package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type cancellationRepository struct {
	repository.Repository
	mu       sync.Mutex
	requests []repository.CommitRequest
	before   func(context.Context, repository.CommitRequest) error
}

func (r *cancellationRepository) Commit(ctx context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	r.mu.Lock()
	r.requests = append(r.requests, q)
	before := r.before
	r.mu.Unlock()
	if before != nil {
		if err := before(ctx, q); err != nil {
			return repository.CommitResult{}, err
		}
	}
	return r.Repository.Commit(ctx, q)
}
func (r *cancellationRepository) record(before func(context.Context, repository.CommitRequest) error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests = nil
	r.before = before
}
func (r *cancellationRepository) commits() []repository.CommitRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]repository.CommitRequest(nil), r.requests...)
}
func cancellationFixture(t *testing.T) (*Service, *cancellationRepository, apicore.Principal, apitypes.Job, JobHandle, context.Context) {
	t.Helper()
	_, repo, owner := fixture(t)
	counter := &cancellationRepository{Repository: repo}
	service, err := New(counter, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	job := accept(t, service, owner, "metadataUpdateResult")
	started := make(chan struct {
		handle JobHandle
		ctx    context.Context
	}, 1)
	if err = service.Start(job.JobId, runnerFunc(func(ctx context.Context, h JobHandle) error {
		started <- struct {
			handle JobHandle
			ctx    context.Context
		}{h, ctx}
		<-ctx.Done()
		return ctx.Err()
	})); err != nil {
		t.Fatal(err)
	}
	runner := <-started
	job, err = service.Get(context.Background(), owner, job.JobId)
	if err != nil {
		t.Fatal(err)
	}
	return service, counter, owner, job, runner.handle, runner.ctx
}
func testCancellationSingleCommit(t *testing.T) {
	s, r, p, j, h, runner := cancellationFixture(t)
	if err := h.AppendItems(context.Background(), []apitypes.JobItem{{ItemId: "already-done", Status: "succeeded"}}); err != nil {
		t.Fatal(err)
	}
	before, err := s.ListJobItems(context.Background(), p, j.JobId, apitypes.JobItemQuery{})
	if err != nil {
		t.Fatal(err)
	}
	snap, err := r.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	revision := snap.Revision()
	snap.Close()
	r.record(nil)
	cancelled, err := s.Cancel(context.Background(), p, j.JobId)
	if err != nil {
		t.Fatal(err)
	}
	if runner.Err() == nil || cancelled.Status != "cancelled" {
		t.Fatal("cancel did not stop runner after durability")
	}
	requests := r.commits()
	if len(requests) != 1 {
		t.Fatalf("Cancel Commit count = %d; want 1", len(requests))
	}
	q := requests[0]
	if q.ExpectedRevision != revision || len(q.Jobs) != 1 || q.Jobs[0].ID != j.JobId {
		t.Fatalf("atomic cancellation: %+v", q)
	}
	if len(q.Entities) != 1 || q.Entities[0].Collection != storage.JobDefinitions || q.Entities[0].ID != j.JobId {
		t.Fatalf("definition is not in the same commit: %+v", q)
	}
	after, err := s.ListJobItems(context.Background(), p, j.JobId, apitypes.JobItemQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before.Items, after.Items) {
		t.Fatal("cancellation lost completed items")
	}
	snap, err = r.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	stored, definition, err := load(snap, j.JobId)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Status != "cancelled" || stored.ItemsPageRef.SnapshotRevision != stored.Revision || definition.ItemPages != 1 {
		t.Fatal(stored, definition)
	}
}
func testCancellationConcurrentProgress(t *testing.T) {
	s, r, p, j, h, _ := cancellationFixture(t)
	peer, err := New(r.Repository, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(peer.Close)
	// A second service forces a real repository conflict, rather than merely
	// serialising both operations on the first service's mutex.
	h.service = peer
	ready := make(chan struct{})
	done := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		defer close(done)
		<-ready
		var progress apitypes.JobProgressPayload
		if err := progress.FromMetadataUpdateProgress(apitypes.MetadataUpdateProgress{JobId: j.JobId, CurrentItemId: "track-racing", ItemsDone: 1, Stage: "writing"}); err != nil {
			result <- err
			return
		}
		result <- h.ReportProgress(context.Background(), "1", progress)
	}()
	var once sync.Once
	r.record(func(ctx context.Context, _ repository.CommitRequest) error {
		once.Do(func() { close(ready) })
		select {
		case <-done:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
			return errors.New("progress commit did not finish")
		}
	})
	cancelled, err := s.Cancel(context.Background(), p, j.JobId)
	if err != nil {
		t.Fatal(err)
	}
	if err = <-result; err != nil {
		t.Fatal(err)
	}
	requests := r.commits()
	if len(requests) != 2 || requests[0].ExpectedRevision == requests[1].ExpectedRevision {
		t.Fatalf("cancel attempts = %d; want 2 with refreshed snapshot revisions", len(requests))
	}
	if cancelled.Status != "cancelled" || cancelled.Progress.ItemsDone != 1 {
		t.Fatal(cancelled)
	}
	snap, err := r.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	stored, definition, err := load(snap, j.JobId)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Status != "cancelled" || stored.Revision != cancelled.Revision || stored.Progress.ItemsDone != 1 || definition.ProgressRevision != "1" {
		t.Fatal(stored, definition)
	}
	var payload apitypes.JobProgressPayload
	_ = payload.FromMetadataUpdateProgress(apitypes.MetadataUpdateProgress{JobId: j.JobId, CurrentItemId: "too-late", ItemsDone: 2, Stage: "writing"})
	checkCode(t, h.ReportProgress(context.Background(), "2", payload), "precondition_failed")
}
func testCancellationBoundedConflicts(t *testing.T) {
	s, r, p, j, _, runner := cancellationFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	r.record(func(ctx context.Context, q repository.CommitRequest) error {
		_, err := r.Repository.Commit(ctx, repository.CommitRequest{ExpectedRevision: q.ExpectedRevision})
		return err
	})
	_, err := s.Cancel(ctx, p, j.JobId)
	if !errors.Is(err, repository.ErrRevisionConflict) {
		t.Fatalf("want revision conflict after bounded retries, got %v", err)
	}
	if attempts := len(r.commits()); attempts != 4 {
		t.Fatalf("got %d attempts; want initial attempt plus 3 retries", attempts)
	}
	if runner.Err() != nil {
		t.Fatal("failed cancellation stopped runner")
	}
	r.record(nil)
	current, err := s.Get(context.Background(), p, j.JobId)
	if err != nil {
		t.Fatal(err)
	}
	if current.Status != "running" {
		t.Fatal(current)
	}
}
func testCancellationFailedCommit(t *testing.T) {
	s, r, p, j, _, runner := cancellationFixture(t)
	failure := errors.New("durability failure")
	r.record(func(context.Context, repository.CommitRequest) error { return failure })
	_, err := s.Cancel(context.Background(), p, j.JobId)
	if !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if len(r.commits()) != 1 || runner.Err() != nil {
		t.Fatal("failed commit retried or cancelled runner")
	}
	r.record(nil)
	snap, err := r.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	record, _ := snap.Job(j.JobId)
	var stored apitypes.Job
	if err = json.Unmarshal(record.Value, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.Status != "running" {
		t.Fatal(stored)
	}
}

func testCancellationExpectedRevision(t *testing.T) {
	s, r, p, j, h, runner := cancellationFixture(t)
	var payload apitypes.JobProgressPayload
	_ = payload.FromMetadataUpdateProgress(apitypes.MetadataUpdateProgress{JobId: j.JobId, CurrentItemId: "new-progress", ItemsDone: 1, Stage: "writing"})
	if err := h.ReportProgress(context.Background(), "1", payload); err != nil {
		t.Fatal(err)
	}
	r.record(nil)
	_, err := s.CancelAtRevision(context.Background(), p, j.JobId, j.Revision)
	checkCode(t, err, "revision_conflict")
	var api *apicore.APIError
	if !errors.As(err, &api) || api.CurrentRevision == j.Revision {
		t.Fatal("conflict omitted current job revision", err)
	}
	if len(r.commits()) != 0 || runner.Err() != nil {
		t.Fatal("stale cancellation wrote or stopped runner")
	}
}
