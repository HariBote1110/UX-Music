package lyricsservice

import (
	"context"
	"errors"
	"testing"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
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
