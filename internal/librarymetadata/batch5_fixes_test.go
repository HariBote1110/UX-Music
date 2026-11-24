package librarymetadata

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"go.senan.xyz/taglib"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// startGate fails Start a fixed number of times before delegating, simulating a
// Start failure (or crash) between the durable accept commit and the job start.
type startGate struct {
	JobAcceptor
	mu    sync.Mutex
	fails int
}

func (g *startGate) Start(id string, r jobs.Runner) error {
	g.mu.Lock()
	if g.fails > 0 {
		g.fails--
		g.mu.Unlock()
		return errors.New("injected start failure")
	}
	g.mu.Unlock()
	return g.JobAcceptor.Start(id, r)
}

// F228: a job whose Start failed after acceptance must be started when the
// acceptance is replayed, not returned as queued forever.
func TestStartFailureHealedByRetry(t *testing.T) {
	f := setup(t)
	f.s.options.Jobs = &startGate{JobAcceptor: f.s.options.Jobs, fails: 1}
	req := api.UpdateTrackMetadataRequest{Body: api.TrackMetadataUpdate{ExpectedRevision: f.revision(t), TrackIds: []string{"t1"}, Patch: decode[api.TrackMetadataPatch](t, `{"artistText":{"kind":"set","value":"New"}}`)}}
	j, e := f.s.UpdateTrackMetadata(testCtx, f.c, req)
	if e == nil {
		t.Fatal("first accept should report the Start failure")
	}
	again, e := f.s.UpdateTrackMetadata(testCtx, f.c, req)
	if e != nil {
		t.Fatalf("replay: %v", e)
	}
	if again.JobId != j.JobId {
		t.Fatalf("replay returned a different job: %s != %s", again.JobId, j.JobId)
	}
	items := f.wait(t, again)
	if len(items) != 1 || items[0].Status != "succeeded" {
		t.Fatal(items)
	}
	if tr := f.track(t, "t1"); tr.Metadata.ArtistText != "New" {
		t.Fatal("healed job did not apply the update", tr)
	}
}

// F222: TrackCount must track TrackOrder membership exactly — re-adding a
// member or removing a non-member changes neither.
func TestAlbumMembershipCountMatchesOrder(t *testing.T) {
	f := setup(t)
	apply := func(before, after *string, id string) api.Album {
		t.Helper()
		snap, e := f.r.Snapshot(testCtx)
		if e != nil {
			t.Fatal(e)
		}
		q := repository.CommitRequest{ExpectedRevision: snap.Revision()}
		e = updateAlbumMembership(snap, &q, before, after, id, "9")
		snap.Close()
		if e != nil {
			t.Fatal(e)
		}
		if _, e := f.r.Commit(testCtx, q); e != nil {
			t.Fatal(e)
		}
		snap, e = f.r.Snapshot(testCtx)
		if e != nil {
			t.Fatal(e)
		}
		defer snap.Close()
		a, e := load[api.Album](snap, storage.Albums, "a1")
		if e != nil {
			t.Fatal(e)
		}
		return a
	}
	if a := apply(nil, ptr("a1"), "t1"); a.TrackCount != 3 || len(a.TrackOrder) != 3 {
		t.Fatal("re-adding a member changed the count", a)
	}
	if a := apply(ptr("a1"), nil, "tX"); a.TrackCount != 3 || len(a.TrackOrder) != 3 {
		t.Fatal("removing a non-member changed the count", a)
	}
	if a := apply(nil, ptr("a1"), "t9"); a.TrackCount != 4 || len(a.TrackOrder) != 4 {
		t.Fatal("adding a member did not move the count", a)
	}
	if a := apply(ptr("a1"), nil, "t9"); a.TrackCount != 3 || len(a.TrackOrder) != 3 {
		t.Fatal("removing a member did not move the count", a)
	}
}

// F230: a whitespace-only album artist is no credit; the track artist is used
// instead, mirroring the whitespace guard in refreshCredits.
func TestReloadAlbumIgnoresWhitespaceAlbumArtist(t *testing.T) {
	f := setup(t)
	snap, e := f.r.Snapshot(testCtx)
	if e != nil {
		t.Fatal(e)
	}
	defer snap.Close()
	q := repository.CommitRequest{ExpectedRevision: snap.Revision()}
	tr := api.Track{Id: "tx", Title: "X", Artists: []api.ArtistCredit{}, Metadata: api.TrackMetadata{ArtistText: "Real Artist", AlbumArtistText: "   "}}
	if e := reloadAlbum(snap, &q, &tr, "Some Album", "9"); e != nil {
		t.Fatal(e)
	}
	if tr.AlbumId == nil {
		t.Fatal("no album assigned")
	}
	credited := false
	for _, entity := range q.Entities {
		switch entity.Collection {
		case storage.Artists:
			var a api.Artist
			if e := json.Unmarshal(entity.Value, &a); e != nil {
				t.Fatal(e)
			}
			if strings.TrimSpace(a.Name) == "" {
				t.Fatal("blank artist written", a)
			}
		case storage.Albums:
			var a api.Album
			if e := json.Unmarshal(entity.Value, &a); e != nil {
				t.Fatal(e)
			}
			if len(a.Artists) == 1 && a.Artists[0].Name == "Real Artist" {
				credited = true
			}
		}
	}
	if !credited {
		t.Fatal("album not credited to the real artist")
	}
}

