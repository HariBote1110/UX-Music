package librarycatalog

import (
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func TestListTracksCursorSurvivesUnrelatedWrite(t *testing.T) {
	c, r, caller, _ := fixture(t)
	first, e := c.ListTracks(ctx, caller, decode[api.ListTracksRequest](t, `{"query":{"limit":1}}`))
	if e != nil || first.NextCursor == nil {
		t.Fatalf("first page: %v %+v", e, first)
	}
	_, e = r.Repository.Commit(ctx, repository.CommitRequest{Entities: []repository.EntityChange{{Collection: storage.PlaybackSessions, ID: "session_1", Value: []byte(`{"id":"session_1"}`)}}})
	if e != nil {
		t.Fatal(e)
	}
	second, e := c.ListTracks(ctx, caller, decode[api.ListTracksRequest](t, `{"query":{"limit":1,"cursor":"`+*first.NextCursor+`"}}`))
	if e != nil {
		t.Fatalf("page 2 after unrelated write: %v", e)
	}
	if len(second.Items) != 1 || second.Items[0].Id == first.Items[0].Id {
		t.Fatalf("page 2: %+v", second)
	}
}

func TestListTracksCursorExpiresOnTrackWrite(t *testing.T) {
	c, r, caller, _ := fixture(t)
	first, e := c.ListTracks(ctx, caller, decode[api.ListTracksRequest](t, `{"query":{"limit":1}}`))
	if e != nil || first.NextCursor == nil {
		t.Fatalf("first page: %v %+v", e, first)
	}
	_, e = r.Repository.Commit(ctx, repository.CommitRequest{Entities: []repository.EntityChange{{Collection: storage.Tracks, ID: "t2", Delete: true}}})
	if e != nil {
		t.Fatal(e)
	}
	_, e = c.ListTracks(ctx, caller, decode[api.ListTracksRequest](t, `{"query":{"limit":1,"cursor":"`+*first.NextCursor+`"}}`))
	code(t, e, "cursor_expired")
}
