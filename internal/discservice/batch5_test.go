package discservice

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/pkg/cdrip"
)

// flakyJobs fails Start a fixed number of times before delegating to the
// real jobs service, simulating a transient start failure after the
// acceptance commit has landed.
type flakyJobs struct {
	real     *jobs.Service
	mu       sync.Mutex
	failures int
}

func (f *flakyJobs) AcceptInCommit(ctx context.Context, r jobs.AcceptRequest, x jobs.CommitExtras) (api.Job, error) {
	return f.real.AcceptInCommit(ctx, r, x)
}
func (f *flakyJobs) Start(id string, r jobs.Runner) error {
	f.mu.Lock()
	if f.failures > 0 {
		f.failures--
		f.mu.Unlock()
		return errors.New("transient start failure")
	}
	f.mu.Unlock()
	return f.real.Start(id, r)
}

// F188: a retry of a request whose first Start failed must start the
// committed job instead of replaying a queued job that never runs.
func TestStartFailureHealsOnRetry(t *testing.T) {
	f := setup(t)
	f.s.options.Jobs = &flakyJobs{real: f.jobs, failures: 1}
	q := api.SearchDiscMetadataRequest{Body: api.DiscMetadataSearch{Provider: "all"}}
	if _, e := f.s.SearchDiscMetadata(bg, f.caller, q); e == nil {
		t.Fatal("first attempt should fail at Start")
	}
	j, e := f.s.SearchDiscMetadata(bg, f.caller, q)
	if e != nil {
		t.Fatal(e)
	}
	done := wait(t, f, j.JobId)
	if done.Status != "succeeded" {
		t.Fatalf("healed job did not run: %+v", done)
	}
}

type stubBackend struct {
	drives []Drive
}

func (b *stubBackend) List(context.Context) ([]Drive, error) { return clone(b.drives), nil }
func (b *stubBackend) RipTrack(context.Context, string, cdrip.Track, api.DiscRipCreateMode, api.DiscEncoding, string) error {
	return nil
}
func (b *stubBackend) Eject(context.Context, string) error { return nil }

// F195: refresh must de-duplicate drives that share a disc identity and
// must not apply a list containing an invalid entry at all.
func TestRefreshDeduplicatesAndValidatesFirst(t *testing.T) {
	f := setup(t)
	tocA := cdrip.TOC{Tracks: []cdrip.TOCTrack{{Number: 1, StartLBA: 0, Length: 150, Audio: true}}, LeadOutLBA: 150}
	tocB := cdrip.TOC{Tracks: []cdrip.TOCTrack{{Number: 1, StartLBA: 0, Length: 300, Audio: true}}, LeadOutLBA: 300}
	stub := &stubBackend{drives: []Drive{{ID: "d1", TOC: tocA}, {ID: "d2", TOC: tocA}, {ID: "d3", TOC: tocB}}}
	f.s.options.Drives = stub
	drives, e := f.s.refresh(bg)
	if e != nil {
		t.Fatal(e)
	}
	if len(drives) != 2 {
		t.Fatalf("duplicate disc identities not merged: %+v", drives)
	}
	// An invalid entry anywhere in the list rejects the whole refresh and
	// leaves the previously recorded state untouched.
	stub.drives = []Drive{{ID: "d9", TOC: tocB}, {ID: "", TOC: tocA}}
	if _, e := f.s.refresh(bg); e == nil {
		t.Fatal("expected an error for a drive with an empty ID")
	}
	f.s.mu.Lock()
	count := len(f.s.discs)
	f.s.mu.Unlock()
	if count != 2 {
		t.Fatalf("invalid refresh mutated state: %d discs", count)
	}
}

// F186/F187: a lone probed drive adopts the operable ID "default", and
// listing never blocks behind a rip/eject — it reports the busy drive.
func TestRipperBackendProbeIDAndBusyList(t *testing.T) {
	toc := cdrip.TOC{Tracks: []cdrip.TOCTrack{{Number: 1, StartLBA: 0, Length: 150, Audio: true}}, LeadOutLBA: 150}
	backend := &RipperBackend{Probe: func(context.Context) ([]Drive, error) {
		return []Drive{{ID: "/dev/sr0", TOC: toc}}, nil
	}}
	drives, e := backend.List(bg)
	if e != nil || len(drives) != 1 || drives[0].ID != "default" {
		t.Fatalf("%+v %v", drives, e)
	}
	backend.mu.Lock()
	_, e = backend.List(bg)
	backend.mu.Unlock()
	requireCode(t, e, "resource_busy")
}

