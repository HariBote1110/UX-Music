package playback

import (
	"fmt"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
)

// preparingSession returns a claimed session whose first track resolves to
// media that is still preparing, so play leaves the session in "preparing".
func preparingSession(t *testing.T, f *fixture) api.PlaybackSession {
	t.Helper()
	f.media.preparing["a"] = true
	s := f.session("dev_host")
	f.attach("dev_host", "engine")
	s = must(f.claim(f.get(s.SessionId), "dev_host", "engine"))
	if _, err := f.replace(s.SessionId, []string{"a", "b", "c"}); err != nil {
		t.Fatal(err)
	}
	f.cmd(s.SessionId, "play", "play")
	s = f.get(s.SessionId)
	if s.Phase != "preparing" {
		t.Fatalf("phase=%q, want preparing", s.Phase)
	}
	return s
}

func (f *fixture) jump(id, entryID, key string) {
	f.t.Helper()
	s := f.get(id)
	body := decode[api.PlaybackCommand](f.t, fmt.Sprintf(`{"kind":"jump","expectedRevision":%q,"idempotencyKey":%q,"entryId":%q}`, s.Revision, key, entryID))
	must(f.c.CommandPlayback(f.ctx, f.call(), api.CommandPlaybackRequest{Path: api.CommandPlaybackPath{Id: id}, Body: body}))
}

func (f *fixture) entryFor(id, track string) string {
	f.t.Helper()
	for _, e := range f.queue(id).Items {
		if e.TrackId == track {
			return e.EntryId
		}
	}
	f.t.Fatalf("no entry for track %q", track)
	return ""
}

// F373: toggling a session that is still preparing must pause it, not run a
// second prepare/play sequence for the same entry.
func TestTogglePausesPreparingSession(t *testing.T) {
	f := setup(t)
	s := preparingSession(t, f)
	before := f.runtime(s.SessionId)
	f.cmd(s.SessionId, "toggle", "toggle-preparing")
	s = f.get(s.SessionId)
	if s.Phase != "paused" {
		t.Fatalf("phase=%q, want paused", s.Phase)
	}
	if after := f.runtime(s.SessionId); after.EntryOccurrence != before.EntryOccurrence {
		t.Fatalf("toggle re-prepared the entry: occurrence %d -> %d", before.EntryOccurrence, after.EntryOccurrence)
	}
}

// F372: replacing the queue while preparing must stop the old preparation
// and start the new queue instead of leaving the old track to complete.
func TestReplaceQueueWhilePreparingStartsNewQueue(t *testing.T) {
	f := setup(t)
	s := preparingSession(t, f)
	delete(f.media.preparing, "a")
	if _, err := f.replace(s.SessionId, []string{"b", "c"}); err != nil {
		t.Fatal(err)
	}
	s = f.get(s.SessionId)
	if s.CurrentEntryId == nil {
		t.Fatal("no current entry after replace")
	}
	current := ""
	for _, e := range f.queue(s.SessionId).Items {
		if e.EntryId == *s.CurrentEntryId {
			current = e.TrackId
		}
	}
	if current != "b" {
		t.Fatalf("current track=%q, want b (first of the new queue)", current)
	}
	if s.Phase != "playing" {
		t.Fatalf("phase=%q, want playing (new queue started)", s.Phase)
	}
}

// F370: removing the current entry continues with the next entry in play
// order, not with the first entry in queue order.
func TestEditQueueRemoveCurrentPicksPlayOrderSuccessor(t *testing.T) {
	f := setup(t)
	s := f.playing()
	f.jump(s.SessionId, f.entryFor(s.SessionId, "b"), "jump-b")
	entryB := f.entryFor(s.SessionId, "b")
	_, err := f.c.EditQueue(f.ctx, f.call(), api.EditQueueRequest{
		Path: api.EditQueuePath{Id: s.SessionId},
		Body: api.QueueEdit{ExpectedRevision: f.get(s.SessionId).Revision, Edits: []api.QueueEditItem{{Kind: "remove", EntryId: &entryB}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	s = f.get(s.SessionId)
	if s.CurrentEntryId == nil {
		t.Fatal("no current entry after removing the current one")
	}
	if got := *s.CurrentEntryId; got != f.entryFor(s.SessionId, "c") {
		t.Fatalf("current entry=%q, want the play-order successor (track c, entry %q)", got, f.entryFor(s.SessionId, "c"))
	}
}

// F362/F364: a lifecycle callback that cancels its own registration from
// inside the callback must not deadlock the flush.
func TestLifecycleCallbackCanCancelItself(t *testing.T) {
	f := setup(t)
	s := f.session("dev_host")
	var cancel func()
	done := make(chan struct{})
	cancel = f.c.OnSessionClosed(func(id string) {
		cancel()
		close(done)
	})
	q := api.ClosePlaybackSessionRequest{Path: api.ClosePlaybackSessionPath{Id: s.SessionId}, Body: api.SessionClose{ExpectedRevision: s.Revision}}
	finished := make(chan error, 1)
	go func() {
		_, err := f.c.ClosePlaybackSession(f.ctx, f.call(), q)
		finished <- err
	}()
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("ClosePlaybackSession deadlocked on a self-cancelling lifecycle callback")
	}
	select {
	case <-done:
	default:
		t.Fatal("callback did not run")
	}
}

// F379: a synthetic observation minted for an "ended" report must not reuse
// the report sequence: a real receipt already owns that sequence under a
// different dedup key, and reusing it fails the whole batch as a conflict.
func TestSyntheticObservationSequenceDoesNotCollide(t *testing.T) {
	f := setup(t)
	s := f.playing()
	occurred := time.Now().UTC()
	if _, err := f.c.AcceptObservations(f.ctx, f.call(), "dev_host", []api.PlayObservation{{
		ObservationId:  "obs_real",
		OriginDeviceId: "dev_host",
		DeviceSequence: "1",
		TrackId:        "a",
		OccurredAt:     occurred,
	}}, "0", ""); err != nil {
		t.Fatal(err)
	}
	ack := f.report(s.SessionId, api.EngineReport{
		Kind:             "ended",
		EngineInstanceId: "engine",
		AuthorityEpoch:   s.AuthorityEpoch,
		DeviceSequence:   "1",
	})
	if len(ack.ObservationReceipts) != 1 {
		t.Fatalf("observation receipts=%v, want the synthetic observation accepted", ack.ObservationReceipts)
	}
}

// F365: a plan minted for a different session must not activate on this one,
// even when device, authority epoch and queue revision all match.
func TestActivateOfflineRejectsPlanForAnotherSession(t *testing.T) {
	f := setup(t)
	s := f.playing()
	plan := api.OfflinePlaybackPlan{
		PlanId:         "plan_other",
		SessionId:      "ps_someone_else",
		TargetDeviceId: s.TargetDeviceId,
		TargetKind:     "iPhone",
		AuthorityEpoch: s.AuthorityEpoch,
		QueueRevision:  s.QueueRevision,
		ExecutionEpoch: "1",
	}
	if _, err := f.c.ActivateOffline(f.ctx, f.call(), s.SessionId, plan, "1"); err == nil {
		t.Fatal("plan for another session was activated")
	}
	if got := f.get(s.SessionId); got.ExecutionMode == "offlineExecuting" {
		t.Fatal("session entered offline execution from another session's plan")
	}
}
