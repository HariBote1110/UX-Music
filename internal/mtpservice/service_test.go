package mtpservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/libraryjobs"
	"ux-music-sidecar/internal/platformservice"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

var _ GrantResolver = (*platformservice.Service)(nil)
var _ LibraryImporter = (*libraryjobs.Service)(nil)
var ctx = context.Background()

func ptr[T any](v T) *T { return &v }

var schemaOnce sync.Once
var schemaDoc *openapi3.T
var schemaErr error

func valid(t *testing.T, name string, v any) {
	t.Helper()
	schemaOnce.Do(func() { schemaDoc, schemaErr = openapi3.NewLoader().LoadFromFile("../../api/openapi.yaml") })
	if schemaErr != nil {
		t.Fatal(schemaErr)
	}
	var x any
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(b, &x); e != nil {
		t.Fatal(e)
	}
	if e = schemaDoc.Components.Schemas[name].Value.VisitJSON(x); e != nil {
		t.Fatalf("%s: %v\n%s", name, e, b)
	}
}

func code(t *testing.T, e error, want string) {
	t.Helper()
	var a *apicore.APIError
	if !errors.As(e, &a) || a.Code != want {
		t.Fatalf("got %v, want %s", e, want)
	}
	valid(t, "ApiError", a.ErrorDTO())
}
func must[T any](t *testing.T, v T, e error) T {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
	return v
}

type fakeBackend struct {
	storages      []api.MtpStorage
	mu            sync.Mutex
	connected     bool
	tree          map[string]api.MtpEntry
	data          map[string][]byte
	entered       chan struct{}
	release       chan struct{}
	failAfter     int
	transfers     int
	blockAt       int
	downloadPaths []string
}

