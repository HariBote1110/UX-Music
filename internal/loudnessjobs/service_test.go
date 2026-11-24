package loudnessjobs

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
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/playback"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

var ctx = context.Background()
var specOnce sync.Once
var spec *openapi3.T

func valid(t *testing.T, name string, v any) {
	t.Helper()
	specOnce.Do(func() {
		var e error
		spec, e = openapi3.NewLoader().LoadFromFile("../../api/openapi.yaml")
		if e != nil {
			t.Fatal(e)
		}
	})
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	var x any
	if e = json.Unmarshal(b, &x); e != nil {
		t.Fatal(e)
	}
	if e = spec.Components.Schemas[name].Value.VisitJSON(x); e != nil {
		t.Fatalf("%s: %v %s", name, e, b)
	}
}
func raw(v any) []byte     { b, _ := json.Marshal(v); return b }
func hash(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

type analyserFunc func(context.Context, string, api.LoudnessMeasurementMetric) (float64, error)

func (f analyserFunc) Measure(c context.Context, p string, m api.LoudnessMeasurementMetric) (float64, error) {
	return f(c, p, m)
}

type encoderFunc func(context.Context, string, string, float64, api.DiscEncoding) error

func (f encoderFunc) Encode(c context.Context, i, o string, g float64, p api.DiscEncoding) error {
	return f(c, i, o, g, p)
}

// keptFormatEncoder also supports profile-less encoding, which keeps each source format.
type keptFormatEncoder struct{ encoderFunc }

func (e keptFormatEncoder) EncodeKeptFormat(_ context.Context, i, o string, g float64, ext string) error {
	return os.WriteFile(o, []byte(fmt.Sprintf("encoded:%s:%g", strings.TrimPrefix(ext, "."), g)), 0600)
}

type grants struct{ path string }

func (g grants) ResolveGrant(context.Context, application.Caller, api.GrantId) ([]string, api.FileGrantKind, error) {
	return []string{g.path}, "directory", nil
}

type gainReader struct {
	gain, measured *float64
	ok             bool
}

func (g gainReader) CurrentGain(context.Context) (string, *float64, *float64, bool, error) {
	return "session", g.gain, g.measured, g.ok, nil
}

type failingRepo struct {
	repository.Repository
	mu        sync.Mutex
	fail      bool
	conflicts int
}

func (r *failingRepo) Commit(c context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, v := range q.Entities {
		if v.Collection == storage.Tracks && r.conflicts > 0 {
			r.conflicts--
			return repository.CommitResult{}, repository.ErrRevisionConflict
		}
		if r.fail && v.Collection == storage.Tracks {
			return repository.CommitResult{}, errors.New("injected commit failure")
		}
	}
	return r.Repository.Commit(c, q)
}

type fixture struct {
	r         *failingRepo
	j         *jobs.Service
	s         *Service
	c         application.Caller
	root, out string
}

func setup(t *testing.T) *fixture {
	t.Helper()
	r, e := repository.Open(t.TempDir(), repository.Options{})
	if e != nil {
		t.Fatal(e)
	}
	f := &fixture{r: &failingRepo{Repository: r}, root: t.TempDir(), out: t.TempDir(), c: application.Caller{Principal: apicore.LocalPrincipal(), RequestID: "request"}}
	f.j, e = jobs.New(f.r, nil)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { f.j.Close(); r.Close() })
	now := time.Now().UTC().Truncate(time.Second)
	f.s = New(Options{Repository: f.r, Clock: func() time.Time { return now }, Jobs: f.j, Grants: grants{f.out}, Analyser: analyserFunc(func(_ context.Context, p string, _ api.LoudnessMeasurementMetric) (float64, error) {
		if strings.Contains(p, "bad") {
			return 0, apicore.PreconditionFailed()
		}
		return -20, nil
	}), Encoder: keptFormatEncoder{encoderFunc(func(_ context.Context, i, o string, g float64, p api.DiscEncoding) error {
		return os.WriteFile(o, []byte(fmt.Sprintf("encoded:%s:%g", p.Format, g)), 0600)
	})}})
	b, e := os.ReadFile("../../api/fixtures/track-extra.json")
	if e != nil {
		t.Fatal(e)
	}
	var tr api.Track
	json.Unmarshal(b, &tr)
	changes := []repository.EntityChange{{Collection: storage.LocalIdentity, ID: storage.SingletonID, Value: []byte(`{"deviceId":"dev_host"}`)}, {Collection: storage.LibraryRootLocators, ID: "root", Value: raw(api.FileLocator{Path: f.root})}}
	for _, id := range []string{"good", "bad"} {
		tr.Id = id
		tr.Loudness = nil
		tr.Availability.AssetId = nil
		p := filepath.Join(f.root, "album", id+".flac")
		os.MkdirAll(filepath.Dir(p), 0700)
		os.WriteFile(p, []byte("original:"+id), 0600)
		changes = append(changes, repository.EntityChange{Collection: storage.Tracks, ID: id, Value: raw(tr)}, repository.EntityChange{Collection: storage.FileLocators, ID: id, Value: raw(api.FileLocator{Path: p})})
	}
	snap, _ := r.Snapshot(ctx)
	rev := snap.Revision()
	snap.Close()
	if _, e = r.Commit(ctx, repository.CommitRequest{ExpectedRevision: rev, Entities: changes}); e != nil {
		t.Fatal(e)
	}
	return f
}
func (f *fixture) wait(t *testing.T, id string) api.Job {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
		j, e := f.j.Get(ctx, f.c.Principal, id)
		if e != nil {
			t.Fatal(e)
		}
		switch j.Status {
		case "succeeded", "partiallySucceeded", "failed", "cancelled":
			valid(t, "Job", j)
			f.validStore(t)
			return j
		}
		time.Sleep(time.Millisecond * 5)
	}
	t.Fatal("job timeout")
	return api.Job{}
}
func (f *fixture) items(t *testing.T, id string) []api.JobItem {
	t.Helper()
	s, e := f.r.Snapshot(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	entries, _ := s.List(storage.JobItems, repository.ListOptions{Limit: 1000})
	out := []api.JobItem{}
	for _, v := range entries {
		if strings.HasPrefix(v.ID, id+"/") {
			var p api.JobItemPage
			if e = json.Unmarshal(v.Value, &p); e != nil {
				t.Fatal(e)
			}
			valid(t, "JobItemPage", p)
			out = append(out, p.Items...)
		}
	}
	return out
}
func (f *fixture) track(t *testing.T, id string) api.Track {
	t.Helper()
	s, _ := f.r.Snapshot(ctx)
	defer s.Close()
	b, _ := s.Get(storage.Tracks, id)
	var tr api.Track
	json.Unmarshal(b, &tr)
	valid(t, "Track", tr)
	return tr
}
func TestAnalyseMetrics(t *testing.T) {
	f := setup(t)
	for _, m := range []api.LoudnessAnalysisCreateMetric{"integratedLufs", "meanDbfs", "samplePeakDbfs", "truePeakDbtp"} {
		f.c.RequestID = string(m)
		q := api.AnalyseLoudnessRequest{Body: api.LoudnessAnalysisCreate{Metric: m, TrackIds: []string{"good", "bad"}}}
		j, e := f.s.AnalyseLoudness(ctx, f.c, q)
		if e != nil {
			t.Fatal(e)
		}
		valid(t, "Job", j)
		if got := f.wait(t, j.JobId); got.Status != "partiallySucceeded" {
			t.Fatalf("%+v", got)
		}
		items := f.items(t, j.JobId)
		if len(items) != 2 || items[0].Result == nil || items[1].Error == nil {
			t.Fatalf("%+v", items)
		}
		tr := f.track(t, "good")
		found := false
		for _, v := range *tr.Loudness {
			if string(v.Metric) == string(m) {
				found = true
				if v.Value != -20 || v.AssetHash != hash([]byte("original:good")) {
					t.Fatal(v)
				}
			}
		}
		if !found {
			t.Fatal("measurement absent")
		}
		again, e := f.s.AnalyseLoudness(ctx, f.c, q)
		if e != nil || again.JobId != j.JobId {
			t.Fatalf("replay %+v %v", again, e)
		}
	}
}
func normal(mode string, backup, hierarchy bool) api.NormaliseAudioRequest {
	g := float64(3)
	grant := "grant"
	q := api.NormaliseAudioRequest{Body: api.NormalisationCreate{TrackIds: &[]string{"good"}, ExplicitGainDb: &g, OutputMode: api.NormalisationCreateOutputMode(mode), Backup: backup, PreserveRelativeHierarchy: hierarchy}}
	if mode == "separate" {
		q.Body.OutputGrantId = &grant
		q.Body.Profile = &api.DiscEncoding{Format: "flac"}
	}
	return q
}
func TestNormaliseModes(t *testing.T) {
	for _, mode := range []string{"separate", "overwrite"} {
		for _, flag := range []bool{false, true} {
			t.Run(fmt.Sprint(mode, flag), func(t *testing.T) {
				f := setup(t)
				q := normal(mode, flag, flag)
				j, e := f.s.NormaliseAudio(ctx, f.c, q)
				if e != nil {
					t.Fatal(e)
				}
				valid(t, "Job", j)
				if j = f.wait(t, j.JobId); j.Status != "succeeded" {
					t.Fatalf("%+v", j)
				}
				f.items(t, j.JobId)
				original := filepath.Join(f.root, "album", "good.flac")
				output := original
				if mode == "separate" {
					output = filepath.Join(f.out, "good.flac")
					if flag {
						output = filepath.Join(f.out, "album", "good.flac")
					}
					b, _ := os.ReadFile(original)
					if string(b) != "original:good" {
						t.Fatal(string(b))
					}
				}
				b, e := os.ReadFile(output)
				if e != nil || string(b) != "encoded:flac:3" {
					t.Fatalf("%q %v", b, e)
				}
				if mode == "overwrite" {
					tr := f.track(t, "good")
					if tr.Loudness != nil {
						t.Fatal("stale loudness")
					}
					s, _ := f.r.Snapshot(ctx)
					defer s.Close()
					v, _ := s.Get(storage.Assets, *tr.Availability.AssetId)
					var a api.Asset
					json.Unmarshal(v, &a)
					valid(t, "Asset", a)
					if a.Sha256 != hash(b) {
						t.Fatal(a)
					}
					backup, e := os.ReadFile(original + ".bak")
					if flag && (e != nil || string(backup) != "original:good") {
						t.Fatalf("backup %q %v", backup, e)
					}
					if !flag && !os.IsNotExist(e) {
						t.Fatal("unexpected backup")
					}
				}
			})
		}
	}
	f := setup(t)
	for _, q := range []api.NormaliseAudioRequest{func() api.NormaliseAudioRequest {
		q := normal("overwrite", false, false)
		q.Body.ExplicitGainDb = nil
		return q
	}(), func() api.NormaliseAudioRequest {
		q := normal("overwrite", false, false)
		m := api.NormalisationCreateTargetMetric("meanDbfs")
		v := float64(-14)
		q.Body.TargetMetric = &m
		q.Body.TargetValue = &v
		return q
	}()} {
		_, e := f.s.NormaliseAudio(ctx, f.c, q)
		var a *apicore.APIError
		if !errors.As(e, &a) || a.Code != "invalid_request" {
			t.Fatalf("%v", e)
		}
	}
}
func TestNormaliseCommitFailureRestores(t *testing.T) {
	f := setup(t)
	f.r.mu.Lock()
	f.r.fail = true
	f.r.mu.Unlock()
	j, e := f.s.NormaliseAudio(ctx, f.c, normal("overwrite", true, false))
	if e != nil {
		t.Fatal(e)
	}
	if j = f.wait(t, j.JobId); j.Status != "failed" {
		t.Fatal(j.Status)
	}
	p := filepath.Join(f.root, "album", "good.flac")
	b, _ := os.ReadFile(p)
	if string(b) != "original:good" {
		t.Fatalf("%q", b)
	}
	entries, _ := os.ReadDir(filepath.Dir(p))
	for _, v := range entries {
		if v.Name() != "good.flac" && v.Name() != "bad.flac" {
			t.Fatal("leftover", v.Name())
		}
	}
}
func TestCancelAndPartialFailure(t *testing.T) {
	f := setup(t)
	reached := make(chan struct{})
	release := make(chan struct{})
	f.s.options.Analyser = analyserFunc(func(c context.Context, p string, m api.LoudnessMeasurementMetric) (float64, error) {
		close(reached)
		<-release
		return -20, nil
	})
	j, e := f.s.AnalyseLoudness(ctx, f.c, api.AnalyseLoudnessRequest{Body: api.LoudnessAnalysisCreate{Metric: "integratedLufs", TrackIds: []string{"good", "bad"}}})
	if e != nil {
		t.Fatal(e)
	}
	<-reached
	if _, e = f.j.Cancel(ctx, f.c.Principal, j.JobId); e != nil {
		t.Fatal(e)
	}
	close(release)
	if j = f.wait(t, j.JobId); j.Status != "cancelled" {
		t.Fatal(j.Status)
	}
	f.j.Close()
	if f.track(t, "good").Loudness != nil || len(f.items(t, j.JobId)) != 0 {
		t.Fatal("cancelled batch committed")
	}
}
func TestGainDiagnostics(t *testing.T) {
	f := setup(t)
	m := -20.0
	g := playback.NormalisationGainDb(&api.PlaybackProcessing{Normalisation: true, TargetLufs: -14}, m, true)
	for _, ok := range []bool{true, false} {
		f.s.options.Playback = gainReader{g, &m, ok}
		d, e := f.s.PlaybackGainDiagnostics(ctx, f.c)
		if e != nil {
			t.Fatal(e)
		}
		snapshot := api.DiagnosticSnapshot{MemoryBytes: "0", Playback: &d}
		valid(t, "DiagnosticSnapshot", snapshot)
		if ok && (d.NormalisationGainDb == nil || *d.NormalisationGainDb != *g) {
			t.Fatal(d)
		}
		if !ok && d.NormalisationGainDb != nil {
			t.Fatal("invented gain")
		}
	}
}

func TestTargetGainAndPartialFailure(t *testing.T) {
	f := setup(t)
	metric := api.NormalisationCreateTargetMetric("integratedLufs")
	target := float64(30)
	q := normal("overwrite", false, false)
	q.Body.ExplicitGainDb = nil
	q.Body.TargetMetric = &metric
	q.Body.TargetValue = &target
	q.Body.TrackIds = &[]string{"good", "bad"}
	j, e := f.s.NormaliseAudio(ctx, f.c, q)
	if e != nil {
		t.Fatal(e)
	}
	j = f.wait(t, j.JobId)
	if j.Status != "partiallySucceeded" {
		t.Fatal(j.Status)
	}
	items := f.items(t, j.JobId)
	got, e := items[0].Result.AsNormalisationItemResult()
	if e != nil {
		t.Fatal(e)
	}
	expected := playback.NormalisationGainDb(&api.PlaybackProcessing{Normalisation: true, TargetLufs: target}, -20, true)
	if got.GainDb != *expected || items[1].Status != "failed" {
		t.Fatal(items)
	}
}
func TestAnalysisRejectsChangedFile(t *testing.T) {
	f := setup(t)
	f.s.options.Analyser = analyserFunc(func(_ context.Context, p string, _ api.LoudnessMeasurementMetric) (float64, error) {
		return -20, os.WriteFile(p, []byte("changed during analysis"), 0600)
	})
	j, e := f.s.AnalyseLoudness(ctx, f.c, api.AnalyseLoudnessRequest{Body: api.LoudnessAnalysisCreate{Metric: "integratedLufs", TrackIds: []string{"good"}}})
	if e != nil {
		t.Fatal(e)
	}
	f.wait(t, j.JobId)
	items := f.items(t, j.JobId)
	if len(items) != 1 || items[0].Status != "failed" || f.track(t, "good").Loudness != nil {
		t.Fatal("stale measurement committed", items)
	}
}
func TestIdempotencyAndValidation(t *testing.T) {
	f := setup(t)
	q := api.AnalyseLoudnessRequest{Body: api.LoudnessAnalysisCreate{Metric: "meanDbfs", TrackIds: []string{"good"}}}
	j, e := f.s.AnalyseLoudness(ctx, f.c, q)
	if e != nil {
		t.Fatal(e)
	}
	f.wait(t, j.JobId)
	q.Body.Metric = "integratedLufs"
	_, e = f.s.AnalyseLoudness(ctx, f.c, q)
	var a *apicore.APIError
	if !errors.As(e, &a) || a.Code != "precondition_failed" {
		t.Fatal(e)
	}
	f.c.RequestID = ""
	_, e = f.s.AnalyseLoudness(ctx, f.c, q)
	if !errors.As(e, &a) || a.Code != "invalid_request" {
		t.Fatal(e)
	}
	f.c.RequestID = "device"
	f.c.Principal = apicore.DevicePrincipal("dev_other", apicore.ScopeSet{"library.write": {}})
	_, e = f.s.NormaliseAudio(ctx, f.c, normal("overwrite", false, false))
	if !errors.As(e, &a) || a.Code != "permission_denied" {
		t.Fatal(e)
	}
}
func TestDiagnosticMerge(t *testing.T) {
	f := setup(t)
	sources := []string{"cpu"}
	snapshot, e := f.s.MergePlaybackGainDiagnostics(ctx, f.c, api.DiagnosticSnapshot{MemoryBytes: "0", UnavailableSources: &sources})
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "DiagnosticSnapshot", snapshot)
	if snapshot.Playback.NormalisationGainDb != nil || len(*snapshot.UnavailableSources) != 3 || (*snapshot.UnavailableSources)[1] != "playback.normalisationGainDb" {
		t.Fatal(snapshot)
	}
}
func TestAdapterArgumentsAndMeasurementParsing(t *testing.T) {
	for _, format := range []api.DiscEncodingFormat{"flac", "wav", "mp3", "aac", "alac"} {
		args, e := encodingArguments("input", "output", 3, api.DiscEncoding{Format: format})
		if e != nil || args[len(args)-1] != "output" {
			t.Fatal(args, e)
		}
	}
	for _, m := range []api.LoudnessMeasurementMetric{"integratedLufs", "truePeakDbtp"} {
		v, e := parseLoudnorm([]byte("log\n"+`{"input_i":"-20","input_tp":"-2"}`), m)
		want := float64(-20)
		if m == "truePeakDbtp" {
			want = -2
		}
		if e != nil || v != want {
			t.Fatal(v, e)
		}
	}
}

