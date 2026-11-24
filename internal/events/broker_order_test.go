package events

import (
	"testing"

	"ux-music-sidecar/internal/repository"
)

func attachedBroker(t *testing.T) (*Broker, repository.Repository) {
	t.Helper()
	repo, err := repository.Open(t.TempDir(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { repo.Close() })
	b := broker(t, Options{})
	if err := b.AttachRepository(repo); err != nil {
		t.Fatal(err)
	}
	return b, repo
}

// A queued event whose durable publish fails is retained; events queued
// behind it must not be published ahead of it on the same advance.
func TestPendingFailureBlocksLaterEvents(t *testing.T) {
	b, repo := attachedBroker(t)
	if err := b.Enqueue(background, "1", directive("dup")); err != nil {
		t.Fatal(err)
	}
	if err := b.Enqueue(background, "1", library()); err != nil {
		t.Fatal(err)
	}
	// The direct publish puts "dup" in the outbox, so the queued copy can
	// never publish: it fails with a precondition error on advance.
	publish(t, b, directive("dup"))
	if _, err := repo.Commit(background, repository.CommitRequest{ExpectedRevision: "0"}); err != nil {
		t.Fatal(err)
	}
	if b.Err() == nil {
		t.Fatal("deferred failure not recorded")
	}
	if len(b.pending) != 2 {
		t.Fatalf("pending = %d, want the failed event and the one behind it", len(b.pending))
	}
	if len(b.history) != 1 {
		t.Fatalf("history = %d, want only the direct publish", len(b.history))
	}
}

// While a failed event is retained, a newly enqueued event whose revision is
// already durable must queue behind it instead of publishing immediately.
func TestDurableEnqueueQueuesBehindRetainedFailure(t *testing.T) {
	b, repo := attachedBroker(t)
	if err := b.Enqueue(background, "1", directive("dup")); err != nil {
		t.Fatal(err)
	}
	publish(t, b, directive("dup"))
	if _, err := repo.Commit(background, repository.CommitRequest{ExpectedRevision: "0"}); err != nil {
		t.Fatal(err)
	}
	if len(b.pending) != 1 || len(b.history) != 1 {
		t.Fatalf("setup: pending=%d history=%d", len(b.pending), len(b.history))
	}
	if err := b.Enqueue(background, "1", library()); err != nil {
		t.Fatal(err)
	}
	if len(b.history) != 1 {
		t.Fatalf("durable event overtook the retained failure: history=%d", len(b.history))
	}
	if len(b.pending) != 2 {
		t.Fatalf("pending = %d, want the failure and the queued event", len(b.pending))
	}
}

// A finished subscription reports the cursor of its last delivered frame,
// never the broker's current position: frames dropped when the subscription
// ended must stay visible to a resuming client as a gap, not be skipped.
func TestCursorDoesNotAdvanceAfterClose(t *testing.T) {
	b := broker(t, Options{ChangeLogWatermark: true})
	s := subscribe(t, b, request())
	publish(t, b, library())
	_ = next(t, s)
	want := s.cursor
	s.Close()
	publish(t, b, library())
	publish(t, b, library())
	if got := s.Cursor(); got != want {
		t.Fatalf("cursor advanced after close: %q -> %q", want, got)
	}
}
