package discservice

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/pkg/cdrip"
)

type observedRepository struct {
	repository.Repository
	mu        sync.Mutex
	commits   []repository.CommitRequest
	conflicts int
}

func (r *observedRepository) Commit(ctx context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	r.mu.Lock()
	if r.conflicts > 0 && len(q.Receipts) > 0 {
		r.conflicts--
		r.mu.Unlock()
		return repository.CommitResult{}, repository.ErrRevisionConflict
	}
	r.mu.Unlock()
	v, e := r.Repository.Commit(ctx, q)
	if e == nil {
		r.mu.Lock()
		r.commits = append(r.commits, clone(q))
		r.mu.Unlock()
	}
	return v, e
}
func TestAcceptanceReplayAndTransactions(t *testing.T) {
	f := setup(t)
	observed := f.repo.(*observedRepository)
	observed.conflicts = 1
	q := request(t, f, "burst")
	var wg sync.WaitGroup
	results := make(chan api.Job, 6)
	errs := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); j, e := f.s.RipDisc(bg, f.caller, q); results <- j; errs <- e }()
	}
	wg.Wait()
	close(results)
	close(errs)
	for e := range errs {
		if e != nil {
			t.Fatal(e)
		}
	}
	id := ""
	for j := range results {
		if id != "" && id != j.JobId {
			t.Fatal("duplicate acceptance")
		}
		id = j.JobId
	}
	done := wait(t, f, id)
	r, e := done.Result.AsDiscRipResult()
	if e != nil {
		t.Fatal(e)
	}
	page, e := f.jobs.ListJobItems(bg, f.caller.Principal, id, api.JobItemQuery{Cursor: &r.FailedItemsRef.Cursor, SnapshotRevision: &r.FailedItemsRef.SnapshotRevision})
	if e != nil {
		t.Fatalf("result reference: %v", e)
	}
	schema(t, "JobItemPage", page)
	q.Body.Mode = "secure"
	_, e = f.s.RipDisc(bg, f.caller, q)
	requireCode(t, e, "precondition_failed")
	observed.mu.Lock()
	defer observed.mu.Unlock()
	for _, commit := range observed.commits {
		if len(commit.Receipts) == 0 || !strings.HasPrefix(commit.Receipts[0].Key, "disc:item:") {
			continue
		}
		if len(commit.Jobs) != 1 || len(commit.ChangeLog) == 0 {
			t.Fatalf("incomplete transaction: %+v", commit)
		}
		for _, v := range commit.Entities {
			schema(t, storage.Schemas[v.Collection], json.RawMessage(v.Value))
			logged := false
			for _, log := range commit.ChangeLog {
				logged = logged || v.Collection == log.Collection && v.ID == log.ID
			}
			if !logged {
				t.Fatalf("missing change log: %s", v.Collection)
			}
		}
	}
}
func requireCode(t *testing.T, e error, want string) {
	t.Helper()
	var a *apicore.APIError
	if !errors.As(e, &a) || a.Code != want {
		t.Fatalf("want %s: %v", want, e)
	}
	schema(t, "ApiError", a.ErrorDTO())
}

type invalidGrant struct {
	err   error
	kind  api.FileGrantKind
	paths []string
}

