package lyricsservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

var schemaOnce sync.Once
var testSpec *openapi3.T
var testSpecErr error

func valid(t *testing.T, name string, v any) {
	t.Helper()
	schemaOnce.Do(func() {
		testSpec, testSpecErr = openapi3.NewLoader().LoadFromFile("../../api/openapi.yaml")
	})
	if testSpecErr != nil {
		t.Fatal(testSpecErr)
	}
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	var x any
	if e = json.Unmarshal(b, &x); e != nil {
		t.Fatal(e)
	}
	if e = testSpec.Components.Schemas[name].Value.VisitJSON(x); e != nil {
		t.Fatalf("%s: %v\n%s", name, e, b)
	}
}
func expectCode(t *testing.T, e error, w string) {
	t.Helper()
	var a *apicore.APIError
	if !errors.As(e, &a) || a.Code != w {
		t.Fatalf("error %v, want %s", e, w)
	}
	valid(t, "ApiError", a.ErrorDTO())
}
func set(v string) *api.StringPatch {
	var p api.StringPatch
	_ = p.FromSetString(api.SetString{Kind: "set", Value: v})
	return &p
}

type memoryFiles struct {
	mu      sync.Mutex
	files   map[string]ImportFile
	gate    chan struct{}
	reached chan struct{}
}

