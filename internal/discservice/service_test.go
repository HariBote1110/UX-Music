package discservice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/libraryjobs"
	"ux-music-sidecar/internal/librarymetadata"
	"ux-music-sidecar/internal/platformservice"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/pkg/cdrip"
)

var _ LibraryImporter = (*libraryjobs.Service)(nil)
var _ ArtworkImporter = (*librarymetadata.Service)(nil)
var _ GrantResolver = (*platformservice.Service)(nil)
var _ JobService = (*jobs.Service)(nil)
var bg = context.Background()

type fakeDrive struct {
	mu      sync.Mutex
	disc    Drive
	fail    int
	gone    bool
	modes   []api.DiscRipCreateMode
	reached chan struct{}
	release chan struct{}
	stop    int
}

func (d *fakeDrive) List(context.Context) ([]Drive, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.gone {
		return []Drive{}, nil
	}
	return []Drive{clone(d.disc)}, nil
}
func (d *fakeDrive) Eject(context.Context, string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.gone = true
	return nil
}
func (d *fakeDrive) RipTrack(ctx context.Context, drive string, track cdrip.Track, mode api.DiscRipCreateMode, enc api.DiscEncoding, path string) error {
	d.mu.Lock()
	d.modes = append(d.modes, mode)
	fail := d.fail == track.Number
	stop := d.stop == track.Number
	d.mu.Unlock()
	if err := os.WriteFile(path, []byte("audio"), 0600); err != nil {
		return err
	}
	if stop {
		close(d.reached)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-d.release:
		}
	}
	d.mu.Lock()
	gone := d.gone
	d.mu.Unlock()
	if gone {
		return cdrip.ErrNoDisc
	}
	if fail {
		return errors.New("read failure")
	}
	return nil
}

type source struct {
	name       string
	candidates []Candidate
	err        error
}

func (p source) Name() string { return p.name }
func (p source) Search(context.Context, Drive, api.DiscMetadataSearch) ([]Candidate, error) {
	return clone(p.candidates), p.err
}

type fileGrants struct{ dir string }

func (g fileGrants) ResolveGrant(context.Context, application.Caller, api.GrantId) ([]string, api.FileGrantKind, error) {
	return []string{g.dir}, "directory", nil
}
func (g fileGrants) IssueFileGrant(_ context.Context, _ application.Caller, p []string) (api.GrantId, error) {
	if len(p) != 1 {
		return "", errors.New("paths")
	}
	return p[0], nil
}

type importer struct {
	jobs    *jobs.Service
	mu      sync.Mutex
	paths   []string
	reached chan struct{}
	release chan struct{}
}

func (i *importer) ImportLocalFiles(ctx context.Context, c application.Caller, q api.ImportLocalFilesRequest) (api.Job, error) {
	if q.Body.Purpose != "track" {
		return api.Job{}, apicore.InvalidRequest()
	}
	i.mu.Lock()
	i.paths = append(i.paths, q.Body.GrantIds...)
	n := len(i.paths)
	reached, release := i.reached, i.release
	i.mu.Unlock()
	j, e := i.jobs.Accept(ctx, jobs.AcceptRequest{OperationID: "importLocalFiles", Owner: apicore.Principal{Kind: apicore.Local, DeviceID: "dev_host"}})
	if e != nil {
		return j, e
	}
	e = i.jobs.Start(j.JobId, runFunc(func(ctx context.Context, h jobs.JobHandle) error {
		if reached != nil {
			close(reached)
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		var r api.JobItemResult
		_ = r.FromLibraryItemResult(api.LibraryItemResult{Kind: "libraryItemResult", TrackId: fmt.Sprintf("trk_%d", n), Action: "added"})
		return h.AppendItems(ctx, []api.JobItem{{ItemId: "imported", Status: "succeeded", Result: &r}})
	}))
	return j, e
}

type artwork struct{}

func (artwork) ImportArtwork(context.Context, application.Caller, api.LocalFileImport) (api.Job, error) {
	return api.Job{}, apicore.DependencyUnavailable()
}

type runFunc func(context.Context, jobs.JobHandle) error

func (r runFunc) Run(c context.Context, h jobs.JobHandle) error { return r(c, h) }

type fixture struct {
	s        *Service
	repo     repository.Repository
	jobs     *jobs.Service
	drive    *fakeDrive
	importer *importer
	dir      string
	caller   application.Caller
}

func setup(t *testing.T) *fixture {
	t.Helper()
	base, e := repository.Open(t.TempDir(), repository.Options{})
	if e != nil {
		t.Fatal(e)
	}
	r := &observedRepository{Repository: base}
	t.Cleanup(func() { _ = r.Close() })
	_, e = r.Commit(bg, repository.CommitRequest{ExpectedRevision: "0", Entities: []repository.EntityChange{{Collection: storage.LocalIdentity, ID: storage.SingletonID, Value: []byte(`{"deviceId":"dev_host"}`)}}})
	if e != nil {
		t.Fatal(e)
	}
	j, e := jobs.New(r, nil)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { j.Close() })
	toc := cdrip.TOC{Tracks: []cdrip.TOCTrack{{Number: 1, StartLBA: 0, Length: 150, Audio: true}, {Number: 2, StartLBA: 150, Length: 225, Audio: true}}, LeadOutLBA: 375}
	d := &fakeDrive{disc: Drive{ID: "drive0", TOC: toc, CDText: &cdrip.ReleaseInfo{ID: "cdtext", Title: "Disc", Tracks: []cdrip.Track{{Number: 1, Title: "One", Sectors: 150}, {Number: 2, Title: "Two", Sectors: 225}}}}, reached: make(chan struct{}), release: make(chan struct{})}
	dir := t.TempDir()
	im := &importer{jobs: j}
	now := time.Now().UTC().Truncate(time.Second)
	s, e := New(Options{Repository: r, Clock: func() time.Time { return now }, Jobs: j, Drives: d, Grants: fileGrants{dir}, Issuer: fileGrants{dir}, Importer: im, Artwork: artwork{}})
	if e != nil {
		t.Fatal(e)
	}
	return &fixture{s: s, repo: r, jobs: j, drive: d, importer: im, dir: dir, caller: application.Caller{Principal: apicore.Principal{Kind: apicore.Local}, RequestID: "req_one"}}
}