func (g invalidGrant) ResolveGrant(context.Context, application.Caller, api.GrantId) ([]string, api.FileGrantKind, error) {
	return g.paths, g.kind, g.err
}
func TestResourceRules(t *testing.T) {
	f := setup(t)
	q := request(t, f, "secure")
	c := f.caller
	c.Principal.Kind = apicore.Device
	_, e := f.s.ListDiscs(bg, c, api.ListDiscsRequest{})
	requireCode(t, e, "permission_denied")
	_, e = f.s.RipDisc(bg, c, q)
	requireCode(t, e, "permission_denied")
	c = f.caller
	c.RequestID = ""
	_, e = f.s.RipDisc(bg, c, q)
	requireCode(t, e, "invalid_request")
	for _, code := range []string{"not_found", "precondition_failed"} {
		f.s.options.Grants = invalidGrant{err: apicore.ErrorConstructors[code]()}
		_, e = f.s.RipDisc(bg, f.caller, q)
		requireCode(t, e, code)
	}
	f.s.options.Grants = invalidGrant{kind: "file", paths: []string{f.dir}}
	_, e = f.s.RipDisc(bg, f.caller, q)
	requireCode(t, e, "invalid_request")
	f.s.options.Grants = fileGrants{f.dir}
	q.Body.Tracks = append(q.Body.Tracks, q.Body.Tracks[0])
	_, e = f.s.RipDisc(bg, f.caller, q)
	requireCode(t, e, "invalid_request")
}
func TestEjectClearsCandidates(t *testing.T) {
	f := setup(t)
	q := request(t, f, "secure")
	j, e := f.s.SearchDiscMetadata(bg, f.caller, api.SearchDiscMetadataRequest{Body: api.DiscMetadataSearch{Provider: "all"}})
	if e != nil {
		t.Fatal(e)
	}
	wait(t, f, j.JobId)
	c := f.caller
	c.RequestID = "req_eject"
	eq := api.EjectDiscRequest{Path: api.EjectDiscPath{Id: q.Body.DiscId}, Body: api.DiscIdRequest{Id: q.Body.DiscId}}
	v, e := f.s.EjectDisc(bg, c, eq)
	if e != nil {
		t.Fatal(e)
	}
	schema(t, "MutationReceipt", v)
	again, e := f.s.EjectDisc(bg, c, eq)
	if e != nil || again != v {
		t.Fatalf("eject replay: %v", e)
	}
	_, e = f.s.MetadataCandidates(bg, c, j.JobId)
	requireCode(t, e, "not_found")
	p, e := f.s.ListDiscs(bg, c, api.ListDiscsRequest{})
	if e != nil || len(p.Items) != 0 {
		t.Fatalf("empty drive: %+v %v", p, e)
	}
	schema(t, "DiscPage", p)
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(q *http.Request) (*http.Response, error) { return f(q) }
func TestHTTPProviders(t *testing.T) {
	for _, name := range []string{"musicbrainz", "vocadb"} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			requests := 0
			p := &HTTPMetadataSource{Provider: name, BaseURL: "https://metadata.invalid", CoverArtURL: "https://art.invalid"}
			p.Client = &http.Client{Transport: roundTrip(func(q *http.Request) (*http.Response, error) {
				requests++
				status := 200
				body := ""
				if name == "vocadb" {
					if q.URL.Path == "/api/albums" {
						body = `{"items":[{"id":42}]}`
					} else {
						body = `{"id":42,"name":"Album","artistString":"Artist","releaseDate":{"year":2020},"tracks":[{"trackNumber":1,"discNumber":1,"song":{"name":"One"}},{"trackNumber":2,"discNumber":1,"song":{"name":"Two"}}]}`
					}
				} else {
					switch {
					case q.URL.Host == "art.invalid":
						status = 503
						body = `{}`
					case strings.HasSuffix(q.URL.Path, "/discid/-"):
						if q.URL.Query().Get("toc") != tocText(f.drive.disc.TOC) {
							t.Error("TOC query")
						}
						body = `{"releases":[{"id":"mb1","score":98}]}`
					default:
						body = `{"id":"mb1","title":"Album","date":"2020-04-05","artist-credit":[{"name":"Artist"}],"media":[{"tracks":[{"position":1,"title":"One"},{"position":2,"title":"Two"}]}]}`
					}
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
			})}
			text := "Album"
			q := api.DiscMetadataSearch{Provider: name}
			if name == "vocadb" {
				q.Text = &text
			}
			found, e := p.Search(bg, f.drive.disc, q)
			if e != nil || len(found) != 1 {
				t.Fatalf("%+v %v", found, e)
			}
			schema(t, "DiscMetadata", found[0].Metadata)
			if found[0].Artist != "Artist" || found[0].Year == nil || *found[0].Year != 2020 {
				t.Fatal("provider release fields missing")
			}
			if !validMetadata(f.drive.disc, found[0].Metadata) || requests < 2 {
				t.Fatal(found)
			}
			if name == "musicbrainz" && found[0].ArtworkWarning == "" {
				t.Fatal("lost artwork failure")
			}
			cancelled, cancel := context.WithCancel(bg)
			cancel()
			_, e = p.Search(cancelled, f.drive.disc, q)
			if e == nil {
				t.Fatal("cancel ignored")
			}
		})
	}
}
func TestRipperBackend(t *testing.T) {
	t.Setenv("UX_MUSIC_CDRIP_NATIVE", "0")
	var modeArgs []string
	ripper := cdrip.NewRipper("", "", t.TempDir())
	ripper.RunCommand = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		switch name {
		case "cdparanoia":
			if len(args) == 1 && args[0] == "-Q" {
				return []byte(" 1. 150\n 2. 225\n"), nil
			}
			modeArgs = append([]string{}, args...)
			return nil, osWrite(args[len(args)-1])
		case "ffmpeg":
			return nil, osWrite(args[len(args)-1])
		case "drutil":
			return nil, nil
		}
		return nil, errors.New("unexpected command")
	}
	backend := &RipperBackend{Ripper: ripper}
	d, e := backend.List(bg)
	if e != nil || len(d) != 1 {
		t.Fatalf("%+v %v", d, e)
	}
	for _, mode := range []api.DiscRipCreateMode{"secure", "burst"} {
		dest := t.TempDir() + "/track.flac"
		if e = backend.RipTrack(bg, "default", cdrip.Track{Number: 1, Title: "One", Sectors: 150}, mode, api.DiscEncoding{Format: "flac"}, dest); e != nil {
			t.Fatal(e)
		}
		burst := false
		for _, a := range modeArgs {
			burst = burst || a == "-Z"
		}
		if burst != (mode == "burst") {
			t.Fatalf("%s: %v", mode, modeArgs)
		}
	}
	if e = backend.Eject(bg, "default"); e != nil {
		t.Fatal(e)
	}
}
func osWrite(path string) error { return os.WriteFile(path, []byte("audio"), 0600) }

