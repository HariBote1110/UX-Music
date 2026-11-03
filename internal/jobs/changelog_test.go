package jobs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func TestJobChangeLog(t *testing.T) {
	s, r, p := fixture(t)
	ctx := context.Background()
	var after string = "0"
	check := func(name string, ids map[string][]string) {
		t.Helper()
		snap, err := r.Snapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer snap.Close()
		entries, _ := snap.ChangeLog(after, 1000)
		count := 0
		for collection, keys := range ids {
			for _, id := range keys {
				count++
				stored, ok := snap.Get(collection, id)
				if !ok {
					t.Fatalf("%s: record absent", name)
				}
				found := 0
				for _, e := range entries {
					if e.Collection == collection && e.ID == id && !e.Delete && bytes.Equal(e.Value, stored) {
						found++
					}
				}
				if found != 1 {
					t.Errorf("%s: %s/%s: matching entries = %d", name, collection, id, found)
				}
			}
		}
		if len(entries) != count {
			t.Errorf("%s: entries = %d, want %d", name, len(entries), count)
		}
		if len(entries) > 0 {
			after = entries[len(entries)-1].Sequence
		}
		if err := snap.Err(); err != nil {
			t.Fatal(err)
		}
	}
	j := accept(t, s, p, "metadataUpdateResult")
	def := map[string][]string{storage.JobDefinitions: {j.JobId}}
	check("Accept", def)
	commands := make(chan func(JobHandle) error)
	results := make(chan error)
	if err := s.Start(j.JobId, runnerFunc(func(_ context.Context, h JobHandle) error {
		for f := range commands {
			results <- f(h)
		}
		return nil
	})); err != nil {
		t.Fatal(err)
	}
	check("Start", def)
	run := func(name string, f func(JobHandle) error, expected map[string][]string) {
		t.Helper()
		commands <- f
		if err := <-results; err != nil {
			t.Fatal(err)
		}
		check(name, expected)
	}
	var progress api.JobProgressPayload
	_ = progress.FromMetadataUpdateProgress(api.MetadataUpdateProgress{JobId: j.JobId, CurrentItemId: "track", Stage: "writing", ItemsDone: 1})
	run("ReportProgress", func(h JobHandle) error { return h.ReportProgress(ctx, "1", progress) }, def)
	var result api.JobResult
	_ = result.FromMetadataUpdateResult(api.MetadataUpdateResult{LibraryOnly: true, UpdatedTracksRef: pageRef(), FailedItemsRef: pageRef()})
	run("SetResult", func(h JobHandle) error { return h.SetResult(ctx, result) }, def)
	items := make([]api.JobItem, 201)
	for i := range items {
		items[i] = api.JobItem{ItemId: fmt.Sprint(i), Status: "succeeded"}
	}
	run("AppendItems", func(h JobHandle) error { return h.AppendItems(ctx, items) }, map[string][]string{storage.JobDefinitions: {j.JobId}, storage.JobItems: {itemPageID(j.JobId, 0), itemPageID(j.JobId, 1)}})
	run("Finish", func(h JobHandle) error { return h.Finish(ctx, "succeeded", nil) }, def)
	close(commands)
	s.workers.Wait()
	for _, atRevision := range []bool{false, true} {
		job := accept(t, s, p, "")
		d := map[string][]string{storage.JobDefinitions: {job.JobId}}
		check("Accept", d)
		var err error
		if atRevision {
			_, err = s.CancelAtRevision(ctx, p, job.JobId, job.Revision)
		} else {
			_, err = s.Cancel(ctx, p, job.JobId)
		}
		if err != nil {
			t.Fatal(err)
		}
		check("Cancel", d)
	}
	snap, err := r.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rev := snap.Revision()
	snap.Close()
	extra := acceptanceExtras(rev)
	job, err := s.AcceptInCommit(ctx, AcceptRequest{OperationID: "updateTrackMetadata", Owner: p}, extra)
	if err != nil {
		t.Fatal(err)
	}
	check("AcceptInCommit", map[string][]string{storage.JobDefinitions: {job.JobId}, storage.Tracks: {"track_atomic"}})
	if err = s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	check("Recover", map[string][]string{storage.JobDefinitions: {job.JobId}})
	t.Run("fault", func(t *testing.T) {
		injected := errors.New("injected")
		repo, err := repository.Open(t.TempDir(), repository.Options{CrashHook: func(p repository.CrashPoint) error {
			if p == repository.AfterChangeLog {
				return injected
			}
			return nil
		}})
		if err != nil {
			t.Fatal(err)
		}
		defer repo.Close()
		service, err := New(repo, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer service.Close()
		if _, err = service.Accept(ctx, AcceptRequest{OperationID: "updateTrackMetadata", Owner: p}); !errors.Is(err, injected) {
			t.Fatal(err)
		}
		assertAcceptanceEmpty(t, repo, "0")
	})
}
