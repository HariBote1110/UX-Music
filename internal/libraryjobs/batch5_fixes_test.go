package libraryjobs

import (
	"errors"
	"sync"
	"testing"

	api "ux-music-sidecar/api/generated/go"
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

// F221: a job whose Start failed after acceptance must be started when the
// acceptance is replayed, not returned as queued forever.
func TestStartFailureHealedByRetry(t *testing.T) {
	f := setup(t, 2)
	f.s.options.Jobs = &startGate{JobAcceptor: f.s.options.Jobs, fails: 1}
	req := api.ScanLibraryRequest{Body: api.ScanRequest{}}
	j, e := f.s.ScanLibrary(ctx, f.c, req)
	if e == nil {
		t.Fatal("first accept should report the Start failure")
	}
	again, e := f.s.ScanLibrary(ctx, f.c, req)
	if e != nil {
		t.Fatalf("replay: %v", e)
	}
	if again.JobId != j.JobId {
		t.Fatalf("replay returned a different job: %s != %s", again.JobId, j.JobId)
	}
	v := wait(t, f, again)
	if v.Status != "succeeded" {
		t.Fatalf("healed job status: %s", v.Status)
	}
	if len(entities(t, f, storage.Tracks)) != 2 {
		t.Fatal("healed job did not run the scan")
	}
}

// F219: deleting one track must not be aborted by a duplicate locator held by
// two other, unrelated tracks.
func TestDeleteIgnoresUnrelatedDuplicateLocators(t *testing.T) {
	f := setup(t, 0)
	mkTrack := func(id string) api.Track {
		var source api.TrackSource
		if e := source.FromFileTrackSource(api.FileTrackSource{Kind: "file"}); e != nil {
			t.Fatal(e)
		}
		return api.Track{Id: id, Title: "Song " + id, Artists: []api.ArtistCredit{}, Revision: "1", Source: source, Statistics: api.TrackStatistics{PlayCount: "0"}, Availability: api.TrackAvailability{LocalAudio: true, Playable: true, RemoteDeviceIds: []string{}, State: "local", Revision: "1"}}
	}
	seed := repository.CommitRequest{ExpectedRevision: revision(t, f)}
	for _, id := range []string{"dup1", "dup2"} {
		seed.Entities = append(seed.Entities,
			repository.EntityChange{Collection: storage.Tracks, ID: id, Value: raw(mkTrack(id))},
			repository.EntityChange{Collection: storage.FileLocators, ID: id, Value: raw(api.FileLocator{Path: "/music/same.flac"})})
	}
	seed.Entities = append(seed.Entities,
		repository.EntityChange{Collection: storage.Tracks, ID: "victim", Value: raw(mkTrack("victim"))},
		repository.EntityChange{Collection: storage.FileLocators, ID: "victim", Value: raw(api.FileLocator{Path: "/music/victim.flac"})})
	if _, e := f.r.Commit(ctx, seed); e != nil {
		t.Fatal(e)
	}
	f.c.RequestID = "delete-victim"
	j, e := f.s.DeleteTracks(ctx, f.c, api.DeleteTracksRequest{Body: api.TrackDeletion{Mode: "removeMembership", ExpectedRevision: revision(t, f), TrackIds: []string{"victim"}}})
	if e != nil {
		t.Fatal(e)
	}
	v := wait(t, f, j)
	if v.Status != "succeeded" {
		t.Fatalf("delete status: %s (%v)", v.Status, v.Error)
	}
	snap, e := f.r.Snapshot(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer snap.Close()
	if _, ok := snap.Get(storage.Tracks, "victim"); ok {
		t.Fatal("victim track remains")
	}
	for _, id := range []string{"dup1", "dup2"} {
		if _, ok := snap.Get(storage.Tracks, id); !ok {
			t.Fatal("unrelated track removed", id)
		}
	}
}
