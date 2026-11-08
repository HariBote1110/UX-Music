package loudnessjobs

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
)

// countingAnalyser counts every measurement. Its true peak is fixed; the
// integrated loudness is -20 LUFS, and any path containing "bad" fails.
type countingAnalyser struct {
	mu       sync.Mutex
	calls    int
	truePeak float64
}

func (a *countingAnalyser) Measure(_ context.Context, p string, m api.LoudnessMeasurementMetric) (float64, error) {
	a.mu.Lock()
	a.calls++
	a.mu.Unlock()
	if strings.Contains(p, "bad") {
		return 0, apicore.PreconditionFailed()
	}
	if m == "truePeakDbtp" {
		return a.truePeak, nil
	}
	return -20, nil
}

func (a *countingAnalyser) count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.calls
}

// previewRequest targets integratedLufs -14, so every -20 LUFS file has a planned gain of +6.
func previewRequest(ids []api.GrantId, mode string, output api.GrantId) api.PreviewNormalisationRequest {
	metric := api.NormalisationCreateTargetMetric("integratedLufs")
	value := float64(-14)
	q := api.PreviewNormalisationRequest{Body: api.NormalisationCreate{GrantIds: &ids, TargetMetric: &metric, TargetValue: &value, OutputMode: api.NormalisationCreateOutputMode(mode), Backup: false, PreserveRelativeHierarchy: false}}
	if mode == "separate" {
		q.Body.OutputGrantId = &output
	}
	return q
}

// previewAndWait accepts a preview under a fresh request identifier and waits for it.
func previewAndWait(t *testing.T, f *fixture, name string, q api.PreviewNormalisationRequest) (api.Job, []api.JobItem) {
	t.Helper()
	f.c.RequestID = name
	j, e := f.s.PreviewNormalisation(ctx, f.c, q)
	if e != nil {
		t.Fatalf("%s: %v", name, e)
	}
	valid(t, "Job", j)
	j = f.wait(t, j.JobId)
	return j, f.items(t, j.JobId)
}

// treeState lists every directory and file (with content digests) under roots.
func treeState(t *testing.T, roots ...string) string {
	t.Helper()
	var lines []string
	for _, root := range roots {
		if e := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				lines = append(lines, "dir "+p)
				return nil
			}
			b, e := os.ReadFile(p)
			lines = append(lines, "file "+p+" "+hash(b))
			return e
		}); e != nil {
			t.Fatal(e)
		}
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

func TestPreviewReportsPlanForEachSourceFormat(t *testing.T) {
	cases := []struct {
		name, source, mode string
		profile            *api.DiscEncoding
		clips, reencodes   bool
		outputBase         string
	}{
		{"flac overwrite", "a.flac", "overwrite", nil, true, false, "a.flac"},
		{"flac separate", "a.flac", "separate", nil, true, false, "a.flac"},
		{"wav overwrite", "a.wav", "overwrite", nil, true, false, "a.wav"},
		{"wav separate", "a.wav", "separate", nil, true, false, "a.wav"},
		{"mp3 overwrite", "a.mp3", "overwrite", nil, false, true, "a.mp3"},
		{"mp3 separate", "a.mp3", "separate", nil, false, false, "a.mp3"},
		{"m4a overwrite", "a.m4a", "overwrite", nil, false, true, "a.m4a"},
		{"m4a separate becomes flac", "a.m4a", "separate", nil, true, false, "a.flac"},
		{"mp3 separate to flac profile", "a.mp3", "separate", profilePtr("flac"), true, false, "a.flac"},
		{"flac separate to mp3 profile", "a.flac", "separate", profilePtr("mp3"), false, false, "a.mp3"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := setup(t)
			analyser := &countingAnalyser{truePeak: -2}
			f.s.options.Analyser = analyser
			f.s.options.Encoder = &recordingEncoder{}
			src := f.dropped(t, c.source)
			out := t.TempDir()
			resolvedOut, _ := filepath.EvalSymlinks(out)
			f.s.options.Grants = grantTable{"out": {[]string{out}, "directory"}, "src": {[]string{src}, "file"}}
			q := previewRequest([]api.GrantId{"src"}, c.mode, "out")
			q.Body.Profile = c.profile
			_, items := previewAndWait(t, f, c.name, q)
			if len(items) != 1 {
				t.Fatalf("%+v", items)
			}
			if items[0].Status != "succeeded" {
				t.Fatalf("%+v", items[0])
			}
			r, e := items[0].Result.AsNormalisationPreviewItemResult()
			if e != nil {
				t.Fatal(e)
			}
			valid(t, "NormalisationPreviewItemResult", r)
			if r.TrackId != nil || r.GrantId == nil || r.SourcePath != src {
				t.Fatalf("identity: %+v", r)
			}
			if r.MeasuredValue == nil || *r.MeasuredValue != -20 || r.TruePeakDbtp == nil || *r.TruePeakDbtp != -2 {
				t.Fatalf("measurements: %+v", r)
			}
			if r.PlannedGainDb != 6 || r.AppliedGainDb != 6 {
				t.Fatalf("gain planned=%v applied=%v", r.PlannedGainDb, r.AppliedGainDb)
			}
			if r.Clips != c.clips || r.ReencodesLossy != c.reencodes {
				t.Fatalf("clips=%v reencodes=%v, want %v %v", r.Clips, r.ReencodesLossy, c.clips, c.reencodes)
			}
			want := src
			if c.mode == "separate" {
				want = filepath.Join(resolvedOut, c.outputBase)
			}
			if r.OutputPath != want {
				t.Fatalf("output %q want %q", r.OutputPath, want)
			}
		})
	}
}

