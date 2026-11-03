package librarymetadata

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"testing"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type atomicJobs struct{ *jobs.Service }

func (j atomicJobs) Start(string, jobs.Runner) error { return nil }

type atomicRepo struct {
	repository.Repository
	fail               bool
	conflicts, commits int
	last               repository.CommitRequest
}

func (r *atomicRepo) Commit(c context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	r.last = q
	if r.conflicts > 0 {
		r.conflicts--
		snap, e := r.Repository.Snapshot(c)
		if e != nil {
			return repository.CommitResult{}, e
		}
		rev := snap.Revision()
		snap.Close()
		if _, e = r.Repository.Commit(c, repository.CommitRequest{ExpectedRevision: rev}); e != nil {
			return repository.CommitResult{}, e
		}
		return repository.CommitResult{}, repository.ErrRevisionConflict
	}
	out, e := r.Repository.Commit(c, q)
	if e == nil {
		r.commits++
	}
	return out, e
}
func TestAcceptInCommitAtomicLibrarymetadata(t *testing.T) {
	f := setup(t)
	c := context.Background()
	r := &atomicRepo{}
	base, e := repository.Open(t.TempDir(), repository.Options{CrashHook: func(point repository.CrashPoint) error {
		if r.fail && point == repository.AfterReceipts {
			return errors.New("injected acceptance failure")
		}
		return nil
	}})
	if e != nil {
		t.Fatal(e)
	}
	defer base.Close()
	// Copy the seeded fixture into a real repository with transaction fault injection.
	seed := repository.CommitRequest{ExpectedRevision: "0"}
	source, e := f.s.options.Repository.Snapshot(c)
	if e != nil {
		t.Fatal(e)
	}
	for col := range storage.Schemas {
		for after := ""; ; {
			rows, more := source.List(col, repository.ListOptions{After: after, Limit: 200})
			for _, row := range rows {
				seed.Entities = append(seed.Entities, repository.EntityChange{Collection: col, ID: row.ID, Value: row.Value})
			}
			if more == "" {
				break
			}
			after = more
		}
	}
	if e = source.Err(); e != nil {
		t.Fatal(e)
	}
	source.Close()
	if _, e = base.Commit(c, seed); e != nil {
		t.Fatal(e)
	}
	r.Repository = base
	r.fail = true
	j, e := jobs.New(r, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer j.Close()
	f.s.options.Jobs = atomicJobs{j}
	f.s.options.Repository = r
	call := func() (api.Job, error) {
		return f.s.ReloadTrackTags(c, f.c, api.ReloadTrackTagsRequest{Body: api.TrackSelection{TrackIds: []string{"t1"}}})
	}
	snap, _ := r.Snapshot(c)
	before := snap.Revision()
	snap.Close()
	_, e = call()
	if e == nil {
		t.Fatal("fault accepted")
	}
	if len(r.last.Receipts) != 1 || len(r.last.Jobs) != 1 {
		t.Fatalf("acceptance Jobs=%d Receipts=%d", len(r.last.Jobs), len(r.last.Receipts))
	}
	snap, _ = r.Snapshot(c)
	if snap.Revision() != before {
		t.Fatal("failed acceptance committed")
	}
	for _, entity := range r.last.Entities {
		if _, ok := snap.Get(entity.Collection, entity.ID); ok {
			t.Fatal("entity leaked")
		}
	}
	for _, job := range r.last.Jobs {
		if _, ok := snap.Job(job.ID); ok {
			t.Fatal("job leaked")
		}
	}
	for _, receipt := range r.last.Receipts {
		if _, ok := snap.Receipt(receipt.Key); ok {
			t.Fatal("receipt leaked")
		}
	}
	rows, _ := snap.List(storage.JobDefinitions, repository.ListOptions{})
	if len(rows) != 0 {
		t.Fatal("definition leaked")
	}
	snap.Close()
	r.fail = false
	r.conflicts = 1
	accepted, e := call()
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "Job", accepted)
	if r.conflicts != 0 || r.commits != 1 || r.last.ExpectedRevision != incrementRevision(t, before) {
		t.Fatalf("conflict retry: %+v", r)
	}
	replay, e := call()
	if e != nil {
		t.Fatal(e)
	}
	if string(mustJSON(accepted)) != string(mustJSON(replay)) || r.commits != 1 {
		t.Fatal("replay changed or committed")
	}
	valid(t, "Job", replay)
	f.c.RequestID += "-busy"
	r.conflicts = 8
	_, e = call()
	var a *apicore.APIError
	if !errors.As(e, &a) || a.Code != "resource_busy" || r.conflicts != 0 || r.commits != 1 {
		t.Fatalf("retry limit: %v", e)
	}
	valid(t, "ApiError", a.ErrorDTO())
	snap, e = r.Snapshot(c)
	if e != nil {
		t.Fatal(e)
	}
	current := snap.Revision()
	snap.Close()
	f.c.RequestID += "-stale"
	r.conflicts = 1
	_, e = f.s.UpdateTrackMetadata(c, f.c, api.UpdateTrackMetadataRequest{Body: api.TrackMetadataUpdate{TrackIds: []string{"t1"}, ExpectedRevision: current, Patch: api.TrackMetadataPatch{}}})
	if !errors.As(e, &a) || a.Code != "revision_conflict" || r.conflicts != 0 || r.commits != 1 {
		t.Fatalf("stale request: %v", e)
	}
	valid(t, "ApiError", a.ErrorDTO())
	if a.CurrentRevision != incrementRevision(t, current) {
		t.Fatal("stale current revision")
	}

}
func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

func incrementRevision(t *testing.T, rev string) string {
	t.Helper()
	n, e := strconv.ParseUint(rev, 10, 64)
	if e != nil {
		t.Fatal(e)
	}
	return strconv.FormatUint(n+1, 10)
}