func TestCommittedLoudnessSource(t *testing.T) {
	f := setup(t)
	j, e := f.s.AnalyseLoudness(ctx, f.c, api.AnalyseLoudnessRequest{Body: api.LoudnessAnalysisCreate{Metric: "integratedLufs", TrackIds: []string{"good"}}})
	if e != nil {
		t.Fatal(e)
	}
	f.wait(t, j.JobId)
	value, ok, e := (RepositoryLoudness{Repository: f.r}).IntegratedLoudness(ctx, "good")
	if e != nil || !ok || value != (*f.track(t, "good").Loudness)[0].Value {
		t.Fatal(value, ok, e)
	}
}
func TestCancellationRetainsCommittedBatch(t *testing.T) {
	f := setup(t)
	s, _ := f.r.Snapshot(ctx)
	rev := s.Revision()
	b, _ := s.Get(storage.Tracks, "good")
	s.Close()
	var tr api.Track
	json.Unmarshal(b, &tr)
	changes := []repository.EntityChange{}
	ids := []string{}
	for i := 0; i < 201; i++ {
		id := fmt.Sprintf("track_%03d", i)
		ids = append(ids, id)
		tr.Id = id
		changes = append(changes, entity(storage.Tracks, id, tr), entity(storage.FileLocators, id, api.FileLocator{Path: filepath.Join(f.root, "album", "good.flac")}))
	}
	if _, e := f.r.Commit(ctx, repository.CommitRequest{ExpectedRevision: rev, Entities: changes}); e != nil {
		t.Fatal(e)
	}
	calls := 0
	reached := make(chan struct{})
	release := make(chan struct{})
	f.s.options.Analyser = analyserFunc(func(c context.Context, _ string, _ api.LoudnessMeasurementMetric) (float64, error) {
		calls++
		if calls == 201 {
			close(reached)
			<-release
		}
		return -20, nil
	})
	j, e := f.s.AnalyseLoudness(ctx, f.c, api.AnalyseLoudnessRequest{Body: api.LoudnessAnalysisCreate{Metric: "meanDbfs", TrackIds: ids}})
	if e != nil {
		t.Fatal(e)
	}
	select {
	case <-reached:
	case <-time.After(15 * time.Second):
		t.Fatal("second batch timeout")
	}
	if _, e = f.j.Cancel(ctx, f.c.Principal, j.JobId); e != nil {
		t.Fatal(e)
	}
	close(release)
	f.j.Close()
	if len(f.items(t, j.JobId)) != 200 || f.track(t, ids[199]).Loudness == nil || f.track(t, ids[200]).Loudness != nil {
		t.Fatal("batch cancellation was not atomic")
	}
}