func fake() *fakeBackend {
	return &fakeBackend{connected: true, tree: map[string]api.MtpEntry{}, data: map[string][]byte{}, failAfter: -1}
}
func (f *fakeBackend) check() error {
	if !f.connected {
		return ErrDisconnected
	}
	return nil
}
func (f *fakeBackend) Devices(context.Context) ([]api.MtpDevice, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.connected {
		return []api.MtpDevice{}, nil
	}
	return []api.MtpDevice{{DeviceId: "dev_mtp", DisplayName: "Player", Connected: true, Manufacturer: ptr("Maker"), Model: ptr("Model"), DeviceVersion: ptr("1"), SerialNumber: ptr("Serial"), Product: ptr("Product")}}, nil
}
func (f *fakeBackend) Open(context.Context, string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.check()
}
func (f *fakeBackend) Close(context.Context, string) error { return nil }
func (f *fakeBackend) Eject(context.Context, string) error { return nil }
func (f *fakeBackend) Storages(context.Context, string) ([]api.MtpStorage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e := f.check(); e != nil {
		return nil, e
	}
	if f.storages != nil {
		return append([]api.MtpStorage{}, f.storages...), nil
	}
	return []api.MtpStorage{{StorageId: "s1", DisplayName: "Memory", Capacity: "10000", FreeBytes: "9000"}}, nil
}
func (f *fakeBackend) Entries(_ context.Context, _, storage, parent string) ([]api.MtpEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e := f.check(); e != nil {
		return nil, e
	}
	out := []api.MtpEntry{}
	for _, v := range f.tree {
		p := ""
		if v.ParentEntryId != nil {
			p = *v.ParentEntryId
		}
		if v.StorageId == storage && p == parent {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].EntryId < out[j].EntryId })
	return out, nil
}
func (f *fakeBackend) add(storage, parent, name string, folder bool, data []byte) api.MtpEntry {
	id := path.Join("/", parent, name)
	v := api.MtpEntry{EntryId: id, StorageId: storage, Name: name, Kind: "file", ByteSize: ptr(fmt.Sprint(len(data)))}
	if parent != "" {
		v.ParentEntryId = ptr(parent)
	}
	if folder {
		v.Kind = "directory"
		v.ByteSize = nil
	}
	f.tree[id] = v
	f.data[id] = data
	return v
}
func (f *fakeBackend) Mkdir(_ context.Context, _, storage, parent, name string) (api.MtpEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e := f.check(); e != nil {
		return api.MtpEntry{}, e
	}
	return f.add(storage, parent, name, true, nil), nil
}
func (f *fakeBackend) Delete(_ context.Context, _, id string, recursive bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e := f.check(); e != nil {
		return e
	}
	for k, v := range f.tree {
		if v.ParentEntryId != nil && *v.ParentEntryId == id && !recursive {
			return apicore.PreconditionFailed()
		}
		if k == id || recursive && len(k) > len(id) && k[:len(id)+1] == id+"/" {
			delete(f.tree, k)
			delete(f.data, k)
		}
	}
	return nil
}
func (f *fakeBackend) transfer(c context.Context) error {
	f.mu.Lock()
	var entered, release chan struct{}
	if f.transfers == f.blockAt {
		entered, release = f.entered, f.release
		f.entered = nil
	}
	f.mu.Unlock()
	if entered != nil {
		close(entered)
		select {
		case <-release:
		case <-c.Done():
			return c.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if e := f.check(); e != nil {
		return e
	}
	if f.failAfter >= 0 && f.transfers >= f.failAfter {
		f.connected = false
		return ErrDisconnected
	}
	f.transfers++
	return nil
}
func (f *fakeBackend) Upload(c context.Context, _, storage, local, destination string) error {
	if e := f.transfer(c); e != nil {
		return e
	}
	b, e := os.ReadFile(local)
	if e != nil {
		return e
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.add(storage, path.Dir(destination), path.Base(destination), false, b)
	return nil
}
func (f *fakeBackend) Download(c context.Context, _, id, destination string) error {
	f.mu.Lock()
	f.downloadPaths = append(f.downloadPaths, destination)
	f.mu.Unlock()
	if e := os.WriteFile(destination, []byte("partial"), 0600); e != nil {
		return e
	}
	if e := f.transfer(c); e != nil {
		return e
	}
	f.mu.Lock()
	b := append([]byte(nil), f.data[id]...)
	f.mu.Unlock()
	return os.WriteFile(destination, b, 0600)
}

type grants struct {
	paths   map[string][]string
	kinds   map[string]api.FileGrantKind
	mu      sync.Mutex
	imports []api.ImportLocalFilesRequest
}

func (g *grants) ResolveGrant(_ context.Context, _ application.Caller, id api.GrantId) ([]string, api.FileGrantKind, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	p, ok := g.paths[id]
	if !ok {
		return nil, "", apicore.NotFound()
	}
	return append([]string(nil), p...), g.kinds[id], nil
}
func (g *grants) IssueFileGrant(_ context.Context, _ application.Caller, p []string) (api.GrantId, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.paths["written"] = append([]string(nil), p...)
	g.kinds["written"] = "file"
	return "written", nil
}
func (g *grants) ImportLocalFiles(_ context.Context, _ application.Caller, r api.ImportLocalFilesRequest) (api.Job, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.imports = append(g.imports, r)
	return api.Job{}, nil
}

type fixture struct {
	s       *Service
	r       repository.Repository
	j       *jobs.Service
	b       *fakeBackend
	g       *grants
	c       application.Caller
	session api.MtpSession
	dir     string
}

func setup(t *testing.T) *fixture {
	t.Helper()
	r, e := repository.Open(t.TempDir(), repository.Options{})
	if e != nil {
		t.Fatal(e)
	}
	_, e = r.Commit(ctx, repository.CommitRequest{ExpectedRevision: "0", Entities: []repository.EntityChange{{Collection: storage.LocalIdentity, ID: storage.SingletonID, Value: []byte(`{"deviceId":"dev_host"}`)}}})
	if e != nil {
		t.Fatal(e)
	}
	j, e := jobs.New(r, nil)
	if e != nil {
		t.Fatal(e)
	}
	f := &fixture{r: r, j: j, b: fake(), g: &grants{paths: map[string][]string{}, kinds: map[string]api.FileGrantKind{}}, c: application.Caller{Principal: apicore.LocalPrincipal(), RequestID: "open"}, dir: t.TempDir()}
	now := time.Now().UTC().Truncate(time.Second)
	f.s = New(Options{Repository: r, Jobs: j, Backend: f.b, Grants: f.g, Issuer: f.g, Importer: f.g, Clock: func() time.Time { return now }})
	t.Cleanup(func() { j.Close(); r.Close() })
	v, e := f.s.OpenMtpSession(ctx, f.c, api.OpenMtpSessionRequest{Body: api.MtpSessionCreate{DeviceId: "dev_mtp"}})
	f.session = must(t, v, e)
	valid(t, "MtpSession", f.session)
	return f
}
func (f *fixture) caller(id string) application.Caller { c := f.c; c.RequestID = id; return c }
func (f *fixture) seed(t *testing.T, n int) {
	t.Helper()
	snap, e := f.r.Snapshot(ctx)
	if e != nil {
		t.Fatal(e)
	}
	rev := snap.Revision()
	snap.Close()
	q := repository.CommitRequest{ExpectedRevision: rev}
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("song%d.flac", i)
		p := filepath.Join(f.dir, name)
		if e = os.WriteFile(p, []byte(name), 0600); e != nil {
			t.Fatal(e)
		}
		id := fmt.Sprintf("t%d", i)
		var v api.Track
		if e := json.Unmarshal([]byte(`{"id":"placeholder","title":"Song","revision":"1","artists":[],"source":{"kind":"file"},"metadata":{"albumArtistText":"Artist","artistText":"Artist","composerText":"","composers":[],"genreText":"","genres":[],"originalTechnicalMetadata":{"format":"flac","formatLabel":"FLAC"}},"statistics":{"playCount":"0","skipCount":"0"},"availability":{"localAudio":true,"playable":true,"remoteDeviceIds":[],"state":"local","revision":"1"}}`), &v); e != nil {
			t.Fatal(e)
		}
		v.Id = id
		v.Title = name
		valid(t, "Track", v)
		b, _ := json.Marshal(v)
		q.Entities = append(q.Entities, repository.EntityChange{Collection: storage.Tracks, ID: id, Value: b}, repository.EntityChange{Collection: storage.FileLocators, ID: id, Value: []byte(fmt.Sprintf(`{"path":%q}`, p))})
		f.g.paths["input"] = append(f.g.paths["input"], p)
	}
	f.g.kinds["input"] = "file"
	if _, e = f.r.Commit(ctx, q); e != nil {
		t.Fatal(e)
	}
}
func (f *fixture) wait(t *testing.T, id string) api.Job {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		j, e := f.j.Get(ctx, f.c.Principal, id)
		if e != nil {
			t.Fatal(e)
		}
		if j.Status != "queued" && j.Status != "running" && j.Status != "cancelling" {
			valid(t, "Job", j)
			snap, err := f.r.Snapshot(ctx)
			if err != nil {
				t.Fatal(err)
			}
			b, ok := snap.Get(storage.JobDefinitions, id)
			snap.Close()
			var def api.JobDefinition
			if !ok || json.Unmarshal(b, &def) != nil {
				t.Fatal("missing definition")
			}
			valid(t, "JobDefinition", def)
			return j
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("job timed out")
	return api.Job{}
}
func (f *fixture) items(t *testing.T, id string) []api.JobItem {
	t.Helper()
	v, e := f.j.ListJobItems(ctx, f.c.Principal, id, api.JobItemQuery{})
	v = must(t, v, e)
	valid(t, "JobItemPage", v)
	for _, x := range v.Items {
		valid(t, "JobItem", x)
	}
	return v.Items
}
func (f *fixture) plan(t *testing.T, r api.MtpTransferPlanCreate) api.Job {
	t.Helper()
	r.SessionId = f.session.SessionId
	v, e := f.s.PlanMtpTransfer(ctx, f.caller("plan-"+fmt.Sprint(time.Now().UnixNano())), api.PlanMtpTransferRequest{Body: r})
	v = must(t, v, e)
	valid(t, "Job", v)
	return f.wait(t, v.JobId)
}
func uploadRequest() api.MtpTransferPlanCreate {
	return api.MtpTransferPlanCreate{Direction: "upload", DuplicatePolicy: "rename", GrantIds: &[]string{"input"}, PreserveHierarchy: true}
}
func TestDeviceListing(t *testing.T) {
	f := setup(t)
	d, e := f.s.ListMtpDevices(ctx, f.c, api.ListMtpDevicesRequest{})
	d = must(t, d, e)
	valid(t, "MtpDevicePage", d)
	if len(d.Items) != 1 || d.Items[0].SerialNumber == nil || d.Items[0].Product == nil || d.Items[0].Manufacturer == nil || d.Items[0].DeviceVersion == nil || d.Items[0].Model == nil {
		t.Fatal(d)
	}
	st, e := f.s.ListMtpStorages(ctx, f.c, api.ListMtpStoragesRequest{Path: api.ListMtpStoragesPath{Id: f.session.SessionId}})
	st = must(t, st, e)
	valid(t, "MtpStoragePage", st)
	for _, name := range []string{"a", "b"} {
		f.b.Mkdir(ctx, "dev_mtp", "s1", "", name)
	}
	q := api.ListMtpEntriesRequest{Path: api.ListMtpEntriesPath{Id: f.session.SessionId}, Query: &api.ListMtpEntriesQuery{StorageId: ptr("s1"), Limit: ptr(1)}}
	p, e := f.s.ListMtpEntries(ctx, f.c, q)
	p = must(t, p, e)
	valid(t, "MtpEntryPage", p)
	if len(p.Items) != 1 || p.NextCursor == nil {
		t.Fatal(p)
	}
	q.Query.Cursor = p.NextCursor
	p2, e := f.s.ListMtpEntries(ctx, f.c, q)
	p2 = must(t, p2, e)
	valid(t, "MtpEntryPage", p2)
	if p2.Items[0].EntryId == p.Items[0].EntryId {
		t.Fatal("repeated entry")
	}
	v, e := f.s.CreateMtpDirectory(ctx, f.caller("mkdir"), api.CreateMtpDirectoryRequest{Path: api.CreateMtpDirectoryPath{Id: f.session.SessionId}, Body: api.MtpDirectoryCreate{StorageId: "s1", Name: "c"}})
	valid(t, "MtpEntry", must(t, v, e))
	_, e = f.s.ListMtpEntries(ctx, f.c, q)
	code(t, e, "cursor_expired")
}
func TestSessionLifecycle(t *testing.T) {
	f := setup(t)
	v, e := f.s.OpenMtpSession(ctx, f.caller("open2"), api.OpenMtpSessionRequest{Body: api.MtpSessionCreate{DeviceId: "dev_mtp"}})
	v = must(t, v, e)
	if v.SessionId != f.session.SessionId {
		t.Fatal("duplicate session")
	}
	remote := f.c
	remote.Principal.Kind = apicore.Device
	_, e = f.s.ListMtpDevices(ctx, remote, api.ListMtpDevicesRequest{})
	code(t, e, "permission_denied")
	f.b.mu.Lock()
	f.b.connected = false
	f.b.mu.Unlock()
	_, e = f.s.ListMtpStorages(ctx, f.c, api.ListMtpStoragesRequest{Path: api.ListMtpStoragesPath{Id: v.SessionId}})
	code(t, e, "not_found")
	f.b.mu.Lock()
	f.b.connected = true
	f.b.mu.Unlock()
	_, e = f.s.ListMtpEntries(ctx, f.c, api.ListMtpEntriesRequest{Path: api.ListMtpEntriesPath{Id: v.SessionId}})
	code(t, e, "not_found")
	v, e = f.s.OpenMtpSession(ctx, f.caller("reopen"), api.OpenMtpSessionRequest{Body: api.MtpSessionCreate{DeviceId: "dev_mtp"}})
	v = must(t, v, e)
	closed, e := f.s.CloseMtpSession(ctx, f.caller("close"), api.CloseMtpSessionRequest{Path: api.CloseMtpSessionPath{Id: v.SessionId}, Body: api.MtpSessionIdRequest{Id: v.SessionId}})
	valid(t, "MutationReceipt", must(t, closed, e))
	v, e = f.s.OpenMtpSession(ctx, f.caller("reopen2"), api.OpenMtpSessionRequest{Body: api.MtpSessionCreate{DeviceId: "dev_mtp"}})
	v = must(t, v, e)
	out, e := f.s.EjectMtpDevice(ctx, f.caller("eject"), api.EjectMtpDeviceRequest{Path: api.EjectMtpDevicePath{Id: v.SessionId}, Body: api.MtpSessionIdRequest{Id: v.SessionId}})
	valid(t, "MutationReceipt", must(t, out, e))
}
func TestTransferPlan(t *testing.T) {
	f := setup(t)
	f.seed(t, 1)
	p := f.plan(t, uploadRequest())
	if p.Status != "succeeded" {
		t.Fatal(p)
	}
	items := f.items(t, p.JobId)
	if len(items) != 1 {
		t.Fatal(items)
	}
	r, e := items[0].Result.AsMtpPlanItemResult()
	r = must(t, r, e)
	if r.TrackId == nil || r.AssetId == nil {
		t.Fatal(r)
	}
	for _, tc := range []struct{ name, path, reason string }{{"unmatched", "other.flac", "noLibraryMatch"}, {"missing", "absent.flac", "missingLocalFile"}, {"unsupported", "song.xyz", "unsupportedFormat"}} {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(f.dir, tc.path)
			if tc.name != "missing" {
				os.WriteFile(p, []byte("x"), 0600)
			}
			f.g.paths["input"] = []string{p}
			j := f.plan(t, uploadRequest())
			it := f.items(t, j.JobId)
			r, e := it[0].Result.AsMtpPlanItemResult()
			r = must(t, r, e)
			if r.UnmatchedReason == nil || string(*r.UnmatchedReason) != tc.reason {
				t.Fatalf("%+v", r)
			}
		})
	}
}
func TestUploadDownload(t *testing.T) {
	f := setup(t)
	f.seed(t, 2)
	p := f.plan(t, uploadRequest())
	j, e := f.s.TransferMtpFiles(ctx, f.caller("upload"), api.TransferMtpFilesRequest{Body: api.MtpTransferCreate{PlanningJobId: p.JobId}})
	j = must(t, j, e)
	if v := f.wait(t, j.JobId); v.Status != "succeeded" {
		t.Fatal(v)
	}
	it := f.items(t, j.JobId)
	if len(it) != 2 {
		t.Fatal(it)
	}
	f.b.mu.Lock()
	ids := []string{}
	for id, e := range f.b.tree {
		if e.Kind == "file" {
			ids = append(ids, id)
			if path.Dir(id) != "/Music/Artist/Unknown Album" {
				t.Fatal(id)
			}
		}
	}
	f.b.mu.Unlock()
	p = f.plan(t, api.MtpTransferPlanCreate{Direction: "download", DuplicatePolicy: "rename", EntryIds: &ids})
	out := t.TempDir()
	f.g.paths["output"] = []string{out}
	f.g.kinds["output"] = "directory"
	j, e = f.s.TransferMtpFiles(ctx, f.caller("download"), api.TransferMtpFilesRequest{Body: api.MtpTransferCreate{PlanningJobId: p.JobId, OutputGrantId: ptr("output")}})
	j = must(t, j, e)
	if v := f.wait(t, j.JobId); v.Status != "succeeded" {
		t.Fatal(v)
	}
	f.items(t, j.JobId)
	f.g.mu.Lock()
	defer f.g.mu.Unlock()
	if len(f.g.imports) != 1 || f.g.imports[0].Body.Purpose != "track" || len(f.g.paths["written"]) != 2 {
		t.Fatal(f.g.imports)
	}
	valid(t, "ImportLocalFilesRequest", f.g.imports[0])
	for _, p := range f.g.paths["written"] {
		b, e := os.ReadFile(p)
		if e != nil || string(b) != filepath.Base(p) {
			t.Fatalf("%s %s %v", p, b, e)
		}
	}
}
func TestTransferInterruption(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		t.Run(fmt.Sprint(cancel), func(t *testing.T) {
			f := setup(t)
			f.seed(t, 3)
			p := f.plan(t, uploadRequest())
			f.b.mu.Lock()
			f.b.failAfter = 1
			if cancel {
				f.b.failAfter = -1
				f.b.blockAt = 1
				f.b.entered = make(chan struct{})
				f.b.release = make(chan struct{})
			}
			entered := f.b.entered
			f.b.mu.Unlock()
			j, e := f.s.TransferMtpFiles(ctx, f.caller("upload"), api.TransferMtpFilesRequest{Body: api.MtpTransferCreate{PlanningJobId: p.JobId}})
			j = must(t, j, e)
			if cancel {
				select {
				case <-entered:
				case <-time.After(10 * time.Second):
					t.Fatal("transfer did not enter")
				}
				_, e = f.s.EjectMtpDevice(ctx, f.caller("busy"), api.EjectMtpDeviceRequest{Path: api.EjectMtpDevicePath{Id: f.session.SessionId}, Body: api.MtpSessionIdRequest{Id: f.session.SessionId}})
				code(t, e, "resource_busy")
				_, e = f.s.ListMtpStorages(ctx, f.c, api.ListMtpStoragesRequest{Path: api.ListMtpStoragesPath{Id: f.session.SessionId}})
				if e != nil {
					t.Fatal(e)
				}
				_, e = f.j.Cancel(ctx, f.c.Principal, j.JobId)
				if e != nil {
					t.Fatal(e)
				}
			}
			done := f.wait(t, j.JobId)
			items := f.items(t, j.JobId)
			if !cancel {
				if done.Status != "failed" || len(items) != 3 || items[0].Status != "succeeded" || items[1].Status != "failed" || items[2].Status != "failed" {
					t.Fatalf("%s %+v", done.Status, items)
				}
			} else if done.Status != "cancelled" || len(items) != 1 || items[0].Status != "succeeded" {
				t.Fatal(done)
			}
		})
	}
}

