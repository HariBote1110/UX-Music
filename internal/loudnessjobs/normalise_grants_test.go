package loudnessjobs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
)

type grantEntry struct {
	paths []string
	kind  api.FileGrantKind
}

// grantTable resolves grant identifiers to the paths they stand for.
type grantTable map[api.GrantId]grantEntry

func (g grantTable) ResolveGrant(_ context.Context, _ application.Caller, id api.GrantId) ([]string, api.FileGrantKind, error) {
	e, ok := g[id]
	if !ok {
		return nil, "", apicore.NotFound()
	}
	return e.paths, e.kind, nil
}

type recordedCall struct {
	input, output string
	gain          float64
	extension     string
	profile       *api.DiscEncoding
}

// recordingEncoder records every call, and writes a placeholder output file.
type recordingEncoder struct {
	mu    sync.Mutex
	calls []recordedCall
}

func (e *recordingEncoder) record(c recordedCall) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls = append(e.calls, c)
}
func (e *recordingEncoder) Encode(_ context.Context, i, o string, g float64, p api.DiscEncoding) error {
	e.record(recordedCall{input: i, output: o, gain: g, profile: &p})
	return os.WriteFile(o, []byte("encoded"), 0600)
}
func (e *recordingEncoder) EncodeKeptFormat(_ context.Context, i, o string, g float64, ext string) error {
	e.record(recordedCall{input: i, output: o, gain: g, extension: ext})
	return os.WriteFile(o, []byte("kept"), 0600)
}

// measuring reports a fixed true peak and a constant value for every other metric.
func measuring(truePeak float64) analyserFunc {
	return func(_ context.Context, _ string, m api.LoudnessMeasurementMetric) (float64, error) {
		if m == "truePeakDbtp" {
			return truePeak, nil
		}
		return -20, nil
	}
}

func (f *fixture) dropped(t *testing.T, rel string) string {
	t.Helper()
	p := filepath.Join(f.root, "dropped", rel)
	if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(p, []byte("source:"+rel), 0600); e != nil {
		t.Fatal(e)
	}
	return p
}

func gainPtr(v float64) *float64 { return &v }
func boolPtr(v bool) *bool       { return &v }
func profilePtr(f api.DiscEncodingFormat) *api.DiscEncoding {
	return &api.DiscEncoding{Format: f}
}

func grantRequest(ids []api.GrantId, mode string, gain float64) api.NormaliseAudioRequest {
	out := api.GrantId("grant")
	q := api.NormaliseAudioRequest{Body: api.NormalisationCreate{GrantIds: &ids, ExplicitGainDb: gainPtr(gain), OutputMode: api.NormalisationCreateOutputMode(mode), OutputGrantId: &out, Backup: false, PreserveRelativeHierarchy: false}}
	return q
}

func TestNormaliseGrantFilesKeepFormat(t *testing.T) {
	f := setup(t)
	rec := &recordingEncoder{}
	f.s.options.Encoder = rec
	a := f.dropped(t, "a.flac")
	b := f.dropped(t, "b.mp3")
	f.s.options.Grants = grantTable{"grant": {[]string{f.out}, "directory"}, "ga": {[]string{a}, "file"}, "gb": {[]string{b}, "file"}}
	j, e := f.s.NormaliseAudio(ctx, f.c, grantRequest([]api.GrantId{"ga", "gb"}, "separate", 3))
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "Job", j)
	if j = f.wait(t, j.JobId); j.Status != "succeeded" {
		t.Fatalf("%+v", j)
	}
	items := f.items(t, j.JobId)
	if len(items) != 2 {
		t.Fatalf("%+v", items)
	}
	resolved, _ := filepath.EvalSymlinks(f.out)
	want := map[string]string{"ga": filepath.Join(resolved, "a.flac"), "gb": filepath.Join(resolved, "b.mp3")}
	for _, item := range items {
		r, e := item.Result.AsNormalisationItemResult()
		if e != nil {
			t.Fatal(e)
		}
		valid(t, "NormalisationItemResult", r)
		if r.TrackId != nil || r.GrantId == nil {
			t.Fatalf("grant item carries a track: %+v", r)
		}
		output, ok := want[string(*r.GrantId)]
		if !ok || r.OutputPath != output || r.GainDb != 3 {
			t.Fatalf("%+v", r)
		}
		if r.SourcePath != map[string]string{"ga": a, "gb": b}[string(*r.GrantId)] {
			t.Fatalf("source path %q", r.SourcePath)
		}
		if _, e := os.Stat(output); e != nil {
			t.Fatal(e)
		}
	}
	if len(rec.calls) != 2 || rec.calls[0].extension != ".flac" || rec.calls[1].extension != ".mp3" || rec.calls[0].profile != nil {
		t.Fatalf("%+v", rec.calls)
	}
}

