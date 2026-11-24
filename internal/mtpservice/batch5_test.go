package mtpservice

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// flakyStartJobs fails Start a fixed number of times before delegating to
// the real jobs service, simulating a transient start failure after the
// acceptance commit has landed.
type flakyStartJobs struct {
	real     *jobs.Service
	mu       sync.Mutex
	failures int
}

func (f *flakyStartJobs) AcceptInCommit(ctx context.Context, r jobs.AcceptRequest, x jobs.CommitExtras) (api.Job, error) {
	return f.real.AcceptInCommit(ctx, r, x)
}
func (f *flakyStartJobs) Start(id string, r jobs.Runner) error {
	f.mu.Lock()
	if f.failures > 0 {
		f.failures--
		f.mu.Unlock()
		return errors.New("transient start failure")
	}
	f.mu.Unlock()
	return f.real.Start(id, r)
}

// F290: a retry of a request whose first Start failed must start the
// committed job instead of replaying a queued job that never runs.
func TestStartFailureHealsOnRetry(t *testing.T) {
	f := setup(t)
	f.seed(t, 1)
	f.s.options.Jobs = &flakyStartJobs{real: f.j, failures: 1}
	q := api.PlanMtpTransferRequest{Body: uploadRequest()}
	q.Body.SessionId = f.session.SessionId
	c := f.caller("accept-flaky")
	if _, e := f.s.PlanMtpTransfer(ctx, c, q); e == nil {
		t.Fatal("first attempt should fail at Start")
	}
	accepted, e := f.s.PlanMtpTransfer(ctx, c, q)
	accepted = must(t, accepted, e)
	done := f.wait(t, accepted.JobId)
	if done.Status != "succeeded" {
		t.Fatalf("healed job did not run: %+v", done)
	}
}

// seedSameNameTracks registers two library tracks whose local files share
// a base name but live in different directories.
func seedSameNameTracks(t *testing.T, f *fixture) {
	t.Helper()
	base := t.TempDir()
	paths := []string{}
	for _, sub := range []string{"a", "b"} {
		dir := filepath.Join(base, sub)
		if e := os.MkdirAll(dir, 0755); e != nil {
			t.Fatal(e)
		}
		p := filepath.Join(dir, "song.flac")
		if e := os.WriteFile(p, []byte("song"+sub), 0600); e != nil {
			t.Fatal(e)
		}
		paths = append(paths, p)
	}
	snap, e := f.r.Snapshot(ctx)
	if e != nil {
		t.Fatal(e)
	}
	rev := snap.Revision()
	snap.Close()
	q := repository.CommitRequest{ExpectedRevision: rev}
	for i, p := range paths {
		id := "tx" + string(rune('0'+i))
		var v api.Track
		if e := json.Unmarshal([]byte(`{"id":"placeholder","title":"Song","revision":"1","artists":[],"source":{"kind":"file"},"metadata":{"albumArtistText":"Artist","artistText":"Artist","composerText":"","composers":[],"genreText":"","genres":[],"originalTechnicalMetadata":{"format":"flac","formatLabel":"FLAC"}},"statistics":{"playCount":"0","skipCount":"0"},"availability":{"localAudio":true,"playable":true,"remoteDeviceIds":[],"state":"local","revision":"1"}}`), &v); e != nil {
			t.Fatal(e)
		}
		v.Id = id
		v.Title = "song.flac"
		b, _ := json.Marshal(v)
		q.Entities = append(q.Entities,
			repository.EntityChange{Collection: storage.Tracks, ID: id, Value: b},
			repository.EntityChange{Collection: storage.FileLocators, ID: id, Value: []byte(`{"path":` + quoteJSON(p) + `}`)})
	}
	if _, e := f.r.Commit(ctx, q); e != nil {
		t.Fatal(e)
	}
	f.g.paths["input"] = paths
	f.g.kinds["input"] = "file"
}

func quoteJSON(s string) string { b, _ := json.Marshal(s); return string(b) }

