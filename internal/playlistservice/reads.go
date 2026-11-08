package playlistservice

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type storedEntry struct {
	key   string
	value api.PlaylistEntry
}

func playlistEntries(snap repository.Snapshot, id string) ([]storedEntry, error) {
	es, err := entities(snap, storage.PlaylistEntries)
	if err != nil {
		return nil, err
	}
	mappings, err := all[api.MigrationIdMapping](snap, storage.MigrationIDMappings)
	if err != nil {
		return nil, err
	}
	parents := map[string]string{}
	for _, m := range mappings {
		if m.Kind == "playlistEntryParent" {
			parents[m.LegacyKey] = m.NewId
		}
	}
	out := []storedEntry{}
	for _, e := range es {
		var v api.PlaylistEntry
		if err = json.Unmarshal(e.Value, &v); err != nil {
			return nil, failure(err)
		}
		// New IDs include their permanent parent; migrated entries use ID mappings.
		if strings.HasPrefix(e.ID, id+"/") || parents[v.EntryId] == id {
			out = append(out, storedEntry{key: e.ID, value: v})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].value, out[j].value
		if a.Position != b.Position {
			return a.Position < b.Position
		}
		return a.EntryId < b.EntryId
	})
	return out, nil
}

type pageQuery struct {
	Cursor           *string
	Limit            *int
	SnapshotRevision *string
	Filter           *string
	Sort             *string
	Query            *string
}

func query(v any) pageQuery { var p pageQuery; _ = json.Unmarshal(encoded(v), &p); return p }

type pageCursor struct {
	Resource, Revision, Subject, Query string
	Offset                             int
	Issued                             int64
}