func TestNormaliseFolderGrantExpandsLegacyRule(t *testing.T) {
	f := setup(t)
	f.s.options.Encoder = &recordingEncoder{}
	root := filepath.Join(f.root, "folder")
	for _, rel := range []string{"b.mp3", "a/c.ogg", "a/F.FLAC", "a/.hidden.flac", ".dot/d.flac", "e.txt", "z.wav"} {
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0700)
		os.WriteFile(p, []byte(rel), 0600)
	}
	empty := filepath.Join(f.root, "empty")
	os.MkdirAll(empty, 0700)
	f.s.options.Grants = grantTable{"grant": {[]string{f.out}, "directory"}, "dir": {[]string{root}, "directory"}, "none": {[]string{empty}, "directory"}}
	j, e := f.s.NormaliseAudio(ctx, f.c, grantRequest([]api.GrantId{"dir", "none"}, "separate", 1))
	if e != nil {
		t.Fatal(e)
	}
	if j = f.wait(t, j.JobId); j.Status != "partiallySucceeded" {
		t.Fatalf("%+v", j)
	}
	items := f.items(t, j.JobId)
	if len(items) != 5 {
		t.Fatalf("%d items: %+v", len(items), items)
	}
	expected := []string{filepath.Join(root, "a", "F.FLAC"), filepath.Join(root, "a", "c.ogg"), filepath.Join(root, "b.mp3"), filepath.Join(root, "z.wav")}
	if !sort.StringsAreSorted(expected) {
		t.Fatal("expected list not sorted")
	}
	for i, want := range expected {
		r, e := items[i].Result.AsNormalisationItemResult()
		if e != nil || r.SourcePath != want || items[i].Status != "succeeded" {
			t.Fatalf("item %d: %+v %v", i, r, e)
		}
	}
	last := items[4]
	r, e := last.Result.AsNormalisationItemResult()
	if e != nil || last.Status != "failed" || last.Error == nil || last.Error.Code != "precondition_failed" || r.GrantId == nil || string(*r.GrantId) != "none" || r.SourcePath != empty {
		t.Fatalf("empty grant: %+v %+v", last, r)
	}
}

func TestNormaliseRequestValidation(t *testing.T) {
	f := setup(t)
	f.s.options.Encoder = &recordingEncoder{}
	f.s.options.Grants = grantTable{"grant": {[]string{f.out}, "directory"}, "ga": {[]string{f.dropped(t, "x.flac")}, "file"}}
	neither := grantRequest(nil, "separate", 1)
	emptyBoth := grantRequest([]api.GrantId{}, "separate", 1)
	emptyBoth.Body.TrackIds = &[]string{}
	duplicate := grantRequest([]api.GrantId{"ga", "ga"}, "separate", 1)
	tooMany := grantRequest(nil, "separate", 1)
	trackIDs := make([]string, 3000)
	tooMany.Body.TrackIds = &trackIDs
	grantIDs := make([]api.GrantId, 2001)
	for i := range grantIDs {
		grantIDs[i] = api.GrantId(fmt.Sprintf("g%d", i))
	}
	tooMany.Body.GrantIds = &grantIDs
	f.s.options.Grants = grantTable{"grant": {[]string{f.out}, "directory"}, "ga": {[]string{f.dropped(t, "x.flac")}, "file"}, "gb": {[]string{f.dropped(t, "x.flac")}, "file"}}
	overwriteProfile := normal("overwrite", false, false)
	overwriteProfile.Body.Profile = profilePtr("flac")
	for name, q := range map[string]api.NormaliseAudioRequest{"neither": neither, "emptyBoth": emptyBoth, "tooMany": tooMany, "duplicate": duplicate, "overwriteProfile": overwriteProfile} {
		_, e := f.s.NormaliseAudio(ctx, f.c, q)
		var a *apicore.APIError
		if e == nil || !errors.As(e, &a) || a.Code != "invalid_request" {
			t.Fatalf("%s: %v", name, e)
		}
	}
}

