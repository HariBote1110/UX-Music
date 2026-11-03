package platformservice_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/libraryjobs"
	"ux-music-sidecar/internal/librarymetadata"
	"ux-music-sidecar/internal/loudnessjobs"
	"ux-music-sidecar/internal/nativebridge"
	p "ux-music-sidecar/internal/platformservice"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

var _ libraryjobs.GrantResolver = (*p.Service)(nil)
var _ librarymetadata.GrantResolver = (*p.Service)(nil)
var _ loudnessjobs.GrantResolver = (*p.Service)(nil)
var _ p.PlaybackDiagnostics = (*loudnessjobs.Service)(nil)

var local = application.Caller{Principal: apicore.Principal{Kind: apicore.Local}, RequestID: "request-1"}

func caller(id string) application.Caller { c := local; c.RequestID = id; return c }
func selection(kind string) api.SelectLocalFilesRequest {
	return api.SelectLocalFilesRequest{Body: api.FileSelectionRequest{Kind: api.FileSelectionRequestKind(kind), Purpose: "import"}}
}
func shutdown() api.ShutdownLocalInstanceRequest {
	return api.ShutdownLocalInstanceRequest{Body: api.ShutdownRequest{DrainDeadlineMilliseconds: 1000}}
}

type dialogFunc func(context.Context, api.FileSelectionRequest) ([]string, error)

func (f dialogFunc) Select(ctx context.Context, r api.FileSelectionRequest) ([]string, error) {
	return f(ctx, r)
}

type drainFunc func(context.Context) error

func (f drainFunc) Drain(ctx context.Context) error { return f(ctx) }

type runtimeFunc func(context.Context) (p.RuntimeSample, error)

func (f runtimeFunc) Sample(ctx context.Context) (p.RuntimeSample, error) { return f(ctx) }

type playbackFunc func(context.Context, application.Caller) (p.PlaybackSample, error)

func (f playbackFunc) PlaybackGainDiagnostics(ctx context.Context, c application.Caller) (p.PlaybackSample, error) {
	return f(ctx, c)
}

type probeFunc func(context.Context, string) (p.DependencyInfo, error)

func (f probeFunc) Probe(ctx context.Context, n string) (p.DependencyInfo, error) { return f(ctx, n) }

type frameFunc func(context.Context, application.Caller, api.GetVisualisationRequest) (api.VisualisationFrame, error)

func (f frameFunc) Frame(ctx context.Context, c application.Caller, r api.GetVisualisationRequest) (api.VisualisationFrame, error) {
	return f(ctx, c, r)
}

type instanceFunc func(context.Context) (api.LocalInstanceStatus, error)

func (f instanceFunc) Status(ctx context.Context) (api.LocalInstanceStatus, error) { return f(ctx) }
func repo(t *testing.T) repository.Repository {
	t.Helper()
	r, e := repository.Open(t.TempDir(), repository.Options{})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { r.Close() })
	return r
}
func code(t *testing.T, e error, want string) {
	t.Helper()
	var a *apicore.APIError
	if !errors.As(e, &a) || a.Code != want {
		t.Fatalf("error=%v, want %s", e, want)
	}
	validate(t, "ApiError", a.ErrorDTO())
}

var schemasOnce sync.Once
var schemas *openapi3.T
var schemasErr error

func validate(t *testing.T, name string, v any) {
	t.Helper()
	schemasOnce.Do(func() { schemas, schemasErr = openapi3.NewLoader().LoadFromFile("../../api/openapi.yaml") })
	if schemasErr != nil {
		t.Fatal(schemasErr)
	}
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	var value any
	if e = json.Unmarshal(b, &value); e != nil {
		t.Fatal(e)
	}
	if e = schemas.Components.Schemas[name].Value.VisitJSON(value); e != nil {
		t.Fatalf("%s: %s: %v", name, b, e)
	}
}
func selected(t *testing.T, s *p.Service, c application.Caller, kind string) api.FileSelection {
	t.Helper()
	v, e := s.SelectLocalFiles(context.Background(), c, selection(kind))
	if e != nil {
		t.Fatal(e)
	}
	validate(t, "FileSelection", v)
	for _, g := range v.Grants {
		validate(t, "FileGrant", g)
	}
	return v
}

