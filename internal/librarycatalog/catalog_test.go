package librarycatalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

var ctx = context.Background()

func decode[T any](t *testing.T, value string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(value), &v); err != nil {
		t.Fatal(err)
	}
	return v
}
func valid(t *testing.T, schema string, value any) {
	t.Helper()
	l := openapi3.NewLoader()
	d, e := l.LoadFromFile("../../api/openapi.yaml")
	if e != nil {
		t.Fatal(e)
	}
	b, e := json.Marshal(value)
	if e != nil {
		t.Fatal(e)
	}
	var v any
	if e = json.Unmarshal(b, &v); e != nil {
		t.Fatal(e)
	}
	if e = d.Components.Schemas[schema].Value.VisitJSON(v); e != nil {
		t.Fatalf("%s: %v\n%s", schema, e, b)
	}
}
func code(t *testing.T, err error, want string) {
	t.Helper()
	var e *apicore.APIError
	if !errors.As(err, &e) || e.Code != want {
		t.Fatalf("got %v, want %s", err, want)
	}
	valid(t, "ApiError", e.ErrorDTO())
}

type observedRepo struct {
	repository.Repository
	commits      []repository.CommitRequest
	snapshots    int
	beforeCommit func()
}

func (r *observedRepo) Commit(c context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	r.commits = append(r.commits, q)
	if r.beforeCommit != nil {
		hook := r.beforeCommit
		r.beforeCommit = nil
		hook()
	}
	return r.Repository.Commit(c, q)
}

func (r *observedRepo) Snapshot(c context.Context) (repository.Snapshot, error) {
	r.snapshots++
	return r.Repository.Snapshot(c)
}

type delegated struct {
	revision api.Revision
	ids      []api.TrackId
	err      error
}

func (d *delegated) PlaylistTrackIds(context.Context, application.Caller, api.PlaylistId) ([]api.TrackId, api.Revision, error) {
	return d.ids, d.revision, d.err
}
func (d *delegated) RecommendationTrackIds(context.Context, application.Caller, api.CollectionRef) ([]api.TrackId, error) {
	return d.ids, d.err
}
func fixture(t *testing.T) (*Catalog, *observedRepo, application.Caller, *delegated) {
	t.Helper()
	r, e := repository.Open(t.TempDir(), repository.Options{})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { r.Close() })
	o := &observedRepo{Repository: r}
	d := &delegated{revision: "1", ids: []api.TrackId{"t2", "t1"}}
	c := New(Options{Repository: o, Clock: func() time.Time { return time.Unix(1800000000, 0) }, Playlists: d, Recommendations: d, Stat: func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }, ResolveGrant: func(_ context.Context, _ application.Caller, g api.GrantId) (string, error) {
		return "/music/" + g, nil
	}})
	caller := application.Caller{Principal: apicore.LocalPrincipal(), RequestID: "write-1"}
	entities := []repository.EntityChange{}
	add := func(col, id, raw string) {
		entities = append(entities, repository.EntityChange{Collection: col, ID: id, Value: []byte(raw)})
	}
	for i := 1; i <= 2; i++ {
		id := fmt.Sprint(i)
		add(storage.Tracks, "t"+id, `{"id":"t`+id+`","title":"Song `+id+`","revision":"1","albumId":"a1","artists":[{"artistId":"r1","name":"Same"}],"source":{"kind":"file"},"metadata":{"albumArtistText":"Same","artistText":"Same","composerText":"","composers":[],"genreText":"","genres":[],"trackNumber":`+fmt.Sprint(3-i)+`,"originalTechnicalMetadata":{"format":"flac","formatLabel":"FLAC"}},"statistics":{"playCount":"0","skipCount":"0"},"availability":{"localAudio":true,"playable":true,"remoteDeviceIds":[],"state":"local","revision":"1"}}`)
		add(storage.Albums, "a"+id, `{"id":"a`+id+`","title":"Same","artists":[],"revision":"1","trackCount":2,"trackOrder":[],"tracksPageRef":{"resource":"tracks","snapshotRevision":"1","cursor":"seed"}}`)
		add(storage.Artists, "r"+id, `{"id":"r`+id+`","name":"Same","revision":"1","albumsPageRef":{"resource":"albums","snapshotRevision":"1","cursor":"seed"}}`)
	}
	if _, e = r.Commit(ctx, repository.CommitRequest{ExpectedRevision: "0", Entities: entities}); e != nil {
		t.Fatal(e)
	}
	return c, o, caller, d
}