// keptFormatArguments must reproduce the legacy codec and picture rules.
func TestKeptFormatArgumentsLegacyRules(t *testing.T) {
	base := []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-i", "in", "-af", "volume=-1.5dB", "-map", "0:a"}
	pictures := []string{"-map", "0:v?", "-map", "-0:V?", "-c:v", "copy"}
	mp4Pictures := []string{"-map", "0:v?", "-c:v", "copy"}
	cases := map[string][]string{
		".flac": append(append(append([]string{}, base...), pictures...), "-c:a", "flac", "-y", "out.flac"),
		".wav":  append(append([]string{}, base...), "-c:a", "pcm_s16le", "-vn", "-y", "out.wav"),
		".mp3":  append(append(append([]string{}, base...), pictures...), "-c:a", "libmp3lame", "-q:a", "2", "-y", "out.mp3"),
		".m4a":  append(append(append([]string{}, base...), pictures...), "-c:a", "aac", "-b:a", "256k", "-y", "out.m4a"),
		".mp4":  append(append(append([]string{}, base...), mp4Pictures...), "-c:a", "aac", "-b:a", "256k", "-y", "out.mp4"),
		".ogg":  append(append([]string{}, base...), "-y", "out.ogg"),
	}
	for ext, want := range cases {
		got, e := keptFormatArguments("in", "out"+ext, -1.5, ext)
		if e != nil || strings.Join(got, "\x00") != strings.Join(want, "\x00") {
			t.Fatalf("%s:\n got %q\nwant %q %v", ext, got, want, e)
		}
	}
}

func TestNormaliseKeptFormatExtensions(t *testing.T) {
	f := setup(t)
	rec := &recordingEncoder{}
	f.s.options.Encoder = rec
	m4a := f.dropped(t, "song.m4a")
	flac := f.dropped(t, "same.flac")
	f.s.options.Grants = grantTable{"grant": {[]string{f.out}, "directory"}, "m4a": {[]string{m4a}, "file"}, "flac": {[]string{flac}, "file"}}
	j, e := f.s.NormaliseAudio(ctx, f.c, grantRequest([]api.GrantId{"m4a", "flac"}, "separate", 0))
	if e != nil {
		t.Fatal(e)
	}
	if j = f.wait(t, j.JobId); j.Status != "succeeded" {
		t.Fatalf("%+v", j)
	}
	if _, e := os.Stat(filepath.Join(f.out, "song.flac")); e != nil {
		t.Fatal("m4a not converted to flac in separate mode:", e)
	}
	if len(rec.calls) != 2 || rec.calls[0].extension != ".flac" || rec.calls[1].extension != ".flac" {
		t.Fatalf("%+v", rec.calls)
	}
	// Overwrite keeps the source format: an m4a stays an m4a.
	f.c.RequestID = "overwrite"
	f.s.options.Grants = grantTable{"m4a": {[]string{m4a}, "file"}}
	q := grantRequest([]api.GrantId{"m4a"}, "overwrite", 0)
	q.Body.OutputGrantId = nil
	j, e = f.s.NormaliseAudio(ctx, f.c, q)
	if e != nil {
		t.Fatal(e)
	}
	if j = f.wait(t, j.JobId); j.Status != "succeeded" {
		t.Fatalf("%+v", j)
	}
	if last := rec.calls[len(rec.calls)-1]; last.extension != ".m4a" || last.profile != nil {
		t.Fatalf("%+v", last)
	}
}

