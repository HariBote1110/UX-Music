package jobs

import (
	"context"
	"errors"
	"testing"

	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func acceptanceExtras(revision string) CommitExtras {
	return CommitExtras{
		ExpectedRevision: &revision,
		Entities:         []repository.EntityChange{{Collection: storage.Tracks, ID: "track_atomic", Value: []byte(`{"title":"atomic"}`)}},
		ChangeLog:        []repository.ChangeLogEntry{{Collection: storage.Tracks, ID: "track_atomic", Value: []byte(`{"title":"atomic"}`)}},
		Receipt:          &repository.Receipt{Key: "accept_atomic", Response: []byte(`{"accepted":true}`)},
	}
}

func assertAcceptanceEmpty(t *testing.T, r repository.Repository, revision string) {
	t.Helper()
	snap, err := r.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	if snap.Revision() != revision {
		t.Fatalf("revision: got %s, want %s", snap.Revision(), revision)
	}
	for _, collection := range []string{storage.JobDefinitions, storage.Tracks} {
		entries, _ := snap.List(collection, repository.ListOptions{Limit: 100})
		if len(entries) != 0 {
			t.Errorf("partial entities in %s: %v", collection, entries)
		}
	}
	changes, _ := snap.ChangeLog("0", 100)
	if len(changes) != 0 {
		t.Errorf("partial change log: %v", changes)
	}
	if _, ok := snap.Receipt("accept_atomic"); ok {
		t.Error("partial receipt")
	}
	if err := snap.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestAcceptInCommitAtomic(t *testing.T) {
	for _, point := range []repository.CrashPoint{"", repository.AfterEntities, repository.AfterChangeLog, repository.AfterReceipts, repository.AfterJobs, repository.BeforeCommit} {
		t.Run(string(point), func(t *testing.T) {
			ctx := context.Background()
			injected := errors.New("injected acceptance failure")
			dir := t.TempDir()
			var attempted repository.CommitRequest
			r, err := repository.Open(dir, repository.Options{CrashHook: func(p repository.CrashPoint) error {
				if point != "" && p == point {
					return injected
				}
				return nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			wrapped := &acceptanceRepository{Repository: r, request: &attempted}
			s, err := New(wrapped, nil)
			if err != nil {
				t.Fatal(err)
			}
			owner := apicore.LocalPrincipal()
			owner.DeviceID = "dev_host"
			j, err := s.AcceptInCommit(ctx, AcceptRequest{OperationID: "updateTrackMetadata", Owner: owner}, acceptanceExtras("0"))
			s.Close()
			if point == "" {
				if err != nil {
					t.Fatal(err)
				}
				snap, e := r.Snapshot(ctx)
				if e != nil {
					t.Fatal(e)
				}
				if wrapped.commits != 1 {
					t.Fatalf("acceptance used %d commit calls", wrapped.commits)
				}
				if snap.Revision() != "1" {
					t.Fatalf("acceptance used multiple commits: %s", snap.Revision())
				}
				if _, ok := snap.Get(storage.JobDefinitions, j.JobId); !ok {
					t.Error("missing job definition")
				}
				if _, ok := snap.Job(j.JobId); !ok {
					t.Error("missing job record")
				}
				if _, ok := snap.Get(storage.Tracks, "track_atomic"); !ok {
					t.Error("missing extra entity")
				}
				if receipt, ok := snap.Receipt("accept_atomic"); !ok {
					t.Error("missing receipt")
				} else if string(receipt.Response) != `{"accepted":true}` {
					t.Errorf("receipt response changed: %s", receipt.Response)
				}
				changes, _ := snap.ChangeLog("0", 100)
				if len(changes) != len(attempted.ChangeLog) || len(changes) != 2 {
					t.Errorf("change log: %v", changes)
				}
				if err := snap.Err(); err != nil {
					t.Fatal(err)
				}
				snap.Close()
				r.Close()
				return
			}
			if !errors.Is(err, injected) {
				t.Fatalf("want injected failure, got %v", err)
			}
			if wrapped.commits != 1 || len(attempted.Jobs) != 1 {
				t.Fatalf("commit attempts: %d; jobs: %d", wrapped.commits, len(attempted.Jobs))
			}
			r.Close()
			reopened, e := repository.Open(dir, repository.Options{})
			if e != nil {
				t.Fatal(e)
			}
			defer reopened.Close()
			assertAcceptanceEmpty(t, reopened, "0")
			snap, e := reopened.Snapshot(ctx)
			if e != nil {
				t.Fatal(e)
			}
			defer snap.Close()
			if _, ok := snap.Job(attempted.Jobs[0].ID); ok {
				t.Error("partial job record")
			}
		})
	}
}

type acceptanceRepository struct {
	repository.Repository
	request *repository.CommitRequest
	commits int
	err     error
}

func (r *acceptanceRepository) Commit(ctx context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	r.commits++
	*r.request = q
	result, err := r.Repository.Commit(ctx, q)
	r.err = err
	return result, err
}

func TestAcceptInCommitConflict(t *testing.T) {
	s, r, p := fixture(t)
	ctx := context.Background()
	if _, err := r.Commit(ctx, repository.CommitRequest{ExpectedRevision: "0"}); err != nil {
		t.Fatal(err)
	}
	var attempted repository.CommitRequest
	wrapped := &acceptanceRepository{Repository: r, request: &attempted}
	s.repo = wrapped
	_, err := s.AcceptInCommit(ctx, AcceptRequest{OperationID: "updateTrackMetadata", Owner: p}, acceptanceExtras("0"))
	var conflict *repository.RevisionConflictError
	if !errors.Is(err, repository.ErrRevisionConflict) || !errors.As(err, &conflict) || conflict.CurrentRevision != "1" {
		t.Fatalf("want unchanged revision conflict, got %v", err)
	}
	if err != wrapped.err {
		t.Fatalf("revision conflict was replaced: %v", err)
	}
	if wrapped.commits != 1 {
		t.Fatalf("conflict retried %d times", wrapped.commits)
	}
	assertAcceptanceEmpty(t, r, "1")
	snap, err := r.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	if _, ok := snap.Job(attempted.Jobs[0].ID); ok {
		t.Error("conflicting job stored")
	}
}
