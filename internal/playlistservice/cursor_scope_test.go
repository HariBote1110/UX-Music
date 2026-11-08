package playlistservice

import (
	"context"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func TestListPlaylistsCursorScope(t *testing.T) {
	s, repo, caller := fixture(t)
	ctx := context.Background()
	for _, title := range []string{"First", "Second"} {
		caller.RequestID = "create-" + title
		if _, err := s.CreatePlaylist(ctx, caller, api.CreatePlaylistRequest{Body: api.PlaylistCreate{Title: title}}); err != nil {
			t.Fatal(err)
		}
	}
	first, err := s.ListPlaylists(ctx, caller, decode[api.ListPlaylistsRequest](t, map[string]any{"query": map[string]any{"limit": 1}}))
	if err != nil || first.NextCursor == nil {
		t.Fatalf("first page: %v %+v", err, first)
	}
	if _, err = repo.Commit(ctx, repository.CommitRequest{Entities: []repository.EntityChange{{Collection: storage.PlaybackSessions, ID: "session_1", Value: []byte(`{"id":"session_1"}`)}}}); err != nil {
		t.Fatal(err)
	}
	second, err := s.ListPlaylists(ctx, caller, decode[api.ListPlaylistsRequest](t, map[string]any{"query": map[string]any{"limit": 1, "cursor": *first.NextCursor}}))
	if err != nil {
		t.Fatalf("page 2 after unrelated write: %v", err)
	}
	if len(second.Items) != 1 || second.Items[0].Id == first.Items[0].Id {
		t.Fatalf("page 2: %+v", second)
	}
	caller.RequestID = "create-third"
	if _, err = s.CreatePlaylist(ctx, caller, api.CreatePlaylistRequest{Body: api.PlaylistCreate{Title: "Third"}}); err != nil {
		t.Fatal(err)
	}
	_, err = s.ListPlaylists(ctx, caller, decode[api.ListPlaylistsRequest](t, map[string]any{"query": map[string]any{"limit": 1, "cursor": *first.NextCursor}}))
	requireCode(t, err, "cursor_expired")
}

func TestListPlaylistEntriesCursorSurvivesUnrelatedWrite(t *testing.T) {
	s, repo, caller := fixture(t)
	ctx := context.Background()
	caller.RequestID = "create-entries"
	p, err := s.CreatePlaylist(ctx, caller, api.CreatePlaylistRequest{Body: api.PlaylistCreate{Title: "Entries"}})
	if err != nil {
		t.Fatal(err)
	}
	caller.RequestID = "add-entries"
	p, err = s.AddPlaylistEntries(ctx, caller, decode[api.AddPlaylistEntriesRequest](t, map[string]any{"path": map[string]any{"id": p.Id}, "body": map[string]any{"expectedRevision": p.Revision, "source": map[string]any{"kind": "inlineTrackIds", "trackIds": []string{"track_1", "track_2"}}}}))
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.ListPlaylistEntries(ctx, caller, decode[api.ListPlaylistEntriesRequest](t, map[string]any{"path": map[string]any{"id": p.Id}, "query": map[string]any{"limit": 1}}))
	if err != nil || first.NextCursor == nil {
		t.Fatalf("first page: %v %+v", err, first)
	}
	if _, err = repo.Commit(ctx, repository.CommitRequest{Entities: []repository.EntityChange{{Collection: storage.PlaybackSessions, ID: "session_1", Value: []byte(`{"id":"session_1"}`)}}}); err != nil {
		t.Fatal(err)
	}
	second, err := s.ListPlaylistEntries(ctx, caller, decode[api.ListPlaylistEntriesRequest](t, map[string]any{"path": map[string]any{"id": p.Id}, "query": map[string]any{"limit": 1, "cursor": *first.NextCursor}}))
	if err != nil {
		t.Fatalf("page 2 after unrelated write: %v", err)
	}
	if len(second.Items) != 1 || second.Items[0].EntryId == first.Items[0].EntryId {
		t.Fatalf("page 2: %+v", second)
	}
}