type retryJobs struct {
	JobAcceptor
	fail      bool
	conflicts int
}

func (j *retryJobs) Start(id string, r jobs.Runner) error {
	if j.fail {
		j.fail = false
		return apicore.DependencyUnavailable()
	}
	return j.JobAcceptor.Start(id, r)
}
func TestRetryQueuedAcceptance(t *testing.T) {
	f := setup(t)
	f.s.options.Jobs = &retryJobs{JobAcceptor: f.j, fail: true}
	q := api.AnalyseLoudnessRequest{Body: api.LoudnessAnalysisCreate{Metric: "meanDbfs", TrackIds: []string{"good"}}}
	first, e := f.s.AnalyseLoudness(ctx, f.c, q)
	if e == nil {
		t.Fatal("expected injected start failure")
	}
	second, e := f.s.AnalyseLoudness(ctx, f.c, q)
	if e != nil || second.JobId != first.JobId {
		t.Fatal(second, e)
	}
	s, _ := f.r.Snapshot(ctx)
	rec, _ := s.Job(second.JobId)
	s.Close()
	var durable api.Job
	json.Unmarshal(rec.Value, &durable)
	if durable.Status == "queued" {
		t.Fatal("accepted retry did not start runner")
	}
	f.wait(t, second.JobId)
}

