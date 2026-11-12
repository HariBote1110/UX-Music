package librarycatalog

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"sort"
	"strings"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type query struct {
	Cursor           *string `json:"cursor,omitempty"`
	Limit            *int    `json:"limit,omitempty"`
	SnapshotRevision *string `json:"snapshotRevision,omitempty"`
	Filter           *string `json:"filter,omitempty"`
	Sort             *string `json:"sort,omitempty"`
	Query            *string `json:"query,omitempty"`
	AlbumId          *string `json:"albumId,omitempty"`
	ArtistId         *string `json:"artistId,omitempty"`
	PlaylistId       *string `json:"playlistId,omitempty"`
}

func queryOf(v any) query { var q query; _ = json.Unmarshal(raw(v), &q); return q }
func value(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}
func subject(c application.Caller) string { return digest(c.Principal) }

type cursor struct {
	Resource, Revision, Subject, Query string
	Offset                             int
	Issued                             int64
}

func (c *Catalog) cursor(caller application.Caller, resource, revision string, q query, offset int) string {
	q.Cursor = nil
	q.Limit = nil
	q.SnapshotRevision = nil
	b := raw(cursor{resource, revision, subject(caller), digest(q), offset, c.options.Clock().Unix()})
	m := hmac.New(sha256.New, c.cursorKey)
	m.Write(b)
	return base64.RawURLEncoding.EncodeToString(b) + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// trackCollections are read by the track projection: the track itself, the playlist
// filter (playlist entries and their migration mappings) and the file inventory.
var trackCollections = []string{storage.Tracks, storage.Playlists, storage.PlaylistEntries, storage.MigrationIDMappings, storage.FileLocators, storage.Assets, storage.CacheEntries, storage.ReplicaProvenance}

// libraryCollections maps a list resource to the collections its rows come from.
// nil means the resource keeps the global revision.
func libraryCollections(resource string) []string {
	switch {
	case resource == "tracks":
		return trackCollections
	case strings.HasPrefix(resource, "album/"):
		return append([]string{storage.Albums}, trackCollections...)
	case resource == "albums":
		return []string{storage.Albums}
	case resource == "artists":
		return []string{storage.Artists}
	case resource == "loudness":
		return []string{storage.Tracks}
	}
	return nil
}

// libraryRevision is the revision a cursor for resource is bound to, so writes to
// unrelated collections (playback, observations, outputs) do not expire it.
func libraryRevision(s repository.Snapshot, resource string) string {
	cols := libraryCollections(resource)
	if cols == nil {
		return s.Revision()
	}
	return s.CollectionRevision(cols...)
}
func (c *Catalog) pageRef(caller application.Caller, s repository.Snapshot, resource string) api.PageRef {
	return c.queryPageRef(caller, s, resource, query{})
}
func (c *Catalog) queryPageRef(caller application.Caller, s repository.Snapshot, resource string, q query) api.PageRef {
	return api.PageRef{Resource: resource, SnapshotRevision: s.Revision(), Cursor: c.cursor(caller, resource, libraryRevision(s, resource), q, 0)}
}

// pageRefAt is for writers that know the post-commit revisions.
func (c *Catalog) pageRefAt(caller application.Caller, resource, snapshot, revision string) api.PageRef {
	return api.PageRef{Resource: resource, SnapshotRevision: snapshot, Cursor: c.cursor(caller, resource, revision, query{}, 0)}
}
func (c *Catalog) projectArtist(caller application.Caller, s repository.Snapshot, a api.Artist) api.Artist {
	q := query{ArtistId: &a.Id}
	a.AlbumsPageRef = c.queryPageRef(caller, s, "albums", q)
	a.TracksPageRef = c.queryPageRef(caller, s, "tracks", q)
	return a
}
func (c *Catalog) bounds(caller application.Caller, resource, snapshot, revision string, q query, n int) (int, int, error) {
	limit := 100
	if q.Limit != nil {
		limit = *q.Limit
	}
	if limit < 1 || limit > 200 {
		return 0, 0, apicore.InvalidRequest()
	}
	if q.SnapshotRevision != nil && *q.SnapshotRevision != snapshot {
		return 0, 0, stale(snapshot)
	}
	start := 0
	if q.Cursor != nil {
		if len(*q.Cursor) > 8192 {
			return 0, 0, apicore.InvalidRequest()
		}
		p := strings.Split(*q.Cursor, ".")
		if len(p) != 2 {
			return 0, 0, apicore.InvalidRequest()
		}
		b, e := base64.RawURLEncoding.DecodeString(p[0])
		sig, e2 := base64.RawURLEncoding.DecodeString(p[1])
		m := hmac.New(sha256.New, c.cursorKey)
		m.Write(b)
		var v cursor
		bound := q
		bound.Cursor = nil
		bound.Limit = nil
		bound.SnapshotRevision = nil
		if e != nil || e2 != nil || !hmac.Equal(sig, m.Sum(nil)) || json.Unmarshal(b, &v) != nil || v.Resource != resource || v.Query != digest(bound) {
			return 0, 0, apicore.InvalidRequest()
		}
		if v.Revision != revision || v.Subject != subject(caller) || c.options.Clock().Sub(time.Unix(v.Issued, 0)) > 15*time.Minute || v.Issued > c.options.Clock().Unix() {
			return 0, 0, apicore.CursorExpired()
		}
		start = v.Offset
	}
	if start < 0 || start > n {
		return 0, 0, apicore.CursorExpired()
	}
	return start, min(start+limit, n), nil
}
func page[T any, V any](c *Catalog, caller application.Caller, s repository.Snapshot, resource string, q query, items []V) (T, error) {
	var out T
	revision := libraryRevision(s, resource)
	start, end, e := c.bounds(caller, resource, s.Revision(), revision, q, len(items))
	if e != nil {
		return out, e
	}
	m := map[string]any{"items": append([]V{}, items[start:end]...), "revision": s.Revision(), "eventWatermark": "0", "snapshotCursor": c.cursor(caller, resource, revision, q, start)}
	if end < len(items) {
		m["nextCursor"] = c.cursor(caller, resource, revision, q, end)
	}
	if json.Unmarshal(raw(m), &out) != nil {
		return out, apicore.InternalError()
	}
	return out, nil
}
func matches(name string, q query) bool {
	return strings.Contains(strings.ToLower(name), strings.ToLower(value(q.Query))) && strings.Contains(strings.ToLower(name), strings.ToLower(value(q.Filter)))
}
func artist(credits []api.ArtistCredit, id *string) bool {
	if id == nil {
		return true
	}
	for _, cr := range credits {
		if cr.ArtistId == *id {
			return true
		}
	}
	return false
}
func sortValid(q query, allowed ...string) error {
	v := value(q.Sort)
	if v == "" {
		return nil
	}
	for _, a := range allowed {
		if v == a || v == "-"+a {
			return nil
		}
	}
	return apicore.InvalidRequest()
}
func (c *Catalog) tracks(ctx context.Context, s repository.Snapshot, caller application.Caller, q query) ([]api.Track, error) {
	if e := sortValid(q, "title", "id", "trackNumber", "album"); e != nil {
		return nil, e
	}
	items, e := all[api.Track](s, storage.Tracks)
	if e != nil {
		return nil, e
	}
	var albums albumIndex
	if strings.TrimPrefix(value(q.Sort), "-") == "album" {
		albums, e = newAlbumIndex(s)
		if e != nil {
			return nil, e
		}
	}
	var playlist map[string]bool
	if q.PlaylistId != nil {
		if c.options.Playlists == nil {
			return nil, apicore.CapabilityUnavailable()
		}
		ids, _, e := c.options.Playlists.PlaylistTrackIds(ctx, caller, *q.PlaylistId)
		if e != nil {
			return nil, failure(e)
		}
		playlist = map[string]bool{}
		for _, id := range ids {
			playlist[id] = true
		}
	}
	out := []api.Track{}
	for _, tr := range items {
		if q.AlbumId != nil && (tr.AlbumId == nil || *tr.AlbumId != *q.AlbumId) || !artist(tr.Artists, q.ArtistId) || !matches(tr.Title, q) || playlist != nil && !playlist[tr.Id] {
			continue
		}
		out = append(out, tr)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		order := 0
		switch strings.TrimPrefix(value(q.Sort), "-") {
		case "id":
			order = strings.Compare(a.Id, b.Id)
		case "trackNumber":
			order = compareNumber(a.Metadata.DiscNumber, b.Metadata.DiscNumber)
			if order == 0 {
				order = compareNumber(a.Metadata.TrackNumber, b.Metadata.TrackNumber)
			}
		case "album":
			order = albums.compare(a, b)
		default:
			order = strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
		}
		if strings.HasPrefix(value(q.Sort), "-") {
			order = -order
		}
		if order == 0 {
			return a.Id < b.Id
		}
		return order < 0
	})
	return out, nil
}
func compareNumber(a, b *int) int {
	av, bv := 0, 0
	if a != nil {
		av = *a
	}
	if b != nil {
		bv = *b
	}
	return av - bv
}

