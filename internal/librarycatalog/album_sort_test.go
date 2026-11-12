package librarycatalog

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// albumSortFixture has albums whose titles order differently from their ids, a track
// order that differs from track numbers, a track outside its album's trackOrder, and
// tracks without an album. Track titles interleave the albums, so title order differs
// from album order.
func albumSortFixture(t *testing.T) (*Catalog, application.Caller) {
	t.Helper()
	r, e := repository.Open(t.TempDir(), repository.Options{})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { r.Close() })
	o := &observedRepo{Repository: r}
	c := New(Options{Repository: o, Clock: func() time.Time { return time.Unix(1800000000, 0) }, Stat: func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }, ResolveGrant: func(_ context.Context, _ application.Caller, g api.GrantId) (string, error) {
		return "/music/" + g, nil
	}})
	caller := application.Caller{Principal: apicore.LocalPrincipal(), RequestID: "album-sort-1"}
	type track struct {
		id, title, album string
		disc, number     int
	}
	tracks := []track{
		{"t1", "Charlie", "a1", 1, 1},
		{"t2", "Foxtrot", "a1", 1, 2},
		{"t3", "Delta", "a1", 1, 3},
		{"t4", "Bravo", "a2", 1, 2},
		{"t5", "Echo", "a2", 1, 1},
		{"t6", "Aardvark", "", 0, 0},
		{"t7", "Zulu", "", 0, 0},
		{"t8", "Golf", "a0", 1, 1},
	}
	entities := []repository.EntityChange{}
	for _, tr := range tracks {
		m := map[string]any{
			"id": tr.id, "title": tr.title, "revision": "1",
			"artists":      []any{map[string]any{"artistId": "r1", "name": "Same"}},
			"source":       map[string]any{"kind": "file"},
			"metadata":     map[string]any{"albumArtistText": "Same", "artistText": "Same", "composerText": "", "composers": []any{}, "genreText": "", "genres": []any{}, "discNumber": tr.disc, "trackNumber": tr.number, "originalTechnicalMetadata": map[string]any{"format": "flac", "formatLabel": "FLAC"}},
			"statistics":   map[string]any{"playCount": "0", "skipCount": "0"},
			"availability": map[string]any{"localAudio": false, "playable": false, "remoteDeviceIds": []any{}, "state": "local", "revision": "1"},
		}
		if tr.album != "" {
			m["albumId"] = tr.album
		}
		b, _ := json.Marshal(m)
		entities = append(entities, repository.EntityChange{Collection: storage.Tracks, ID: tr.id, Value: b})
	}
	albums := []struct {
		id, title string
		order     []string
	}{
		{"a0", "Alpha", nil},
		{"a1", "Beta", []string{"t3", "t1"}},
		{"a2", "Alpha", nil},
	}
	for _, a := range albums {
		order := []api.TrackId{}
		for _, id := range a.order {
			order = append(order, api.TrackId(id))
		}
		b, _ := json.Marshal(map[string]any{"id": a.id, "title": a.title, "artists": []any{}, "revision": "1", "trackCount": 0, "trackOrder": order, "tracksPageRef": map[string]any{"resource": "tracks", "snapshotRevision": "1", "cursor": "seed"}})
		entities = append(entities, repository.EntityChange{Collection: storage.Albums, ID: a.id, Value: b})
	}
	if _, e = r.Commit(ctx, repository.CommitRequest{ExpectedRevision: "0", Entities: entities}); e != nil {
		t.Fatal(e)
	}
	return c, caller
}

func TestListTracksAlbumSortGroupsByAlbum(t *testing.T) {
	c, caller := albumSortFixture(t)
	want := []api.TrackId{"t8", "t5", "t4", "t3", "t1", "t2", "t6", "t7"}
	p, e := c.ListTracks(ctx, caller, decode[api.ListTracksRequest](t, `{"query":{"sort":"album"}}`))
	if e != nil {
		t.Fatal(e)
	}
	var got []api.TrackId
	for _, tr := range p.Items {
		got = append(got, tr.Id)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sort=album: got %v want %v", got, want)
	}
}

func TestListTracksAlbumSortPagesInOrder(t *testing.T) {
	c, caller := albumSortFixture(t)
	want := []api.TrackId{"t8", "t5", "t4", "t3", "t1", "t2", "t6", "t7"}
	var got []api.TrackId
	cursor := ""
	for i := 0; i < 10; i++ {
		body := `{"query":{"limit":2,"sort":"album"}}`
		if cursor != "" {
			body = `{"query":{"limit":2,"sort":"album","cursor":"` + cursor + `"}}`
		}
		p, e := c.ListTracks(ctx, caller, decode[api.ListTracksRequest](t, body))
		if e != nil {
			t.Fatal(e)
		}
		for _, tr := range p.Items {
			got = append(got, tr.Id)
		}
		if p.NextCursor == nil {
			break
		}
		cursor = *p.NextCursor
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("paged sort=album: got %v want %v", got, want)
	}
}