func TestRevisionConflictRestoresAndRetries(t *testing.T) {
	for _, count := range []int{1, 8} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			f := setup(t)
			f.r.mu.Lock()
			f.r.conflicts = count
			f.r.mu.Unlock()
			j, e := f.s.NormaliseAudio(ctx, f.c, normal("overwrite", true, false))
			if e != nil {
				t.Fatal(e)
			}
			j = f.wait(t, j.JobId)
			want := "succeeded"
			bytes := "encoded:flac:3"
			if count == 8 {
				want = "failed"
				bytes = "original:good"
			}
			if count == 8 && (j.Error == nil || string(j.Error.Code) != "resource_busy") {
				t.Fatalf("expected resource_busy: %+v", j)
			}
			if string(j.Status) != want {
				t.Fatalf("%+v", j)
			}
			b, e := os.ReadFile(filepath.Join(f.root, "album", "good.flac"))
			if e != nil || string(b) != bytes {
				t.Fatal(string(b), e)
			}
			entries, _ := os.ReadDir(filepath.Join(f.root, "album"))
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), ".loudness-") {
					t.Fatal(entry.Name())
				}
			}
		})
	}
}
func TestConcurrentIdempotentAcceptance(t *testing.T) {
	f := setup(t)
	q := api.AnalyseLoudnessRequest{Body: api.LoudnessAnalysisCreate{Metric: "meanDbfs", TrackIds: []string{"good"}}}
	type response struct {
		job api.Job
		err error
	}
	responses := make(chan response, 8)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); j, e := f.s.AnalyseLoudness(ctx, f.c, q); responses <- response{j, e} }()
	}
	wg.Wait()
	close(responses)
	id := ""
	for v := range responses {
		if v.err != nil {
			t.Fatal(v.err)
		}
		valid(t, "Job", v.job)
		if id != "" && id != v.job.JobId {
			t.Fatal("duplicate job")
		}
		id = v.job.JobId
	}
	f.wait(t, id)
}