func (f *memoryFiles) Read(ctx context.Context, _ application.Caller, kind, id string) (ImportFile, error) {
	if id == "gate" {
		close(f.reached)
		<-f.gate
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.files[id]
	if !ok {
		return v, apicore.NotFound()
	}
	return v, nil
}

type memoryAssets struct {
	text string
	now  time.Time
}

func (a *memoryAssets) Prepare(_ context.Context, c application.Caller, v api.Asset, text []byte) (api.MediaLease, error) {
	a.text = string(text)
	return api.MediaLease{AssetId: v.AssetId, LeaseId: "lease", RenditionId: "original", SubjectDeviceId: "dev_host", CredentialGeneration: "1", Etag: `"` + v.Sha256 + `"`, ExpiresAt: a.now.Add(300 * time.Second), TtlSeconds: 300, Renewable: true, Url: "/v1/assets/" + v.AssetId + "/renditions/original?lease=test"}, nil
}

type fixture struct {
	repo   repository.Repository
	s      *Service
	j      *jobs.Service
	c      application.Caller
	files  *memoryFiles
	assets *memoryAssets
}

func setup(t *testing.T) *fixture {
	t.Helper()
	r, e := repository.Open(t.TempDir(), repository.Options{})
	if e != nil {
		t.Fatal(e)
	}
	j, e := jobs.New(r, nil)
	if e != nil {
		t.Fatal(e)
	}
	testNow := time.Now().UTC().Truncate(time.Second)
	f := &fixture{repo: r, j: j, c: application.Caller{Principal: apicore.LocalPrincipal(), RequestID: "request"}, files: &memoryFiles{files: map[string]ImportFile{}}, assets: &memoryAssets{now: testNow}}
	f.s = New(Options{Repository: r, Clock: func() time.Time { return testNow }, Jobs: j, Files: f.files, Assets: f.assets})
	t.Cleanup(func() { j.Close(); r.Close() })
	b, e := os.ReadFile("../../api/fixtures/track-extra.json")
	if e != nil {
		t.Fatal(e)
	}
	var tr api.Track
	if e = json.Unmarshal(b, &tr); e != nil {
		t.Fatal(e)
	}
	tr.Id = "track"
	tr.Title = "Song"
	raw, _ := json.Marshal(tr)
	snap, _ := r.Snapshot(context.Background())
	rev := snap.Revision()
	snap.Close()
	_, e = r.Commit(context.Background(), repository.CommitRequest{ExpectedRevision: rev, Entities: []repository.EntityChange{{Collection: storage.Tracks, ID: tr.Id, Value: raw}, {Collection: storage.LocalIdentity, ID: storage.SingletonID, Value: []byte(`{"deviceId":"dev_host"}`)}}})
	if e != nil {
		t.Fatal(e)
	}
	return f
}
func (f *fixture) put(t *testing.T, format, text, revision string) api.LyricsDocument {
	t.Helper()
	f.c.RequestID = fmt.Sprintf("put-%s-%s", format, revision)
	v, e := f.s.PutLyrics(context.Background(), f.c, api.PutLyricsRequest{Path: api.PutLyricsPath{Id: "track"}, Body: api.LyricsUpdate{ExpectedRevision: revision, Format: api.LyricsUpdateFormat(format), Text: set(text), Translation: set("翻訳はそのまま")}})
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "LyricsDocument", v)
	return v
}
func (f *fixture) wait(t *testing.T, id string) api.Job {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		j, e := f.j.Get(context.Background(), f.c.Principal, id)
		if e != nil {
			t.Fatal(e)
		}
		if j.Status != "queued" && j.Status != "running" && j.Status != "cancelling" {
			valid(t, "Job", j)
			return j
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("job timeout")
	return api.Job{}
}
func (f *fixture) items(t *testing.T, id string) []api.JobItem {
	t.Helper()
	s, e := f.repo.Snapshot(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	es, _ := s.List(storage.JobItems, repository.ListOptions{Limit: 10000})
	var items []api.JobItem
	for _, e := range es {
		if strings.HasPrefix(e.ID, id+"/") {
			var p api.JobItemPage
			if e := json.Unmarshal(e.Value, &p); e != nil {
				t.Fatal(e)
			}
			valid(t, "JobItemPage", p)
			items = append(items, p.Items...)
		}
	}
	return items
}
func TestLyricsLifecycle(t *testing.T) {
	t.Run("formats", func(t *testing.T) {
		f := setup(t)
		ctx := context.Background()
		empty, e := f.s.GetLyrics(ctx, f.c, api.GetLyricsRequest{Path: api.GetLyricsPath{Id: "track"}})
		if e != nil || empty.Available || len(empty.Cues) != 0 {
			t.Fatalf("empty=%+v %v", empty, e)
		}
		valid(t, "LyricsDocument", empty)
		_, e = f.s.GetLyrics(ctx, f.c, api.GetLyricsRequest{Path: api.GetLyricsPath{Id: "missing"}})
		expectCode(t, e, "not_found")
		rev := empty.Revision
		for _, tc := range []struct {
			format, text string
			n            int
		}{{"plain", "Hello\nWorld", 0}, {"lrc", "[00:01.25]Hello\n[00:03.00]World", 2}, {"srt", "1\n00:00:01,250 --> 00:00:02,500\nHello\n\n2\n00:00:03,000 --> 00:00:04,000\nWorld\n", 2}, {"vtt", "WEBVTT\n\n00:01.250 --> 00:02.500\nHello\n\n00:03.000 --> 00:04.000\nWorld\n", 2}} {
			v := f.put(t, tc.format, tc.text, rev)
			rev = v.Revision
			if v.Translation == nil || *v.Translation != "翻訳はそのまま" || len(v.Cues) != tc.n {
				t.Fatalf("document=%+v", v)
			}
			got, e := f.s.GetLyrics(ctx, f.c, api.GetLyricsRequest{Path: api.GetLyricsPath{Id: "track"}})
			if e != nil || *got.Text != tc.text {
				t.Fatalf("round trip: %+v %v", got, e)
			}
			valid(t, "LyricsDocument", got)
			f.c.RequestID = "export-" + tc.format
			out, e := f.s.ExportLyrics(ctx, f.c, api.ExportLyricsRequest{Path: api.ExportLyricsPath{Id: "track"}})
			if e != nil {
				t.Fatal(e)
			}
			valid(t, "TextAssetDescriptor", out)
			if f.assets.text != tc.text {
				t.Fatalf("export %q", f.assets.text)
			}
			snap, _ := f.repo.Snapshot(ctx)
			raw, ok := snap.Get(storage.Assets, out.AssetId)
			snap.Close()
			if !ok {
				t.Fatal("missing asset")
			}
			var a api.Asset
			json.Unmarshal(raw, &a)
			valid(t, "Asset", a)
		}
		_, e = f.s.PutLyrics(ctx, f.c, api.PutLyricsRequest{Path: api.PutLyricsPath{Id: "track"}, Body: api.LyricsUpdate{ExpectedRevision: "0", Format: "plain", Text: set("bad")}})
		expectCode(t, e, "revision_conflict")
	})
	t.Run("partial import", func(t *testing.T) {
		f := setup(t)
		f.files.files["good"] = ImportFile{Name: "Song.lrc", Text: []byte("[00:01.00]Hello")}
		f.files.files["bad"] = ImportFile{Name: "Song.srt", Text: []byte("broken")}
		f.files.files["unmatched"] = ImportFile{Name: "Unknown.txt", Text: []byte("text")}
		ids := []string{"good", "bad", "unmatched", "missing"}
		j, e := f.s.ImportLyrics(context.Background(), f.c, api.ImportLyricsRequest{Body: api.LyricsImport{Mappings: []api.LyricsTrackMapping{}, GrantIds: &ids}})
		if e != nil {
			t.Fatal(e)
		}
		valid(t, "Job", j)
		done := f.wait(t, j.JobId)
		if done.Status != "partiallySucceeded" {
			t.Fatalf("job %+v", done)
		}
		result, e := done.Result.AsLyricsImportResult()
		if e != nil || result.ImportedCount != 1 || result.FailedCount != 2 {
			t.Fatalf("result %+v %v", result, e)
		}
		items := f.items(t, j.JobId)
		if len(items) != 4 {
			t.Fatalf("items=%+v", items)
		}
		for i, w := range []api.JobItemStatus{"succeeded", "failed", "skipped", "failed"} {
			if items[i].Status != w {
				t.Fatalf("item %d=%+v", i, items[i])
			}
		}
	})
	t.Run("batch cancellation", func(t *testing.T) {
		f := setup(t)
		recorder := &recordingRepository{Repository: f.repo}
		f.s.options.Repository = recorder
		f.files.gate = make(chan struct{})
		f.files.reached = make(chan struct{})
		mappings := make([]api.LyricsTrackMapping, 200)
		for i := range mappings {
			id := fmt.Sprint(i)
			mappings[i] = api.LyricsTrackMapping{TrackId: "track", UploadId: id}
			f.files.files[id] = ImportFile{Name: "Song.txt", Text: []byte(id)}
		}
		f.files.files["gate"] = ImportFile{Name: "Song.txt", Text: []byte("uncommitted")}
		ids := []string{"gate"}
		j, e := f.s.ImportLyrics(context.Background(), f.c, api.ImportLyricsRequest{Body: api.LyricsImport{Mappings: mappings, GrantIds: &ids}})
		if e != nil {
			t.Fatal(e)
		}
		select {
		case <-f.files.reached:
		case <-time.After(10 * time.Second):
			t.Fatal("batch timeout")
		}
		if n := len(f.items(t, j.JobId)); n != 200 {
			t.Fatalf("committed items=%d", n)
		}
		_, e = f.j.Cancel(context.Background(), f.c.Principal, j.JobId)
		if e != nil {
			t.Fatal(e)
		}
		close(f.files.gate)
		done := f.wait(t, j.JobId)
		if done.Status != "cancelled" {
			t.Fatalf("status=%s", done.Status)
		}
		f.j.Close()
		items := f.items(t, j.JobId)
		if len(items) != 200 {
			t.Fatalf("items=%d", len(items))
		}
		if len(recorder.commits) != 1 {
			t.Fatalf("batch commits=%d", len(recorder.commits))
		}
		commit := recorder.commits[0]
		if len(commit.Receipts) != 1 || len(commit.Jobs) != 1 || len(commit.Entities) != len(commit.ChangeLog) {
			t.Fatalf("incomplete batch commit: %+v", commit)
		}
		v, e := f.s.GetLyrics(context.Background(), f.c, api.GetLyricsRequest{Path: api.GetLyricsPath{Id: "track"}})
		if e != nil || v.Text == nil || *v.Text != "199" {
			t.Fatalf("committed document %+v %v", v, e)
		}
		valid(t, "LyricsDocument", v)
	})
}

// recordingRepository preserves the real storage engine while observing atomic
// boundaries and injecting one optimistic concurrency failure.
type recordingRepository struct {
	repository.Repository
	mu       sync.Mutex
	commits  []repository.CommitRequest
	conflict bool
}

func (r *recordingRepository) Commit(ctx context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	r.mu.Lock()
	if r.conflict {
		r.conflict = false
		r.mu.Unlock()
		return repository.CommitResult{}, repository.ErrRevisionConflict
	}
	r.mu.Unlock()
	v, e := r.Repository.Commit(ctx, q)
	if e == nil {
		r.mu.Lock()
		r.commits = append(r.commits, q)
		r.mu.Unlock()
	}
	return v, e
}

func TestAtomicMutations(t *testing.T) {
	f := setup(t)
	r := &recordingRepository{Repository: f.repo, conflict: true}
	f.s.options.Repository = r
	ctx := context.Background()
	q := api.PutLyricsRequest{Path: api.PutLyricsPath{Id: "track"}, Body: api.LyricsUpdate{ExpectedRevision: "0", Format: "lrc", Text: set("[00:01.250]Hello")}}
	f.c.RequestID = "same-request"
	first, e := f.s.PutLyrics(ctx, f.c, q)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "LyricsDocument", first)
	replayed, e := f.s.PutLyrics(ctx, f.c, q)
	if e != nil || replayed.Revision != first.Revision {
		t.Fatalf("replay %+v %v", replayed, e)
	}
	valid(t, "LyricsDocument", replayed)
	if len(r.commits) != 1 {
		t.Fatalf("commits=%d", len(r.commits))
	}
	commit := r.commits[0]
	if len(commit.Entities) != 1 || len(commit.ChangeLog) != 1 || len(commit.Receipts) != 1 {
		t.Fatalf("non-atomic mutation: %+v", commit)
	}
	entity, change := commit.Entities[0], commit.ChangeLog[0]
	if entity.Collection != storage.Lyrics || change.Collection != entity.Collection || change.ID != entity.ID || string(change.Value) != string(entity.Value) {
		t.Fatalf("change log differs: %+v", commit)
	}
	q.Body.Text = set("different")
	_, e = f.s.PutLyrics(ctx, f.c, q)
	expectCode(t, e, "precondition_failed")
	f.c.RequestID = "invalid-format"
	q.Body.ExpectedRevision = first.Revision
	q.Body.Format = "srt"
	q.Body.Text = set("1\n00:00:02,000 --> 00:00:01,000\nbroken cue")
	_, e = f.s.PutLyrics(ctx, f.c, q)
	expectCode(t, e, "invalid_request")
	if len(r.commits) != 1 {
		t.Fatal("failed request committed")
	}
}

func TestImportTranslationAndResourceRules(t *testing.T) {
	f := setup(t)
	f.files.files["main"] = ImportFile{Name: "Song.txt", Text: []byte("Hello")}
	f.files.files["translation"] = ImportFile{Name: "Song.ja.txt", Text: []byte("不透明な翻訳\n[独自の内容]")}
	ids := []string{"main", "translation"}
	q := api.ImportLyricsRequest{Body: api.LyricsImport{Mappings: []api.LyricsTrackMapping{}, GrantIds: &ids}}
	remote := application.Caller{Principal: apicore.DevicePrincipal("dev_remote", apicore.ScopeSet{"library.write": {}}), RequestID: "remote"}
	_, e := f.s.ImportLyrics(context.Background(), remote, q)
	expectCode(t, e, "permission_denied")
	j, e := f.s.ImportLyrics(context.Background(), f.c, q)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "Job", j)
	if j.OwnerDeviceId != "dev_host" {
		t.Fatalf("owner=%s", j.OwnerDeviceId)
	}
	done := f.wait(t, j.JobId)
	if done.Status != "succeeded" {
		t.Fatalf("job=%+v", done)
	}
	d, e := f.s.GetLyrics(context.Background(), f.c, api.GetLyricsRequest{Path: api.GetLyricsPath{Id: "track"}})
	if e != nil || d.Text == nil || *d.Text != string(f.files.files["main"].Text) || d.Translation == nil || *d.Translation != string(f.files.files["translation"].Text) {
		t.Fatalf("document=%+v error=%v", d, e)
	}
	valid(t, "LyricsDocument", d)
	if len(f.items(t, j.JobId)) != len(ids) {
		t.Fatal("missing import items")
	}
}