// albumIndex serves the album-grouped track order: albums by title, and within an
// album the album's trackOrder position.
type albumIndex struct {
	albums   map[string]api.Album
	position map[[2]string]int
}

func newAlbumIndex(s repository.Snapshot) (albumIndex, error) {
	list, e := all[api.Album](s, storage.Albums)
	if e != nil {
		return albumIndex{}, e
	}
	idx := albumIndex{albums: map[string]api.Album{}, position: map[[2]string]int{}}
	for _, a := range list {
		idx.albums[a.Id] = a
		for i, id := range a.TrackOrder {
			key := [2]string{a.Id, string(id)}
			if _, seen := idx.position[key]; !seen {
				idx.position[key] = i
			}
		}
	}
	return idx, nil
}

// compare orders tracks with an album first (grouped by album title, then album id),
// then by trackOrder, then by disc, track number, title and id. Tracks without an album,
// or whose album is unknown, follow by title and id.
func (idx albumIndex) compare(a, b api.Track) int {
	aa, okA := idx.album(a)
	bb, okB := idx.album(b)
	if okA != okB {
		if okA {
			return -1
		}
		return 1
	}
	if !okA {
		return titleOrder(a, b)
	}
	if c := strings.Compare(strings.ToLower(aa.Title), strings.ToLower(bb.Title)); c != 0 {
		return c
	}
	if c := strings.Compare(aa.Id, bb.Id); c != 0 {
		return c
	}
	pa, okPA := idx.position[[2]string{aa.Id, a.Id}]
	pb, okPB := idx.position[[2]string{aa.Id, b.Id}]
	if okPA != okPB {
		if okPA {
			return -1
		}
		return 1
	}
	if okPA && pa != pb {
		return pa - pb
	}
	if c := compareNumberLast(a.Metadata.DiscNumber, b.Metadata.DiscNumber); c != 0 {
		return c
	}
	if c := compareNumberLast(a.Metadata.TrackNumber, b.Metadata.TrackNumber); c != 0 {
		return c
	}
	return titleOrder(a, b)
}