func TestPreventClipping(t *testing.T) {
	if got := clippingSafeGain(3, -2); got != 2 {
		t.Fatal(got)
	}
	if got := clippingSafeGain(-5, -2); got != -5 {
		t.Fatal(got)
	}
	f := setup(t)
	rec := &recordingEncoder{}
	f.s.options.Encoder = rec
	f.s.options.Analyser = measuring(-2)
	src := f.dropped(t, "loud.flac")
	srcMp3 := f.dropped(t, "loud.mp3")
	f.s.options.Grants = grantTable{"grant": {[]string{f.out}, "directory"}, "flac": {[]string{src}, "file"}, "mp3": {[]string{srcMp3}, "file"}}
	cases := []struct {
		name    string
		id      api.GrantId
		profile *api.DiscEncoding
		want    float64
		ext     string
	}{
		{"profile flac lossless", "flac", profilePtr("flac"), 2, ""},
		{"kept flac lossless", "flac", nil, 2, ".flac"},
		{"profile mp3 lossy", "flac", profilePtr("mp3"), 3, ""},
		{"kept mp3 lossy", "mp3", nil, 3, ".mp3"},
	}
	for _, c := range cases {
		rec.calls = nil
		f.c.RequestID = c.name
		out := t.TempDir()
		f.s.options.Grants = grantTable{"grant": {[]string{out}, "directory"}, "flac": {[]string{src}, "file"}, "mp3": {[]string{srcMp3}, "file"}}
		q := grantRequest([]api.GrantId{c.id}, "separate", 3)
		q.Body.PreventClipping = boolPtr(true)
		q.Body.Profile = c.profile
		j, e := f.s.NormaliseAudio(ctx, f.c, q)
		if e != nil {
			t.Fatalf("%s: %v", c.name, e)
		}
		if j = f.wait(t, j.JobId); j.Status != "succeeded" {
			t.Fatalf("%s: %+v", c.name, j)
		}
		if len(rec.calls) != 1 || rec.calls[0].gain != c.want || rec.calls[0].extension != c.ext {
			t.Fatalf("%s: %+v", c.name, rec.calls)
		}
	}
}

func TestGrantHierarchyUsesCommonParent(t *testing.T) {
	if got := commonParent([]string{"/a/b/x.flac", "/a/b/c/y.flac"}); got != "/a/b" {
		t.Fatal(got)
	}
	if got := commonParent([]string{"/x/a.flac", "/y/b.flac"}); got != "/" {
		t.Fatal(got)
	}
	if got := commonParent([]string{"/a/b/x.flac"}); got != "/a/b" {
		t.Fatal(got)
	}
	f := setup(t)
	f.s.options.Encoder = &recordingEncoder{}
	x := f.dropped(t, "tree/a/x.flac")
	y := f.dropped(t, "tree/a/sub/y.flac")
	f.s.options.Grants = grantTable{"grant": {[]string{f.out}, "directory"}, "gx": {[]string{x}, "file"}, "gy": {[]string{y}, "file"}}
	q := grantRequest([]api.GrantId{"gx", "gy"}, "separate", 0)
	q.Body.PreserveRelativeHierarchy = true
	j, e := f.s.NormaliseAudio(ctx, f.c, q)
	if e != nil {
		t.Fatal(e)
	}
	if j = f.wait(t, j.JobId); j.Status != "succeeded" {
		t.Fatalf("%+v", j)
	}
	for _, rel := range []string{"x.flac", filepath.Join("sub", "y.flac")} {
		if _, e := os.Stat(filepath.Join(f.out, rel)); e != nil {
			t.Fatal(rel, e)
		}
	}
}

// Two grants naming the same file are caught when the run expands them: the
// second item fails with invalid_request and the first file is written once.
func TestNormaliseSameFileTwiceFailsItem(t *testing.T) {
	f := setup(t)
	f.s.options.Encoder = &recordingEncoder{}
	shared := f.dropped(t, "x.flac")
	f.s.options.Grants = grantTable{"grant": {[]string{f.out}, "directory"}, "ga": {[]string{shared}, "file"}, "gb": {[]string{shared}, "file"}}
	j, e := f.s.NormaliseAudio(ctx, f.c, grantRequest([]api.GrantId{"ga", "gb"}, "separate", 1))
	if e != nil {
		t.Fatal(e)
	}
	if j = f.wait(t, j.JobId); j.Status != "partiallySucceeded" {
		t.Fatalf("%+v", j)
	}
	items := f.items(t, j.JobId)
	if len(items) != 2 || items[0].Status != "succeeded" || items[1].Status != "failed" || items[1].Error == nil || items[1].Error.Code != "invalid_request" {
		t.Fatalf("%+v", items)
	}
}

