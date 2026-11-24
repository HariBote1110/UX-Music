package lyricsservice

import (
	"context"
	"errors"
	"testing"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/jobs"
)

func TestLyricsIdempotencyRequiresRequestID(t *testing.T) {
	f := setup(t)
	f.c.RequestID = ""
	_, e := f.s.PutLyrics(context.Background(), f.c, api.PutLyricsRequest{Path: api.PutLyricsPath{Id: "track"}, Body: api.LyricsUpdate{ExpectedRevision: "0", Format: "plain", Text: set("text")}})
	var a *apicore.APIError
	if !errors.As(e, &a) || a.Code != "invalid_request" {
		t.Fatalf("got %v, want invalid_request", e)
	}
	valid(t, "ApiError", a.ErrorDTO())
	_, e = f.s.ImportLyrics(context.Background(), f.c, api.ImportLyricsRequest{Body: api.LyricsImport{Mappings: []api.LyricsTrackMapping{}}})
	expectCode(t, e, "invalid_request")
	_, e = f.s.ExportLyrics(context.Background(), f.c, api.ExportLyricsRequest{Path: api.ExportLyricsPath{Id: "track"}})
	expectCode(t, e, "invalid_request")
}

// failFirstStart simulates a Jobs.Start failure after the acceptance commit
// has already persisted the job and its receipt.
type failFirstStart struct {
	*jobs.Service
	failed bool
}

func (j *failFirstStart) Start(id string, r jobs.Runner) error {
	if !j.failed {
		j.failed = true
		return errors.New("injected start failure")
	}
	return j.Service.Start(id, r)
}

func TestLyricsImportReplayStartsStrandedJob(t *testing.T) {
	f := setup(t)
	f.files.files["up"] = ImportFile{Name: "Song.lrc", Text: []byte("[00:01.00]alpha")}
	f.s.options.Jobs = &failFirstStart{Service: f.j}
	c := context.Background()
	q := api.ImportLyricsRequest{Body: api.LyricsImport{Mappings: []api.LyricsTrackMapping{{TrackId: "track", UploadId: "up"}}}}
	accepted, e := f.s.ImportLyrics(c, f.c, q)
	if e == nil {
		t.Fatal("first attempt should report the start failure")
	}
	valid(t, "Job", accepted)
	// The retry takes the receipt branch; it must start the stranded job
	// instead of returning it queued forever.
	replay, e := f.s.ImportLyrics(c, f.c, q)
	if e != nil {
		t.Fatal(e)
	}
	if replay.JobId != accepted.JobId {
		t.Fatalf("replay job %s, want %s", replay.JobId, accepted.JobId)
	}
	done := f.wait(t, accepted.JobId)
	if done.Status != "succeeded" {
		t.Fatalf("status %s, error %+v", done.Status, done.Error)
	}
}

func TestLyricsImportIdempotencyInputBound(t *testing.T) {
	f := setup(t)
	f.s.options.Jobs = atomicJobs{f.j}
	c := context.Background()
	q := api.ImportLyricsRequest{Body: api.LyricsImport{Mappings: []api.LyricsTrackMapping{}}}
	first, e := f.s.ImportLyrics(c, f.c, q)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "Job", first)
	snap, e := f.repo.Snapshot(c)
	if e != nil {
		t.Fatal(e)
	}
	revision := snap.Revision()
	snap.Close()
	replay, e := f.s.ImportLyrics(c, f.c, q)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "Job", replay)
	if string(mustJSON(first)) != string(mustJSON(replay)) {
		t.Fatal("replay changed")
	}
	q.Body.Mappings = []api.LyricsTrackMapping{{TrackId: "track", UploadId: "other"}}
	_, e = f.s.ImportLyrics(c, f.c, q)
	expectCode(t, e, "precondition_failed")
	snap, e = f.repo.Snapshot(c)
	if e != nil {
		t.Fatal(e)
	}
	defer snap.Close()
	if snap.Revision() != revision {
		t.Fatal("replay or mismatched input committed")
	}
}