func TestPreviewAgreesWithNormalise(t *testing.T) {
	f := setup(t)
	f.s.options.Analyser = &countingAnalyser{truePeak: -2}
	rec := &recordingEncoder{}
	f.s.options.Encoder = rec
	loud := f.dropped(t, "loud.flac")
	quiet := f.dropped(t, "quiet.mp3")
	previewOut, normaliseOut := t.TempDir(), t.TempDir()
	f.s.options.Grants = grantTable{"previewOut": {[]string{previewOut}, "directory"}, "normaliseOut": {[]string{normaliseOut}, "directory"}, "loud": {[]string{loud}, "file"}, "quiet": {[]string{quiet}, "file"}}
	ids := []api.GrantId{"loud", "quiet"}
	pq := previewRequest(ids, "separate", "previewOut")
	pq.Body.PreventClipping = boolPtr(true)
	_, previewItems := previewAndWait(t, f, "preview", pq)

	nq := grantRequest(ids, "separate", 0)
	nq.Body.ExplicitGainDb = nil
	metric := api.NormalisationCreateTargetMetric("integratedLufs")
	value := float64(-14)
	nq.Body.TargetMetric = &metric
	nq.Body.TargetValue = &value
	nq.Body.OutputGrantId = ptrGrant("normaliseOut")
	nq.Body.PreventClipping = boolPtr(true)
	f.c.RequestID = "normalise"
	j, e := f.s.NormaliseAudio(ctx, f.c, nq)
	if e != nil {
		t.Fatal(e)
	}
	if j = f.wait(t, j.JobId); j.Status != "succeeded" {
		t.Fatalf("%+v", j)
	}
	normaliseItems := f.items(t, j.JobId)
	if len(previewItems) != 2 || len(normaliseItems) != 2 {
		t.Fatalf("%+v %+v", previewItems, normaliseItems)
	}
	for i := range previewItems {
		p, e := previewItems[i].Result.AsNormalisationPreviewItemResult()
		if e != nil {
			t.Fatal(e)
		}
		n, e := normaliseItems[i].Result.AsNormalisationItemResult()
		if e != nil {
			t.Fatal(e)
		}
		if p.AppliedGainDb != n.GainDb {
			t.Fatalf("item %d gain preview=%v apply=%v", i, p.AppliedGainDb, n.GainDb)
		}
		// The two runs write to different folders, so compare the path inside each folder.
		resolvedPreview, _ := filepath.EvalSymlinks(previewOut)
		resolvedNormalise, _ := filepath.EvalSymlinks(normaliseOut)
		previewRel, _ := filepath.Rel(resolvedPreview, p.OutputPath)
		normaliseRel, _ := filepath.Rel(resolvedNormalise, n.OutputPath)
		if previewRel != normaliseRel {
			t.Fatalf("item %d output preview=%q apply=%q", i, previewRel, normaliseRel)
		}
		if _, e := os.Stat(n.OutputPath); e != nil {
			t.Fatal(e)
		}
	}
}

