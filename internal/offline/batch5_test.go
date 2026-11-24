package offline

import (
	"context"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/repository"
)

type snapshotCounter struct {
	repository.Repository
	count int
}

func (c *snapshotCounter) Snapshot(ctx context.Context) (repository.Snapshot, error) {
	c.count++
	return c.Repository.Snapshot(ctx)
}

// List reads must take the plan and its pages from a single repository
// snapshot; two snapshots can observe different plan revisions.
func TestListEntriesReadsPlanAndPagesFromOneSnapshot(t *testing.T) {
	f := setup(t, 5)
	p := must(f.plan("iPhone"))
	counter := &snapshotCounter{Repository: f.repo}
	svc := New(Options{Repository: counter, Clock: func() time.Time { return f.now }, IDs: func(prefix string) string { return prefix + "_x" }})

	counter.count = 0
	page := must(svc.ListOfflinePlanEntries(f.ctx, f.call(), api.ListOfflinePlanEntriesRequest{Path: api.ListOfflinePlanEntriesPath{Id: p.PlanId}}))
	if len(page.Items) != 5 {
		t.Fatalf("entries=%d", len(page.Items))
	}
	if counter.count != 1 {
		t.Fatalf("entries list took %d snapshots, want 1", counter.count)
	}

	counter.count = 0
	transitions := must(svc.ListOfflinePlanTransitions(f.ctx, f.call(), api.ListOfflinePlanTransitionsRequest{Path: api.ListOfflinePlanTransitionsPath{Id: p.PlanId}}))
	if len(transitions.Items) == 0 {
		t.Fatal("no transitions")
	}
	if counter.count != 1 {
		t.Fatalf("transitions list took %d snapshots, want 1", counter.count)
	}
}

// An observation naming an entry that is not in the manifest must be
// rejected even when its TrackId is empty (the manifest lookup alone
// would return "" for the unknown entry and match it).
func TestReconcileRejectsObservationForUnknownEntry(t *testing.T) {
	f := setup(t, 5)
	p := must(f.plan("iPhone"))
	f.activate(p)
	b := f.batch(p, 1, 1, false)
	b.Observations[0].EntryId = ptr("entry_unknown")
	b.Observations[0].TrackId = ""
	_, err := f.report(f.receiver("dev_phone"), b)
	assertCode(t, err, "invalid_request")
}

func TestMaximumClampsToJSONSafeValues(t *testing.T) {
	details := maximum(5, 10).Details.(api.LimitErrorDetails)
	if details.Actual != 5 || details.Maximum != 10 {
		t.Fatalf("small values changed: %+v", details)
	}
	details = maximum(1<<60, 1<<62).Details.(api.LimitErrorDetails)
	if details.Actual != 9007199254740991 || details.Maximum != 9007199254740991 {
		t.Fatalf("values above the JSON-safe bound not clamped: %+v", details)
	}
}

func TestCursorExpiredCoversFutureIssuedCursors(t *testing.T) {
	f := setup(t, 1)
	s := f.service
	now := f.now
	if s.cursorExpired(pageCursor{IssuedAt: now}) {
		t.Fatal("fresh cursor expired")
	}
	if !s.cursorExpired(pageCursor{IssuedAt: now.Add(-16 * time.Minute)}) {
		t.Fatal("stale cursor accepted")
	}
	if !s.cursorExpired(pageCursor{IssuedAt: now.Add(time.Minute)}) {
		t.Fatal("future-issued cursor accepted after a backwards clock step")
	}
}