// Library tracks and grant items may be given in one request. Items run in
// order: the track ids first, then the grant items in grant order.
func TestNormaliseMixedTracksAndGrants(t *testing.T) {
	f := setup(t)
	rec := &recordingEncoder{}
	f.s.options.Encoder = rec
	dir := filepath.Join(f.root, "folder")
	for _, rel := range []string{"b.mp3", "a.flac"} {
		os.MkdirAll(dir, 0700)
		os.WriteFile(filepath.Join(dir, rel), []byte(rel), 0600)
	}
	x := f.dropped(t, "x.flac")
	f.s.options.Grants = grantTable{"grant": {[]string{f.out}, "directory"}, "gx": {[]string{x}, "file"}, "gdir": {[]string{dir}, "directory"}}
	q := grantRequest([]api.GrantId{"gx", "gdir"}, "separate", 1)
	q.Body.TrackIds = &[]string{"good"}
	j, e := f.s.NormaliseAudio(ctx, f.c, q)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "Job", j)
	if j = f.wait(t, j.JobId); j.Status != "succeeded" {
		t.Fatalf("%+v", j)
	}
	items := f.items(t, j.JobId)
	wantSources := []string{filepath.Join(f.root, "album", "good.flac"), x, filepath.Join(dir, "a.flac"), filepath.Join(dir, "b.mp3")}
	if len(items) != len(wantSources) {
		t.Fatalf("%d items: %+v", len(items), items)
	}
	for i, item := range items {
		r, e := item.Result.AsNormalisationItemResult()
		if e != nil {
			t.Fatal(e)
		}
		valid(t, "NormalisationItemResult", r)
		if item.Status != "succeeded" || r.SourcePath != wantSources[i] {
			t.Fatalf("item %d: %+v %+v", i, item, r)
		}
		if i == 0 && (r.TrackId == nil || string(*r.TrackId) != "good" || r.GrantId != nil) {
			t.Fatalf("track item: %+v", r)
		}
		if i > 0 && (r.TrackId != nil || r.GrantId == nil) {
			t.Fatalf("grant item %d: %+v", i, r)
		}
	}
	for _, name := range []string{"good.flac", "x.flac", "a.flac", "b.mp3"} {
		if _, e := os.Stat(filepath.Join(f.out, name)); e != nil {
			t.Fatal(name, e)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(f.root, "album", "good.flac")); string(b) != "original:good" {
		t.Fatal("separate mode changed the library file")
	}
}

// A library track whose file is also named by a grant: the grant item fails
// with invalid_request, the track item succeeds. The grant names the file
// through a symlink, so the comparison must use resolved paths.
func TestNormaliseTrackFileAlsoInGrantFailsItem(t *testing.T) {
	f := setup(t)
	f.s.options.Encoder = &recordingEncoder{}
	track := filepath.Join(f.root, "album", "good.flac")
	alias := filepath.Join(t.TempDir(), "alias.flac")
	if e := os.Symlink(track, alias); e != nil {
		t.Fatal(e)
	}
	f.s.options.Grants = grantTable{"grant": {[]string{f.out}, "directory"}, "gt": {[]string{alias}, "file"}}
	q := grantRequest([]api.GrantId{"gt"}, "separate", 1)
	q.Body.TrackIds = &[]string{"good"}
	j, e := f.s.NormaliseAudio(ctx, f.c, q)
	if e != nil {
		t.Fatal(e)
	}
	if j = f.wait(t, j.JobId); j.Status != "partiallySucceeded" {
		t.Fatalf("%+v", j)
	}
	items := f.items(t, j.JobId)
	if len(items) != 2 || items[0].Status != "succeeded" || items[1].Status != "failed" || items[1].Error == nil || items[1].Error.Code != "invalid_request" {
		t.Fatalf("%+v", items)
	}
}

// expandFolder takes regular files only: a symlink with an audio extension
// must not pull content from outside the granted folder into the job, and a
// granted folder whose own name starts with a dot still expands.
func TestExpandFolderSkipsNonRegularFiles(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.mp3")
	if e := os.WriteFile(outside, []byte("x"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(root, "song.mp3"), []byte("x"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(outside, filepath.Join(root, "linked.mp3")); e != nil {
		t.Fatal(e)
	}
	files, e := expandFolder(context.Background(), root)
	if e != nil {
		t.Fatal(e)
	}
	if len(files) != 1 || filepath.Base(files[0]) != "song.mp3" {
		t.Fatalf("%v", files)
	}
	dot := filepath.Join(t.TempDir(), ".music")
	if e := os.MkdirAll(dot, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(dot, "a.flac"), []byte("x"), 0600); e != nil {
		t.Fatal(e)
	}
	files, e = expandFolder(context.Background(), dot)
	if e != nil || len(files) != 1 {
		t.Fatalf("%v %v", files, e)
	}
}