func ptrGrant(id string) *api.GrantId {
	g := api.GrantId(id)
	return &g
}

func TestPreviewWritesNoFile(t *testing.T) {
	f := setup(t)
	f.s.options.Analyser = &countingAnalyser{truePeak: -2}
	f.s.options.Encoder = &recordingEncoder{}
	nested := f.dropped(t, "tree/a/x.flac")
	out := t.TempDir()
	f.s.options.Grants = grantTable{"out": {[]string{out}, "directory"}, "x": {[]string{nested}, "file"}}
	before := treeState(t, f.root, out)
	q := previewRequest([]api.GrantId{"x"}, "separate", "out")
	q.Body.PreserveRelativeHierarchy = true
	q.Body.Backup = true
	if _, items := previewAndWait(t, f, "nowrite", q); len(items) != 1 {
		t.Fatalf("%+v", items)
	}
	ow := previewRequest([]api.GrantId{"x"}, "overwrite", "")
	previewAndWait(t, f, "nowrite-overwrite", ow)
	if after := treeState(t, f.root, out); after != before {
		t.Fatalf("preview changed the tree:\nbefore\n%s\nafter\n%s", before, after)
	}
}

func TestPreviewMeasurementCache(t *testing.T) {
	f := setup(t)
	analyser := &countingAnalyser{truePeak: -2}
	f.s.options.Analyser = analyser
	f.s.options.Encoder = &recordingEncoder{}
	a := f.dropped(t, "cache/a.flac")
	b := f.dropped(t, "cache/b.mp3")
	out := t.TempDir()
	f.s.options.Grants = grantTable{"out": {[]string{out}, "directory"}, "a": {[]string{a}, "file"}, "b": {[]string{b}, "file"}}
	q := previewRequest([]api.GrantId{"a", "b"}, "separate", "out")
	q.Body.PreventClipping = boolPtr(true)

	previewAndWait(t, f, "first", q)
	first := analyser.count()
	if first == 0 {
		t.Fatal("first preview measured nothing")
	}
	previewAndWait(t, f, "second", q)
	if got := analyser.count(); got != first {
		t.Fatalf("unchanged files measured again: %d -> %d", first, got)
	}
	if e := os.WriteFile(a, []byte("changed content"), 0600); e != nil {
		t.Fatal(e)
	}
	previewAndWait(t, f, "third", q)
	// Only a.flac changed: its integrated loudness and true peak are measured again.
	if got := analyser.count(); got != first+2 {
		t.Fatalf("changed file measured %d times, want 2", got-first)
	}
}

func TestAnalyseFillsCacheForPreview(t *testing.T) {
	f := setup(t)
	analyser := &countingAnalyser{truePeak: -2}
	f.s.options.Analyser = analyser
	f.s.options.Encoder = &recordingEncoder{}
	for _, m := range []api.LoudnessAnalysisCreateMetric{"integratedLufs", "truePeakDbtp"} {
		f.c.RequestID = "analyse-" + string(m)
		j, e := f.s.AnalyseLoudness(ctx, f.c, api.AnalyseLoudnessRequest{Body: api.LoudnessAnalysisCreate{Metric: m, TrackIds: []string{"good"}}})
		if e != nil {
			t.Fatal(e)
		}
		if j = f.wait(t, j.JobId); j.Status != "succeeded" {
			t.Fatalf("%+v", j)
		}
	}
	measured := analyser.count()
	good := filepath.Join(f.root, "album", "good.flac")
	out := t.TempDir()
	f.s.options.Grants = grantTable{"out": {[]string{out}, "directory"}, "good": {[]string{good}, "file"}}
	q := previewRequest([]api.GrantId{"good"}, "separate", "out")
	q.Body.PreventClipping = boolPtr(true)
	previewAndWait(t, f, "after-analyse", q)
	if got := analyser.count(); got != measured {
		t.Fatalf("preview measured %d files again after analyse", got-measured)
	}
}