func TestExportReceiptLifetime(t *testing.T) {
	f := setup(t)
	f.put(t, "plain", "Hello", "0")
	r := &recordingRepository{Repository: f.repo}
	f.s.options.Repository = r
	f.c.RequestID = "export"
	out, e := f.s.ExportLyrics(context.Background(), f.c, api.ExportLyricsRequest{Path: api.ExportLyricsPath{Id: "track"}})
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "TextAssetDescriptor", out)
	if len(r.commits) != 1 || len(r.commits[0].Receipts) != 1 {
		t.Fatal("missing export receipt")
	}
	expires := r.commits[0].Receipts[0].ExpiresAt
	if expires.IsZero() || expires.After(out.Lease.ExpiresAt) {
		t.Fatalf("receipt expiry %s exceeds lease expiry %s", expires, out.Lease.ExpiresAt)
	}
}

func clearText() *api.StringPatch {
	var p api.StringPatch
	_ = p.FromClearValue(api.ClearValue{Kind: "clear"})
	return &p
}

func TestTranslationFormat(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	put := func(id, rev string, translation *api.StringPatch, format *api.LyricsUpdateTranslationFormat) api.LyricsDocument {
		t.Helper()
		f.c.RequestID = "translation-format-" + id
		v, e := f.s.PutLyrics(ctx, f.c, api.PutLyricsRequest{Path: api.PutLyricsPath{Id: "track"}, Body: api.LyricsUpdate{ExpectedRevision: rev, Format: "plain", Text: set("Hello"), Translation: translation, TranslationFormat: format}})
		if e != nil {
			t.Fatal(e)
		}
		valid(t, "LyricsDocument", v)
		return v
	}
	lrc := api.LyricsUpdateTranslationFormat("lrc")
	v := put("a", "0", set("翻訳"), &lrc)
	if v.TranslationFormat == nil || *v.TranslationFormat != "lrc" {
		t.Fatalf("put: %+v", v)
	}
	got, e := f.s.GetLyrics(ctx, f.c, api.GetLyricsRequest{Path: api.GetLyricsPath{Id: "track"}})
	if e != nil || got.TranslationFormat == nil || *got.TranslationFormat != "lrc" {
		t.Fatalf("get: %+v %v", got, e)
	}
	v = put("b", v.Revision, nil, nil)
	if v.TranslationFormat == nil || *v.TranslationFormat != "lrc" {
		t.Fatalf("absent translationFormat must keep the stored format: %+v", v)
	}
	v = put("c", v.Revision, set("新しい翻訳"), nil)
	if v.TranslationFormat == nil || *v.TranslationFormat != "plain" {
		t.Fatalf("translation without a format must store plain: %+v", v)
	}
	v = put("d", v.Revision, clearText(), nil)
	if v.Translation != nil || v.TranslationFormat != nil {
		t.Fatalf("cleared translation must drop its format: %+v", v)
	}
}