func TestGrantLifecycle(t *testing.T) {
	var seconds atomic.Int64
	start := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "song.flac")
	s := p.New(p.Options{Repository: repo(t), Clock: func() time.Time { return start.Add(time.Duration(seconds.Load()) * time.Second) }, Dialogs: dialogFunc(func(context.Context, api.FileSelectionRequest) ([]string, error) { return []string{path}, nil }), Shutdown: drainFunc(func(context.Context) error { return nil })})
	v := selected(t, s, local, "file")
	g := v.Grants[0]
	if !g.ExpiresAt.Equal(start.Add(12 * time.Hour)) {
		t.Fatal(g.ExpiresAt)
	}
	paths, kind, e := s.ResolveGrant(context.Background(), local, g.GrantId)
	if e != nil || kind != "file" || !reflect.DeepEqual(paths, []string{path}) {
		t.Fatalf("%v %s %v", paths, kind, e)
	}
	paths[0] = "changed"
	again, _, _ := s.ResolveGrant(context.Background(), local, g.GrantId)
	if again[0] != path {
		t.Fatal("grant storage aliased")
	}
	other := local
	other.Principal.DeviceID = "other"
	_, _, e = s.ResolveGrant(context.Background(), other, g.GrantId)
	code(t, e, "not_found")
	other.Principal.Kind = apicore.Device
	_, _, e = s.ResolveGrant(context.Background(), other, g.GrantId)
	code(t, e, "not_found")
	seconds.Store(int64((12 * time.Hour) / time.Second))
	_, _, e = s.ResolveGrant(context.Background(), local, g.GrantId)
	code(t, e, "precondition_failed")
	seconds.Store(0)
	receipt, e := s.ShutdownLocalInstance(context.Background(), caller("shutdown"), shutdown())
	if e != nil {
		t.Fatal(e)
	}
	validate(t, "MutationReceipt", receipt)
	_, _, e = s.ResolveGrant(context.Background(), local, g.GrantId)
	code(t, e, "not_found")
	_, _, e = s.ResolveGrant(context.Background(), local, "grant_unknown")
	code(t, e, "not_found")
}
func TestGrantPathEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	inside := filepath.Join(root, "inside")
	os.WriteFile(inside, []byte("x"), 0600)
	os.WriteFile(filepath.Join(outside, "song"), nil, 0600)
	if e := os.Symlink(outside, filepath.Join(root, "escape")); e != nil {
		t.Fatal(e)
	}
	s := p.New(p.Options{Dialogs: dialogFunc(func(context.Context, api.FileSelectionRequest) ([]string, error) { return []string{root}, nil })})
	id := selected(t, s, local, "folder").Grants[0].GrantId
	if !s.ContainsPath(id, inside) || !s.ContainsPath(id, filepath.Join(root, ".", "inside")) {
		t.Fatal("inside rejected")
	}
	for _, path := range []string{filepath.Join(root, "..", filepath.Base(outside), "song"), filepath.Join(root, "escape", "song"), root + "-suffix", "relative"} {
		if s.ContainsPath(id, path) {
			t.Fatalf("escape accepted: %s", path)
		}
	}
}
func TestDialogOutcomes(t *testing.T) {
	t.Run("cancel", func(t *testing.T) {
		s := p.New(p.Options{Dialogs: dialogFunc(func(context.Context, api.FileSelectionRequest) ([]string, error) { return nil, nil })})
		v := selected(t, s, local, "files")
		if v.Status != "cancelled" || len(v.Grants) != 0 {
			t.Fatal(v)
		}
	})
	t.Run("timeout", func(t *testing.T) {
		s := p.New(p.Options{Dialogs: dialogFunc(func(ctx context.Context, _ api.FileSelectionRequest) ([]string, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		})})
		r := selection("file")
		ms := 1
		r.Body.TimeoutMilliseconds = &ms
		v, e := s.SelectLocalFiles(context.Background(), local, r)
		if e != nil || v.Status != "timedOut" {
			t.Fatalf("%+v %v", v, e)
		}
		validate(t, "FileSelection", v)
	})
	t.Run("headless", func(t *testing.T) {
		s := p.New(p.Options{Headless: true})
		_, e := s.SelectLocalFiles(context.Background(), local, selection("file"))
		code(t, e, "capability_unavailable")
	})
	t.Run("concurrent", func(t *testing.T) {
		entered := make(chan struct{})
		release := make(chan struct{})
		s := p.New(p.Options{Dialogs: dialogFunc(func(context.Context, api.FileSelectionRequest) ([]string, error) {
			close(entered)
			<-release
			return nil, nil
		})})
		done := make(chan struct{})
		go func() { defer close(done); s.SelectLocalFiles(context.Background(), local, selection("file")) }()
		<-entered
		_, e := s.SelectLocalFiles(context.Background(), caller("second"), selection("file"))
		code(t, e, "resource_busy")
		close(release)
		<-done
	})
	t.Run("ownership and key", func(t *testing.T) {
		s := p.New(p.Options{})
		c := local
		c.Principal.Kind = apicore.Device
		_, e := s.SelectLocalFiles(context.Background(), c, selection("file"))
		code(t, e, "permission_denied")
		c = local
		c.RequestID = ""
		_, e = s.SelectLocalFiles(context.Background(), c, selection("file"))
		code(t, e, "invalid_request")
	})
	t.Run("replay", func(t *testing.T) {
		var calls atomic.Int64
		s := p.New(p.Options{Dialogs: dialogFunc(func(context.Context, api.FileSelectionRequest) ([]string, error) {
			calls.Add(1)
			return []string{filepath.Join(t.TempDir(), "song")}, nil
		})})
		a := selected(t, s, local, "file")
		b := selected(t, s, local, "file")
		if !reflect.DeepEqual(a, b) || calls.Load() != 1 {
			t.Fatal("reopened")
		}
		_, e := s.SelectLocalFiles(context.Background(), local, selection("folder"))
		code(t, e, "precondition_failed")
	})
}
func TestShutdownBarrier(t *testing.T) {
	r := repo(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int64
	s := p.New(p.Options{Repository: r, Shutdown: drainFunc(func(context.Context) error { calls.Add(1); close(entered); <-release; return nil })})
	const n = 12
	results := make(chan api.MutationReceipt, n)
	errs := make(chan error, n)
	go func() {
		v, e := s.ShutdownLocalInstance(context.Background(), local, shutdown())
		results <- v
		errs <- e
	}()
	<-entered
	var wg sync.WaitGroup
	for i := 1; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, e := s.ShutdownLocalInstance(context.Background(), caller("other"), shutdown())
			results <- v
			errs <- e
		}()
	}
	close(release)
	wg.Wait()
	var first api.MutationReceipt
	for i := 0; i < n; i++ {
		v := <-results
		if e := <-errs; e != nil {
			t.Fatal(e)
		}
		validate(t, "MutationReceipt", v)
		if i == 0 {
			first = v
		} else if v != first {
			t.Fatalf("different receipts: %+v %+v", first, v)
		}
	}
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
	again, e := s.ShutdownLocalInstance(context.Background(), local, shutdown())
	if e != nil || again != first {
		t.Fatalf("%+v %v", again, e)
	}
	req := shutdown()
	req.Body.DrainDeadlineMilliseconds++
	_, e = s.ShutdownLocalInstance(context.Background(), local, req)
	code(t, e, "precondition_failed")
	snap, e := r.Snapshot(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	defer snap.Close()
	if snap.Revision() != "1" {
		t.Fatal(snap.Revision())
	}
}
func TestDiagnosticsSources(t *testing.T) {
	r := repo(t)
	_, e := r.Commit(context.Background(), repository.CommitRequest{ExpectedRevision: "0", Entities: []repository.EntityChange{{Collection: storage.Tracks, ID: "track_fixture", Value: []byte(`{}`)}}})
	if e != nil {
		t.Fatal(e)
	}
	gain := 2.0
	rss := uint64(4096)
	now := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	for _, failRuntime := range []bool{false, true} {
		for _, failPlayback := range []bool{false, true} {
			s := p.New(p.Options{Repository: r, Clock: func() time.Time { return now }, Runtime: runtimeFunc(func(context.Context) (p.RuntimeSample, error) {
				if failRuntime {
					return p.RuntimeSample{}, errors.New("runtime")
				}
				return p.RuntimeSample{GoHeapAllocBytes: 1024, GoSysBytes: 2048, RSSBytes: &rss, GoroutineCount: 3}, nil
			}), Playback: playbackFunc(func(context.Context, application.Caller) (p.PlaybackSample, error) {
				if failPlayback {
					return p.PlaybackSample{}, errors.New("playback")
				}
				return p.PlaybackSample{NormalisationGainDb: &gain}, nil
			})})
			v, e := s.GetDiagnostics(context.Background(), local, api.GetDiagnosticsRequest{})
			if e != nil {
				t.Fatal(e)
			}
			validate(t, "DiagnosticSnapshot", v)
			if (v.Runtime == nil) != failRuntime || (v.Playback == nil) != failPlayback {
				t.Fatalf("%+v", v)
			}
			if !failRuntime && (*v.Runtime.LibraryTrackCount != 1 || !v.Runtime.SampledAt.Equal(now)) {
				t.Fatal(v.Runtime)
			}
			if failRuntime || failPlayback {
				if v.UnavailableSources == nil || len(*v.UnavailableSources) == 0 {
					t.Fatal("missing failures")
				}
			}
		}
	}
}
func TestReadPorts(t *testing.T) {
	s := p.New(p.Options{Repository: repo(t), Dependencies: probeFunc(func(_ context.Context, n string) (p.DependencyInfo, error) {
		if n == "ffprobe" {
			return p.DependencyInfo{}, errors.New("probe")
		}
		return p.DependencyInfo{Available: true, Path: "/tools/" + n, Version: "1"}, nil
	}), Visualisation: frameFunc(func(context.Context, application.Caller, api.GetVisualisationRequest) (api.VisualisationFrame, error) {
		return api.VisualisationFrame{Generation: "1", Fft: []float64{1, 2}, Rms: 0.5}, nil
	}), Instance: instanceFunc(func(context.Context) (api.LocalInstanceStatus, error) {
		return api.LocalInstanceStatus{InstanceId: "instance_fixture", BootEpoch: "boot_fixture", Mode: "gui", State: "running", RepositoryRevision: "0"}, nil
	})})
	d, e := s.GetDependencies(context.Background(), local, api.GetDependenciesRequest{})
	if e != nil {
		t.Fatal(e)
	}
	validate(t, "DependencyStatus", d)
	found := map[string]bool{}
	for _, v := range d.Dependencies {
		validate(t, "Dependency", v)
		found[v.Name] = true
		if v.Name == "ffprobe" && v.Available {
			t.Fatal(v)
		}
	}
	for _, n := range []string{"ffmpeg", "ffprobe", "cdparanoia", "cd-paranoia", "drutil", "dns-sd", "launchctl", "ps", "cp"} {
		if !found[n] {
			t.Fatal(n)
		}
	}
	v, e := s.GetVisualisation(context.Background(), local, api.GetVisualisationRequest{})
	if e != nil {
		t.Fatal(e)
	}
	validate(t, "VisualisationFrame", v)
	i, e := s.GetLocalInstanceStatus(context.Background(), local, api.GetLocalInstanceStatusRequest{})
	if e != nil {
		t.Fatal(e)
	}
	validate(t, "LocalInstanceStatus", i)
	_, e = p.New(p.Options{}).GetVisualisation(context.Background(), local, api.GetVisualisationRequest{})
	code(t, e, "capability_unavailable")
}