func TestDirectoryGrantExpandsInRun(t *testing.T) {
	root := filepath.Join(t.TempDir(), "folder")
	for _, rel := range []string{"b.mp3", "a/c.ogg", "a/F.FLAC", "a/.hidden.flac", "e.txt", "z.wav"} {
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0700)
		os.WriteFile(p, []byte(rel), 0600)
	}
	f := setup(t)
	f.s.options.Encoder = &recordingEncoder{}
	f.s.options.Grants = grantTable{"grant": {[]string{f.out}, "directory"}, "dir": {[]string{root}, "directory"}}
	var walks atomic.Int32
	original := walkDirectory
	walkDirectory = func(p string, fn fs.WalkDirFunc) error {
		walks.Add(1)
		return original(p, fn)
	}
	defer func() { walkDirectory = original }()
	j, e := f.s.NormaliseAudio(ctx, f.c, grantRequest([]api.GrantId{"dir"}, "separate", 1))
	if e != nil {
		t.Fatal(e)
	}
	if walks.Load() != 0 {
		t.Fatalf("acceptance walked the folder %d times", walks.Load())
	}
	if j = f.wait(t, j.JobId); j.Status != "succeeded" {
		t.Fatalf("%+v", j)
	}
	if walks.Load() == 0 {
		t.Fatal("the run did not expand the folder")
	}
	if items := f.items(t, j.JobId); len(items) != 4 {
		t.Fatalf("%d items", len(items))
	}
	if j.Progress.ItemsTotal == nil || *j.Progress.ItemsTotal != 4 {
		t.Fatalf("progress total %+v", j.Progress)
	}
}

func TestDirectoryGrantMissingFailsInRun(t *testing.T) {
	f := setup(t)
	f.s.options.Encoder = &recordingEncoder{}
	missing := filepath.Join(t.TempDir(), "gone")
	f.s.options.Grants = grantTable{"grant": {[]string{f.out}, "directory"}, "dir": {[]string{missing}, "directory"}}
	j, e := f.s.NormaliseAudio(ctx, f.c, grantRequest([]api.GrantId{"dir"}, "separate", 1))
	if e != nil {
		t.Fatalf("acceptance refused a grant that resolves: %v", e)
	}
	if j = f.wait(t, j.JobId); j.Status != "failed" {
		t.Fatalf("%+v", j)
	}
	items := f.items(t, j.JobId)
	if len(items) != 1 || items[0].Error == nil || items[0].Error.Code != "precondition_failed" {
		t.Fatalf("%+v", items)
	}
}

func TestPreviewRequestValidation(t *testing.T) {
	f := setup(t)
	f.s.options.Analyser = &countingAnalyser{truePeak: -2}
	f.s.options.Encoder = &recordingEncoder{}
	f.s.options.Grants = grantTable{"out": {[]string{f.out}, "directory"}, "ga": {[]string{f.dropped(t, "x.flac")}, "file"}}
	neither := previewRequest(nil, "separate", "out")
	duplicate := previewRequest([]api.GrantId{"ga", "ga"}, "separate", "out")
	overwriteProfile := previewRequest([]api.GrantId{"ga"}, "overwrite", "")
	overwriteProfile.Body.Profile = profilePtr("flac")
	tooMany := previewRequest(nil, "separate", "out")
	trackIDs := make([]string, 3000)
	tooMany.Body.TrackIds = &trackIDs
	grantIDs := make([]api.GrantId, 2001)
	for i := range grantIDs {
		grantIDs[i] = api.GrantId(fmt.Sprintf("g%d", i))
	}
	tooMany.Body.GrantIds = &grantIDs
	for name, q := range map[string]api.PreviewNormalisationRequest{"neither": neither, "duplicate": duplicate, "overwriteProfile": overwriteProfile, "tooMany": tooMany} {
		_, e := f.s.PreviewNormalisation(ctx, f.c, q)
		var a *apicore.APIError
		if e == nil || !errors.As(e, &a) || a.Code != "invalid_request" {
			t.Fatalf("%s: %v", name, e)
		}
	}
}