var schemaOnce sync.Once
var testSpec *openapi3.T
var testSpecError error

func schema(t *testing.T, name string, v any) {
	t.Helper()
	schemaOnce.Do(func() { testSpec, testSpecError = openapi3.NewLoader().LoadFromData(registry.Spec) })
	if testSpecError != nil {
		t.Fatal(testSpecError)
	}
	spec := testSpec
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	var x any
	_ = json.Unmarshal(b, &x)
	if e = spec.Components.Schemas[name].Value.VisitJSON(x); e != nil {
		t.Fatalf("%s: %v\n%s", name, e, b)
	}
}
func wait(t *testing.T, f *fixture, id string) api.Job {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		j, e := f.jobs.Get(bg, f.caller.Principal, id)
		if e != nil {
			t.Fatal(e)
		}
		if j.Status != "queued" && j.Status != "running" && j.Status != "cancelling" {
			schema(t, "Job", j)
			return j
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("job timeout")
	return api.Job{}
}
func request(t *testing.T, f *fixture, mode api.DiscRipCreateMode) api.RipDiscRequest {
	t.Helper()
	p, e := f.s.ListDiscs(bg, f.caller, api.ListDiscsRequest{})
	if e != nil {
		t.Fatal(e)
	}
	schema(t, "DiscPage", p)
	tr := p.Items[0].Tracks
	return api.RipDiscRequest{Body: api.DiscRipCreate{DiscId: p.Items[0].DiscId, Metadata: api.DiscMetadata{ReleaseId: "manual", Title: "Album", Tracks: tr}, Tracks: tr, Mode: mode, Encoding: api.DiscEncoding{Format: "flac"}, OutputGrantId: "grant_output"}}
}
func items(t *testing.T, f *fixture, j api.Job) []api.JobItem {
	t.Helper()
	p, e := f.jobs.ListJobItems(bg, f.caller.Principal, j.JobId, api.JobItemQuery{})
	if e != nil {
		t.Fatal(e)
	}
	schema(t, "JobItemPage", p)
	for _, i := range p.Items {
		schema(t, "JobItem", i)
	}
	return p.Items
}
func TestMetadataSearch(t *testing.T) {
	f := setup(t)
	q := request(t, f, "secure")
	b, _ := json.Marshal(f.drive.disc.TOC)
	sum := sha256.Sum256(b)
	want := "disc_" + hex.EncodeToString(sum[:])
	if q.Body.DiscId != want {
		t.Fatalf("disc ID %s != %s", q.Body.DiscId, want)
	}
	m := q.Body.Metadata
	m.ReleaseId = "low"
	low := Candidate{Metadata: m, Score: 1}
	m.ReleaseId = "high"
	high := Candidate{Metadata: m, Score: 9}
	f.s.options.Metadata = []MetadataSource{source{name: "musicbrainz", candidates: []Candidate{low, high}}, source{name: "vocadb", err: errors.New("offline")}}
	j, e := f.s.SearchDiscMetadata(bg, f.caller, api.SearchDiscMetadataRequest{Body: api.DiscMetadataSearch{Provider: "all"}})
	if e != nil {
		t.Fatal(e)
	}
	schema(t, "Job", j)
	j = wait(t, f, j.JobId)
	if j.Status != "succeeded" {
		t.Fatalf("%+v", j)
	}
	r, e := j.Result.AsDiscMetadataSearchResult()
	if e != nil {
		t.Fatal(e)
	}
	schema(t, "DiscMetadataSearchResult", r)
	if len(r.Errors) != 1 || len(r.Providers) != 3 {
		t.Fatalf("%+v", r)
	}
	candidates, e := f.s.MetadataCandidates(bg, f.caller, j.JobId)
	if e != nil {
		t.Fatal(e)
	}
	for _, m := range candidates {
		schema(t, "DiscMetadata", m)
	}
	if len(candidates) != 3 || candidates[0].ReleaseId != "cdtext" || candidates[1].ReleaseId != "high" || candidates[2].ReleaseId != "low" {
		t.Fatalf("%+v", candidates)
	}
}
func TestSelectMetadata(t *testing.T) {
	f := setup(t)
	q := request(t, f, "secure")
	bad := q.Body.Metadata
	bad.ReleaseId = "bad"
	bad.Tracks = bad.Tracks[:1]
	f.s.options.Metadata = []MetadataSource{source{name: "bad", candidates: []Candidate{{Metadata: bad}}}}
	j, e := f.s.SearchDiscMetadata(bg, f.caller, api.SearchDiscMetadataRequest{Body: api.DiscMetadataSearch{Provider: "all"}})
	if e != nil {
		t.Fatal(e)
	}
	wait(t, f, j.JobId)
	c := f.caller
	c.RequestID = "req_bad"
	_, e = f.s.SelectDiscMetadata(bg, c, api.SelectDiscMetadataRequest{Body: api.DiscMetadataSelect{SearchJobId: j.JobId, ReleaseId: "bad"}})
	if e == nil {
		t.Fatal("track count accepted")
	}
	c.RequestID = "req_select"
	sel := api.SelectDiscMetadataRequest{Body: api.DiscMetadataSelect{SearchJobId: j.JobId, ReleaseId: "cdtext"}}
	m, e := f.s.SelectDiscMetadata(bg, c, sel)
	if e != nil {
		t.Fatal(e)
	}
	schema(t, "DiscMetadata", m)
	rev := f.s.discs[q.Body.DiscId].revision
	if rev != 1 {
		t.Fatal(rev)
	}
	_, e = f.s.SelectDiscMetadata(bg, c, sel)
	if e != nil || f.s.discs[q.Body.DiscId].revision != rev {
		t.Fatalf("replay: %v", e)
	}
	c.RequestID = "req_select2"
	_, e = f.s.SelectDiscMetadata(bg, c, sel)
	if e != nil || f.s.discs[q.Body.DiscId].revision != 2 {
		t.Fatalf("revision: %v", e)
	}
}
func TestRipModes(t *testing.T) {
	for _, mode := range []api.DiscRipCreateMode{"secure", "burst"} {
		t.Run(string(mode), func(t *testing.T) {
			f := setup(t)
			f.drive.fail = 2
			q := request(t, f, mode)
			j, e := f.s.RipDisc(bg, f.caller, q)
			if e != nil {
				t.Fatal(e)
			}
			schema(t, "Job", j)
			done := wait(t, f, j.JobId)
			if done.Status != "partiallySucceeded" {
				t.Fatalf("%+v", done)
			}
			r, e := done.Result.AsDiscRipResult()
			if e != nil {
				t.Fatal(e)
			}
			schema(t, "DiscRipResult", r)
			if r.FailedItemsRef.Resource != "/jobs/"+j.JobId+"/items" {
				t.Fatal(r)
			}
			is := items(t, f, done)
			if len(is) != 2 {
				t.Fatal(is)
			}
			for n, i := range is {
				v, e := i.Result.AsDiscTrackItemResult()
				if e != nil {
					t.Fatal(e)
				}
				schema(t, "DiscTrackItemResult", v)
				if v.TrackNumber != n+1 {
					t.Fatal(v)
				}
				if n == 0 && (v.TrackId == nil || *v.TrackId != "trk_1") {
					t.Fatal(v)
				}
				if n == 1 && (i.Status != "failed" || i.Error == nil) {
					t.Fatal(i)
				}
			}
			f.drive.mu.Lock()
			defer f.drive.mu.Unlock()
			for _, m := range f.drive.modes {
				if m != mode {
					t.Fatal(m)
				}
			}
		})
	}
}
func TestRipInterruption(t *testing.T) {
	for _, kind := range []string{"cancel", "eject"} {
		t.Run(kind, func(t *testing.T) {
			f := setup(t)
			f.drive.stop = 2
			q := request(t, f, "secure")
			j, e := f.s.RipDisc(bg, f.caller, q)
			if e != nil {
				t.Fatal(e)
			}
			select {
			case <-f.drive.reached:
			case <-time.After(10 * time.Second):
				t.Fatal("track timeout")
			}
			c := f.caller
			c.RequestID = "req_eject"
			_, e = f.s.EjectDisc(bg, c, api.EjectDiscRequest{Path: api.EjectDiscPath{Id: q.Body.DiscId}, Body: api.DiscIdRequest{Id: q.Body.DiscId}})
			var a *apicore.APIError
			if !errors.As(e, &a) || a.Code != "resource_busy" {
				t.Fatalf("busy: %v", e)
			}
			if kind == "cancel" {
				_, e = f.jobs.Cancel(bg, f.caller.Principal, j.JobId)
				if e != nil {
					t.Fatal(e)
				}
			} else {
				_ = f.drive.Eject(bg, "drive0")
				close(f.drive.release)
			}
			_ = wait(t, f, j.JobId)
			f.jobs.Close()
			done, e := f.jobs.Get(bg, f.caller.Principal, j.JobId)
			if e != nil {
				t.Fatal(e)
			}
			is := items(t, f, done)
			if len(is) < 1 {
				t.Fatal(is)
			}
			v, _ := is[0].Result.AsDiscTrackItemResult()
			if v.TrackId == nil {
				t.Fatal(v)
			}
			entries, e := os.ReadDir(f.dir)
			if e != nil {
				t.Fatal(e)
			}
			if len(entries) != 1 || filepath.Ext(entries[0].Name()) != ".flac" {
				t.Fatalf("partial remains: %v", entries)
			}
		})
	}
}
func TestArtworkWarning(t *testing.T) {
	f := setup(t)
	q := request(t, f, "secure")
	m := q.Body.Metadata
	m.ReleaseId = "art"
	f.s.options.Metadata = []MetadataSource{source{name: "art", candidates: []Candidate{{Metadata: m, ArtworkURL: "data:image/png;base64,aW1hZ2U="}}}}
	c := f.caller
	c.RequestID = "req_search_art"
	search, e := f.s.SearchDiscMetadata(bg, c, api.SearchDiscMetadataRequest{Body: api.DiscMetadataSearch{Provider: "all"}})
	if e != nil {
		t.Fatal(e)
	}
	wait(t, f, search.JobId)
	c.RequestID = "req_select_art"
	selected, e := f.s.SelectDiscMetadata(bg, c, api.SelectDiscMetadataRequest{Body: api.DiscMetadataSelect{SearchJobId: search.JobId, ReleaseId: "art"}})
	if e != nil {
		t.Fatal(e)
	}
	q.Body.Metadata = selected
	j, e := f.s.RipDisc(bg, f.caller, q)
	if e != nil {
		t.Fatal(e)
	}
	j = wait(t, f, j.JobId)
	if j.Status != "succeeded" {
		t.Fatal(j)
	}
	r, e := j.Result.AsDiscRipResult()
	if e != nil {
		t.Fatal(e)
	}
	schema(t, "DiscRipResult", r)
	if r.ArtworkWarning == nil || !strings.Contains(*r.ArtworkWarning, "dependency_unavailable") {
		t.Fatal(r)
	}
}

func TestDiscReleasesInline(t *testing.T) {
	f := setup(t)
	f.drive.disc.CDText.Year = 2020
	f.drive.disc.CDText.Artist = "CD Artist"
	base := request(t, f, "secure").Body.Metadata
	candidates := []Candidate{}
	for i := 0; i < 30; i++ {
		m := clone(base)
		m.ReleaseId = fmt.Sprintf("release_%03d", i)
		m.Title = fmt.Sprintf("Album %d", i)
		for n := range m.Tracks {
			m.Tracks[n].Metadata.AlbumArtistText = "Release Artist"
		}
		candidates = append(candidates, Candidate{Metadata: m, Score: float64(i)})
	}
	f.s.options.Metadata = []MetadataSource{source{name: "musicbrainz", candidates: candidates}, source{name: "vocadb", candidates: []Candidate{candidates[len(candidates)-1]}}}
	j, e := f.s.SearchDiscMetadata(bg, f.caller, api.SearchDiscMetadataRequest{Body: api.DiscMetadataSearch{Provider: "all"}})
	if e != nil {
		t.Fatal(e)
	}
	schema(t, "Job", j)
	j = wait(t, f, j.JobId)
	r, e := j.Result.AsDiscMetadataSearchResult()
	if e != nil {
		t.Fatal(e)
	}
	schema(t, "DiscMetadataSearchResult", r)
	expected := []string{"cdtext"}
	for i := len(candidates) - 1; i >= 0; i-- {
		expected = append(expected, candidates[i].Metadata.ReleaseId)
	}
	expected = expected[:25]
	if len(r.Releases) != len(expected) {
		t.Fatalf("releases count=%d want=%d", len(r.Releases), len(expected))
	}
	for i, release := range r.Releases {
		schema(t, "DiscRelease", release)
		if release.ReleaseId != expected[i] {
			t.Fatalf("order at %d", i)
		}
		provider := "musicbrainz"
		if i == 0 {
			provider = "cdtext"
		}
		if release.Provider != provider || release.TrackCount != len(base.Tracks) {
			t.Fatalf("summary %+v", release)
		}
		if i == 0 && (release.Year == nil || *release.Year != f.drive.disc.CDText.Year || release.Artist != f.drive.disc.CDText.Artist) {
			t.Fatal("CD-Text summary")
		}
		if i > 0 && (release.Year != nil || release.Artist != "Release Artist") {
			t.Fatal("artist")
		}
	}
	// Duplicates remain suppressed even when the full unique list fits inline.
	f.s.options.Metadata = []MetadataSource{source{name: "musicbrainz", candidates: candidates[:1]}, source{name: "vocadb", candidates: candidates[:1]}}
	c := f.caller
	c.RequestID = "small-search"
	j, e = f.s.SearchDiscMetadata(bg, c, api.SearchDiscMetadataRequest{Body: api.DiscMetadataSearch{Provider: "all"}})
	if e != nil {
		t.Fatal(e)
	}
	schema(t, "Job", j)
	j = wait(t, f, j.JobId)
	r, e = j.Result.AsDiscMetadataSearchResult()
	if e != nil {
		t.Fatal(e)
	}
	schema(t, "DiscMetadataSearchResult", r)
	if len(r.Releases) != 2 || r.Releases[1].Provider != "musicbrainz" {
		t.Fatal("duplicate release")
	}
}

func TestDiscMetadataRevisionAndTitles(t *testing.T) {
	f := setup(t)
	base := request(t, f, "secure").Body.Metadata
	titles := []string{}
	for _, track := range base.Tracks {
		titles = append(titles, fmt.Sprintf("Candidate title %d", track.TrackNumber))
	}
	base.ReleaseId = "titles"
	f.s.options.Metadata = []MetadataSource{source{name: "musicbrainz", candidates: []Candidate{{Metadata: base, Titles: titles}}}}
	j, e := f.s.SearchDiscMetadata(bg, f.caller, api.SearchDiscMetadataRequest{Body: api.DiscMetadataSearch{Provider: "all"}})
	if e != nil {
		t.Fatal(e)
	}
	schema(t, "Job", j)
	wait(t, f, j.JobId)
	selection := api.SelectDiscMetadataRequest{Body: api.DiscMetadataSelect{SearchJobId: j.JobId, ReleaseId: base.ReleaseId}}
	for revision := 1; revision <= 2; revision++ {
		c := f.caller
		c.RequestID = fmt.Sprintf("select-titles-%d", revision)
		selected, e := f.s.SelectDiscMetadata(bg, c, selection)
		if e != nil {
			t.Fatal(e)
		}
		schema(t, "DiscMetadata", selected)
		if selected.Revision == nil || *selected.Revision != fmt.Sprint(revision) {
			t.Fatalf("selection revision=%v want=%d", selected.Revision, revision)
		}
		for i, track := range selected.Tracks {
			if track.Title == nil || *track.Title != titles[i] {
				t.Fatal("candidate title missing")
			}
		}
		replay, e := f.s.SelectDiscMetadata(bg, c, selection)
		if e != nil {
			t.Fatal(e)
		}
		schema(t, "DiscMetadata", replay)
		if string(raw(replay)) != string(raw(selected)) {
			t.Fatal("replay changed")
		}
		read, e := f.s.MetadataCandidates(bg, f.caller, j.JobId)
		if e != nil {
			t.Fatal(e)
		}
		for _, m := range read {
			schema(t, "DiscMetadata", m)
			if m.ReleaseId == base.ReleaseId && string(raw(m)) != string(raw(selected)) {
				t.Fatal("read differs from selection")
			}
		}
	}
}
