package librarycatalog

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func TestInventoryFacts(t *testing.T) {
	c, r, caller, _ := fixture(t)
	s, e := r.Repository.Snapshot(ctx)
	if e != nil {
		t.Fatal(e)
	}
	tr, _, e := read[api.Track](s, storage.Tracks, "t1")
	s.Close()
	if e != nil {
		t.Fatal(e)
	}
	assetID := "asset_test"
	if e = tr.Source.FromFileTrackSource(api.FileTrackSource{Kind: "file", AssetId: &assetID}); e != nil {
		t.Fatal(e)
	}
	path := t.TempDir() + "/track.flac"
	if e = os.WriteFile(path, []byte("audio"), 0600); e != nil {
		t.Fatal(e)
	}
	info, e := os.Stat(path)
	if e != nil {
		t.Fatal(e)
	}
	c.options.Stat = func(p string) (os.FileInfo, error) {
		if p != path {
			return nil, os.ErrNotExist
		}
		return info, nil
	}
	q := repository.CommitRequest{ExpectedRevision: "1", Entities: []repository.EntityChange{
		{Collection: storage.Tracks, ID: "t1", Value: raw(tr)},
		{Collection: storage.FileLocators, ID: "t1", Value: raw(api.FileLocator{Path: path})},
		{Collection: storage.Assets, ID: assetID, Value: raw(api.Asset{AssetId: assetID, ByteSize: "5", ContentType: "audio/flac", Sha256: strings.Repeat("a", 64)})},
		{Collection: storage.ReplicaProvenance, ID: "t1", Value: raw(api.ReplicaProvenance{OriginDeviceId: "dev_remote", OriginTrackId: "origin", LastKnownDisplayName: "Remote"})},
	}}
	if _, e = r.Repository.Commit(ctx, q); e != nil {
		t.Fatal(e)
	}
	r.snapshots = 0
	got, e := c.TrackInventory(ctx, caller, "t1", nil)
	if e != nil || !got.LocalAudio || got.AssetID == nil || *got.AssetID != assetID || got.DownloadJobID != nil || !reflect.DeepEqual(got.RemoteDeviceIDs, []api.DeviceId{"dev_remote"}) {
		t.Fatalf("inventory: %+v, %v", got, e)
	}
	if r.snapshots != 1 {
		t.Fatal("inventory snapshots", r.snapshots)
	}
	r.snapshots = 0
	track, e := c.GetTrack(ctx, caller, decode[api.GetTrackRequest](t, `{"path":{"id":"t1"}}`))
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "Track", track)
	if r.snapshots != 1 || !track.Availability.LocalAudio {
		t.Fatal("track projection snapshot", r.snapshots, track.Availability)
	}
	c.options.Stat = func(string) (os.FileInfo, error) { return nil, os.ErrPermission }
	got, e = c.TrackInventory(ctx, caller, "t1", nil)
	if e != nil || got.LocalAudio {
		t.Fatalf("unreadable: %+v, %v", got, e)
	}
}

func TestCursorBindingsAndFiltering(t *testing.T) {
	c, _, caller, _ := fixture(t)
	p, e := c.ListTracks(ctx, caller, decode[api.ListTracksRequest](t, `{"query":{"limit":1,"sort":"-title"}}`))
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "TrackPage", p)
	if p.Items[0].Id != "t2" {
		t.Fatal(p.Items)
	}
	_, e = c.ListTracks(ctx, caller, api.ListTracksRequest{Query: &api.ListTracksQuery{Cursor: p.NextCursor}})
	code(t, e, "invalid_request")
	_, e = c.ListTracks(ctx, caller, api.ListTracksRequest{Query: &api.ListTracksQuery{Cursor: stringPointer("tampered")}})
	code(t, e, "invalid_request")
	clock := c.options.Clock
	c.options.Clock = func() time.Time { return clock().Add(16 * time.Minute) }
	_, e = c.ListTracks(ctx, caller, api.ListTracksRequest{Query: &api.ListTracksQuery{Cursor: p.NextCursor, Sort: stringPointer("-title")}})
	code(t, e, "cursor_expired")
	c.options.Clock = clock
	q := decode[api.ListTracksRequest](t, `{"query":{"albumId":"a1","artistId":"r1","query":"SONG","filter":"2","sort":"-title"}}`)
	p, e = c.ListTracks(ctx, caller, q)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "TrackPage", p)
	ids, e := c.ResolveCollection(ctx, caller, api.CollectionRef{Kind: "libraryQuery", Revision: "1", Query: &api.TrackQuery{AlbumId: q.Query.AlbumId, ArtistId: q.Query.ArtistId, Query: q.Query.Query, Filter: q.Query.Filter, Sort: q.Query.Sort}})
	if e != nil || !reflect.DeepEqual(ids, []api.TrackId{p.Items[0].Id}) || len(p.Items) != 1 {
		t.Fatalf("query resolver: %v %v %+v", ids, e, p)
	}
	_, e = c.ListTracks(ctx, caller, decode[api.ListTracksRequest](t, `{"query":{"limit":201}}`))
	code(t, e, "invalid_request")
	_, e = c.ListTracks(ctx, caller, decode[api.ListTracksRequest](t, `{"query":{"sort":"unknown"}}`))
	code(t, e, "invalid_request")
	_, e = c.ResolveCollection(ctx, caller, decode[api.CollectionRef](t, `{"kind":"album","id":"a1","revision":"0"}`))
	code(t, e, "precondition_failed")
}
func stringPointer(s string) *string { return &s }