func (f *fixture) storedPlan(t *testing.T, id string) acceptedInput {
	t.Helper()
	snap, e := f.r.Snapshot(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer snap.Close()
	b, ok := snap.Get(storage.JobDefinitions, id)
	var d api.JobDefinition
	var in acceptedInput
	if !ok || json.Unmarshal(b, &d) != nil || json.Unmarshal(raw(d.Input), &in) != nil {
		t.Fatal("missing plan")
	}
	return in
}
func TestTransferPlanPolicies(t *testing.T) {
	for _, policy := range []string{"skip", "overwrite", "rename"} {
		t.Run(policy, func(t *testing.T) {
			f := setup(t)
			f.seed(t, 1)
			folder, _ := f.b.Mkdir(ctx, "dev_mtp", "s1", "", "Music")
			f.b.mu.Lock()
			existing := f.b.add("s1", folder.EntryId, "song0.flac", false, []byte("old"))
			f.b.mu.Unlock()
			q := uploadRequest()
			q.PreserveHierarchy = false
			q.DuplicatePolicy = api.MtpTransferPlanCreateDuplicatePolicy(policy)
			j := f.plan(t, q)
			in := f.storedPlan(t, j.JobId)
			p := in.Files[0]
			switch policy {
			case "skip":
				if p.Item.Status != "skipped" || p.Item.Error == nil {
					t.Fatal(p)
				}
			case "overwrite":
				if p.Overwrite != existing.EntryId || p.Destination != "/Music/song0.flac" {
					t.Fatal(p)
				}
			case "rename":
				if p.Destination != "/Music/song0 (2).flac" {
					t.Fatal(p)
				}
			}
			v, e := f.s.TransferMtpFiles(ctx, f.caller("transfer"), api.TransferMtpFilesRequest{Body: api.MtpTransferCreate{PlanningJobId: j.JobId}})
			v = must(t, v, e)
			if done := f.wait(t, v.JobId); done.Status != "succeeded" {
				t.Fatal(done)
			}
			f.items(t, v.JobId)
			f.b.mu.Lock()
			defer f.b.mu.Unlock()
			switch policy {
			case "skip":
				if string(f.b.data[existing.EntryId]) != "old" {
					t.Fatal("skip wrote bytes")
				}
			case "overwrite":
				if string(f.b.data[existing.EntryId]) != "song0.flac" {
					t.Fatal(f.b.data)
				}
			case "rename":
				if string(f.b.data["/Music/song0 (2).flac"]) != "song0.flac" || string(f.b.data[existing.EntryId]) != "old" {
					t.Fatal(f.b.data)
				}
			}
		})
	}
	t.Run("ambiguous", func(t *testing.T) {
		f := setup(t)
		f.seed(t, 1)
		snap, e := f.r.Snapshot(ctx)
		if e != nil {
			t.Fatal(e)
		}
		track, _ := snap.Get(storage.Tracks, "t0")
		locator, _ := snap.Get(storage.FileLocators, "t0")
		rev := snap.Revision()
		snap.Close()
		var v api.Track
		json.Unmarshal(track, &v)
		v.Id = "t_other"
		_, e = f.r.Commit(ctx, repository.CommitRequest{ExpectedRevision: rev, Entities: []repository.EntityChange{{Collection: storage.Tracks, ID: v.Id, Value: raw(v)}, {Collection: storage.FileLocators, ID: v.Id, Value: locator}}})
		if e != nil {
			t.Fatal(e)
		}
		j := f.plan(t, uploadRequest())
		items := f.items(t, j.JobId)
		result, e := items[0].Result.AsMtpPlanItemResult()
		result = must(t, result, e)
		if result.UnmatchedReason == nil || *result.UnmatchedReason != "ambiguousLibraryMatch" {
			t.Fatal(result)
		}
	})
}
func TestDownloadInterruption(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		t.Run(fmt.Sprint(cancel), func(t *testing.T) {
			f := setup(t)
			ids := []string{}
			f.b.mu.Lock()
			for i := 0; i < 3; i++ {
				v := f.b.add("s1", "", fmt.Sprintf("song%d.flac", i), false, []byte(fmt.Sprint(i)))
				ids = append(ids, v.EntryId)
			}
			f.b.mu.Unlock()
			p := f.plan(t, api.MtpTransferPlanCreate{Direction: "download", DuplicatePolicy: "overwrite", EntryIds: &ids})
			out := t.TempDir()
			f.g.paths["output"] = []string{out}
			f.g.kinds["output"] = "directory"
			f.b.mu.Lock()
			if cancel {
				f.b.blockAt = 1
				f.b.entered = make(chan struct{})
				f.b.release = make(chan struct{})
			} else {
				f.b.failAfter = 1
			}
			entered := f.b.entered
			f.b.mu.Unlock()
			j, e := f.s.TransferMtpFiles(ctx, f.caller("download"), api.TransferMtpFilesRequest{Body: api.MtpTransferCreate{PlanningJobId: p.JobId, OutputGrantId: ptr("output")}})
			j = must(t, j, e)
			if cancel {
				select {
				case <-entered:
				case <-time.After(10 * time.Second):
					t.Fatal("transfer did not enter")
				}
				_, e = f.j.Cancel(ctx, f.c.Principal, j.JobId)
				if e != nil {
					t.Fatal(e)
				}
			}
			done := f.wait(t, j.JobId)
			if cancel && done.Status != "cancelled" || !cancel && done.Status != "failed" {
				t.Fatal(done)
			}
			// Cancel responds before the runner finishes cleaning up; Close waits for it.
			f.j.Close()
			f.b.mu.Lock()
			stages := append([]string(nil), f.b.downloadPaths...)
			f.b.mu.Unlock()
			for _, stage := range stages {
				if _, err := os.Stat(filepath.Dir(stage)); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("staging directory remains: %s %v", stage, err)
				}
			}
			f.g.mu.Lock()
			imports := len(f.g.imports)
			f.g.mu.Unlock()
			if imports != 1 {
				t.Fatalf("completed files were not imported: %d", imports)
			}
			items := f.items(t, j.JobId)
			if len(items) == 0 || items[0].Status != "succeeded" {
				t.Fatal(items)
			}
			files, e := os.ReadDir(out)
			if e != nil {
				t.Fatal(e)
			}
			if len(files) != 1 || files[0].Name() != "song0.flac" {
				t.Fatalf("temporary files remain: %+v", files)
			}
			b, e := os.ReadFile(filepath.Join(out, "song0.flac"))
			if e != nil || string(b) != "0" {
				t.Fatalf("%s %v", b, e)
			}
			if !cancel && len(items) != 3 {
				t.Fatal(items)
			}
		})
	}
}
func TestDeleteMtpEntry(t *testing.T) {
	f := setup(t)
	folder, e := f.s.CreateMtpDirectory(ctx, f.caller("mkdir"), api.CreateMtpDirectoryRequest{Path: api.CreateMtpDirectoryPath{Id: f.session.SessionId}, Body: api.MtpDirectoryCreate{StorageId: "s1", Name: "folder"}})
	folder = must(t, folder, e)
	f.b.mu.Lock()
	f.b.add("s1", folder.EntryId, "song.flac", false, []byte("song"))
	f.b.mu.Unlock()
	q := api.DeleteMtpEntryRequest{Path: api.DeleteMtpEntryPath{Id: f.session.SessionId, EntryId: folder.EntryId}, Body: api.MtpEntryDelete{ExpectedRevision: "2"}}
	_, e = f.s.DeleteMtpEntry(ctx, f.caller("nonrecursive"), q)
	code(t, e, "precondition_failed")
	q.Body.Recursive = true
	q.Body.ExpectedRevision = "1"
	_, e = f.s.DeleteMtpEntry(ctx, f.caller("stale"), q)
	code(t, e, "revision_conflict")
	q.Body.ExpectedRevision = "2"
	j, e := f.s.DeleteMtpEntry(ctx, f.caller("delete"), q)
	j = must(t, j, e)
	done := f.wait(t, j.JobId)
	if done.Status != "succeeded" {
		t.Fatal(done)
	}
	items := f.items(t, j.JobId)
	if len(items) != 2 {
		t.Fatal(items)
	}
	for _, item := range items {
		result, e := item.Result.AsMtpEntryItemResult()
		valid(t, "MtpEntryItemResult", must(t, result, e))
	}
	f.b.mu.Lock()
	defer f.b.mu.Unlock()
	if len(f.b.tree) != 0 {
		t.Fatal(f.b.tree)
	}
}

