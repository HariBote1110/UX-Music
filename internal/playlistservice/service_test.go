package playlistservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

func decode[T any](t *testing.T, v any) T {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out T
	if err = json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}
func requireCode(t *testing.T, err error, code string) {
	t.Helper()
	var e *apicore.APIError
	if !errors.As(err, &e) || e.Code != code {
		t.Fatalf("error = %v, want %s", err, code)
	}
}
func fixture(t *testing.T) (*Service, repository.Repository, application.Caller) {
	t.Helper()
	repo, err := repository.Open(t.TempDir(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { repo.Close() })
	changes := []repository.EntityChange{}
	for i := 1; i <= 3; i++ {
		id := fmt.Sprintf("track_%d", i)
		track := decode[api.Track](t, map[string]any{"id": id, "albumId": "album_1", "revision": "1", "title": id, "metadata": map[string]any{"artistText": "Artist", "genreText": "Rock", "genres": []string{"Rock"}, "trackNumber": i}, "statistics": map[string]any{"playCount": fmt.Sprint(i)}})
		raw, _ := json.Marshal(track)
		changes = append(changes, repository.EntityChange{Collection: storage.Tracks, ID: id, Value: raw})
		stat, _ := json.Marshal(api.TrackStatistics{PlayCount: fmt.Sprint(i)})
		changes = append(changes, repository.EntityChange{Collection: storage.TrackStatistics, ID: id, Value: stat})
	}
	album, _ := json.Marshal(api.Album{Id: "album_1", Revision: "1", TrackOrder: []string{"track_2", "track_1"}})
	changes = append(changes, repository.EntityChange{Collection: storage.Albums, ID: "album_1", Value: album})
	if _, err = repo.Commit(context.Background(), repository.CommitRequest{Entities: changes}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	return New(Options{Repository: repo, Clock: func() time.Time { return now }}), repo, application.Caller{Principal: apicore.LocalPrincipal(), RequestID: "create"}
}
func TestPlaylistLifecycle(t *testing.T) {
	s, repo, caller := fixture(t)
	ctx := context.Background()
	loader := openapi3.NewLoader()
	doc, err := loader.LoadFromFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	validate := func(schema string, v any) {
		t.Helper()
		raw, _ := json.Marshal(v)
		var value any
		if e := json.Unmarshal(raw, &value); e != nil {
			t.Fatal(e)
		}
		if e := doc.Components.Schemas[schema].Value.VisitJSON(value); e != nil {
			t.Fatalf("%s: %v", schema, e)
		}
	}
	create := api.CreatePlaylistRequest{Body: api.PlaylistCreate{Title: "Original"}}
	p, err := s.CreatePlaylist(ctx, caller, create)
	if err != nil {
		t.Fatal(err)
	}
	validate("Playlist", p)
	replay, err := s.CreatePlaylist(ctx, caller, create)
	if err != nil || !reflect.DeepEqual(p, replay) {
		t.Fatalf("replay: %v %v", replay, err)
	}
	_, err = s.CreatePlaylist(ctx, caller, api.CreatePlaylistRequest{Body: api.PlaylistCreate{Title: "Different"}})
	requireCode(t, err, "precondition_failed")
	originalID := p.Id
	caller.RequestID = "rename"
	p, err = s.UpdatePlaylist(ctx, caller, decode[api.UpdatePlaylistRequest](t, map[string]any{"path": map[string]any{"id": p.Id}, "body": map[string]any{"expectedRevision": p.Revision, "title": map[string]any{"kind": "set", "value": "Renamed"}}}))
	if err != nil {
		t.Fatal(err)
	}
	validate("Playlist", p)
	if p.Id != originalID || p.Title != "Renamed" {
		t.Fatal(p)
	}
	caller.RequestID = "stale"
	_, err = s.UpdatePlaylist(ctx, caller, decode[api.UpdatePlaylistRequest](t, map[string]any{"path": map[string]any{"id": p.Id}, "body": map[string]any{"expectedRevision": "0"}}))
	requireCode(t, err, "revision_conflict")
	add := func(key string, source any) {
		t.Helper()
		caller.RequestID = key
		var e error
		p, e = s.AddPlaylistEntries(ctx, caller, decode[api.AddPlaylistEntriesRequest](t, map[string]any{"path": map[string]any{"id": p.Id}, "body": map[string]any{"expectedRevision": p.Revision, "source": source}}))
		if e != nil {
			t.Fatal(e)
		}
		validate("Playlist", p)
	}
	add("duplicates", map[string]any{"kind": "inlineTrackIds", "trackIds": []string{"track_1", "track_1"}})
	add("album", map[string]any{"kind": "album", "id": "album_1", "revision": "1"})
	if p.EntryCount != 4 {
		t.Fatal(p)
	}
	caller.RequestID = "unknown"
	_, err = s.AddPlaylistEntries(ctx, caller, decode[api.AddPlaylistEntriesRequest](t, map[string]any{"path": map[string]any{"id": p.Id}, "body": map[string]any{"expectedRevision": p.Revision, "source": map[string]any{"kind": "inlineTrackIds", "trackIds": []string{"missing"}}}}))
	requireCode(t, err, "invalid_request")
	entries, err := s.ListPlaylistEntries(ctx, caller, decode[api.ListPlaylistEntriesRequest](t, map[string]any{"path": map[string]any{"id": p.Id}, "query": map[string]any{"limit": 2}}))
	if err != nil {
		t.Fatal(err)
	}
	validate("PlaylistEntryPage", entries)
	if len(entries.Items) != 2 || entries.NextCursor == nil || entries.Items[0].EntryId == entries.Items[1].EntryId {
		t.Fatal(entries)
	}
	tail, err := s.ListPlaylistEntries(ctx, caller, decode[api.ListPlaylistEntriesRequest](t, map[string]any{"path": map[string]any{"id": p.Id}, "query": map[string]any{"limit": 2, "cursor": *entries.NextCursor}}))
	if err != nil {
		t.Fatal(err)
	}
	validate("PlaylistEntryPage", tail)
	all := append(entries.Items, tail.Items...)
	order := []string{}
	want := []string{}
	for i := len(all) - 1; i >= 0; i-- {
		order = append(order, all[i].EntryId)
		want = append(want, all[i].TrackId)
	}
	caller.RequestID = "order"
	p, err = s.SetPlaylistEntryOrder(ctx, caller, decode[api.SetPlaylistEntryOrderRequest](t, map[string]any{"path": map[string]any{"id": p.Id}, "body": map[string]any{"expectedRevision": p.Revision, "entryIds": order}}))
	if err != nil {
		t.Fatal(err)
	}
	validate("Playlist", p)
	tracks, err := s.PlaylistTrackIds(ctx, caller, p.Id)
	if err != nil || !reflect.DeepEqual(tracks, want) {
		t.Fatalf("%v %v != %v", tracks, err, want)
	}
	caller.RequestID = "bad-order"
	_, err = s.SetPlaylistEntryOrder(ctx, caller, decode[api.SetPlaylistEntryOrderRequest](t, map[string]any{"path": map[string]any{"id": p.Id}, "body": map[string]any{"expectedRevision": p.Revision, "entryIds": []string{order[0], order[0]}}}))
	requireCode(t, err, "invalid_request")
	_, err = s.ListPlaylistEntries(ctx, caller, decode[api.ListPlaylistEntriesRequest](t, map[string]any{"path": map[string]any{"id": p.Id}, "query": map[string]any{"cursor": *entries.NextCursor}}))
	requireCode(t, err, "cursor_expired")
	caller.RequestID = "remove"
	p, err = s.RemovePlaylistEntry(ctx, caller, decode[api.RemovePlaylistEntryRequest](t, map[string]any{"path": map[string]any{"id": p.Id, "entryId": order[0]}, "body": map[string]any{"expectedRevision": p.Revision}}))
	if err != nil {
		t.Fatal(err)
	}
	validate("Playlist", p)
	got, err := s.GetPlaylist(ctx, caller, decode[api.GetPlaylistRequest](t, map[string]any{"path": map[string]any{"id": p.Id}}))
	if err != nil {
		t.Fatal(err)
	}
	validate("Playlist", got)
	page, err := s.ListPlaylists(ctx, caller, api.ListPlaylistsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	validate("PlaylistPage", page)
	recommendations, err := s.ListPlaylistRecommendations(ctx, caller, api.ListPlaylistRecommendationsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	validate("PlaylistRecommendationPage", recommendations)
	again, err := s.ListPlaylistRecommendations(ctx, caller, api.ListPlaylistRecommendationsRequest{})
	if err != nil || !reflect.DeepEqual(recommendations, again) {
		t.Fatal("non-deterministic recommendations", err)
	}
	if len(recommendations.Items) < 3 {
		t.Fatal(recommendations)
	}
	for _, rec := range recommendations.Items {
		validate("PlaylistRecommendation", rec)
		ref := api.CollectionRef{Kind: "recommendation", Id: &rec.Id, Revision: rec.SelectionVersion}
		a, e := s.RecommendationTrackIds(ctx, caller, ref)
		if e != nil || len(a) == 0 {
			t.Fatal(a, e)
		}
		b, e := s.RecommendationTrackIds(ctx, caller, ref)
		if e != nil || !reflect.DeepEqual(a, b) {
			t.Fatal(a, b, e)
		}
	}
	caller.RequestID = "delete"
	req := decode[api.DeletePlaylistRequest](t, map[string]any{"path": map[string]any{"id": p.Id}, "body": map[string]any{"expectedRevision": p.Revision}})
	receipt, err := s.DeletePlaylist(ctx, caller, req)
	if err != nil {
		t.Fatal(err)
	}
	validate("MutationReceipt", receipt)
	replayDelete, err := s.DeletePlaylist(ctx, caller, req)
	if err != nil || receipt != replayDelete {
		t.Fatal(replayDelete, err)
	}
	_, err = s.GetPlaylist(ctx, caller, decode[api.GetPlaylistRequest](t, map[string]any{"path": map[string]any{"id": p.Id}}))
	requireCode(t, err, "not_found")
	snap, err := repo.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	remaining, _ := snap.List(storage.PlaylistEntries, repository.ListOptions{Limit: 100})
	if len(remaining) != 0 {
		t.Fatal(remaining)
	}
	logs, _ := snap.ChangeLog("", 100)
	seen := map[string]bool{}
	for _, l := range logs {
		seen[l.Collection] = true
	}
	if !seen[storage.Playlists] || !seen[storage.PlaylistEntries] {
		t.Fatal(seen)
	}
}