func (idx albumIndex) album(t api.Track) (api.Album, bool) {
	if t.AlbumId == nil {
		return api.Album{}, false
	}
	a, ok := idx.albums[*t.AlbumId]
	return a, ok
}

func titleOrder(a, b api.Track) int {
	if c := strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)); c != 0 {
		return c
	}
	return strings.Compare(a.Id, b.Id)
}

// compareNumberLast is compareNumber with missing numbers ordered after present ones.
func compareNumberLast(a, b *int) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	}
	return *a - *b
}
func (c *Catalog) ListTracks(ctx context.Context, caller application.Caller, r api.ListTracksRequest) (api.TrackPage, error) {
	if e := scope(caller, "library.read"); e != nil {
		return api.TrackPage{}, e
	}
	s, e := c.snapshot(ctx)
	if e != nil {
		return api.TrackPage{}, e
	}
	defer s.Close()
	q := queryOf(r.Query)
	items, e := c.tracks(ctx, s, caller, q)
	if e != nil {
		return api.TrackPage{}, e
	}
	p, e := page[api.TrackPage](c, caller, s, "tracks", q, items)
	if e != nil {
		return p, e
	}
	p.Items, e = c.projectPage(ctx, s, caller, p.Items)
	return p, e
}

// projectPage overlays the statistics of a page from one snapshot read, then projects availability.
func (c *Catalog) projectPage(ctx context.Context, s repository.Snapshot, caller application.Caller, items []api.Track) ([]api.Track, error) {
	index, e := application.ReadTrackStatisticsIndex(s)
	if e != nil {
		return items, failure(e)
	}
	index.Overlay(items)
	for i := range items {
		items[i], e = application.ProjectTrackAvailability(ctx, s, caller, items[i], inventoryProjection{c: c, s: s})
		if e != nil {
			return items, failure(e)
		}
	}
	return items, nil
}
func (c *Catalog) albumTracks(ctx context.Context, s repository.Snapshot, caller application.Caller, id string) (api.Album, []api.Track, error) {
	a, ok, e := read[api.Album](s, storage.Albums, id)
	if e != nil {
		return a, nil, e
	}
	if !ok {
		return a, nil, apicore.NotFound()
	}
	sortBy := "trackNumber"
	items, e := c.tracks(ctx, s, caller, query{AlbumId: &id, Sort: &sortBy})
	if e != nil {
		return a, nil, e
	}
	rank := map[string]int{}
	for i, id := range a.TrackOrder {
		rank[id] = i
	}
	if len(rank) > 0 {
		sort.SliceStable(items, func(i, j int) bool {
			a, okA := rank[items[i].Id]
			b, okB := rank[items[j].Id]
			if okA != okB {
				return okA
			}
			return okA && a < b
		})
	}
	return a, items, nil
}
func (c *Catalog) ListAlbumTracks(ctx context.Context, caller application.Caller, r api.ListAlbumTracksRequest) (api.AlbumTrackPage, error) {
	if e := scope(caller, "library.read"); e != nil {
		return api.AlbumTrackPage{}, e
	}
	s, e := c.snapshot(ctx)
	if e != nil {
		return api.AlbumTrackPage{}, e
	}
	defer s.Close()
	q := queryOf(r.Query)
	if e = sortValid(q); e != nil {
		return api.AlbumTrackPage{}, e
	}
	_, items, e := c.albumTracks(ctx, s, caller, r.Path.Id)
	if e != nil {
		return api.AlbumTrackPage{}, e
	}
	filtered := []api.Track{}
	for _, tr := range items {
		if matches(tr.Title, q) {
			filtered = append(filtered, tr)
		}
	}
	p, e := page[api.AlbumTrackPage](c, caller, s, "album/"+r.Path.Id, q, filtered)
	if e != nil {
		return p, e
	}
	p.Items, e = c.projectPage(ctx, s, caller, p.Items)
	return p, e
}
func (c *Catalog) ListAlbums(ctx context.Context, caller application.Caller, r api.ListAlbumsRequest) (api.AlbumPage, error) {
	if e := scope(caller, "library.read"); e != nil {
		return api.AlbumPage{}, e
	}
	s, e := c.snapshot(ctx)
	if e != nil {
		return api.AlbumPage{}, e
	}
	defer s.Close()
	q := queryOf(r.Query)
	if e = sortValid(q, "title", "id"); e != nil {
		return api.AlbumPage{}, e
	}
	items, e := all[api.Album](s, storage.Albums)
	if e != nil {
		return api.AlbumPage{}, e
	}
	out := []api.Album{}
	for _, a := range items {
		if matches(a.Title, q) && artist(a.Artists, q.ArtistId) {
			a = application.ProjectAlbum(a)
			a.TracksPageRef = c.pageRef(caller, s, "album/"+a.Id)
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Title), strings.ToLower(out[j].Title)
		if strings.TrimPrefix(value(q.Sort), "-") == "id" {
			a, b = out[i].Id, out[j].Id
		}
		if a == b {
			return out[i].Id < out[j].Id
		}
		if strings.HasPrefix(value(q.Sort), "-") {
			return a > b
		}
		return a < b
	})
	return page[api.AlbumPage](c, caller, s, "albums", q, out)
}
func (c *Catalog) ListArtists(ctx context.Context, caller application.Caller, r api.ListArtistsRequest) (api.ArtistPage, error) {
	if e := scope(caller, "library.read"); e != nil {
		return api.ArtistPage{}, e
	}
	s, e := c.snapshot(ctx)
	if e != nil {
		return api.ArtistPage{}, e
	}
	defer s.Close()
	q := queryOf(r.Query)
	if e = sortValid(q, "name", "id"); e != nil {
		return api.ArtistPage{}, e
	}
	items, e := all[api.Artist](s, storage.Artists)
	if e != nil {
		return api.ArtistPage{}, e
	}
	out := []api.Artist{}
	for _, a := range items {
		if matches(a.Name, q) {
			a = c.projectArtist(caller, s, a)
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if strings.TrimPrefix(value(q.Sort), "-") == "id" {
			a, b = out[i].Id, out[j].Id
		}
		if a == b {
			return out[i].Id < out[j].Id
		}
		if strings.HasPrefix(value(q.Sort), "-") {
			return a > b
		}
		return a < b
	})
	return page[api.ArtistPage](c, caller, s, "artists", q, out)
}
func (c *Catalog) ListLoudness(ctx context.Context, caller application.Caller, r api.ListLoudnessRequest) (api.LoudnessPage, error) {
	if e := scope(caller, "library.read"); e != nil {
		return api.LoudnessPage{}, e
	}
	s, e := c.snapshot(ctx)
	if e != nil {
		return api.LoudnessPage{}, e
	}
	defer s.Close()
	q := queryOf(r.Query)
	if e = sortValid(q); e != nil {
		return api.LoudnessPage{}, e
	}
	tracks, e := all[api.Track](s, storage.Tracks)
	if e != nil {
		return api.LoudnessPage{}, e
	}
	out := []api.LoudnessMeasurement{}
	for _, tr := range tracks {
		if tr.Loudness != nil && matches(tr.Id, q) {
			out = append(out, (*tr.Loudness)...)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		return cmp.Or(
			cmp.Compare(a.TrackId, b.TrackId),
			cmp.Compare(a.Metric, b.Metric),
			cmp.Compare(a.AlgorithmVersion, b.AlgorithmVersion),
			cmp.Compare(a.AssetHash, b.AssetHash),
			cmp.Compare(a.Value, b.Value),
		) < 0
	})
	return page[api.LoudnessPage](c, caller, s, "loudness", q, out)
}
func (c *Catalog) GetCollectionPreferences(ctx context.Context, caller application.Caller, r api.GetCollectionPreferencesRequest) (api.CollectionPreferencePage, error) {
	if e := scope(caller, "playback.read"); e != nil {
		return api.CollectionPreferencePage{}, e
	}
	s, e := c.snapshot(ctx)
	if e != nil {
		return api.CollectionPreferencePage{}, e
	}
	defer s.Close()
	q := queryOf(r.Query)
	if e = sortValid(q); e != nil {
		return api.CollectionPreferencePage{}, e
	}
	items, e := all[api.CollectionPreference](s, storage.CollectionPreferences)
	if e != nil {
		return api.CollectionPreferencePage{}, e
	}
	out := []api.CollectionPreference{}
	for _, p := range items {
		if matches(p.CollectionId, q) {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CollectionId < out[j].CollectionId })
	return page[api.CollectionPreferencePage](c, caller, s, "preferences", q, out)
}