func TestPreviewFailedItemKeepsIdentity(t *testing.T) {
	f := setup(t)
	f.s.options.Analyser = &countingAnalyser{truePeak: -2}
	metric := api.NormalisationCreateTargetMetric("integratedLufs")
	value := float64(-14)
	q := api.PreviewNormalisationRequest{Body: api.NormalisationCreate{TrackIds: &[]string{"good", "bad"}, TargetMetric: &metric, TargetValue: &value, OutputMode: "overwrite"}}
	j, items := previewAndWait(t, f, "failed-identity", q)
	if j.Status != "partiallySucceeded" || len(items) != 2 {
		t.Fatalf("%+v %+v", j, items)
	}
	good, e := items[0].Result.AsNormalisationPreviewItemResult()
	if e != nil || good.TrackId == nil || *good.TrackId != "good" || good.MeasuredValue == nil {
		t.Fatalf("good: %+v %v", good, e)
	}
	bad, e := items[1].Result.AsNormalisationPreviewItemResult()
	if e != nil || items[1].Status != "failed" || items[1].Error == nil || items[1].Error.Code != "precondition_failed" || bad.TrackId == nil || *bad.TrackId != "bad" {
		t.Fatalf("bad: %+v %+v %v", items[1], bad, e)
	}
	result, e := j.Result.AsNormalisationPreviewResult()
	if e != nil || result.Kind != "normalisationPreviewResult" {
		t.Fatalf("%+v %v", result, e)
	}
}

func TestPreviewExplicitGainHasNoMeasuredValue(t *testing.T) {
	f := setup(t)
	f.s.options.Analyser = &countingAnalyser{truePeak: -2}
	src := f.dropped(t, "explicit.flac")
	f.s.options.Grants = grantTable{"src": {[]string{src}, "file"}}
	gain := float64(-3)
	q := api.PreviewNormalisationRequest{Body: api.NormalisationCreate{GrantIds: &[]api.GrantId{"src"}, ExplicitGainDb: &gain, OutputMode: "overwrite"}}
	_, items := previewAndWait(t, f, "explicit", q)
	r, e := items[0].Result.AsNormalisationPreviewItemResult()
	if e != nil || r.MeasuredValue != nil || r.PlannedGainDb != -3 || r.AppliedGainDb != -3 || r.TruePeakDbtp == nil {
		t.Fatalf("%+v %v", r, e)
	}
}

// Preview plans library tracks and grant items together, in the same order as
// the normalisation, and writes nothing.
func TestPreviewMixedTracksAndGrants(t *testing.T) {
	f := setup(t)
	f.s.options.Analyser = &countingAnalyser{truePeak: -2}
	f.s.options.Encoder = &recordingEncoder{}
	out := t.TempDir()
	x := f.dropped(t, "x.flac")
	f.s.options.Grants = grantTable{"out": {[]string{out}, "directory"}, "gx": {[]string{x}, "file"}}
	q := previewRequest([]api.GrantId{"gx"}, "separate", "out")
	q.Body.TrackIds = &[]string{"good"}
	_, items := previewAndWait(t, f, "mixed", q)
	if len(items) != 2 {
		t.Fatalf("%+v", items)
	}
	first, e := items[0].Result.AsNormalisationPreviewItemResult()
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "NormalisationPreviewItemResult", first)
	if items[0].Status != "succeeded" || first.TrackId == nil || string(*first.TrackId) != "good" || first.GrantId != nil {
		t.Fatalf("track item: %+v %+v", items[0], first)
	}
	second, e := items[1].Result.AsNormalisationPreviewItemResult()
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "NormalisationPreviewItemResult", second)
	if items[1].Status != "succeeded" || second.TrackId != nil || second.GrantId == nil || second.SourcePath != x {
		t.Fatalf("grant item: %+v %+v", items[1], second)
	}
	if entries, _ := os.ReadDir(out); len(entries) != 0 {
		t.Fatalf("preview wrote %d files", len(entries))
	}
}