func (f *fixture) validStore(t *testing.T) {
	t.Helper()
	snap, e := f.r.Snapshot(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer snap.Close()
	for _, collection := range []string{storage.Tracks, storage.Assets, storage.FileLocators, storage.JobDefinitions, storage.JobItems} {
		after := ""
		for {
			entries, cursor := snap.List(collection, repository.ListOptions{After: after, Limit: 200})
			for _, entry := range entries {
				var value any
				if e = json.Unmarshal(entry.Value, &value); e != nil {
					t.Fatal(e)
				}
				valid(t, storage.Schemas[collection], value)
			}
			if cursor == "" {
				break
			}
			after = cursor
		}
	}
	if e = snap.Err(); e != nil {
		t.Fatal(e)
	}
}

func TestAllItemsFailedRetainsReason(t *testing.T) {
	f := setup(t)
	j, e := f.s.AnalyseLoudness(ctx, f.c, api.AnalyseLoudnessRequest{Body: api.LoudnessAnalysisCreate{Metric: "meanDbfs", TrackIds: []string{"bad"}}})
	if e != nil {
		t.Fatal(e)
	}
	j = f.wait(t, j.JobId)
	if j.Status != "failed" || j.Error == nil || string(j.Error.Code) != "precondition_failed" {
		t.Fatalf("%+v", j)
	}
}

func TestResultRefsFollowable(t *testing.T) {
	f := setup(t)
	j, e := f.s.AnalyseLoudness(ctx, f.c, api.AnalyseLoudnessRequest{Body: api.LoudnessAnalysisCreate{Metric: "meanDbfs", TrackIds: []string{"good"}}})
	if e != nil {
		t.Fatal(e)
	}
	j = f.wait(t, j.JobId)
	result, e := j.Result.AsLoudnessAnalysisResult()
	if e != nil {
		t.Fatal(e)
	}
	ref := result.MeasurementsPageRef
	page, e := f.j.ListJobItems(ctx, f.c.Principal, j.JobId, api.JobItemQuery{Cursor: &ref.Cursor, SnapshotRevision: &ref.SnapshotRevision})
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "JobItemPage", page)
	if len(page.Items) != 1 {
		t.Fatal(page)
	}
}

// A replay of a request whose job already finished returns the persisted
// job state, not a synthetic queued/revision-1 job.
func TestAnalyseReplayReturnsPersistedState(t *testing.T) {
	f := setup(t)
	f.c.RequestID = "replay-state"
	q := api.AnalyseLoudnessRequest{Body: api.LoudnessAnalysisCreate{Metric: "integratedLufs", TrackIds: []string{"good"}}}
	j, e := f.s.AnalyseLoudness(ctx, f.c, q)
	if e != nil {
		t.Fatal(e)
	}
	done := f.wait(t, j.JobId)
	if done.Status == "queued" {
		t.Fatalf("job did not run: %+v", done)
	}
	again, e := f.s.AnalyseLoudness(ctx, f.c, q)
	if e != nil {
		t.Fatal(e)
	}
	if again.Status != done.Status || again.Revision != done.Revision {
		t.Fatalf("replay %+v, durable %+v", again, done)
	}
}