type heldJobs struct {
	real   *jobs.Service
	starts int
}

func (h *heldJobs) AcceptInCommit(c context.Context, r jobs.AcceptRequest, x jobs.CommitExtras) (api.Job, error) {
	return h.real.AcceptInCommit(c, r, x)
}
func (h *heldJobs) Start(string, jobs.Runner) error { h.starts++; return nil }

type conflictRepo struct {
	repository.Repository
	mu        sync.Mutex
	conflicts int
	commits   []repository.CommitRequest
}

func (r *conflictRepo) Commit(ctx context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.commits = append(r.commits, q)
	if r.conflicts > 0 {
		r.conflicts--
		return repository.CommitResult{}, repository.ErrRevisionConflict
	}
	return r.Repository.Commit(ctx, q)
}
func TestAtomicAcceptanceAndIdempotency(t *testing.T) {
	f := setup(t)
	f.seed(t, 1)
	repo := &conflictRepo{Repository: f.r, conflicts: 1}
	j, e := jobs.New(repo, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer j.Close()
	h := &heldJobs{real: j}
	f.s.options.Repository = repo
	f.s.options.Jobs = h
	q := api.PlanMtpTransferRequest{Body: uploadRequest()}
	q.Body.SessionId = f.session.SessionId
	c := f.caller("accept")
	accepted, e := f.s.PlanMtpTransfer(ctx, c, q)
	accepted = must(t, accepted, e)
	valid(t, "Job", accepted)
	if len(repo.commits) != 2 || len(repo.commits[1].Receipts) != 1 || len(repo.commits[1].Jobs) != 1 || len(repo.commits[1].Entities) != 1 {
		t.Fatal(repo.commits)
	}
	again, e := f.s.PlanMtpTransfer(ctx, c, q)
	again = must(t, again, e)
	if again.JobId != accepted.JobId || string(raw(again)) != string(raw(accepted)) || len(repo.commits) != 2 || h.starts != 1 {
		t.Fatal("idempotency failed")
	}
	q.Body.PreserveHierarchy = !q.Body.PreserveHierarchy
	_, e = f.s.PlanMtpTransfer(ctx, c, q)
	code(t, e, "precondition_failed")
	c.RequestID = ""
	_, e = f.s.PlanMtpTransfer(ctx, c, q)
	code(t, e, "invalid_request")
	c.RequestID = "exhaust"
	f.s.release(f.session.SessionId)
	repo.conflicts = 8
	_, e = f.s.PlanMtpTransfer(ctx, c, q)
	code(t, e, "resource_busy")
}
func TestCommandIdempotency(t *testing.T) {
	f := setup(t)
	q := api.CreateMtpDirectoryRequest{Path: api.CreateMtpDirectoryPath{Id: f.session.SessionId}, Body: api.MtpDirectoryCreate{StorageId: "s1", Name: "new"}}
	repo := &conflictRepo{Repository: f.r, conflicts: 1}
	f.s.options.Repository = repo
	c := f.caller("mkdir")
	a, e := f.s.CreateMtpDirectory(ctx, c, q)
	a = must(t, a, e)
	b, e := f.s.CreateMtpDirectory(ctx, c, q)
	b = must(t, b, e)
	if string(raw(a)) != string(raw(b)) || len(repo.commits) != 2 {
		t.Fatal("command replay committed")
	}
	q.Body.Name = "different"
	_, e = f.s.CreateMtpDirectory(ctx, c, q)
	code(t, e, "precondition_failed")
	c.RequestID = ""
	_, e = f.s.CreateMtpDirectory(ctx, c, q)
	code(t, e, "invalid_request")
}
func TestCursorBinding(t *testing.T) {
	f := setup(t)
	f.b.Mkdir(ctx, "dev_mtp", "s1", "", "a")
	f.b.Mkdir(ctx, "dev_mtp", "s1", "", "b")
	q := api.ListMtpEntriesRequest{Path: api.ListMtpEntriesPath{Id: f.session.SessionId}, Query: &api.ListMtpEntriesQuery{Limit: ptr(1)}}
	v, e := f.s.ListMtpEntries(ctx, f.c, q)
	v = must(t, v, e)
	q.Query.Cursor = v.NextCursor
	q.Query.Limit = ptr(2)
	_, e = f.s.ListMtpEntries(ctx, f.c, q)
	code(t, e, "invalid_request")
	q.Query.Limit = ptr(1)
	c := f.c
	c.Principal.CredentialGeneration = "new"
	_, e = f.s.ListMtpEntries(ctx, c, q)
	code(t, e, "not_found")
	q.Query.Cursor = ptr("unknown")
	_, e = f.s.ListMtpEntries(ctx, f.c, q)
	code(t, e, "cursor_expired")
}

func TestPlanRevisionAndPageRef(t *testing.T) {
	f := setup(t)
	f.seed(t, 1)
	p := f.plan(t, uploadRequest())
	result, e := p.Result.AsMtpPlanningResult()
	result = must(t, result, e)
	ref := result.Plan.ItemsPageRef
	page, e := f.j.ListJobItems(ctx, f.c.Principal, p.JobId, api.JobItemQuery{SnapshotRevision: &ref.SnapshotRevision})
	valid(t, "JobItemPage", must(t, page, e))
	if result.Plan.ItemCount != 1 || result.Plan.TotalBytes != fmt.Sprint(len("song0.flac")) {
		t.Fatal(result)
	}
	_, e = f.s.CreateMtpDirectory(ctx, f.caller("mkdir-after-plan"), api.CreateMtpDirectoryRequest{Path: api.CreateMtpDirectoryPath{Id: f.session.SessionId}, Body: api.MtpDirectoryCreate{StorageId: "s1", Name: "changed"}})
	if e != nil {
		t.Fatal(e)
	}
	_, e = f.s.TransferMtpFiles(ctx, f.caller("stale-plan"), api.TransferMtpFilesRequest{Body: api.MtpTransferCreate{PlanningJobId: p.JobId}})
	code(t, e, "precondition_failed")
}
func TestDownloadPoliciesAndContainment(t *testing.T) {
	for _, policy := range []string{"skip", "overwrite", "rename", "symlink"} {
		t.Run(policy, func(t *testing.T) {
			f := setup(t)
			f.b.mu.Lock()
			entry := f.b.add("s1", "", "song.flac", false, []byte("new"))
			f.b.mu.Unlock()
			p := f.plan(t, api.MtpTransferPlanCreate{Direction: "download", DuplicatePolicy: api.MtpTransferPlanCreateDuplicatePolicy(mapPolicy(policy)), EntryIds: &[]string{entry.EntryId}})
			out := t.TempDir()
			f.g.paths["output"] = []string{out}
			f.g.kinds["output"] = "directory"
			dest := filepath.Join(out, "song.flac")
			outside := filepath.Join(t.TempDir(), "outside")
			if policy == "symlink" {
				os.WriteFile(outside, []byte("old"), 0600)
				if e := os.Symlink(outside, dest); e != nil {
					t.Fatal(e)
				}
			} else {
				os.WriteFile(dest, []byte("old"), 0600)
			}
			j, e := f.s.TransferMtpFiles(ctx, f.caller("download"), api.TransferMtpFilesRequest{Body: api.MtpTransferCreate{PlanningJobId: p.JobId, OutputGrantId: ptr("output")}})
			j = must(t, j, e)
			done := f.wait(t, j.JobId)
			items := f.items(t, j.JobId)
			if len(items) != 1 {
				t.Fatal(items)
			}
			target := dest
			want := "new"
			switch policy {
			case "skip":
				want = "old"
				if items[0].Status != "skipped" {
					t.Fatal(items)
				}
			case "rename":
				target = filepath.Join(out, "song (2).flac")
			case "symlink":
				target = outside
				want = "old"
				if done.Status != "failed" || items[0].Error == nil {
					t.Fatal(done)
				}
			}
			b, e := os.ReadFile(target)
			if e != nil || string(b) != want {
				t.Fatalf("%s %v", b, e)
			}
		})
	}
}
func mapPolicy(v string) string {
	if v == "symlink" {
		return "overwrite"
	}
	return v
}
func TestPlanBatching(t *testing.T) {
	f := setup(t)
	paths := make([]string, 205)
	for i := range paths {
		paths[i] = filepath.Join(f.dir, fmt.Sprintf("missing%d.flac", i))
	}
	f.g.paths["input"] = paths
	f.g.kinds["input"] = "file"
	p := f.plan(t, uploadRequest())
	snap, e := f.r.Snapshot(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer snap.Close()
	b, _ := snap.Get(storage.JobDefinitions, p.JobId)
	var d api.JobDefinition
	if json.Unmarshal(b, &d) != nil {
		t.Fatal("definition")
	}
	valid(t, "JobDefinition", d)
	if d.ItemPages != 2 {
		t.Fatal(d.ItemPages)
	}
	count := 0
	for i := 0; i < d.ItemPages; i++ {
		key := fmt.Sprintf("%s/%020d", p.JobId, i)
		b, ok := snap.Get(storage.JobItems, key)
		var page api.JobItemPage
		if !ok || json.Unmarshal(b, &page) != nil {
			t.Fatal(key)
		}
		valid(t, "JobItemPage", page)
		if len(page.Items) > 200 {
			t.Fatal("batch exceeds 200")
		}
		count += len(page.Items)
	}
	if count != len(paths) {
		t.Fatal(count)
	}
	changes, _ := snap.ChangeLog("0", 1000)
	seen := map[string]bool{}
	for _, v := range changes {
		seen[v.Collection+"/"+v.ID] = true
	}
	for i := 0; i < 2; i++ {
		key := fmt.Sprintf("%s/%s/%020d", storage.JobItems, p.JobId, i)
		if !seen[key] {
			t.Fatalf("missing ChangeLog %s", key)
		}
	}
}
func TestBackendEntryCodec(t *testing.T) {
	for _, p := range []string{"/Music/曲.flac", "/a/b c.flac"} {
		id := encodeEntry(42, p)
		v, e := decodeEntry(id)
		if e != nil || v.Storage != 42 || v.Path != p {
			t.Fatalf("%+v %v", v, e)
		}
	}
	for _, id := range []string{"", "plain/path", "mtpe_invalid"} {
		_, e := decodeEntry(id)
		code(t, e, "not_found")
	}
}

func TestLateDisconnectKeepsReplacementSession(t *testing.T) {
	f := setup(t)
	old := f.session.SessionId
	_, e := f.s.CloseMtpSession(ctx, f.caller("close-old"), api.CloseMtpSessionRequest{Path: api.CloseMtpSessionPath{Id: old}, Body: api.MtpSessionIdRequest{Id: old}})
	if e != nil {
		t.Fatal(e)
	}
	opened, e := f.s.OpenMtpSession(ctx, f.caller("replacement"), api.OpenMtpSessionRequest{Body: api.MtpSessionCreate{DeviceId: "dev_mtp"}})
	opened = must(t, opened, e)
	f.s.backendError(old, ErrDisconnected)
	again, e := f.s.OpenMtpSession(ctx, f.caller("existing-replacement"), api.OpenMtpSessionRequest{Body: api.MtpSessionCreate{DeviceId: "dev_mtp"}})
	again = must(t, again, e)
	if again.SessionId != opened.SessionId {
		t.Fatal("late disconnect forgot the replacement session")
	}
}

func TestMtpStoragePaging(t *testing.T) {
	f := setup(t)
	for i := 0; i < 205; i++ {
		f.b.storages = append(f.b.storages, api.MtpStorage{StorageId: fmt.Sprintf("s%03d", i), DisplayName: "Memory", Capacity: "10000", FreeBytes: "9000"})
	}
	q := api.ListMtpStoragesRequest{Path: api.ListMtpStoragesPath{Id: f.session.SessionId}}
	first, e := f.s.ListMtpStorages(ctx, f.c, q)
	first = must(t, first, e)
	if len(first.Items) != 100 || first.NextCursor == nil {
		t.Fatalf("first page count=%d next=%v", len(first.Items), first.NextCursor)
	}
	valid(t, "MtpStoragePage", first)
	all := append([]api.MtpStorage{}, first.Items...)
	q.Query = &api.ListMtpStoragesQuery{Cursor: first.NextCursor}
	for q.Query.Cursor != nil {
		p, e := f.s.ListMtpStorages(ctx, f.c, q)
		p = must(t, p, e)
		valid(t, "MtpStoragePage", p)
		all = append(all, p.Items...)
		q.Query.Cursor = p.NextCursor
	}
	if string(raw(all)) != string(raw(f.b.storages)) {
		t.Fatal("storage order or coverage")
	}
	q.Query = &api.ListMtpStoragesQuery{Cursor: first.NextCursor, Limit: ptr(2)}
	_, e = f.s.ListMtpStorages(ctx, f.c, q)
	code(t, e, "invalid_request")
	for _, query := range []*api.ListMtpStoragesQuery{{Filter: ptr("unsupported")}, {Sort: ptr("unsupported")}, {Limit: ptr(201)}, {SnapshotRevision: ptr("999")}} {
		q.Query = query
		_, e = f.s.ListMtpStorages(ctx, f.c, q)
		want := "invalid_request"
		if query.SnapshotRevision != nil {
			want = "revision_conflict"
		}
		code(t, e, want)
	}
	q.Query = &api.ListMtpStoragesQuery{Limit: ptr(200)}
	p, e := f.s.ListMtpStorages(ctx, f.c, q)
	p = must(t, p, e)
	valid(t, "MtpStoragePage", p)
	if len(p.Items) != 200 {
		t.Fatal(len(p.Items))
	}
	q.Query = &api.ListMtpStoragesQuery{Cursor: first.NextCursor}
	other := f.c
	other.Principal.CredentialGeneration = "other-generation"
	_, e = f.s.ListMtpStorages(ctx, other, q)
	code(t, e, "not_found")
	f.s.mu.Lock()
	copied := *f.s.sessions[f.session.SessionId]
	copied.dto.SessionId = "mtps_other"
	f.s.sessions[copied.dto.SessionId] = &copied
	f.s.mu.Unlock()
	q.Path.Id = copied.dto.SessionId
	_, e = f.s.ListMtpStorages(ctx, f.c, q)
	code(t, e, "invalid_request")
	q.Path.Id = f.session.SessionId
	f.s.mu.Lock()
	v := f.s.sessions[f.session.SessionId]
	v.generation++
	f.s.sessions[f.session.SessionId] = v
	f.s.mu.Unlock()
	q.Query = &api.ListMtpStoragesQuery{Cursor: first.NextCursor}
	_, e = f.s.ListMtpStorages(ctx, f.c, q)
	code(t, e, "cursor_expired")
}

func TestMtpPlanTrackIds(t *testing.T) {
	for _, target := range []string{"default", "root", "folder"} {
		t.Run(target, func(t *testing.T) {
			f := setup(t)
			f.seed(t, 2)
			f.b.storages = []api.MtpStorage{{StorageId: "s1", DisplayName: "First", Capacity: "10000", FreeBytes: "9000"}, {StorageId: "s2", DisplayName: "Second", Capacity: "10000", FreeBytes: "9000"}}
			snap, e := f.r.Snapshot(ctx)
			if e != nil {
				t.Fatal(e)
			}
			rev := snap.Revision()
			snap.Close()
			_, e = f.r.Commit(ctx, repository.CommitRequest{ExpectedRevision: rev, Entities: []repository.EntityChange{{Collection: storage.FileLocators, ID: "t1", Delete: true}}})
			if e != nil {
				t.Fatal(e)
			}
			q := api.MtpTransferPlanCreate{Direction: "upload", DuplicatePolicy: "skip", TrackIds: &[]string{"t0", "t1", "absent"}}
			storageID := "s1"
			folder := "/Music"
			if target != "default" {
				storageID = "s2"
				q.Target = &api.MtpTransferTarget{StorageId: storageID}
				folder = "/"
			}
			if target == "folder" {
				q.Target.FolderEntryId = ptr("folder")
				folder = "/Chosen"
				f.b.tree["folder"] = api.MtpEntry{EntryId: "folder", StorageId: storageID, Name: "Chosen", Kind: "directory"}
			}
			destination := path.Join(folder, "song0.flac")
			j := f.plan(t, q)
			it := f.items(t, j.JobId)
			if len(it) != len(*q.TrackIds) {
				t.Fatalf("items %d", len(it))
			}
			in := f.storedPlan(t, j.JobId)
			if in.Files[0].Destination != destination || in.Files[0].Storage != storageID {
				t.Fatalf("wrong destination")
			}
			for i, item := range it {
				r, e := item.Result.AsMtpPlanItemResult()
				if e != nil {
					t.Fatal(e)
				}
				valid(t, "MtpPlanItemResult", r)
				if r.TrackId == nil || *r.TrackId != (*q.TrackIds)[i] {
					t.Fatal("track identity")
				}
				if i == 0 {
					if item.Status != "succeeded" || r.UnmatchedReason != nil {
						t.Fatal("resolved track")
					}
				} else {
					if item.Status != "skipped" || r.UnmatchedReason == nil {
						t.Fatal("unmatched track")
					}
					want := "missingLocalFile"
					if i == 2 {
						want = "noLibraryMatch"
					}
					if string(*r.UnmatchedReason) != want {
						t.Fatal(*r.UnmatchedReason)
					}
				}
			}
			for _, sameSize := range []bool{true, false} {
				size := fmt.Sprint(len("song0.flac"))
				if !sameSize {
					size = "1"
				}
				entry := api.MtpEntry{EntryId: "existing", StorageId: storageID, Name: "song0.flac", Kind: "file", ByteSize: &size}
				if target == "folder" {
					entry.ParentEntryId = ptr("folder")
				} else if target == "default" {
					f.b.tree["music"] = api.MtpEntry{EntryId: "music", StorageId: "s1", Name: "Music", Kind: "directory"}
					entry.ParentEntryId = ptr("music")
				}
				f.b.tree[entry.EntryId] = entry
				j = f.plan(t, q)
				it = f.items(t, j.JobId)
				r, e := it[0].Result.AsMtpPlanItemResult()
				if e != nil {
					t.Fatal(e)
				}
				valid(t, "MtpPlanItemResult", r)
				want := "nameConflict"
				if sameSize {
					want = "alreadyOnDevice"
				}
				if r.DuplicateReason == nil || string(*r.DuplicateReason) != want || it[0].Status != "skipped" {
					t.Fatalf("duplicate reason: %+v", r)
				}
			}
		})
	}
	f := setup(t)
	q := api.MtpTransferPlanCreate{SessionId: f.session.SessionId, Direction: "upload", DuplicatePolicy: "skip", TrackIds: ptr(make([]string, 5001))}
	_, e := f.s.PlanMtpTransfer(ctx, f.caller("too-many"), api.PlanMtpTransferRequest{Body: q})
	code(t, e, "invalid_request")
}

func TestEndCommandReceiptReplay(t *testing.T) {
	for _, eject := range []bool{false, true} {
		t.Run(fmt.Sprint(eject), func(t *testing.T) {
			f := setup(t)
			caller := f.caller("end-receipt")
			id := f.session.SessionId
			invoke := func() (api.MutationReceipt, error) {
				if eject {
					return f.s.EjectMtpDevice(ctx, caller, api.EjectMtpDeviceRequest{Path: api.EjectMtpDevicePath{Id: id}, Body: api.MtpSessionIdRequest{Id: id}})
				}
				return f.s.CloseMtpSession(ctx, caller, api.CloseMtpSessionRequest{Path: api.CloseMtpSessionPath{Id: id}, Body: api.MtpSessionIdRequest{Id: id}})
			}
			snap, err := f.s.options.Repository.Snapshot(ctx)
			if err != nil {
				t.Fatal(err)
			}
			before := snap.Revision()
			snap.Close()
			expected, err := next(before)
			if err != nil {
				t.Fatal(err)
			}
			out, err := invoke()
			if err != nil {
				t.Fatal(err)
			}
			valid(t, "MutationReceipt", out)
			snap, err = f.s.options.Repository.Snapshot(ctx)
			if err != nil {
				t.Fatal(err)
			}
			after := snap.Revision()
			snap.Close()
			if after != expected || out.AcceptedRevision != after || out.CommitId != "cmt_"+after || out.RequestId != caller.RequestID {
				t.Fatalf("receipt: %+v, commit: %s", out, after)
			}
			// A new service has no session state and can succeed only by replaying the stored receipt.
			f.s = New(f.s.options)
			replay, err := invoke()
			if err != nil || replay != out {
				t.Fatalf("replay: %+v %v", replay, err)
			}
			snap, err = f.s.options.Repository.Snapshot(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer snap.Close()
			if snap.Revision() != after {
				t.Fatal("replay committed twice")
			}
		})
	}
}