// F289 (upload): two files of one plan claiming the same destination must
// be resolved by the duplicate policy; the loser must never receive the
// "planned" sentinel as an overwrite target.
func TestUploadPlanInternalCollisions(t *testing.T) {
	for _, policy := range []string{"overwrite", "rename"} {
		t.Run(policy, func(t *testing.T) {
			f := setup(t)
			seedSameNameTracks(t, f)
			q := api.MtpTransferPlanCreate{Direction: "upload", DuplicatePolicy: api.MtpTransferPlanCreateDuplicatePolicy(policy), GrantIds: &[]string{"input"}, PreserveHierarchy: false}
			j := f.plan(t, q)
			in := f.storedPlan(t, j.JobId)
			if len(in.Files) != 2 {
				t.Fatalf("%+v", in.Files)
			}
			first, second := in.Files[0], in.Files[1]
			if second.Overwrite == "planned" {
				t.Fatal("overwrite target is the planned sentinel")
			}
			switch policy {
			case "overwrite":
				if first.Item.Status != "skipped" || second.Item.Status != "succeeded" || second.Destination != "/Music/song.flac" {
					t.Fatalf("first=%+v second=%+v", first, second)
				}
			case "rename":
				if first.Destination != "/Music/song.flac" || second.Destination != "/Music/song (2).flac" {
					t.Fatalf("first=%q second=%q", first.Destination, second.Destination)
				}
			}
		})
	}
}

// F289 (download): two entries of one plan mapping to the same local
// destination are resolved by the duplicate policy at plan time.
func TestDownloadPlanInternalCollisions(t *testing.T) {
	for _, policy := range []string{"skip", "rename"} {
		t.Run(policy, func(t *testing.T) {
			f := setup(t)
			f.b.mu.Lock()
			folderA := f.b.add("s1", "", "A", true, nil)
			folderB := f.b.add("s1", "", "B", true, nil)
			e1 := f.b.add("s1", folderA.EntryId, "song.flac", false, []byte("1"))
			e2 := f.b.add("s1", folderB.EntryId, "song.flac", false, []byte("2"))
			f.b.mu.Unlock()
			ids := []string{e1.EntryId, e2.EntryId}
			j := f.plan(t, api.MtpTransferPlanCreate{Direction: "download", DuplicatePolicy: api.MtpTransferPlanCreateDuplicatePolicy(policy), EntryIds: &ids})
			in := f.storedPlan(t, j.JobId)
			if len(in.Files) != 2 {
				t.Fatalf("%+v", in.Files)
			}
			switch policy {
			case "skip":
				if in.Files[1].Item.Status != "skipped" {
					t.Fatalf("second download not skipped: %+v", in.Files[1])
				}
			case "rename":
				if in.Files[0].Destination != "song.flac" || in.Files[1].Destination != "song (2).flac" {
					t.Fatalf("destinations: %q %q", in.Files[0].Destination, in.Files[1].Destination)
				}
			}
		})
	}
}

// F294: items that already failed before execution count toward the job
// outcome; a job whose only item pre-failed must not report success.
func TestExecuteCountsPrefailedItems(t *testing.T) {
	f := setup(t)
	errDTO := apicore.PreconditionFailed().ErrorDTO()
	in := acceptedInput{
		Caller:    f.caller("xfer"),
		Session:   f.session.SessionId,
		Direction: "upload",
		Files: []plannedFile{{Item: api.JobItem{ItemId: "mtp_00000000000000000000", Status: "failed", Error: &errDTO}}},
	}
	// Mirror the production accept path in plans.go: the owner must carry
	// the host device ID from the stored LocalIdentity. A bare local
	// principal leaves OwnerDeviceId to fall back to "local" in the accepted
	// job, which the Job schema rejects as invalid_request.
	owner := f.c.Principal
	owner.DeviceID = "dev_host"
	job, e := f.j.Accept(ctx, jobs.AcceptRequest{OperationID: "transferMtpFiles", Owner: owner, Input: raw(in), ResultKind: "mtpTransferResult"})
	if e != nil {
		t.Fatal(e)
	}
	r := &runner{s: f.s, id: job.JobId, kind: "mtpTransferResult", input: in}
	f.s.mu.Lock()
	f.s.sessions[f.session.SessionId].active++
	f.s.mu.Unlock()
	if e := f.j.Start(job.JobId, r); e != nil {
		t.Fatal(e)
	}
	done := f.wait(t, job.JobId)
	if done.Status != "failed" {
		t.Fatalf("job with only a pre-failed item reported %q", done.Status)
	}
}