func importTranslation(t *testing.T, f *fixture, name, text string) api.LyricsDocument {
	t.Helper()
	ctx := context.Background()
	f.files.files["main"] = ImportFile{Name: "Song.txt", Text: []byte("Hello")}
	f.files.files["translation"] = ImportFile{Name: name, Text: []byte(text)}
	ids := []string{"main", "translation"}
	f.c.RequestID = "import-" + name
	j, e := f.s.ImportLyrics(ctx, f.c, api.ImportLyricsRequest{Body: api.LyricsImport{Mappings: []api.LyricsTrackMapping{}, GrantIds: &ids}})
	if e != nil {
		t.Fatal(e)
	}
	if done := f.wait(t, j.JobId); done.Status != "succeeded" {
		t.Fatalf("job=%+v", done)
	}
	d, e := f.s.GetLyrics(ctx, f.c, api.GetLyricsRequest{Path: api.GetLyricsPath{Id: "track"}})
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "LyricsDocument", d)
	return d
}

func TestImportTranslationFormat(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		want       api.LyricsDocumentTranslationFormat
	}{{"Song.ja.lrc", "[00:01.00]翻訳", "lrc"}, {"Song.ja.txt", "翻訳", "plain"}} {
		t.Run(tc.name, func(t *testing.T) {
			d := importTranslation(t, setup(t), tc.name, tc.text)
			if d.TranslationFormat == nil || *d.TranslationFormat != tc.want {
				t.Fatalf("translationFormat=%v want %s", d.TranslationFormat, tc.want)
			}
		})
	}
}
