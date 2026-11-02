package server

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/internal/store"
)

func runtimeData(t *testing.T) string {
	t.Helper()
	if err := store.Instance.Close(); err != nil {
		t.Fatal(err)
	}
	dir := newTempUserDataStore(t)
	t.Cleanup(func() {
		if err := store.Instance.Close(); err != nil {
			t.Error(err)
		}
	})
	return dir
}
func runtimeFor(t *testing.T, o APIRuntimeOptions) *APIRuntime {
	t.Helper()
	r, err := NewAPIRuntime(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}
func invokeRuntime(t *testing.T, r *APIRuntime, id, key string, input any) apicore.Result {
	t.Helper()
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	result, e := r.Dispatcher.Invoke(context.Background(), apicore.Request{OperationID: id, RequestID: key, Transport: registry.Bridge, Principal: apicore.LocalPrincipal(), Input: raw})
	if e != nil {
		t.Fatalf("%s: %+v", id, e)
	}
	return result
}
func settingsRequest(t *testing.T, revision string, patch string) apitypes.UpdateSettingsRequest {
	t.Helper()
	var q apitypes.UpdateSettingsRequest
	if err := json.Unmarshal([]byte(fmt.Sprintf(`{"body":{"expectedRevision":%q,%s}}`, revision, patch)), &q); err != nil {
		t.Fatal(err)
	}
	return q
}

func TestRepositoryBoundary(t *testing.T) {
	dir := runtimeData(t)
	a := runtimeFor(t, APIRuntimeOptions{DataDir: dir})
	b := runtimeFor(t, APIRuntimeOptions{DataDir: dir})
	repo, err := store.Instance.Repository()
	if err != nil {
		t.Fatal(err)
	}
	if a.repo != repo || b.repo != repo {
		t.Fatal("runtime and legacy store must share one repository")
	}
	a.Close()
	a.Close()
	snap, err := repo.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("runtime closed the store repository: %v", err)
	}
	snap.Close()
	for _, root := range []string{"../server", "../cmd", "../internal"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if path == "../internal/repository" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if strings.Contains(string(raw), "repository.Open(") && !strings.HasPrefix(path, "../internal/store/") {
				t.Errorf("repository opened outside store: %s", path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestFacadeWiring(t *testing.T) {
	dir := runtimeData(t)
	r := runtimeFor(t, APIRuntimeOptions{DataDir: dir})
	got := invokeRuntime(t, r, "getSettings", "read-default", apitypes.GetSettingsRequest{}).Body.(apicore.ResponseEnvelope).Result.(apitypes.Settings)
	if got.Revision != "0" || got.Playback.DefaultVolume != 1 {
		t.Fatalf("default: %+v", got)
	}
	updated := invokeRuntime(t, r, "updateSettings", "settings-one", settingsRequest(t, got.Revision, `"playback":{"defaultVolume":{"kind":"set","value":0}}`)).Body.(apicore.ResponseEnvelope).Result.(apitypes.Settings)
	if updated.Playback.DefaultVolume != 0 {
		t.Fatal(updated)
	}
	invokeRuntime(t, r, "getSettings", "read-stored", apitypes.GetSettingsRequest{})
	first := invokeRuntime(t, r, "getIdentity", "identity-one", apitypes.GetIdentityRequest{}).Body.(apicore.ResponseEnvelope).Result.(apitypes.Identity)
	second := invokeRuntime(t, r, "getIdentity", "identity-two", apitypes.GetIdentityRequest{}).Body.(apicore.ResponseEnvelope).Result.(apitypes.Identity)
	if first.DeviceId == "" || first.DeviceId != second.DeviceId {
		t.Fatal("unstable identity")
	}
	owner := apicore.LocalPrincipal()
	owner.DeviceID = first.DeviceId
	job, err := r.Jobs.Accept(context.Background(), jobs.AcceptRequest{OperationID: "scanLibrary", Owner: owner})
	if err != nil {
		t.Fatal(err)
	}
	invokeRuntime(t, r, "getJob", "job-read", apitypes.GetJobRequest{Path: apitypes.GetJobPath{Id: job.JobId}})
	page := invokeRuntime(t, r, "listJobs", "job-list", apitypes.ListJobsRequest{}).Body.(apicore.ResponseEnvelope).Result.(apitypes.JobPage)
	if len(page.Items) != 1 || page.Items[0].JobId != job.JobId {
		t.Fatal(page)
	}
	invokeRuntime(t, r, "listJobItems", "job-items", apitypes.ListJobItemsRequest{Path: apitypes.ListJobItemsPath{Id: job.JobId}})
	_, failure := r.Dispatcher.Invoke(context.Background(), apicore.Request{OperationID: "listTracks", Transport: registry.Bridge, Principal: apicore.LocalPrincipal(), Input: json.RawMessage(`{}`)})
	if failure == nil || failure.Code != "capability_unavailable" || failure.Details.(apitypes.CapabilityErrorDetails).Reason != "missingService" {
		t.Fatalf("missing port: %+v", failure)
	}
	caps := invokeRuntime(t, r, "getCapabilities", "caps", struct{}{}).Body.(apicore.ResponseEnvelope).Result.(apitypes.Capabilities)
	available := []string{}
	for _, op := range caps.Operations {
		if op.Available {
			available = append(available, string(op.OperationId))
		}
	}
	expected := []string{"cancelJob", "getCapabilities", "getIdentity", "getJob", "getSettings", "listJobItems", "listJobs", "readEventBatch", "subscribeEvents", "updateSettings"}
	expected = append(expected, runtimePlaybackOperations...)
	slices.Sort(available)
	slices.Sort(expected)
	if !slices.Equal(available, expected) {
		t.Fatalf("available %v; want %v", available, expected)
	}
	h := runtimeFor(t, APIRuntimeOptions{DataDir: dir, Headless: true})
	_, failure = h.Dispatcher.Invoke(context.Background(), apicore.Request{OperationID: "selectLocalFiles", Transport: registry.Bridge, Principal: apicore.LocalPrincipal(), Input: json.RawMessage(`{}`)})
	if failure == nil || failure.Code != "capability_unavailable" || failure.Details.(apitypes.CapabilityErrorDetails).Reason != "headless" {
		t.Fatalf("headless: %+v", failure)
	}
	for _, op := range registry.Operations {
		if !slices.Contains(op.Transports, registry.LAN) {
			path := strings.ReplaceAll(op.Path, "{id}", "probe")
			req := httptest.NewRequest(op.Method, path, nil)
			w := httptest.NewRecorder()
			r.LANHandler().ServeHTTP(w, req)
			if w.Code != 404 {
				t.Errorf("local route %s %s exposed: %d", op.Method, path, w.Code)
			}
		}
	}
	typ := reflect.TypeOf((*App)(nil))
	var names []string
	for i := 0; i < typ.NumMethod(); i++ {
		names = append(names, typ.Method(i).Name)
	}
	golden, err := os.ReadFile("testdata/app_methods.golden")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(names, "\n")+"\n" != string(golden) {
		t.Fatal("exported App methods changed")
	}
}

type countingRepository struct {
	repository.Repository
	mu      sync.Mutex
	commits []repository.CommitRequest
}

func (c *countingRepository) Commit(ctx context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	c.mu.Lock()
	c.commits = append(c.commits, q)
	c.mu.Unlock()
	return c.Repository.Commit(ctx, q)
}
func dataFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		name := filepath.Base(path)
		if name == "repository.sqlite" || strings.HasSuffix(name, ".sqlite-wal") || strings.HasSuffix(name, ".sqlite-shm") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[path] = fmt.Sprintf("%d:%s", info.ModTime().UnixNano(), raw)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
func TestNoLegacyWritesOutsideCommit(t *testing.T) {
	dir := runtimeData(t)
	var counter *countingRepository
	r := runtimeFor(t, APIRuntimeOptions{DataDir: dir, RepositoryDecorator: func(repo repository.Repository) repository.Repository {
		counter = &countingRepository{Repository: repo}
		return counter
	}})
	counter.mu.Lock()
	counter.commits = nil
	counter.mu.Unlock()
	snap, err := r.repo.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	baselineRevision := snap.Revision()
	snap.Close()
	before := dataFiles(t, dir)
	request := settingsRequest(t, "0", `"playback":{"defaultVolume":{"kind":"set","value":0.25},"normalisation":{"kind":"set","value":false}}`)
	result := invokeRuntime(t, r, "updateSettings", "dedup-settings", request)
	replay := invokeRuntime(t, r, "updateSettings", "dedup-settings", request)
	if !reflect.DeepEqual(result.Body.(apicore.ResponseEnvelope).Result, replay.Body.(apicore.ResponseEnvelope).Result) {
		t.Fatal("receipt response changed")
	}
	counter.mu.Lock()
	defer counter.mu.Unlock()
	if len(counter.commits) != 1 {
		t.Fatalf("got %d commits; want 1", len(counter.commits))
	}
	q := counter.commits[0]
	if len(q.Entities) != 1 || q.Entities[0].Collection != storage.Settings || len(q.ChangeLog) != 1 || len(q.Receipts) != 1 || q.ExpectedRevision != baselineRevision {
		t.Fatalf("non-atomic settings: %+v", q)
	}
	if after := dataFiles(t, dir); !reflect.DeepEqual(before, after) {
		t.Fatalf("non-SQLite writes: before=%v after=%v", before, after)
	}
	// Inspect calls rather than relying solely on the absence of a legacy mirror.
	err = filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasPrefix(filepath.Base(path), "apiruntime") || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if ok && (sel.Sel.Name == "Save" || sel.Sel.Name == "WriteFile") {
				t.Errorf("legacy write in new path: %s", path)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