func TestNativeDialogAdapter(t *testing.T) {
	type invocation struct {
		id   uint64
		kind string
		opts []byte
	}
	sent := make(chan invocation, 1)
	broker := nativebridge.NewDialogBroker(func(id uint64, kind string, opts []byte) { sent <- invocation{id, kind, opts} }, func() bool { return true })
	adapter := p.NativeDialogs{Broker: broker}
	filters := []string{"*.flac;*.mp3"}
	result := make(chan []string, 1)
	errs := make(chan error, 1)
	go func() {
		paths, e := adapter.Select(context.Background(), api.FileSelectionRequest{Kind: "files", Purpose: "import", Filters: &filters})
		result <- paths
		errs <- e
	}()
	got := <-sent
	broker.Resolve(got.id, []byte(`{"paths":["/music/a.flac","/music/b.mp3"]}`))
	paths := <-result
	if e := <-errs; e != nil {
		t.Fatal(e)
	}
	if got.kind != "openMultipleFiles" {
		t.Fatalf("kind=%q", got.kind)
	}
	var opts struct {
		Filters []struct{ DisplayName, Pattern string }
	}
	if e := json.Unmarshal(got.opts, &opts); e != nil {
		t.Fatal(e)
	}
	if len(opts.Filters) != len(filters) || opts.Filters[0].Pattern != filters[0] || len(paths) != 2 {
		t.Fatalf("%+v %v", opts, paths)
	}
	_, e := (p.NativeDialogs{}).Select(context.Background(), selection("file").Body)
	code(t, e, "capability_unavailable")
}
func TestDialogLateResponseAfterShutdown(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	returned := make(chan struct{})
	s := p.New(p.Options{Repository: repo(t), Dialogs: dialogFunc(func(context.Context, api.FileSelectionRequest) ([]string, error) {
		close(entered)
		<-release
		defer close(returned)
		return []string{filepath.Join(t.TempDir(), "late")}, nil
	}), Shutdown: drainFunc(func(context.Context) error { return nil })})
	ctx, cancel := context.WithCancel(context.Background())
	out := make(chan api.FileSelection, 1)
	errs := make(chan error, 1)
	go func() { v, e := s.SelectLocalFiles(ctx, local, selection("file")); out <- v; errs <- e }()
	<-entered
	cancel()
	v := <-out
	if e := <-errs; e != nil || v.Status != "cancelled" {
		t.Fatalf("%+v %v", v, e)
	}
	validate(t, "FileSelection", v)
	_, e := s.SelectLocalFiles(context.Background(), caller("another"), selection("file"))
	code(t, e, "resource_busy")
	receipt, e := s.ShutdownLocalInstance(context.Background(), caller("shutdown"), shutdown())
	if e != nil {
		t.Fatal(e)
	}
	validate(t, "MutationReceipt", receipt)
	close(release)
	<-returned
	_, e = s.SelectLocalFiles(context.Background(), caller("late"), selection("file"))
	code(t, e, "precondition_failed")
}
func TestShutdownFailureBarrier(t *testing.T) {
	var count atomic.Int64
	s := p.New(p.Options{Repository: repo(t), Shutdown: drainFunc(func(context.Context) error { count.Add(1); return errors.New("drain") })})
	_, e := s.ShutdownLocalInstance(context.Background(), local, shutdown())
	code(t, e, "internal_error")
	_, e = s.ShutdownLocalInstance(context.Background(), caller("retry"), shutdown())
	code(t, e, "internal_error")
	if count.Load() != 1 {
		t.Fatal(count.Load())
	}
}