func subject(c application.Caller) string {
	scopes := []string{}
	for scope := range c.Principal.Scopes {
		scopes = append(scopes, scope)
	}
	sort.Strings(scopes)
	return string(encoded([]any{c.Principal.Kind, c.Principal.DeviceID, c.Principal.CredentialGeneration, scopes}))
}
func (s *Service) cursor(c application.Caller, resource, revision, q string, offset int) string {
	raw := encoded(pageCursor{resource, revision, subject(c), q, offset, s.options.Clock().Unix()})
	mac := hmac.New(sha256.New, s.cursorKey[:])
	mac.Write(raw)
	return base64.RawURLEncoding.EncodeToString(raw) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
func queryBinding(q pageQuery) string { return string(encoded([]any{q.Filter, q.Sort, q.Query})) }

// page checks snapshot against SnapshotRevision and binds cursors to revision, which
// may be narrower than the snapshot (for example the playlists collection revision).
func (s *Service) page(c application.Caller, resource, snapshot, revision string, q pageQuery, length int) (int, int, error) {
	limit := 100
	if q.Limit != nil {
		limit = *q.Limit
	}
	if limit < 1 || limit > 200 {
		return 0, 0, apicore.InvalidRequest()
	}
	if q.Filter != nil && *q.Filter != "" || q.Sort != nil && *q.Sort != "" {
		return 0, 0, apicore.InvalidRequest()
	}
	if q.SnapshotRevision != nil && *q.SnapshotRevision != snapshot {
		return 0, 0, precondition(snapshot)
	}
	start := 0
	if q.Cursor != nil {
		parts := strings.Split(*q.Cursor, ".")
		if len(*q.Cursor) > 8192 || len(parts) != 2 {
			return 0, 0, apicore.CursorExpired()
		}
		raw, e1 := base64.RawURLEncoding.DecodeString(parts[0])
		sig, e2 := base64.RawURLEncoding.DecodeString(parts[1])
		mac := hmac.New(sha256.New, s.cursorKey[:])
		mac.Write(raw)
		var v pageCursor
		if e1 != nil || e2 != nil || !hmac.Equal(sig, mac.Sum(nil)) || json.Unmarshal(raw, &v) != nil || v.Resource != resource || v.Revision != revision || v.Subject != subject(c) || v.Query != queryBinding(q) && v.Query != "" || s.options.Clock().Sub(time.Unix(v.Issued, 0)) > 15*time.Minute || v.Issued > s.options.Clock().Unix() {
			return 0, 0, apicore.CursorExpired()
		}
		start = v.Offset
	}
	if start < 0 || start > length {
		return 0, 0, apicore.CursorExpired()
	}
	return start, min(start+limit, length), nil
}
func (s *Service) snapshot(ctx context.Context, c application.Caller) (repository.Snapshot, error) {
	if err := authenticated(c); err != nil {
		return nil, err
	}
	snap, err := s.options.Repository.Snapshot(ctx)
	return snap, failure(err)
}
func (s *Service) GetPlaylist(ctx context.Context, c application.Caller, r api.GetPlaylistRequest) (api.Playlist, error) {
	snap, err := s.snapshot(ctx, c)
	if err != nil {
		return api.Playlist{}, err
	}
	defer snap.Close()
	p, err := read[api.Playlist](snap, storage.Playlists, r.Path.Id)
	if err != nil {
		return p, err
	}
	return s.project(c, p), nil
}
func (s *Service) ListPlaylistEntries(ctx context.Context, c application.Caller, r api.ListPlaylistEntriesRequest) (api.PlaylistEntryPage, error) {
	var out api.PlaylistEntryPage
	snap, err := s.snapshot(ctx, c)
	if err != nil {
		return out, err
	}
	defer snap.Close()
	p, err := read[api.Playlist](snap, storage.Playlists, r.Path.Id)
	if err != nil {
		return out, err
	}
	entries, err := playlistEntries(snap, p.Id)
	if err != nil {
		return out, err
	}
	resource := "playlists/" + p.Id + "/entries"
	q := query(r.Query)
	start, end, err := s.page(c, resource, p.Revision, p.Revision, q, len(entries))
	if err != nil {
		return out, err
	}
	out = api.PlaylistEntryPage{Items: []api.PlaylistEntry{}, Revision: p.Revision, EventWatermark: "0", SnapshotCursor: s.cursor(c, resource, p.Revision, queryBinding(q), start)}
	for _, entry := range entries[start:end] {
		out.Items = append(out.Items, entry.value)
	}
	if end < len(entries) {
		out.NextCursor = pointer(s.cursor(c, resource, p.Revision, queryBinding(q), end))
	}
	return out, nil
}
func (s *Service) ListPlaylists(ctx context.Context, c application.Caller, r api.ListPlaylistsRequest) (api.PlaylistPage, error) {
	var out api.PlaylistPage
	snap, err := s.snapshot(ctx, c)
	if err != nil {
		return out, err
	}
	defer snap.Close()
	playlists, err := all[api.Playlist](snap, storage.Playlists)
	if err != nil {
		return out, err
	}
	q := query(r.Query)
	filtered := []api.Playlist{}
	for _, p := range playlists {
		if q.Query == nil || strings.Contains(strings.ToLower(p.Title), strings.ToLower(*q.Query)) {
			filtered = append(filtered, p)
		}
	}
	sort.Slice(filtered, func(i, j int) bool {
		if filtered[i].Title != filtered[j].Title {
			return filtered[i].Title < filtered[j].Title
		}
		return filtered[i].Id < filtered[j].Id
	})
	revision := snap.CollectionRevision(storage.Playlists)
	start, end, err := s.page(c, "playlists", snap.Revision(), revision, q, len(filtered))
	if err != nil {
		return out, err
	}
	out = api.PlaylistPage{Items: []api.Playlist{}, Revision: snap.Revision(), EventWatermark: "0", SnapshotCursor: s.cursor(c, "playlists", revision, queryBinding(q), start)}
	for _, p := range filtered[start:end] {
		out.Items = append(out.Items, s.project(c, p))
	}
	if end < len(filtered) {
		out.NextCursor = pointer(s.cursor(c, "playlists", revision, queryBinding(q), end))
	}
	return out, nil
}
func (s *Service) PlaylistTrackIds(ctx context.Context, c application.Caller, id api.PlaylistId) ([]api.TrackId, error) {
	snap, err := s.snapshot(ctx, c)
	if err != nil {
		return nil, err
	}
	defer snap.Close()
	if _, err = read[api.Playlist](snap, storage.Playlists, id); err != nil {
		return nil, err
	}
	return playlistTrackIDs(snap, id)
}
func playlistTrackIDs(snap repository.Snapshot, id string) ([]string, error) {
	entries, err := playlistEntries(snap, id)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		ids = append(ids, entry.value.TrackId)
	}
	return ids, nil
}
func (s *Service) resolveSource(ctx context.Context, c application.Caller, snap repository.Snapshot, source api.QueueSource) ([]string, error) {
	kind, err := source.Discriminator()
	if err != nil {
		return nil, apicore.InvalidRequest()
	}
	if kind == "inlineTrackIds" {
		v, e := source.AsInlineTrackIds()
		if e != nil {
			return nil, apicore.InvalidRequest()
		}
		return v.TrackIds, nil
	}
	ref, err := source.AsCollectionRef()
	if err != nil {
		return nil, apicore.InvalidRequest()
	}
	if kind != "libraryQuery" && (ref.Id == nil || *ref.Id == "") {
		return nil, apicore.InvalidRequest()
	}
	switch kind {
	case "album":
		album, e := s.album(ctx, snap, *ref.Id)
		if e != nil {
			return nil, failure(e)
		}
		if album.Revision != ref.Revision {
			return nil, precondition(album.Revision)
		}
		return album.TrackOrder, nil
	case "playlist":
		p, e := read[api.Playlist](snap, storage.Playlists, *ref.Id)
		if e != nil {
			return nil, e
		}
		if p.Revision != ref.Revision {
			return nil, precondition(p.Revision)
		}
		return playlistTrackIDs(snap, p.Id)
	case "recommendation":
		return s.recommendationTrackIDs(snap, ref)
	case "libraryQuery":
		if ref.Query == nil {
			return nil, apicore.InvalidRequest()
		}
		if ref.Revision != snap.Revision() {
			return nil, precondition(snap.Revision())
		}
		q := ref.Query
		if q.Cursor != nil || q.Limit != nil || q.Filter != nil && *q.Filter != "" || q.Sort != nil && *q.Sort != "" {
			return nil, apicore.InvalidRequest()
		}
		tracks, e := all[api.Track](snap, storage.Tracks)
		if e != nil {
			return nil, e
		}
		allowed := map[string]bool{}
		if q.PlaylistId != nil {
			if _, e = read[api.Playlist](snap, storage.Playlists, *q.PlaylistId); e != nil {
				return nil, e
			}
			ids, e := playlistTrackIDs(snap, *q.PlaylistId)
			if e != nil {
				return nil, e
			}
			for _, id := range ids {
				allowed[id] = true
			}
		}
		ids := []string{}
		for _, track := range tracks {
			if q.AlbumId != nil && (track.AlbumId == nil || *q.AlbumId != *track.AlbumId) {
				continue
			}
			if q.PlaylistId != nil && !allowed[track.Id] {
				continue
			}
			if q.Query != nil && !strings.Contains(strings.ToLower(track.Title+" "+track.Metadata.ArtistText), strings.ToLower(*q.Query)) {
				continue
			}
			if q.ArtistId != nil {
				found := false
				for _, credit := range track.Artists {
					if credit.ArtistId == *q.ArtistId {
						found = true
					}
				}
				if !found {
					continue
				}
			}
			ids = append(ids, track.Id)
		}
		return ids, nil
	default:
		return nil, apicore.InvalidRequest()
	}
}
func unsigned(v string) uint64 { n, _ := strconv.ParseUint(v, 10, 64); return n }