func TestCatalogReads(t *testing.T) {
	c, r, caller, _ := fixture(t)
	page, e := c.ListTracks(ctx, caller, decode[api.ListTracksRequest](t, `{"query":{"limit":1}}`))
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "TrackPage", page)
	if len(page.Items) != 1 || page.NextCursor == nil {
		t.Fatalf("page: %+v", page)
	}
	if page.Items[0].Availability.LocalAudio {
		t.Fatal("missing locator reported local")
	}
	q := decode[api.ListTracksRequest](t, `{"query":{"limit":1,"cursor":"`+*page.NextCursor+`"}}`)
	p2, e := c.ListTracks(ctx, caller, q)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "TrackPage", p2)
	if p2.Items[0].Id == page.Items[0].Id {
		t.Fatal("repeated page")
	}
	other := caller
	other.Principal = apicore.DevicePrincipal("dev_other", apicore.DefaultDeviceGrant())
	_, e = c.ListTracks(ctx, other, q)
	code(t, e, "cursor_expired")
	for _, name := range []string{"AlbumPage", "ArtistPage"} {
		var v any
		if name == "AlbumPage" {
			v, e = c.ListAlbums(ctx, caller, api.ListAlbumsRequest{})
		} else {
			v, e = c.ListArtists(ctx, caller, api.ListArtistsRequest{})
		}
		if e != nil {
			t.Fatal(e)
		}
		valid(t, name, v)
		switch p := v.(type) {
		case api.AlbumPage:
			if len(p.Items) != 2 || p.Items[0].Id != "a1" || p.Items[1].Id != "a2" {
				t.Fatalf("lost same-name albums: %+v", p.Items)
			}
		case api.ArtistPage:
			if len(p.Items) != 2 || p.Items[0].Id != "r1" || p.Items[1].Id != "r2" {
				t.Fatalf("lost same-name artists: %+v", p.Items)
			}
		}
	}
	tr, e := c.GetTrack(ctx, caller, decode[api.GetTrackRequest](t, `{"path":{"id":"t1"}}`))
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "Track", tr)
	a, e := c.GetAlbum(ctx, caller, decode[api.GetAlbumRequest](t, `{"path":{"id":"a1"}}`))
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "Album", a)
	ar, e := c.GetArtist(ctx, caller, decode[api.GetArtistRequest](t, `{"path":{"id":"r1"}}`))
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "Artist", ar)
	artistTracks, e := c.ListTracks(ctx, caller, api.ListTracksRequest{Query: &api.ListTracksQuery{ArtistId: &ar.Id, Cursor: &ar.TracksPageRef.Cursor}})
	if e != nil || len(artistTracks.Items) != 2 {
		t.Fatalf("artist track page reference: %+v, %v", artistTracks, e)
	}
	valid(t, "TrackPage", artistTracks)
	artistAlbums, e := c.ListAlbums(ctx, caller, api.ListAlbumsRequest{Query: &api.ListAlbumsQuery{ArtistId: &ar.Id, Cursor: &ar.AlbumsPageRef.Cursor}})
	if e != nil {
		t.Fatal("artist album page reference", e)
	}
	valid(t, "AlbumPage", artistAlbums)
	at, e := c.ListAlbumTracks(ctx, caller, decode[api.ListAlbumTracksRequest](t, `{"path":{"id":"a1"}}`))
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "AlbumTrackPage", at)
	if at.Items[0].Id != "t2" {
		t.Fatal("disc/track order")
	}
	loud, e := c.ListLoudness(ctx, caller, api.ListLoudnessRequest{})
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "LoudnessPage", loud)
	roots, e := c.GetLibraryRoots(ctx, caller, api.GetLibraryRootsRequest{})
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "LibraryRoots", roots)
	prefs, e := c.GetCollectionPreferences(ctx, caller, api.GetCollectionPreferencesRequest{})
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "CollectionPreferencePage", prefs)
	_, e = r.Repository.Commit(ctx, repository.CommitRequest{ExpectedRevision: "1", Entities: []repository.EntityChange{{Collection: storage.Tracks, ID: "t2", Delete: true}}})
	if e != nil {
		t.Fatal(e)
	}
	_, e = c.ListTracks(ctx, caller, q)
	code(t, e, "cursor_expired")
}
func TestCollectionResolver(t *testing.T) {
	c, _, caller, d := fixture(t)
	for _, kind := range []string{"album", "playlist", "recommendation", "libraryQuery"} {
		ref := decode[api.CollectionRef](t, `{"kind":"`+kind+`","id":"a1","revision":"1","query":{}}`)
		ids, e := c.ResolveCollection(ctx, caller, ref)
		if e != nil {
			t.Fatal(e)
		}
		if len(ids) != 2 {
			t.Fatalf("%s: %v", kind, ids)
		}
	}
	d.ids = make([]api.TrackId, 5000)
	for i := range d.ids {
		d.ids[i] = fmt.Sprintf("track_%d", i)
	}
	ref := decode[api.CollectionRef](t, `{"kind":"playlist","id":"p1","revision":"1"}`)
	if _, e := c.ResolveCollection(ctx, caller, ref); e != nil {
		t.Fatal(e)
	}
	d.ids = append(d.ids, "last")
	_, e := c.ResolveCollection(ctx, caller, ref)
	code(t, e, "payload_too_large")
	var tooLarge *apicore.APIError
	if !errors.As(e, &tooLarge) || !reflect.DeepEqual(tooLarge.Details, api.LimitErrorDetails{Kind: "limit", Maximum: 5000, Actual: 5001}) {
		t.Fatal("limit details", e)
	}
	_, e = c.SetAlbumTrackOrder(ctx, caller, decode[api.SetAlbumTrackOrderRequest](t, `{"path":{"id":"a1"},"body":{"expectedRevision":"1","trackIds":["t1","t2"]}}`))
	if e != nil {
		t.Fatal(e)
	}
	ids, e := c.ResolveCollection(ctx, caller, decode[api.CollectionRef](t, `{"kind":"album","id":"a1","revision":"2"}`))
	if e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(ids, []api.TrackId{"t1", "t2"}) {
		t.Fatal(ids)
	}
	_, e = c.ResolveCollection(ctx, caller, decode[api.CollectionRef](t, `{"kind":"album","id":"missing","revision":"1"}`))
	code(t, e, "not_found")
}
func TestCatalogWrites(t *testing.T) {
	c, r, caller, _ := fixture(t)
	req := decode[api.SetAlbumTrackOrderRequest](t, `{"path":{"id":"a1"},"body":{"expectedRevision":"0","trackIds":["t1","t2"]}}`)
	_, e := c.SetAlbumTrackOrder(ctx, caller, req)
	code(t, e, "revision_conflict")
	req.Body.ExpectedRevision = "1"
	req.Body.TrackIds = []api.TrackId{"t1", "t1"}
	_, e = c.SetAlbumTrackOrder(ctx, caller, req)
	code(t, e, "invalid_request")
	req.Body.TrackIds = []api.TrackId{"t1", "t2"}
	a, e := c.SetAlbumTrackOrder(ctx, caller, req)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "Album", a)
	if len(r.commits) != 1 || len(r.commits[0].ChangeLog) != 1 || len(r.commits[0].Receipts) != 1 {
		t.Fatal(r.commits)
	}
	again, e := c.SetAlbumTrackOrder(ctx, caller, req)
	if e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(a, again) || len(r.commits) != 1 {
		t.Fatal("replay committed")
	}
	roots := decode[api.SetLibraryRootsRequest](t, `{"body":{"expectedRevision":"2","grantIds":["music"]}}`)
	remote := caller
	remote.Principal = apicore.DevicePrincipal("dev_other", apicore.DefaultDeviceGrant())
	_, e = c.SetLibraryRoots(ctx, remote, roots)
	code(t, e, "permission_denied")
	caller.RequestID = "roots"
	v, e := c.SetLibraryRoots(ctx, caller, roots)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "LibraryRoots", v)
	if len(r.commits) != 2 || len(r.commits[1].ChangeLog) != 2 {
		t.Fatal("roots commit")
	}
	if _, e = c.SetLibraryRoots(ctx, caller, roots); e != nil || len(r.commits) != 2 {
		t.Fatal("roots replay", e)
	}
	caller.RequestID = "pref"
	p, e := c.SetCollectionPreferences(ctx, caller, decode[api.SetCollectionPreferencesRequest](t, `{"body":{"collectionId":"a1","expectedRevision":"0","shuffle":"on"}}`))
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "CollectionPreferencePage", p)
	if len(r.commits) != 3 || len(r.commits[2].ChangeLog) != 1 {
		t.Fatal("preference commit")
	}
}

func TestPlaylistCollectionRevision(t *testing.T) {
	c, _, caller, d := fixture(t)
	d.revision = "1"
	id := "playlist_test"
	ref := api.CollectionRef{Kind: "playlist", Id: &id, Revision: d.revision}
	ids, err := c.ResolveCollection(ctx, caller, ref)
	if err != nil || !reflect.DeepEqual(ids, d.ids) {
		t.Fatalf("current: %v %v", ids, err)
	}
	d.revision, err = nextRevision(d.revision)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.ResolveCollection(ctx, caller, ref)
	code(t, err, "precondition_failed")
}