func TestCancellationDuringImport(t *testing.T) {
	f := setup(t)
	f.importer.reached = make(chan struct{})
	f.importer.release = make(chan struct{})
	q := request(t, f, "secure")
	j, e := f.s.RipDisc(bg, f.caller, q)
	if e != nil {
		t.Fatal(e)
	}
	select {
	case <-f.importer.reached:
	case <-time.After(10 * time.Second):
		t.Fatal("import timeout")
	}
	_, e = f.jobs.Cancel(bg, f.caller.Principal, j.JobId)
	if e != nil {
		t.Fatal(e)
	}
	close(f.importer.release)
	deadline := time.Now().Add(10 * time.Second)
	reconciled := false
	for time.Now().Before(deadline) {
		current, err := f.jobs.Get(bg, f.caller.Principal, j.JobId)
		if err != nil {
			t.Fatal(err)
		}
		if current.Result != nil {
			page, err := f.jobs.ListJobItems(bg, f.caller.Principal, j.JobId, api.JobItemQuery{})
			if err != nil {
				t.Fatal(err)
			}
			if len(page.Items) == 1 {
				reconciled = true
				break
			}
		}
		time.Sleep(time.Millisecond)
	}
	if !reconciled {
		t.Fatal("cancel reconciliation timeout")
	}
	f.jobs.Close()
	done, e := f.jobs.Get(bg, f.caller.Principal, j.JobId)
	if e != nil {
		t.Fatal(e)
	}
	schema(t, "Job", done)
	if done.Status != "cancelled" {
		t.Fatal(done)
	}
	r, e := done.Result.AsDiscRipResult()
	if e != nil || !r.Cancelled {
		t.Fatalf("%+v %v", r, e)
	}
	schema(t, "DiscRipResult", r)
	is := items(t, f, done)
	if len(is) != 1 {
		t.Fatal(is)
	}
	v, e := is[0].Result.AsDiscTrackItemResult()
	if e != nil || v.TrackId == nil {
		t.Fatalf("%+v %v", v, e)
	}
	entries, e := os.ReadDir(f.dir)
	if e != nil || len(entries) != 1 || strings.HasPrefix(entries[0].Name(), ".") {
		t.Fatalf("%+v %v", entries, e)
	}
}

func TestShutdownDuringImport(t *testing.T) {
	f := setup(t)
	f.importer.reached = make(chan struct{})
	f.importer.release = make(chan struct{})
	q := request(t, f, "secure")
	j, e := f.s.RipDisc(bg, f.caller, q)
	if e != nil {
		t.Fatal(e)
	}
	select {
	case <-f.importer.reached:
	case <-time.After(10 * time.Second):
		t.Fatal("import timeout")
	}
	stopped := make(chan struct{})
	go func() { f.jobs.Close(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		close(f.importer.release)
		t.Fatal("shutdown did not drain")
	}
	done, e := f.jobs.Get(bg, f.caller.Principal, j.JobId)
	if e != nil {
		t.Fatal(e)
	}
	schema(t, "Job", done)
	if done.Status != "cancelled" {
		t.Fatal(done)
	}
	r, e := done.Result.AsDiscRipResult()
	if e != nil || !r.Cancelled {
		t.Fatalf("%+v %v", r, e)
	}
	schema(t, "DiscRipResult", r)
	entries, e := os.ReadDir(f.dir)
	if e != nil {
		t.Fatal(e)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".") {
			t.Fatalf("partial remains: %s", entry.Name())
		}
	}
}
