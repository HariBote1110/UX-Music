package repository

import (
	"context"
	"testing"
)

func TestCollectionRevision(t *testing.T) {
	for _, e := range engines() {
		t.Run(e.name, func(t *testing.T) {
			r := mustOpen(t, e, t.TempDir(), Options{})
			ctx := context.Background()
			commit := func(ents ...EntityChange) string {
				t.Helper()
				res, err := r.Commit(ctx, CommitRequest{Entities: ents})
				if err != nil {
					t.Fatal(err)
				}
				return res.Revision
			}
			read := func(collections ...string) string {
				t.Helper()
				s, err := r.Snapshot(ctx)
				if err != nil {
					t.Fatal(err)
				}
				defer s.Close()
				return s.CollectionRevision(collections...)
			}
			tracks1 := commit(EntityChange{Collection: "tracks", ID: "a", Value: []byte(`1`)})
			if got := read("tracks"); got != tracks1 {
				t.Fatalf("tracks after first write: got %s, want %s", got, tracks1)
			}
			session := commit(EntityChange{Collection: "playbackSessions", ID: "s", Value: []byte(`1`)})
			if got := read("tracks"); got != tracks1 {
				t.Fatalf("tracks after unrelated commit: got %s, want %s", got, tracks1)
			}
			if got := read("playbackSessions"); got != session {
				t.Fatalf("playbackSessions: got %s, want %s", got, session)
			}
			tracks2 := commit(EntityChange{Collection: "tracks", ID: "a", Delete: true})
			if got := read("tracks", "playbackSessions"); got != tracks2 {
				t.Fatalf("tracks after delete: got %s, want %s", got, tracks2)
			}
			if got := read("playbackSessions"); got != session {
				t.Fatalf("playbackSessions after tracks write: got %s, want %s", got, session)
			}
			if got := read("never-written"); got != "0" {
				t.Fatalf("unknown collection: got %s, want 0", got)
			}
		})
	}
}
