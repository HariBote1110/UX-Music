package playlistservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func TestEntryIdentityAndMigration(t *testing.T) {
	s, repo, c := fixture(t)
	ctx := context.Background()
	p, err := s.CreatePlaylist(ctx, c, api.CreatePlaylistRequest{Body: api.PlaylistCreate{Title: "Entries"}})
	if err != nil {
		t.Fatal(err)
	}
	c.RequestID = "add"
	p, err = s.AddPlaylistEntries(ctx, c, decode[api.AddPlaylistEntriesRequest](t, map[string]any{"path": map[string]any{"id": p.Id}, "body": map[string]any{"expectedRevision": p.Revision, "source": map[string]any{"kind": "inlineTrackIds", "trackIds": []string{"track_1"}}}}))
	if err != nil {
		t.Fatal(err)
	}
	snap, err := repo.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	entries, _ := snap.List(storage.PlaylistEntries, repository.ListOptions{Limit: 100})
	snap.Close()
	for _, entity := range entries {
		var entry api.PlaylistEntry
		if err = json.Unmarshal(entity.Value, &entry); err != nil {
			t.Fatal(err)
		}
		if entity.ID != entry.EntryId {
			t.Fatalf("storage key %q differs from permanent entry ID %q", entity.ID, entry.EntryId)
		}
	}
	migrated := api.PlaylistEntry{EntryId: "migrated-entry", TrackId: "track_2", Position: 1}
	mapping := api.MigrationIdMapping{MigrationId: "migration-1", Kind: "playlistEntryParent", LegacyKey: migrated.EntryId, NewId: p.Id}
	_, err = repo.Commit(ctx, repository.CommitRequest{Entities: []repository.EntityChange{{Collection: storage.PlaylistEntries, ID: migrated.EntryId, Value: encoded(migrated)}, {Collection: storage.MigrationIDMappings, ID: "migration-1/playlistEntryParent:" + migrated.EntryId, Value: encoded(mapping)}}})
	if err != nil {
		t.Fatal(err)
	}
	ids, err := s.PlaylistTrackIds(ctx, c, p.Id)
	if err != nil || !reflect.DeepEqual(ids, []string{"track_1", "track_2"}) {
		t.Fatal(ids, err)
	}
}

