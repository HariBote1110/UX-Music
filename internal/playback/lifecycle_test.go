package playback

import (
	"testing"
	api "ux-music-sidecar/api/generated/go"
)

func TestLifecycleAfterCommitOutsideLocks(t *testing.T) {
	f := setup(t)
	s := f.session("dev_host")
	calls := 0
	stop := f.c.OnSessionClosed(func(id string) {
		// Re-entering reads must be safe and see the committed state.
		f.c.topology.Lock()
		defer f.c.topology.Unlock()
		if f.get(id).State != "closed" {
			t.Error("callback preceded commit")
		}
		calls++
	})
	defer stop()
	q := api.ClosePlaybackSessionRequest{Path: api.ClosePlaybackSessionPath{Id: s.SessionId}, Body: api.SessionClose{ExpectedRevision: s.Revision}}
	caller := f.call()
	if _, err := f.c.ClosePlaybackSession(f.ctx, caller, q); err != nil {
		t.Fatal(err)
	}
	if _, err := f.c.ClosePlaybackSession(f.ctx, caller, q); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("callbacks=%d", calls)
	}
	stop()
	s = f.session("dev_host")
	q.Path.Id = s.SessionId
	q.Body.ExpectedRevision = s.Revision
	if _, err := f.c.ClosePlaybackSession(f.ctx, f.call(), q); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}

func TestLifecycleRepeatedEntryChangesSource(t *testing.T) {
	f := setup(t)
	s := f.playing()
	before := f.runtime(s.SessionId)
	calls := 0
	stop := f.c.OnSourceChanged(func(id string) {
		f.c.topology.Lock()
		defer f.c.topology.Unlock()
		if f.runtime(id).EntryOccurrence <= before.EntryOccurrence {
			t.Error("source callback preceded repeated occurrence commit")
		}
		calls++
	})
	defer stop()
	f.cmd(s.SessionId, "previous", "repeat-first")
	if calls != 1 {
		t.Fatalf("source callbacks=%d", calls)
	}
}