type errTags struct{ err error }

func (t errTags) Read(context.Context, string) (TagData, error) { return TagData{}, t.err }
func (t errTags) Write(context.Context, string, TagWrite) error { return t.err }

// F237: a cancelled or timed-out tag read fails the request instead of being
// reported as an ordinary unreadable file.
func TestGetTrackMetadataPropagatesContextErrors(t *testing.T) {
	f := setup(t)
	f.s.options.Tags = errTags{err: context.DeadlineExceeded}
	_, e := f.s.GetTrackMetadata(testCtx, f.c, api.GetTrackMetadataRequest{Body: api.TrackMetadataQuery{TrackIds: []string{"t1"}}})
	var a *apicore.APIError
	if !errors.As(e, &a) || a.Code != "deadline_exceeded" {
		t.Fatalf("got %v, want deadline_exceeded", e)
	}
}

// F225: an artwork import whose items all fail finishes as failed, like the
// metadata runner, not partiallySucceeded.
func TestArtworkImportAllFailuresFailJob(t *testing.T) {
	f := setup(t)
	f.s.options.Grants = fakeGrants{"g1": {"/nonexistent/a.png", "/nonexistent/b.png"}}
	j, e := f.s.ImportArtwork(testCtx, f.c, api.LocalFileImport{Purpose: "artwork", GrantIds: []string{"g1"}})
	if e != nil {
		t.Fatal(e)
	}
	items := f.wait(t, j)
	if len(items) != 2 {
		t.Fatal(items)
	}
	snap, e := f.r.Snapshot(testCtx)
	if e != nil {
		t.Fatal(e)
	}
	defer snap.Close()
	record, ok := snap.Job(j.JobId)
	if !ok {
		t.Fatal("job record missing")
	}
	var job api.Job
	if e := json.Unmarshal(record.Value, &job); e != nil {
		t.Fatal(e)
	}
	if job.Status != "failed" {
		t.Fatalf("all-failed import status: %s", job.Status)
	}
}

// F238: clearing the track number of an MP3 must remove the combined
// TRACKNUMBER frame, not write "0/total" into it. The fixture is a minimal
// hand-built MP3; if taglib cannot treat it as writable the test skips.
func TestTaglibClearTrackNumberRemovesFrame(t *testing.T) {
	var data []byte
	data = append(data, "ID3"...)
	data = append(data, 3, 0, 0, 0, 0, 0, 14) // v2.3 header, syncsafe size 14
	data = append(data, "TRCK"...)
	data = append(data, 0, 0, 0, 4, 0, 0) // frame size 4, no flags
	data = append(data, 0, '5', '/', '9') // latin-1 text "5/9"
	frame := make([]byte, 417)            // one silent MPEG1 Layer III frame (128 kbps, 44.1 kHz)
	frame[0], frame[1], frame[2], frame[3] = 0xFF, 0xFB, 0x90, 0x00
	for i := 0; i < 16; i++ {
		data = append(data, frame...)
	}
	p := filepath.Join(t.TempDir(), "tiny.mp3")
	if e := os.WriteFile(p, data, 0600); e != nil {
		t.Fatal(e)
	}
	tagIO := TaglibIO{}
	d, e := tagIO.Read(testCtx, p)
	if e != nil || !d.Writable || d.Metadata.TrackNumber == nil || *d.Metadata.TrackNumber != 5 {
		t.Skip("minimal mp3 fixture not usable via taglib", e, d)
	}
	patch := decode[api.TrackMetadataPatch](t, `{"trackNumber":{"kind":"clear"}}`)
	if e := tagIO.Write(testCtx, p, TagWrite{Patch: patch}); e != nil {
		t.Fatal(e)
	}
	tags, e := taglib.ReadTags(p)
	if e != nil {
		t.Fatal(e)
	}
	if got := tags["TRACKNUMBER"]; len(got) != 0 && got[0] != "" {
		t.Fatalf("TRACKNUMBER after clear: %v", got)
	}
}