func TestWriteAtomicityAndRetry(t *testing.T) {
	c, r, caller, _ := fixture(t)
	req := decode[api.SetAlbumTrackOrderRequest](t, `{"path":{"id":"a1"},"body":{"expectedRevision":"1","trackIds":["t1","t2"]}}`)
	r.beforeCommit = func() {
		if _, e := r.Repository.Commit(ctx, repository.CommitRequest{ExpectedRevision: "1"}); e != nil {
			t.Fatal(e)
		}
	}
	a, e := c.SetAlbumTrackOrder(ctx, caller, req)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "Album", a)
	if len(r.commits) != 2 || r.commits[0].ExpectedRevision != "1" || r.commits[1].ExpectedRevision != "2" || a.Revision != "3" {
		t.Fatal("revision retry", r.commits, a)
	}
	again, e := c.SetAlbumTrackOrder(ctx, caller, req)
	if e != nil || !reflect.DeepEqual(a, again) || len(r.commits) != 2 {
		t.Fatal("replay", again, e)
	}
	req.Body.TrackIds = []api.TrackId{"t2", "t1"}
	_, e = c.SetAlbumTrackOrder(ctx, caller, req)
	code(t, e, "precondition_failed")
	caller.RequestID = "preferences"
	pr := decode[api.SetCollectionPreferencesRequest](t, `{"body":{"collectionId":"album:a1","expectedRevision":"0","shuffle":"off"}}`)
	pref, e := c.SetCollectionPreferences(ctx, caller, pr)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "CollectionPreferencePage", pref)
	againPref, e := c.SetCollectionPreferences(ctx, caller, pr)
	if e != nil || !reflect.DeepEqual(pref, againPref) || len(r.commits) != 3 {
		t.Fatal("preference replay", e)
	}
	readPref, e := c.GetCollectionPreferences(ctx, caller, api.GetCollectionPreferencesRequest{})
	if e != nil || !reflect.DeepEqual(pref.Items, readPref.Items) {
		t.Fatal("preference persisted", e)
	}
	valid(t, "CollectionPreferencePage", readPref)
	for _, commit := range r.commits {
		if len(commit.Entities) != len(commit.ChangeLog) || len(commit.Receipts) != 1 {
			t.Fatal("atomic commit", commit)
		}
		for i, entity := range commit.Entities {
			change := commit.ChangeLog[i]
			if entity.Collection != change.Collection || entity.ID != change.ID || entity.Delete != change.Delete || !reflect.DeepEqual(entity.Value, change.Value) {
				t.Fatal("change log differs", entity, change)
			}
			var v any
			if json.Unmarshal(entity.Value, &v) != nil {
				t.Fatal("invalid entity JSON")
			}
			valid(t, storage.Schemas[entity.Collection], v)
		}
	}
}

func TestRootValidation(t *testing.T) {
	c, r, caller, _ := fixture(t)
	req := decode[api.SetLibraryRootsRequest](t, `{"body":{"expectedRevision":"0","grantIds":["music"]}}`)
	_, e := c.SetLibraryRoots(ctx, caller, req)
	code(t, e, "revision_conflict")
	req.Body.ExpectedRevision = "1"
	c.options.ResolveGrant = func(context.Context, application.Caller, api.GrantId) (string, error) { return "relative/music", nil }
	_, e = c.SetLibraryRoots(ctx, caller, req)
	code(t, e, "invalid_request")
	c.options.ResolveGrant = func(context.Context, application.Caller, api.GrantId) (string, error) { return "/music", nil }
	unscoped := caller
	unscoped.Principal.Scopes = apicore.ScopeSet{}
	_, e = c.SetLibraryRoots(ctx, unscoped, req)
	code(t, e, "permission_denied")
	if len(r.commits) != 0 {
		t.Fatal("invalid write committed")
	}
	roots, e := c.SetLibraryRoots(ctx, caller, req)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "LibraryRoots", roots)
	for _, entity := range r.commits[0].Entities {
		var v any
		if json.Unmarshal(entity.Value, &v) != nil {
			t.Fatal("entity JSON")
		}
		valid(t, storage.Schemas[entity.Collection], v)
	}
	caller.RequestID = "clear-roots"
	req.Body.ExpectedRevision = roots.Revision
	req.Body.GrantIds = []api.GrantId{}
	roots, e = c.SetLibraryRoots(ctx, caller, req)
	if e != nil || len(roots.Roots) != 0 {
		t.Fatal("clear roots", roots, e)
	}
	valid(t, "LibraryRoots", roots)
	commit := r.commits[1]
	if len(commit.Entities) != 2 || len(commit.ChangeLog) != 2 || !commit.Entities[0].Delete || !commit.Entities[1].Delete || len(commit.Receipts) != 1 {
		t.Fatal("root removal", commit)
	}
}

func TestStoredLoudness(t *testing.T) {
	c, r, caller, _ := fixture(t)
	s, e := r.Repository.Snapshot(ctx)
	if e != nil {
		t.Fatal(e)
	}
	tr, _, e := read[api.Track](s, storage.Tracks, "t1")
	s.Close()
	if e != nil {
		t.Fatal(e)
	}
	measurements := []api.LoudnessMeasurement{{TrackId: tr.Id, Metric: "integratedLufs", Value: -14, AlgorithmVersion: "test-v1", AssetHash: strings.Repeat("a", 64)}}
	tr.Loudness = &measurements
	if _, e = r.Repository.Commit(ctx, repository.CommitRequest{ExpectedRevision: "1", Entities: []repository.EntityChange{{Collection: storage.Tracks, ID: tr.Id, Value: raw(tr)}}}); e != nil {
		t.Fatal(e)
	}
	p, e := c.ListLoudness(ctx, caller, api.ListLoudnessRequest{})
	if e != nil || !reflect.DeepEqual(p.Items, measurements) {
		t.Fatal("loudness", p, e)
	}
	valid(t, "LoudnessPage", p)
}
