package libraryjobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/librarycatalog"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/scanner"
	"ux-music-sidecar/internal/storage"
)

var ctx = context.Background()
var fixed = time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)

type testIDs struct{}

func (testIDs) ID(kind, key string) string { return kind + "_test_" + digest(raw(key)) }

type fakeScanner struct {
	mu    sync.Mutex
	songs []scanner.Song
}

func (s *fakeScanner) Scan(_ context.Context, paths []string) ([]scanner.Song, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]scanner.Song{}, s.songs...), nil
}

type grants struct {
	paths []string
	kind  api.FileGrantKind
}

func (g *grants) ResolveGrant(context.Context, application.Caller, api.GrantId) ([]string, api.FileGrantKind, error) {
	return append([]string{}, g.paths...), g.kind, nil
}

type remover struct{ failed string }

func (r remover) Remove(p string) error {
	if p == r.failed {
		return os.ErrPermission
	}
	return os.Remove(p)
}

type observed struct {
	repository.Repository
	mu      sync.Mutex
	batches []repository.CommitRequest
	hook    func(repository.CommitRequest) error
}

func (r *observed) Commit(c context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	r.mu.Lock()
	hook := r.hook
	r.mu.Unlock()
	if hook != nil {
		if e := hook(q); e != nil {
			return repository.CommitResult{}, e
		}
	}
	v, e := r.Repository.Commit(c, q)
	if e == nil && isBatch(q) {
		r.mu.Lock()
		r.batches = append(r.batches, q)
		r.mu.Unlock()
	}
	return v, e
}

type fixture struct {
	s       *Service
	r       *observed
	j       *jobs.Service
	scanner *fakeScanner
	grants  *grants
	c       application.Caller
	dir     string
}

func setup(t *testing.T, n int) *fixture {
	t.Helper()
	return setupWithOptions(t, n, repository.Options{})
}
func setupWithOptions(t *testing.T, n int, options repository.Options) *fixture {
	t.Helper()
	r, e := repository.Open(t.TempDir(), options)
	if e != nil {
		t.Fatal(e)
	}
	o := &observed{Repository: r}
	j, e := jobs.New(o, nil)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { j.Close(); r.Close() })
	dir := t.TempDir()
	sc := &fakeScanner{}
	for i := 0; i < n; i++ {
		p := filepath.Join(dir, fmt.Sprintf("%04d.flac", i))
		if e = os.WriteFile(p, []byte{0}, 0600); e != nil {
			t.Fatal(e)
		}
		sc.songs = append(sc.songs, scanner.Song{Path: p, Title: fmt.Sprint(i), Album: "Same", Artist: fmt.Sprintf("Artist %d", i%2), AlbumArtist: fmt.Sprintf("Artist %d", i%2), FileType: ".flac"})
	}
	g := &grants{paths: []string{dir}, kind: "directory"}
	c := application.Caller{Principal: apicore.LocalPrincipal(), RequestID: "first"}
	_, e = o.Commit(ctx, repository.CommitRequest{ExpectedRevision: "0", Entities: []repository.EntityChange{{Collection: storage.LocalIdentity, ID: storage.SingletonID, Value: raw(api.LocalIdentity{DeviceId: "dev_host"})}, {Collection: storage.LibraryRoots, ID: "root", Value: raw(api.LibraryRoot{RootId: "root", GrantId: "grant", DisplayName: "music", Available: true})}, {Collection: storage.LibraryRootLocators, ID: "root", Value: raw(api.FileLocator{Path: dir})}}})
	if e != nil {
		t.Fatal(e)
	}
	s := New(Options{Repository: o, Clock: func() time.Time { return fixed }, Jobs: j, Grants: g, Scanner: sc, Files: remover{}, IDs: testIDs{}})
	return &fixture{s, o, j, sc, g, c, dir}
}

var contractOnce sync.Once
var contractDoc *openapi3.T
var contractErr error

func valid(t *testing.T, name string, v any) {
	t.Helper()
	contractOnce.Do(func() { contractDoc, contractErr = openapi3.NewLoader().LoadFromData(registry.Spec) })
	if contractErr != nil {
		t.Fatal(contractErr)
	}
	var x any
	if e := json.Unmarshal(raw(v), &x); e != nil {
		t.Fatal(e)
	}
	if e := contractDoc.Components.Schemas[name].Value.VisitJSON(x); e != nil {
		t.Fatalf("%s: %v\n%s", name, e, raw(v))
	}
}