type failedRandom struct{}

func (failedRandom) Read([]byte) (int, error) { return 0, errors.New("random unavailable") }

func TestShutdownStoredReceiptReplay(t *testing.T) {
	r := repo(t)
	var drains atomic.Int64
	controller := drainFunc(func(context.Context) error { drains.Add(1); return nil })
	first := p.New(p.Options{Repository: r, Shutdown: controller})
	want, e := first.ShutdownLocalInstance(context.Background(), local, shutdown())
	if e != nil {
		t.Fatal(e)
	}
	// A persisted replay must not require fresh entropy or drain a new instance.
	restarted := p.New(p.Options{Repository: r, Shutdown: controller, Random: failedRandom{}})
	got, e := restarted.ShutdownLocalInstance(context.Background(), local, shutdown())
	if e != nil || got != want {
		t.Fatalf("receipt replay: %+v %v; want %+v", got, e, want)
	}
	validate(t, "MutationReceipt", got)
	changed := shutdown()
	changed.Body.DrainDeadlineMilliseconds++
	_, e = restarted.ShutdownLocalInstance(context.Background(), local, changed)
	code(t, e, "precondition_failed")
	if drains.Load() != 1 {
		t.Fatalf("replay drained again: %d", drains.Load())
	}
	snap, e := r.Snapshot(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	defer snap.Close()
	if snap.Revision() != want.AcceptedRevision {
		t.Fatalf("replay committed: %s", snap.Revision())
	}
}
func TestConcurrentGrantExpiry(t *testing.T) {
	var tick atomic.Int64
	start := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "song")
	if e := os.WriteFile(path, nil, 0600); e != nil {
		t.Fatal(e)
	}
	s := p.New(p.Options{Clock: func() time.Time { return start.Add(time.Duration(tick.Load()) * time.Second) }, Dialogs: dialogFunc(func(context.Context, api.FileSelectionRequest) ([]string, error) { return []string{path}, nil })})
	id := selected(t, s, local, "file").Grants[0].GrantId
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				_, _, e := s.ResolveGrant(context.Background(), local, id)
				if e != nil {
					var a *apicore.APIError
					if !errors.As(e, &a) || a.Code != "precondition_failed" {
						t.Errorf("%v", e)
					}
				}
				s.ContainsPath(id, path)
			}
		}()
	}
	tick.Store(int64(12 * time.Hour / time.Second))
	wg.Wait()
}

