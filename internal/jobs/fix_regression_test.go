package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// A cursor must not keep serving jobs the caller is no longer authorised
// for: List rechecks the cached page against current ownership and grants,
// like ListJobItems does.
func TestListCursorRechecksAuthorisation(t *testing.T) {
	s, r, p := fixture(t)
	ctx := context.Background()
	accept(t, s, p, "metadataUpdateResult")
	accept(t, s, p, "metadataUpdateResult")
	one := 1
	listed, err := s.List(ctx, p, apitypes.JobQuery{Limit: &one})
	if err != nil || listed.NextCursor == nil || len(listed.Items) != 1 {
		t.Fatal(listed, err)
	}
	// Move every job to a different owner directly in the repository, as a
	// revocation after the first page was cached would.
	snap, err := r.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	revision := snap.Revision()
	entries, _ := snap.List(storage.JobDefinitions, repository.ListOptions{Limit: 100})
	if len(entries) != 2 {
		t.Fatalf("definitions: %d", len(entries))
	}
	var records []repository.JobRecord
	for _, entry := range entries {
		record, ok := snap.Job(entry.ID)
		if !ok {
			t.Fatal("missing job record")
		}
		var job apitypes.Job
		if err := json.Unmarshal(record.Value, &job); err != nil {
			t.Fatal(err)
		}
		job.OwnerDeviceId = "dev_other"
		raw, err := json.Marshal(job)
		if err != nil {
			t.Fatal(err)
		}
		records = append(records, repository.JobRecord{ID: entry.ID, Value: raw})
	}
	snap.Close()
	if _, err := r.Commit(ctx, repository.CommitRequest{ExpectedRevision: revision, Jobs: records}); err != nil {
		t.Fatal(err)
	}
	second, err := s.List(ctx, p, apitypes.JobQuery{Limit: &one, Cursor: listed.NextCursor})
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Items) != 0 {
		t.Fatalf("revoked jobs leaked through cursor: %v", second.Items)
	}
}

// A panicking runner fails its job instead of crashing the process, and the
// active entry is cleaned up.
func TestRunnerPanicFailsJob(t *testing.T) {
	s, _, p := fixture(t)
	j := accept(t, s, p, "metadataUpdateResult")
	if err := s.Start(j.JobId, runnerFunc(func(context.Context, JobHandle) error { panic("boom") })); err != nil {
		t.Fatal(err)
	}
	got := waitStatus(t, s, p, j.JobId, "failed")
	if got.Error == nil || got.Error.Code != "internal_error" {
		t.Fatalf("panic failure: %+v", got.Error)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.mu.Lock()
		active := len(s.active)
		s.mu.Unlock()
		if active == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("panicked runner left an active entry")
		}
		time.Sleep(time.Millisecond)
	}
}

type alwaysConflictRepository struct {
	repository.Repository
	commits int
}

func (r *alwaysConflictRepository) Commit(context.Context, repository.CommitRequest) (repository.CommitResult, error) {
	r.commits++
	return repository.CommitResult{}, &repository.RevisionConflictError{CurrentRevision: "1"}
}

// With an internally observed revision, a commit that conflicts on every
// attempt must give up after a bounded number of retries instead of
// spinning while holding the service mutex.
func TestAcceptConflictRetriesAreBounded(t *testing.T) {
	s, r, p := fixture(t)
	wrapped := &alwaysConflictRepository{Repository: r}
	s.repo = wrapped
	_, err := s.Accept(context.Background(), AcceptRequest{OperationID: "updateTrackMetadata", Owner: p, Scopes: []string{"library.write"}, Input: json.RawMessage(`{"writeTags":true}`), ResultKind: "metadataUpdateResult"})
	if !errors.Is(err, repository.ErrRevisionConflict) {
		t.Fatalf("want revision conflict, got %v", err)
	}
	if wrapped.commits != acceptConflictRetries+1 {
		t.Fatalf("commits = %d, want %d", wrapped.commits, acceptConflictRetries+1)
	}
}