// F191/F192: multi-disc provider results must describe the disc in the
// drive, and one failing release must not destroy the whole result set.
func TestProvidersMultiDiscAndPartialFailure(t *testing.T) {
	f := setup(t)
	respond := func(status int, body string) *http.Response {
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}
	}
	t.Run("musicbrainz", func(t *testing.T) {
		p := &HTTPMetadataSource{Provider: "musicbrainz", BaseURL: "https://metadata.invalid", CoverArtURL: "https://art.invalid"}
		p.Client = &http.Client{Transport: roundTrip(func(q *http.Request) (*http.Response, error) {
			switch {
			case q.URL.Host == "art.invalid":
				return respond(503, `{}`), nil
			case strings.HasSuffix(q.URL.Path, "/discid/-"):
				return respond(200, `{"releases":[{"id":"bad","score":99},{"id":"mb1","score":98}]}`), nil
			case strings.Contains(q.URL.Path, "/release/bad"):
				return respond(500, `{}`), nil
			default:
				// Media 0 has the right track count but lengths that do
				// not fit the TOC; media 1 fits (150 frames = 2000 ms,
				// 225 frames = 3000 ms).
				return respond(200, `{"id":"mb1","title":"Album","date":"2020-04-05","artist-credit":[{"name":"Artist"}],"media":[
					{"tracks":[{"position":1,"title":"Wrong One","length":9000},{"position":2,"title":"Wrong Two","length":9000}]},
					{"tracks":[{"position":1,"title":"Right One","length":2000},{"position":2,"title":"Right Two","length":3000}]}
				]}`), nil
			}
		})}
		found, e := p.Search(bg, f.drive.disc, api.DiscMetadataSearch{Provider: "musicbrainz"})
		if e != nil {
			t.Fatal(e)
		}
		if len(found) != 1 {
			t.Fatalf("failing release destroyed the result set: %+v", found)
		}
		titles := []string{}
		for _, track := range found[0].Metadata.Tracks {
			titles = append(titles, *track.Title)
		}
		if titles[0] != "Right One" || titles[1] != "Right Two" {
			t.Fatalf("wrong medium applied: %v", titles)
		}
	})
	t.Run("vocadb", func(t *testing.T) {
		p := &HTTPMetadataSource{Provider: "vocadb", BaseURL: "https://metadata.invalid"}
		p.Client = &http.Client{Transport: roundTrip(func(q *http.Request) (*http.Response, error) {
			if q.URL.Path == "/api/albums" {
				return respond(200, `{"items":[{"id":42}]}`), nil
			}
			return respond(200, `{"id":42,"name":"Album","artistString":"Artist","releaseDate":{"year":2020},"tracks":[
				{"trackNumber":1,"discNumber":1,"song":{"name":"D1 One"}},
				{"trackNumber":1,"discNumber":2,"song":{"name":"D2 One"}},
				{"trackNumber":2,"discNumber":2,"song":{"name":"D2 Two"}}
			]}`), nil
		})}
		text := "Album"
		found, e := p.Search(bg, f.drive.disc, api.DiscMetadataSearch{Provider: "vocadb", Text: &text})
		if e != nil {
			t.Fatal(e)
		}
		if len(found) != 1 || len(found[0].Metadata.Tracks) != 2 {
			t.Fatalf("%+v %v", found, e)
		}
		if *found[0].Metadata.Tracks[0].Title != "D2 One" || *found[0].Metadata.Tracks[1].Title != "D2 Two" {
			t.Fatalf("wrong disc applied: %+v", found[0].Metadata.Tracks)
		}
	})
}

// F194: when a previous attempt of the same job already published the
// track file, the rip must keep it and import it instead of failing the
// track on the link's EEXIST.
func TestRipKeepsPreviouslyPublishedFile(t *testing.T) {
	f := setup(t)
	metadata := api.DiscMetadata{ReleaseId: "manual", Title: "Album", Tracks: []api.DiscTrack{
		{TrackNumber: 1, Metadata: api.TrackMetadata{ArtistText: "Artist", AlbumArtistText: "Artist"}},
		{TrackNumber: 2, Metadata: api.TrackMetadata{ArtistText: "Artist", AlbumArtistText: "Artist"}},
	}}
	selected := Candidate{Metadata: clone(metadata), Titles: []string{"One", "Two"}}
	// Mirror the production accept path in operations.go: the owner must
	// carry the host device ID from the stored LocalIdentity. A bare local
	// principal leaves OwnerDeviceId to fall back to "local" in the accepted
	// job, which the Job schema rejects as invalid_request.
	owner := f.caller.Principal
	owner.DeviceID = "dev_host"
	job, e := f.jobs.Accept(bg, jobs.AcceptRequest{OperationID: "ripDisc", Owner: owner, ResultKind: "discRipResult"})
	if e != nil {
		t.Fatal(e)
	}
	final := filepath.Join(f.dir, fmt.Sprintf("%02d - %s - %s.%s", 1, safeName("One"), job.JobId, "flac"))
	if e := os.WriteFile(final, []byte("previous"), 0600); e != nil {
		t.Fatal(e)
	}
	rip := &api.DiscRipCreate{DiscId: DiscID(f.drive.disc.TOC), Metadata: metadata, Tracks: metadata.Tracks, Mode: "secure", Encoding: api.DiscEncoding{Format: "flac"}, OutputGrantId: "grant_output"}
	r := &runner{s: f.s, caller: f.caller, id: job.JobId, discID: DiscID(f.drive.disc.TOC), drive: f.drive.disc, rip: rip, selected: selected, directory: f.dir}
	if e := f.jobs.Start(job.JobId, r); e != nil {
		t.Fatal(e)
	}
	done := wait(t, f, job.JobId)
	if done.Status != "succeeded" {
		t.Fatalf("rip with a pre-published track did not succeed: %+v", done)
	}
	got, e := os.ReadFile(final)
	if e != nil || string(got) != "previous" {
		t.Fatalf("published file was replaced: %q %v", got, e)
	}
	is := items(t, f, done)
	if len(is) != 2 {
		t.Fatal(is)
	}
	for _, item := range is {
		if item.Status != "succeeded" {
			t.Fatalf("item not succeeded: %+v", item)
		}
	}
}