func code(t *testing.T, e error, w string) {
	t.Helper()
	var a *apicore.APIError
	if !errors.As(e, &a) || a.Code != w {
		t.Fatalf("got %v want %s", e, w)
	}
	valid(t, "ApiError", a.ErrorDTO())
}
func wait(t *testing.T, f *fixture, j api.Job) api.Job {
	t.Helper()
	valid(t, "Job", j)
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		v, e := f.j.Get(ctx, f.c.Principal, j.JobId)
		if e != nil {
			t.Fatal(e)
		}
		if v.Status != "queued" && v.Status != "running" {
			valid(t, "Job", v)
			if v.Result != nil {
				valid(t, "JobResult", v.Result)
			}
			return v
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("job timeout")
	return api.Job{}
}
func entities(t *testing.T, f *fixture, col string) []repository.Entity {
	t.Helper()
	s, e := f.r.Snapshot(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	out := []repository.Entity{}
	after := ""
	for {
		v, next := s.List(col, repository.ListOptions{After: after, Limit: 200})
		out = append(out, v...)
		if next == "" {
			break
		}
		after = next
	}
	if e = s.Err(); e != nil {
		t.Fatal(e)
	}
	for _, v := range out {
		valid(t, storage.Schemas[col], json.RawMessage(v.Value))
	}
	return out
}
func scan(t *testing.T, f *fixture) api.Job {
	t.Helper()
	j, e := f.s.ScanLibrary(ctx, f.c, api.ScanLibraryRequest{Body: api.ScanRequest{}})
	if e != nil {
		t.Fatal(e)
	}
	v := wait(t, f, j)
	if v.Status != "succeeded" {
		t.Fatalf("scan: %s %v", v.Status, v.Error)
	}
	return v
}
func revision(t *testing.T, f *fixture) string {
	t.Helper()
	s, e := f.r.Snapshot(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	return s.Revision()
}
func TestScanReconcile(t *testing.T) {
	f := setup(t, 2)
	scan(t, f)
	first := entities(t, f, storage.Tracks)
	if len(first) != 2 || len(entities(t, f, storage.Albums)) != 2 {
		t.Fatal("classification")
	}
	catalog := librarycatalog.New(librarycatalog.Options{Repository: f.r, Clock: func() time.Time { return fixed }})
	page, e := catalog.ListTracks(ctx, f.c, api.ListTracksRequest{})
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "TrackPage", page)
	if len(page.Items) != len(first) {
		t.Fatal("catalog unreadable")
	}
	f.c.RequestID = "rescan"
	scan(t, f)
	second := entities(t, f, storage.Tracks)
	for i := range first {
		if first[i].ID != second[i].ID {
			t.Fatal("duplicate")
		}
	}
	f.scanner.mu.Lock()
	f.scanner.songs = f.scanner.songs[1:]
	f.scanner.songs = append(f.scanner.songs, scanner.Song{Path: filepath.Join(f.dir, ".ux-metadata-working.copy.flac"), Title: "copy"})
	f.scanner.mu.Unlock()
	f.c.RequestID = "missing"
	scan(t, f)
	if len(entities(t, f, storage.Tracks)) != 2 || len(entities(t, f, storage.FileLocators)) != 1 {
		t.Fatal("missing reconciliation")
	}
}
func TestScanRestoresLocator(t *testing.T) {
	f := setup(t, 1)
	original := f.scanner.songs[0]
	scan(t, f)
	id := entities(t, f, storage.Tracks)[0].ID
	f.scanner.mu.Lock()
	f.scanner.songs = nil
	f.scanner.mu.Unlock()
	f.c.RequestID = "disappear"
	scan(t, f)
	f.scanner.mu.Lock()
	f.scanner.songs = []scanner.Song{original}
	f.scanner.mu.Unlock()
	f.c.RequestID = "return"
	scan(t, f)
	tracks := entities(t, f, storage.Tracks)
	if len(tracks) != 1 || tracks[0].ID != id || len(entities(t, f, storage.FileLocators)) != 1 {
		t.Fatal("identity not restored")
	}
}
func TestResultPageRef(t *testing.T) {
	f := setup(t, 2)
	j := scan(t, f)
	result, e := j.Result.AsScanResult()
	if e != nil {
		t.Fatal(e)
	}
	ref := result.AddedTrackIdsRef
	page, e := f.j.ListJobItems(ctx, f.c.Principal, j.JobId, api.JobItemQuery{Cursor: &ref.Cursor, SnapshotRevision: &ref.SnapshotRevision})
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "JobItemPage", page)
	if len(page.Items) != len(entities(t, f, storage.Tracks)) {
		t.Fatal("result items")
	}
}
func TestImportRetry(t *testing.T) {
	f := setup(t, 2)
	q := api.ImportLocalFilesRequest{Body: api.LocalFileImport{Purpose: "track", GrantIds: []string{"grant"}}}
	f.grants.kind = "file"
	f.grants.paths = []string{f.scanner.songs[0].Path, f.scanner.songs[1].Path}
	j, e := f.s.ImportLocalFiles(ctx, f.c, q)
	if e != nil {
		t.Fatal(e)
	}
	wait(t, f, j)
	rev := revision(t, f)
	same, e := f.s.ImportLocalFiles(ctx, f.c, q)
	if e != nil || same.JobId != j.JobId {
		t.Fatalf("retry %v", e)
	}
	valid(t, "Job", same)
	if revision(t, f) != rev {
		t.Fatal("replay committed")
	}
	q.Body.GrantIds = []string{"different"}
	_, e = f.s.ImportLocalFiles(ctx, f.c, q)
	code(t, e, "precondition_failed")
	q.Body.GrantIds = []string{"grant"}
	f.c.RequestID = "second"
	j, e = f.s.ImportLocalFiles(ctx, f.c, q)
	if e != nil {
		t.Fatal(e)
	}
	wait(t, f, j)
	if len(entities(t, f, storage.Tracks)) != 2 {
		t.Fatal("duplicate import")
	}
	for _, p := range []api.LocalFileImportPurpose{"lyrics", "artwork"} {
		q.Body.Purpose = p
		before := len(entities(t, f, storage.JobDefinitions))
		_, e = f.s.ImportLocalFiles(ctx, f.c, q)
		code(t, e, "capability_unavailable")
		if len(entities(t, f, storage.JobDefinitions)) != before {
			t.Fatal("accepted unsupported purpose")
		}
	}
}
func TestDeleteModes(t *testing.T) {
	for _, mode := range []api.TrackDeletionMode{"removeMembership", "trashLocalFile"} {
		t.Run(string(mode), func(t *testing.T) {
			f := setup(t, 3)
			scan(t, f)
			tracks := entities(t, f, storage.Tracks)
			ids := []string{}
			for _, tr := range tracks {
				ids = append(ids, tr.ID)
			}
			seed := repository.CommitRequest{ExpectedRevision: revision(t, f)}
			for _, id := range ids {
				seed.Entities = append(seed.Entities,
					repository.EntityChange{Collection: storage.TrackStatistics, ID: id, Value: raw(api.TrackStatistics{PlayCount: fmt.Sprint(len(ids))})},
					repository.EntityChange{Collection: storage.ArtworkAssociations, ID: id, Value: raw(api.ArtworkAssociation{ArtworkId: "shared-artwork", Renditions: []api.ArtworkRendition{}})})
			}
			if _, e := f.r.Commit(ctx, seed); e != nil {
				t.Fatal(e)
			}
			f.c.RequestID = "delete"
			q := api.DeleteTracksRequest{Body: api.TrackDeletion{Mode: mode, ExpectedRevision: "0", TrackIds: ids}}
			before := len(entities(t, f, storage.JobDefinitions))
			_, e := f.s.DeleteTracks(ctx, f.c, q)
			code(t, e, "revision_conflict")
			if len(entities(t, f, storage.JobDefinitions)) != before {
				t.Fatal("accepted stale delete")
			}
			q.Body.ExpectedRevision = revision(t, f)
			failed := f.scanner.songs[1].Path
			f.s.options.Files = remover{failed: failed}
			j, e := f.s.DeleteTracks(ctx, f.c, q)
			if e != nil {
				t.Fatal(e)
			}
			v := wait(t, f, j)
			remaining := 0
			if mode == "trashLocalFile" {
				remaining = 1
				if v.Status != "partiallySucceeded" {
					t.Fatal(v.Status)
				}
			}
			if len(entities(t, f, storage.Tracks)) != remaining {
				t.Fatal("entity deletion")
			}
			for _, song := range f.scanner.songs {
				_, e = os.Stat(song.Path)
				wantPresent := mode == "removeMembership" || song.Path == failed
				if (e == nil) != wantPresent {
					t.Fatal("file semantics")
				}
			}
			for _, col := range []string{storage.Albums, storage.Artists, storage.TrackStatistics, storage.ArtworkAssociations} {
				if len(entities(t, f, col)) != remaining {
					t.Fatal("related entity deletion", col)
				}
			}
			successes, failures := 0, 0
			for _, row := range entities(t, f, storage.JobItems) {
				if !strings.HasPrefix(row.ID, j.JobId+"/") {
					continue
				}
				var page api.JobItemPage
				if e = json.Unmarshal(row.Value, &page); e != nil {
					t.Fatal(e)
				}
				for _, item := range page.Items {
					valid(t, "JobItem", item)
					switch item.Status {
					case "succeeded":
						successes++
					case "failed":
						failures++
						if item.Error == nil || item.Error.Code != "permission_denied" {
							t.Fatal("untyped removal failure")
						}
					}
				}
			}
			if failures != remaining || successes != len(ids)-remaining {
				t.Fatal("partial result counts")
			}

		})
	}
}
func isBatch(q repository.CommitRequest) bool {
	if len(q.Jobs) == 0 || len(q.Receipts) == 0 {
		return false
	}
	for _, entity := range q.Entities {
		if entity.Collection == storage.JobItems {
			return true
		}
	}
	return false
}
func TestJobCancellation(t *testing.T) {
	f := setup(t, 201)
	entered := make(chan struct{})
	release := make(chan struct{})
	var count int
	f.r.hook = func(q repository.CommitRequest) error {
		if isBatch(q) {
			count++
			if count == 2 {
				close(entered)
				<-release
			}
		}
		return nil
	}
	j, e := f.s.ScanLibrary(ctx, f.c, api.ScanLibraryRequest{})
	if e != nil {
		t.Fatal(e)
	}
	select {
	case <-entered:
	case <-time.After(15 * time.Second):
		t.Fatal("batch timeout")
	}
	cancelled, e := f.j.Cancel(ctx, f.c.Principal, j.JobId)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "Job", cancelled)
	close(release)
	f.j.Close()
	if len(entities(t, f, storage.Tracks)) != 200 {
		t.Fatal("uncommitted batch leaked")
	}
	if len(entities(t, f, storage.FileLocators)) != 200 {
		t.Fatal("orphan locator")
	}
	if len(entities(t, f, storage.JobItems)) != 1 {
		t.Fatal("orphan page")
	}
}
func TestAtomicity(t *testing.T) {
	f := setup(t, 2)
	f.r.hook = func(q repository.CommitRequest) error {
		if isBatch(q) {
			return errors.New("injected commit failure")
		}
		return nil
	}
	j, e := f.s.ScanLibrary(ctx, f.c, api.ScanLibraryRequest{})
	if e != nil {
		t.Fatal(e)
	}
	v := wait(t, f, j)
	if v.Status != "failed" {
		t.Fatal(v.Status)
	}
	for _, col := range []string{storage.Tracks, storage.Albums, storage.Artists, storage.FileLocators, storage.FileProvenance, storage.JobItems} {
		if len(entities(t, f, col)) != 0 {
			t.Fatal("partial batch", col)
		}
	}
	s, e := f.r.Snapshot(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if _, ok := s.Receipt(fmt.Sprintf("libraryjobs:batch:%s:%020d", j.JobId, 0)); ok {
		t.Fatal("orphan receipt")
	}
	changes, _ := s.ChangeLog("0", 200)
	if len(changes) != 3 || slices.ContainsFunc(changes, func(c repository.ChangeLogEntry) bool {
		return c.Collection != storage.JobDefinitions || c.ID != j.JobId || c.Delete
	}) {
		t.Fatal("orphan changes")
	}
}

func TestCommittedBatchEnvelope(t *testing.T) {
	f := setup(t, 201)
	scan(t, f)
	f.r.mu.Lock()
	batches := append([]repository.CommitRequest(nil), f.r.batches...)
	f.r.mu.Unlock()
	wantBatches := (len(f.scanner.songs) + 199) / 200
	if len(batches) != wantBatches {
		t.Fatal("batch count", len(batches))
	}
	snap, e := f.r.Snapshot(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer snap.Close()
	for _, batch := range batches {
		if len(batch.Entities) != len(batch.ChangeLog) || len(batch.Jobs) != 1 {
			t.Fatal("incomplete envelope")
		}
		for i, change := range batch.Entities {
			logged := batch.ChangeLog[i]
			if change.Collection != logged.Collection || change.ID != logged.ID || change.Delete != logged.Delete || string(change.Value) != string(logged.Value) {
				t.Fatal("changelog differs")
			}
		}
		for _, receipt := range batch.Receipts {
			saved, ok := snap.Receipt(receipt.Key)
			if !ok || string(saved.Response) != string(receipt.Response) {
				t.Fatal("missing receipt")
			}
		}
		for _, change := range batch.Entities {
			if change.Collection == storage.JobItems {
				var page api.JobItemPage
				if e = json.Unmarshal(change.Value, &page); e != nil {
					t.Fatal(e)
				}
				if len(page.Items) > 200 {
					t.Fatal("oversized batch")
				}
				valid(t, "JobItemPage", page)
			}
		}
	}
}
func TestAtomicitySecondBatch(t *testing.T) {
	f := setup(t, 201)
	var count int
	f.r.hook = func(q repository.CommitRequest) error {
		if isBatch(q) {
			count++
			if count == 2 {
				return errors.New("injected second commit failure")
			}
		}
		return nil
	}
	j, e := f.s.ScanLibrary(ctx, f.c, api.ScanLibraryRequest{})
	if e != nil {
		t.Fatal(e)
	}
	v := wait(t, f, j)
	if v.Status != "failed" {
		t.Fatal(v.Status)
	}
	for _, col := range []string{storage.Tracks, storage.FileLocators, storage.FileProvenance} {
		if len(entities(t, f, col)) != 200 {
			t.Fatal("partial batch", col)
		}
	}
	if len(entities(t, f, storage.JobItems)) != 1 {
		t.Fatal("orphan page")
	}
	snap, e := f.r.Snapshot(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer snap.Close()
	for batch := 0; batch < 2; batch++ {
		_, ok := snap.Receipt(fmt.Sprintf("libraryjobs:batch:%s:%020d", j.JobId, batch*200))
		if ok != (batch == 0) {
			t.Fatal("receipt atomicity")
		}
	}
}
func TestConflictRetry(t *testing.T) {
	for _, persistent := range []bool{false, true} {
		t.Run(fmt.Sprint(persistent), func(t *testing.T) {
			f := setup(t, 2)
			var attempts int
			f.r.hook = func(q repository.CommitRequest) error {
				if isBatch(q) {
					attempts++
					if persistent || attempts == 1 {
						return repository.ErrRevisionConflict
					}
				}
				return nil
			}
			j, e := f.s.ScanLibrary(ctx, f.c, api.ScanLibraryRequest{})
			if e != nil {
				t.Fatal(e)
			}
			v := wait(t, f, j)
			want := "succeeded"
			if persistent {
				want = "failed"
				if attempts != 8 {
					t.Fatal("unbounded retry", attempts)
				}
				if v.Error == nil || v.Error.Code != "resource_busy" {
					t.Fatal(v.Error)
				}
			}
			if string(v.Status) != want {
				t.Fatal(v.Status)
			}
		})
	}
}
func TestConcurrentImportRetry(t *testing.T) {
	f := setup(t, 1)
	f.grants.kind = "file"
	f.grants.paths = []string{f.scanner.songs[0].Path}
	q := api.ImportLocalFilesRequest{Body: api.LocalFileImport{Purpose: "track", GrantIds: []string{"grant"}}}
	const calls = 8
	results := make(chan api.Job, calls)
	errs := make(chan error, calls)
	var wg sync.WaitGroup
	for i := 0; i < calls; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); j, e := f.s.ImportLocalFiles(ctx, f.c, q); results <- j; errs <- e }()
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
	var job api.Job
	for j := range results {
		valid(t, "Job", j)
		if id != "" && id != j.JobId {
			t.Fatal("duplicate accepted job")
		}
		id = j.JobId
		job = j
	}
	wait(t, f, job)
	if len(entities(t, f, storage.JobDefinitions)) != 1 {
		t.Fatal("duplicate job")
	}
}

type failingGrants struct{ err error }

func (g failingGrants) ResolveGrant(context.Context, application.Caller, api.GrantId) ([]string, api.FileGrantKind, error) {
	return nil, "", g.err
}
func TestAdmissionRules(t *testing.T) {
	f := setup(t, 1)
	q := api.ScanLibraryRequest{Body: api.ScanRequest{GrantIds: &[]string{"unknown"}}}
	for _, e := range []*apicore.APIError{apicore.NotFound(), apicore.PreconditionFailed()} {
		f.s.options.Grants = failingGrants{e}
		_, got := f.s.ScanLibrary(ctx, f.c, q)
		if got != e {
			t.Fatalf("grant error lost: %v", got)
		}
	}
	f.c.RequestID = ""
	_, e := f.s.ScanLibrary(ctx, f.c, api.ScanLibraryRequest{})
	code(t, e, "invalid_request")
	remote := application.Caller{Principal: apicore.DevicePrincipal("dev_remote", apicore.ScopeSet{"library.write": {}}), RequestID: "remote"}
	_, e = f.s.ScanLibrary(ctx, remote, q)
	code(t, e, "permission_denied")
	_, e = f.s.DeleteTracks(ctx, remote, api.DeleteTracksRequest{Body: api.TrackDeletion{TrackIds: []string{}, Mode: "trashLocalFile", ExpectedRevision: revision(t, f)}})
	code(t, e, "permission_denied")
	if len(entities(t, f, storage.JobDefinitions)) != 0 {
		t.Fatal("admitted invalid request")
	}
}

func TestRepositoryRollback(t *testing.T) {
	for _, point := range []repository.CrashPoint{repository.AfterEntities, repository.AfterChangeLog, repository.AfterReceipts, repository.AfterJobs} {
		t.Run(string(point), func(t *testing.T) {
			var armed atomic.Bool
			f := setupWithOptions(t, 2, repository.Options{CrashHook: func(p repository.CrashPoint) error {
				if p == point && armed.CompareAndSwap(true, false) {
					return errors.New("injected transaction failure")
				}
				return nil
			}})
			f.r.hook = func(q repository.CommitRequest) error {
				if isBatch(q) {
					armed.Store(true)
				}
				return nil
			}
			j, e := f.s.ScanLibrary(ctx, f.c, api.ScanLibraryRequest{})
			if e != nil {
				t.Fatal(e)
			}
			v := wait(t, f, j)
			if v.Status != "failed" {
				t.Fatal(v.Status)
			}
			for _, col := range []string{storage.Tracks, storage.Albums, storage.Artists, storage.FileLocators, storage.FileProvenance, storage.JobItems} {
				if len(entities(t, f, col)) != 0 {
					t.Fatal("transaction leaked", col)
				}
			}
			snap, e := f.r.Snapshot(ctx)
			if e != nil {
				t.Fatal(e)
			}
			defer snap.Close()
			if _, ok := snap.Receipt(fmt.Sprintf("libraryjobs:batch:%s:%020d", j.JobId, 0)); ok {
				t.Fatal("receipt survived rollback")
			}
			changes, _ := snap.ChangeLog("0", 200)
			if len(changes) != 3 || slices.ContainsFunc(changes, func(c repository.ChangeLogEntry) bool {
				return c.Collection != storage.JobDefinitions || c.ID != j.JobId || c.Delete
			}) {
				t.Fatal("changes survived rollback")
			}
			var def api.JobDefinition
			b, _ := snap.Get(storage.JobDefinitions, j.JobId)
			if json.Unmarshal(b, &def) != nil || def.ItemPages != 0 {
				t.Fatal("definition survived rollback")
			}
		})
	}
}

func TestProductionScanner(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{".ux-metadata-working.copy.flac", ".ux-metadata-backup-copy.flac", "unsupported.txt"} {
		if e := os.WriteFile(filepath.Join(dir, name), nil, 0600); e != nil {
			t.Fatal(e)
		}
	}
	songs, e := (ProductionScanner{}).Scan(ctx, []string{dir})
	if e != nil {
		t.Fatal(e)
	}
	if len(songs) != 0 {
		t.Fatal("transaction copy scanned")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, e = (ProductionScanner{}).Scan(cancelled, []string{dir})
	if !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	_, e = (ProductionScanner{}).Scan(ctx, []string{filepath.Join(dir, "absent")})
	if !errors.Is(e, os.ErrNotExist) {
		t.Fatal(e)
	}
}