func TestCursorBindingsAndRecommendations(t *testing.T) {
	s, repo, c := fixture(t)
	ctx := context.Background()
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	for i := 0; i < 3; i++ {
		c.RequestID = fmt.Sprintf("create-%d", i)
		if _, err := s.CreatePlaylist(ctx, c, api.CreatePlaylistRequest{Body: api.PlaylistCreate{Title: fmt.Sprintf("Page %d", i)}}); err != nil {
			t.Fatal(err)
		}
	}
	page, err := s.ListPlaylists(ctx, c, decode[api.ListPlaylistsRequest](t, map[string]any{"query": map[string]any{"limit": 1, "query": "Page"}}))
	if err != nil || page.NextCursor == nil {
		t.Fatal(page, err)
	}
	request := decode[api.ListPlaylistsRequest](t, map[string]any{"query": map[string]any{"limit": 1, "query": "Page", "cursor": *page.NextCursor}})
	next, err := s.ListPlaylists(ctx, c, request)
	if err != nil || len(next.Items) != 1 || next.Items[0].Id == page.Items[0].Id {
		t.Fatal(next, err)
	}
	other := c
	other.Principal = apicore.DevicePrincipal("device-1", apicore.DefaultDeviceGrant())
	_, err = s.ListPlaylists(ctx, other, request)
	requireCode(t, err, "cursor_expired")
	changed := request
	changed.Query.Query = pointer("different")
	_, err = s.ListPlaylists(ctx, c, changed)
	requireCode(t, err, "cursor_expired")
	changed = request
	changed.Query.Cursor = pointer(*request.Query.Cursor + "x")
	_, err = s.ListPlaylists(ctx, c, changed)
	requireCode(t, err, "cursor_expired")
	now = now.Add(16 * time.Minute)
	_, err = s.ListPlaylists(ctx, c, request)
	requireCode(t, err, "cursor_expired")
	now = now.Add(-16 * time.Minute)
	_, err = s.ListPlaylists(ctx, c, decode[api.ListPlaylistsRequest](t, map[string]any{"query": map[string]any{"limit": 201}}))
	requireCode(t, err, "invalid_request")
	_, err = s.ListPlaylists(ctx, c, decode[api.ListPlaylistsRequest](t, map[string]any{"query": map[string]any{"snapshotRevision": "0"}}))
	requireCode(t, err, "precondition_failed")
	_, err = s.ListPlaylists(ctx, application.Caller{}, api.ListPlaylistsRequest{})
	requireCode(t, err, "unauthenticated")
	// A persisted selection score takes precedence over track ID order.
	_, err = repo.Commit(ctx, repository.CommitRequest{Entities: []repository.EntityChange{{Collection: storage.SelectionStatistics, ID: "track_2", Value: encoded(api.SelectionStatistic{AlgorithmVersion: "test", Score: 0.9})}, {Collection: storage.SelectionStatistics, ID: "track_1", Value: encoded(api.SelectionStatistic{AlgorithmVersion: "test", Score: 0.1})}}})
	if err != nil {
		t.Fatal(err)
	}
	recs, err := s.ListPlaylistRecommendations(ctx, c, api.ListPlaylistRecommendationsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	expected := map[string][]string{"most_played": {"track_3", "track_2", "track_1"}, "random_pick": {"track_1", "track_2", "track_3"}, "analysed": {"track_3", "track_1", "track_2"}, "album_deep_cut": {"track_1", "track_2", "track_3"}}
	for _, rec := range recs.Items {
		ref := api.CollectionRef{Kind: "recommendation", Id: &rec.Id, Revision: rec.SelectionVersion}
		ids, e := s.RecommendationTrackIds(ctx, c, ref)
		if e != nil {
			t.Fatal(e)
		}
		if want, ok := expected[rec.Id]; ok && !reflect.DeepEqual(ids, want) {
			t.Fatalf("%s: %v != %v", rec.Id, ids, want)
		}
		now = now.Add(24 * time.Hour)
		_, e = s.RecommendationTrackIds(ctx, c, ref)
		requireCode(t, e, "precondition_failed")
		now = now.Add(-24 * time.Hour)
	}
	first, err := s.ListPlaylistRecommendations(ctx, c, decode[api.ListPlaylistRecommendationsRequest](t, map[string]any{"query": map[string]any{"limit": 1}}))
	if err != nil || first.NextCursor == nil {
		t.Fatal(first, err)
	}
	second, err := s.ListPlaylistRecommendations(ctx, c, decode[api.ListPlaylistRecommendationsRequest](t, map[string]any{"query": map[string]any{"limit": 1, "cursor": *first.NextCursor}}))
	if err != nil || second.Items[0].Id == first.Items[0].Id {
		t.Fatal(second, err)
	}
}

// conflictingRepository causes a genuine stale snapshot between read and commit.
type conflictingRepository struct {
	repository.Repository
	calls, snapshots int
	requests         []repository.CommitRequest
}

func (r *conflictingRepository) Snapshot(ctx context.Context) (repository.Snapshot, error) {
	r.snapshots++
	return r.Repository.Snapshot(ctx)
}
func (r *conflictingRepository) Commit(ctx context.Context, request repository.CommitRequest) (repository.CommitResult, error) {
	r.calls++
	r.requests = append(r.requests, request)
	if r.calls == 1 {
		if _, err := r.Repository.Commit(ctx, repository.CommitRequest{}); err != nil {
			return repository.CommitResult{}, err
		}
	}
	return r.Repository.Commit(ctx, request)
}
func TestAtomicRetryAndConcurrentReplay(t *testing.T) {
	s, repo, c := fixture(t)
	ctx := context.Background()
	wrapped := &conflictingRepository{Repository: repo}
	s.options.Repository = wrapped
	p, err := s.CreatePlaylist(ctx, c, api.CreatePlaylistRequest{Body: api.PlaylistCreate{Title: "Retry"}})
	if err != nil {
		t.Fatal(err)
	}
	if wrapped.calls != 2 || wrapped.snapshots != 2 {
		t.Fatal(wrapped.calls, wrapped.snapshots)
	}
	for _, request := range wrapped.requests {
		if len(request.Entities) != 1 || len(request.ChangeLog) != 1 || len(request.Receipts) != 1 || request.ExpectedRevision == "" {
			t.Fatal(request)
		}
	}
	s.options.Repository = repo
	const count = 8
	results := make(chan api.Playlist, count)
	errs := make(chan error, count)
	var wg sync.WaitGroup
	c.RequestID = "concurrent"
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, e := s.CreatePlaylist(ctx, c, api.CreatePlaylistRequest{Body: api.PlaylistCreate{Title: "Concurrent"}})
			results <- v
			errs <- e
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	id := ""
	for result := range results {
		if result.Id == p.Id {
			t.Fatal(result)
		}
		if id != "" && result.Id != id {
			t.Fatal("duplicate committed playlists")
		}
		id = result.Id
	}
	page, err := s.ListPlaylists(ctx, c, api.ListPlaylistsRequest{})
	if err != nil || len(page.Items) != 2 {
		t.Fatal(page, err)
	}
}

func TestRejectedMutationsLeaveNoChanges(t *testing.T) {
	s, repo, c := fixture(t)
	ctx := context.Background()
	p, err := s.CreatePlaylist(ctx, c, api.CreatePlaylistRequest{Body: api.PlaylistCreate{Title: "Unchanged"}})
	if err != nil {
		t.Fatal(err)
	}
	snapshotRevision := func() string {
		t.Helper()
		snap, e := repo.Snapshot(ctx)
		if e != nil {
			t.Fatal(e)
		}
		defer snap.Close()
		return snap.Revision()
	}
	initial := snapshotRevision()
	for name, ids := range map[string][]string{"unknown": {"track_1", "missing-1", "missing-2"}, "too-many": make([]string, 5001)} {
		c.RequestID = name
		_, err = s.AddPlaylistEntries(ctx, c, decode[api.AddPlaylistEntriesRequest](t, map[string]any{"path": map[string]any{"id": p.Id}, "body": map[string]any{"expectedRevision": p.Revision, "source": map[string]any{"kind": "inlineTrackIds", "trackIds": ids}}}))
		requireCode(t, err, "invalid_request")
		if name == "unknown" {
			var apiErr *apicore.APIError
			if !errors.As(err, &apiErr) {
				t.Fatal(err)
			}
			details, ok := apiErr.Details.(api.ValidationErrorDetails)
			if !ok || !strings.Contains(details.Fields[0].Message, "missing-1") || !strings.Contains(details.Fields[0].Message, "missing-2") {
				t.Fatal(apiErr.Details)
			}
		}
		if snapshotRevision() != initial {
			t.Fatal("rejected mutation committed")
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = s.CreatePlaylist(cancelled, c, api.CreatePlaylistRequest{})
	requireCode(t, err, "cancelled")
	c.RequestID = "missing-entry"
	_, err = s.RemovePlaylistEntry(ctx, c, decode[api.RemovePlaylistEntryRequest](t, map[string]any{"path": map[string]any{"id": p.Id, "entryId": "missing"}, "body": map[string]any{"expectedRevision": p.Revision}}))
	requireCode(t, err, "not_found")
	if snapshotRevision() != initial {
		t.Fatal("failed removal committed")
	}
}