func TestShutdownCancelsDialog(t *testing.T) {
	entered := make(chan struct{})
	cancelled := make(chan struct{})
	s := p.New(p.Options{Repository: repo(t), Dialogs: dialogFunc(func(ctx context.Context, _ api.FileSelectionRequest) ([]string, error) {
		close(entered)
		<-ctx.Done()
		close(cancelled)
		return nil, ctx.Err()
	}), Shutdown: drainFunc(func(context.Context) error { return nil })})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan error, 1)
	go func() { _, e := s.SelectLocalFiles(ctx, local, selection("file")); finished <- e }()
	<-entered
	receipt, e := s.ShutdownLocalInstance(context.Background(), caller("shutdown"), shutdown())
	if e != nil {
		t.Fatal(e)
	}
	validate(t, "MutationReceipt", receipt)
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("shutdown did not cancel the presenter")
	}
	code(t, <-finished, "precondition_failed")
}

type conflictRepository struct {
	repository.Repository
	conflicts int
	calls     int
	snapshots int
}

func (r *conflictRepository) Snapshot(ctx context.Context) (repository.Snapshot, error) {
	r.snapshots++
	return r.Repository.Snapshot(ctx)
}
func (r *conflictRepository) Commit(ctx context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	r.calls++
	if len(q.Entities) != 0 || len(q.ChangeLog) != 0 || len(q.Receipts) != 1 {
		return repository.CommitResult{}, errors.New("unexpected shutdown changes")
	}
	if r.conflicts > 0 {
		r.conflicts--
		_, e := r.Repository.Commit(ctx, repository.CommitRequest{ExpectedRevision: q.ExpectedRevision})
		if e != nil {
			return repository.CommitResult{}, e
		}
	}
	return r.Repository.Commit(ctx, q)
}
func TestShutdownRevisionConflict(t *testing.T) {
	for _, conflicts := range []int{1, 8} {
		t.Run(strconv.Itoa(conflicts), func(t *testing.T) {
			r := &conflictRepository{Repository: repo(t), conflicts: conflicts}
			var drains atomic.Int64
			s := p.New(p.Options{Repository: r, Shutdown: drainFunc(func(context.Context) error { drains.Add(1); return nil })})
			v, e := s.ShutdownLocalInstance(context.Background(), local, shutdown())
			if conflicts == 8 {
				code(t, e, "resource_busy")
				if r.calls != 8 || r.snapshots != 8 || drains.Load() != 0 {
					t.Fatalf("%+v %d", r, drains.Load())
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			validate(t, "MutationReceipt", v)
			if v.AcceptedRevision != strconv.Itoa(conflicts+1) || r.calls != conflicts+1 || r.snapshots != r.calls || drains.Load() != 1 {
				t.Fatalf("%+v %+v", v, r)
			}
		})
	}
}
func TestProductionAdapters(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ffmpeg")
	if e := os.WriteFile(path, []byte("#!/bin/sh\nprintf 'fixture version 1\\n'\n"), 0700); e != nil {
		t.Fatal(e)
	}
	t.Setenv("PATH", dir)
	info, e := (p.ExecDependencyProbe{}).Probe(context.Background(), "ffmpeg")
	if e != nil || !info.Available || info.Path != path || info.Version != "fixture version 1" {
		t.Fatalf("%+v %v", info, e)
	}
	info, e = (p.ExecDependencyProbe{}).Probe(context.Background(), "ffprobe")
	if e == nil || info.Available {
		t.Fatalf("%+v %v", info, e)
	}
	sample, e := (p.GoRuntimeStats{}).Sample(context.Background())
	if e != nil || sample.GoroutineCount < 1 || sample.GoSysBytes < sample.GoHeapAllocBytes {
		t.Fatalf("%+v %v", sample, e)
	}
	s := p.New(p.Options{Repository: repo(t)})
	v, e := s.GetDiagnostics(context.Background(), local, api.GetDiagnosticsRequest{})
	if e != nil {
		t.Fatal(e)
	}
	validate(t, "DiagnosticSnapshot", v)
}

func TestFileSelectionTimeout(t *testing.T) {
	s := p.New(p.Options{Dialogs: dialogFunc(func(ctx context.Context, _ api.FileSelectionRequest) ([]string, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})})
	r := selection("file")
	ms := 1
	r.Body.TimeoutMilliseconds = &ms
	v, e := s.SelectLocalFiles(context.Background(), local, r)
	if e != nil || v.Status != "timedOut" {
		t.Fatalf("%+v %v", v, e)
	}
	validate(t, "FileSelection", v)
	again, e := s.SelectLocalFiles(context.Background(), local, r)
	if e != nil || !reflect.DeepEqual(v, again) {
		t.Fatal("timeout replay")
	}
}
func TestDependencyProblem(t *testing.T) {
	for _, problem := range []api.DependencyProblem{"notFound", "notExecutable", "versionUnsupported", "probeFailed"} {
		t.Run(string(problem), func(t *testing.T) {
			s := p.New(p.Options{Dependencies: probeFunc(func(context.Context, string) (p.DependencyInfo, error) {
				return p.DependencyInfo{Problem: problem, Path: "/private/tool"}, errors.New("/private/raw error")
			})})
			v, e := s.GetDependencies(context.Background(), local, api.GetDependenciesRequest{})
			if e != nil {
				t.Fatal(e)
			}
			validate(t, "DependencyStatus", v)
			for _, d := range v.Dependencies {
				if d.Problem == nil || *d.Problem != problem {
					t.Fatalf("%+v", d)
				}
			}
			b, _ := json.Marshal(v)
			if strings.Contains(string(b), "/private") {
				t.Fatal("private data exposed")
			}
		})
	}
}
func TestIssueGrant(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	appData := t.TempDir()
	now := time.Now()
	s := p.New(p.Options{LibraryRoots: []string{root}, AppDataDirs: []string{appData}, Clock: func() time.Time { return now }})
	g, e := s.IssueGrant(context.Background(), "directory", root)
	if e != nil {
		t.Fatal(e)
	}
	validate(t, "FileGrant", g)
	paths, kind, e := s.ResolveGrant(context.Background(), local, g.GrantId)
	if e != nil || kind != "directory" || !reflect.DeepEqual(paths, []string{root}) {
		t.Fatalf("resolution %v %s %v", paths, kind, e)
	}
	_, e = s.IssueGrant(context.Background(), "directory", outside)
	code(t, e, "permission_denied")
	link := filepath.Join(root, "escape")
	if e = os.Symlink(outside, link); e != nil {
		t.Fatal(e)
	}
	_, e = s.IssueGrant(context.Background(), "directory", link)
	code(t, e, "permission_denied")
	output, e := s.IssueGrant(context.Background(), "file", filepath.Join(appData, "new", "output.flac"))
	if e != nil {
		t.Fatal(e)
	}
	validate(t, "FileGrant", output)
	if !s.ContainsPath(g.GrantId, root) {
		t.Fatal("live directory grant missing")
	}
	now = g.ExpiresAt
	if s.ContainsPath(g.GrantId, root) {
		t.Fatal("expired grant contains path")
	}
	_, _, e = s.ResolveGrant(context.Background(), local, g.GrantId)
	code(t, e, "precondition_failed")
}

func TestDependencyProblemExec(t *testing.T) {
	dir := t.TempDir()
	if e := os.WriteFile(filepath.Join(dir, "ffmpeg"), []byte("fixture"), 0600); e != nil {
		t.Fatal(e)
	}
	t.Setenv("PATH", dir)
	s := p.New(p.Options{})
	v, e := s.GetDependencies(context.Background(), local, api.GetDependenciesRequest{})
	if e != nil {
		t.Fatal(e)
	}
	validate(t, "DependencyStatus", v)
	for _, d := range v.Dependencies {
		want := api.DependencyProblem("notFound")
		if d.Name == "ffmpeg" {
			want = "notExecutable"
		}
		if d.Problem == nil || *d.Problem != want {
			t.Fatalf("%s: problem=%v want %s", d.Name, d.Problem, want)
		}
	}
}

func TestIssueGrantConcurrent(t *testing.T) {
	root := t.TempDir()
	s := p.New(p.Options{LibraryRoots: []string{root}})
	var workers sync.WaitGroup
	for range 16 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			g, e := s.IssueGrant(context.Background(), "directory", root)
			if e != nil {
				t.Error(e)
				return
			}
			validate(t, "FileGrant", g)
			_, _, e = s.ResolveGrant(context.Background(), local, g.GrantId)
			if e != nil {
				t.Error(e)
			}
		}()
	}
	workers.Wait()
}

