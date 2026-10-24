package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/pkg/normalize"
)

func normaliseFake(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestNormalizeStoredLoudnessAfterApply(t *testing.T) {
	for _, async := range []bool{false, true} {
		for _, mode := range []string{"overwrite", "separate"} {
			for _, format := range []string{"peak", "legacy", "noPeak", "absent"} {
				t.Run(fmt.Sprintf("%v/%s/%s", async, mode, format), func(t *testing.T) {
					newTempUserDataStore(t)
					dir := t.TempDir()
					source := filepath.Join(dir, "track.wav")
					os.WriteFile(source, []byte("original"), 0600)
					fake := normaliseFake(t, "for last; do :; done\nprintf audio > \"$last\"\n")
					a := &App{ctx: context.Background(), normalizer: normalize.NewNormalizer(fake, "")}
					switch format {
					case "peak":
						a.saveLoudnessEntry(source, -23, -8)
					case "legacy":
						store.Instance.Save("loudness", map[string]interface{}{source: float64(-23)})
					case "noPeak":
						store.Instance.Save("loudness", map[string]interface{}{source: map[string]interface{}{"loudness": float64(-23)}})
					}
					output := normalize.OutputSettings{Mode: mode, Path: filepath.Join(dir, "out")}
					target := source
					if mode == "separate" {
						target = filepath.Join(output.Path, "track.wav")
					}
					if async {
						done := make(chan struct{}, 1)
						a.playCountsEmitter = func(_ context.Context, name string, _ interface{}) {
							if name == "normalize-job-finished" {
								done <- struct{}{}
							}
						}
						a.NormalizeStartJob("normalize", []interface{}{map[string]interface{}{"path": source, "gain": 5.0}}, map[string]interface{}{"output": map[string]interface{}{"mode": mode, "path": output.Path}})
						select {
						case <-done:
						case <-time.After(5 * time.Second):
							t.Fatal("job timed out")
						}
					} else {
						res := a.NormalizeApply(normalize.NormalizeJob{FilePath: source, Gain: 5, Output: output})
						if !res.Success {
							t.Fatalf("%+v", res)
						}
					}
					m := loadLoudnessMap()
					l, tp, hasPeak, ok := extractLoudnessEntry(m[target])
					if format == "absent" {
						if len(m) != 0 {
							t.Fatalf("created entry: %v", m)
						}
						return
					}
					if !ok || l != -18 || hasPeak != (format == "peak") || (hasPeak && tp != -3) {
						t.Fatalf("entry: %v", m[target])
					}
					if mode == "separate" {
						l, _, _, _ := extractLoudnessEntry(m[source])
						if l != -23 {
							t.Fatal("source entry changed")
						}
					}
				})
			}
		}
	}
}

func TestNormalizeFFmpegStatus(t *testing.T) {
	fake := normaliseFake(t, "exit 0\n")
	a := &App{normalizer: normalize.NewNormalizer(fake, "")}
	got := a.NormalizeGetFFmpegStatus()
	if got["available"] != true || got["path"] != fake {
		t.Fatalf("status: %v", got)
	}
	fallback := normalize.NewNormalizer("", "")
	a.normalizer = fallback
	path, err := fallback.FFmpegExecutable()
	got = a.NormalizeGetFFmpegStatus()
	if got["available"] != (err == nil) || got["path"] != path {
		t.Fatalf("fallback status: %v, path=%s err=%v", got, path, err)
	}
}

func TestNormalizeParallelism(t *testing.T) {
	old := runtime.GOMAXPROCS(0)
	defer runtime.GOMAXPROCS(old)
	for _, test := range []struct{ cpus, want int }{{1, 1}, {2, 1}, {4, 3}, {16, 4}} {
		runtime.GOMAXPROCS(test.cpus)
		if got := normalizeParallelism(); got != test.want {
			t.Fatalf("cpus %d: %d", test.cpus, got)
		}
	}
}

type normaliseEvent struct {
	name string
	data map[string]interface{}
}

func TestNormalizeCancelAndRejectConcurrentStart(t *testing.T) {
	for _, test := range []struct {
		jobType       string
		cpus, workers int
	}{{"normalize", 2, 1}, {"analyze", 2, 1}, {"normalize", 16, 4}, {"analyze", 16, 4}} {
		jobType := test.jobType
		t.Run(fmt.Sprintf("%s/%d", jobType, test.cpus), func(t *testing.T) {
			newTempUserDataStore(t)
			old := runtime.GOMAXPROCS(test.cpus)
			defer runtime.GOMAXPROCS(old)
			dir := t.TempDir()
			marker := filepath.Join(dir, "started")
			t.Setenv("NORMALISE_MARKER", marker)
			fake := normaliseFake(t, "for last; do :; done\nif [ \"$last\" != '-' ]; then printf partial > \"$last\"; fi\nprintf started >> \"$NORMALISE_MARKER\"\nexec sleep 30\n")
			events := make(chan normaliseEvent, 32)
			a := &App{ctx: context.Background(), normalizer: normalize.NewNormalizer(fake, ""), playCountsEmitter: func(_ context.Context, n string, d interface{}) {
				events <- normaliseEvent{n, d.(map[string]interface{})}
			}}
			defer a.NormalizeCancelJob()
			files := []interface{}{}
			for i := 0; i < 6; i++ {
				p := filepath.Join(dir, fmt.Sprintf("%d.wav", i))
				os.WriteFile(p, []byte("original"), 0600)
				files = append(files, map[string]interface{}{"path": p, "id": fmt.Sprint(i)})
			}
			a.NormalizeStartJob(jobType, files, nil)
			deadline := time.Now().Add(5 * time.Second)
			for {
				if data, _ := os.ReadFile(marker); strings.Count(string(data), "started") >= test.workers {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("process did not start")
				}
				time.Sleep(5 * time.Millisecond)
			}
			time.Sleep(50 * time.Millisecond)
			data, _ := os.ReadFile(marker)
			if string(data) != strings.Repeat("started", test.workers) {
				t.Fatalf("parallelism: %s", data)
			}
			a.NormalizeStartJob(jobType, files, nil)
			select {
			case e := <-events:
				if e.name != "normalize-job-finished" || e.data["scheduled"] != 0 || e.data["rejected"] != true || e.data["error"] != "別の処理が実行中です" {
					t.Fatalf("rejection: %+v", e)
				}
			case <-time.After(time.Second):
				t.Fatal("no rejection")
			}
			start := time.Now()
			a.NormalizeCancelJob()
			results := 0
			for {
				select {
				case e := <-events:
					if e.name == "normalize-worker-result" {
						results++
						var success bool
						var message string
						switch r := e.data["result"].(type) {
						case normalize.NormalizeResult:
							success, message = r.Success, r.Error
						case normalize.AnalysisResult:
							success, message = r.Success, r.Error
						default:
							t.Fatalf("result type: %T", r)
						}
						if success || message != "キャンセルしました" {
							t.Fatalf("cancel result: %+v", e)
						}
					} else if e.name == "normalize-job-finished" {
						if e.data["cancelled"] != true || e.data["scheduled"] != 6 || results != 6 {
							t.Fatalf("finished: %+v, results=%d", e, results)
						}
						if time.Since(start) > 3*time.Second {
							t.Fatal("process was not killed promptly")
						}
						data, _ := os.ReadFile(marker)
						if string(data) != strings.Repeat("started", test.workers) {
							t.Fatalf("scheduled after cancel: %s", data)
						}
						for _, f := range files {
							p := f.(map[string]interface{})["path"].(string)
							b, _ := os.ReadFile(p)
							if string(b) != "original" {
								t.Fatal("original changed")
							}
							matches, _ := filepath.Glob(p + ".tmp*")
							if len(matches) > 0 {
								t.Fatalf("temporary files: %v", matches)
							}
						}
						if len(loadLoudnessMap()) != 0 {
							t.Fatal("cancelled analysis saved loudness")
						}
						a.NormalizeCancelJob()
						a.NormalizeStartJob(jobType, nil, nil)
						select {
						case next := <-events:
							if next.name != "normalize-job-finished" || next.data["rejected"] == true || next.data["incomingFiles"] != 0 {
								t.Fatalf("restart: %+v", next)
							}
						case <-time.After(time.Second):
							t.Fatal("restart timed out")
						}
						return
					}
				case <-time.After(5 * time.Second):
					t.Fatal("cancellation timed out")
				}
			}
		})
	}
}

func TestNormalizeFailedApplyKeepsLoudness(t *testing.T) {
	newTempUserDataStore(t)
	source := filepath.Join(t.TempDir(), "track.wav")
	os.WriteFile(source, []byte("original"), 0600)
	a := &App{normalizer: normalize.NewNormalizer(normaliseFake(t, "exit 1\n"), "")}
	a.saveLoudnessEntry(source, -23, -8)
	res := a.NormalizeApply(normalize.NormalizeJob{FilePath: source, Gain: 5, Output: normalize.OutputSettings{Mode: "overwrite"}})
	if res.Success || !strings.Contains(res.Error, "FFmpeg") {
		t.Fatalf("result: %+v", res)
	}
	l, _, _, _ := extractLoudnessEntry(loadLoudnessMap()[source])
	if l != -23 {
		t.Fatal("failed apply changed loudness")
	}
}