func TestIssueGrantDynamicAndSelectedRoots(t *testing.T) {
	ctx := context.Background()
	root, selected, outside := t.TempDir(), t.TempDir(), t.TempDir()
	roots := []string{}
	now := time.Now()
	s := p.New(p.Options{Clock: func() time.Time { return now }, RootsProvider: func(context.Context) ([]string, error) { return append([]string{}, roots...), nil }, Dialogs: dialogFunc(func(context.Context, api.FileSelectionRequest) ([]string, error) { return []string{selected}, nil })})
	_, e := s.IssueGrant(ctx, "file", filepath.Join(root, "mtp.flac"))
	code(t, e, "permission_denied")
	roots = []string{root}
	for _, name := range []string{"mtp.flac", "cd.flac"} {
		g, err := s.IssueGrant(ctx, "file", filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		validate(t, "FileGrant", g)
	}
	choice, e := s.SelectLocalFiles(ctx, local, selection("folder"))
	if e != nil {
		t.Fatal(e)
	}
	_, e = s.IssueGrant(ctx, "file", filepath.Join(selected, "output.flac"))
	if e != nil {
		t.Fatal(e)
	}
	_, e = s.IssueGrant(ctx, "file", filepath.Join(outside, "output.flac"))
	code(t, e, "permission_denied")
	if e = os.Symlink(outside, filepath.Join(selected, "escape")); e != nil {
		t.Fatal(e)
	}
	_, e = s.IssueGrant(ctx, "file", filepath.Join(selected, "escape", "output.flac"))
	code(t, e, "permission_denied")
	roots = nil
	_, e = s.IssueGrant(ctx, "file", filepath.Join(root, "new.flac"))
	code(t, e, "permission_denied")
	now = choice.Grants[0].ExpiresAt
	_, e = s.IssueGrant(ctx, "file", filepath.Join(selected, "new.flac"))
	code(t, e, "permission_denied")
}

func TestIssueGrantCanonicalRoot(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	alias := filepath.Join(t.TempDir(), "selected-root")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	s := p.New(p.Options{LibraryRoots: []string{alias}})
	// MTP canonicalises its output directory before issuing the import grant.
	grant, err := s.IssueGrant(context.Background(), "file", filepath.Join(canonical, "mtp.flac"))
	if err != nil {
		t.Fatal(err)
	}
	validate(t, "FileGrant", grant)
	if err = os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	_, err = s.IssueGrant(context.Background(), "file", filepath.Join(alias, "escape", "audio.flac"))
	code(t, err, "permission_denied")
}
