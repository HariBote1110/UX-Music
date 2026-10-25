package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/pkg/audio"
	"ux-music-sidecar/pkg/playqueue"
)

func embedTestApp(t *testing.T) (*App, *[]struct {
	name string
	data interface{}
}, *[]string) {
	t.Helper()
	newTempUserDataStore(t)
	a, events := newQueueTestApp(t)
	old := nativeEmbedHooks
	calls := &[]string{}
	nativeEmbedHooks = embedHooks{
		now:        func() time.Time { return time.Unix(100, 0) },
		signalSeen: func(*App) bool { return false },
		watch:      func(func()) func() { return func() {} },
		url:        func(a *App, id string) (string, error) { return "http://127.0.0.1/embed?v=" + id, nil },
		loudness:   func(*App, string) YouTubeEmbedLoudness { return YouTubeEmbedLoudness{true, -23} },
		tapStart:   func(*App) error { *calls = append(*calls, "tap"); return nil },
		tapStop:    func(*App) error { *calls = append(*calls, "stop"); return nil },
		gain:       func(_ *App, g float64) { *calls = append(*calls, fmt.Sprintf("gain:%.12g", g)) },
		liveStart:  func(*App, float64) { *calls = append(*calls, "live") },
		liveStop:   func(*App) { *calls = append(*calls, "live-stop") },
		relay: func(_ *App, on bool, _, _ string) error {
			*calls = append(*calls, fmt.Sprintf("relay:%v", on))
			return nil
		},
		metadata: func(*App, playqueue.Item) { *calls = append(*calls, "metadata") },
		count:    func(*App, playqueue.Item) { *calls = append(*calls, "count") },
	}
	t.Cleanup(func() { _ = a.EmbedSessionEnd("yt"); nativeEmbedHooks = old })
	a.ensureQueue().SetQueue([]playqueue.Item{{ID: "yt", Type: playqueue.ItemTypeYouTube, Path: "https://www.youtube.com/watch?v=abcdefghijk", Title: "Title", Artist: "Artist"}}, 0)
	return a, events, calls
}

func TestEmbedBeginValidationAndInfo(t *testing.T) {
	a, _, _ := embedTestApp(t)
	if _, err := a.EmbedSessionBegin("other"); err == nil {
		t.Fatal("accepted non-current item")
	}
	_ = store.Instance.Save("library", []interface{}{map[string]interface{}{"id": "yt", "duration": 90.0, "hasVideo": false}})
	info, err := a.EmbedSessionBegin("yt")
	if err != nil {
		t.Fatal(err)
	}
	if info.SongID != "yt" || info.VideoID != "abcdefghijk" || info.Title != "Title" || info.Artist != "Artist" || info.HasVideo || info.Generation == 0 || !strings.HasPrefix(info.URL, "http://127.0.0.1/") {
		t.Fatalf("info %+v", info)
	}
	if a.AudioGetDuration() != 90 {
		t.Fatal("missing library duration")
	}
	_ = a.EmbedSessionEnd("yt")
	a.ensureQueue().SetQueue([]playqueue.Item{{ID: "local", Type: playqueue.ItemTypeLocal}}, 0)
	if _, err = a.EmbedSessionBegin("local"); err == nil {
		t.Fatal("accepted local item")
	}
}

func TestEmbedTapFailureSuccessAndStale(t *testing.T) {
	a, events, calls := embedTestApp(t)
	_, _ = a.EmbedSessionBegin("yt")
	nativeEmbedHooks.tapStart = func(*App) error { return errors.New("tap failed") }
	r, err := a.EmbedStartAudioTap("yt")
	if err != nil || r.Established || r.Reason != "tap failed" {
		t.Fatalf("%+v %v", r, err)
	}
	if !hasEmit(events, "show-notification") {
		t.Fatal("missing notification")
	}
	if _, ok := NativeAudioSnapshot(a); !ok {
		t.Fatal("session lost after failure")
	}
	nativeEmbedHooks.tapStart = func(*App) error { *calls = append(*calls, "tap"); return nil }
	r, err = a.EmbedStartAudioTap("yt")
	if err != nil || !r.Established {
		t.Fatalf("%+v %v", r, err)
	}
	want := "tap,gain:1.77827941004,live,relay:true,metadata,count"
	if strings.Join(*calls, ",") != want {
		t.Fatalf("calls %v", *calls)
	}
	n := len(*calls)
	r, _ = a.EmbedStartAudioTap("yt")
	if !r.Established || len(*calls) != n {
		t.Fatal("not idempotent")
	}
	r, _ = a.EmbedStartAudioTap("stale")
	if r.Established || r.Reason != "stale" {
		t.Fatal(r)
	}
	_ = a.EmbedReportEnded("stale")
	_ = a.EmbedReportError("stale", 100)
	_ = a.EmbedSessionEnd("stale")
	if len(*calls) != n {
		t.Fatal("stale side effects")
	}
}

func TestEmbedSnapshotTransportAndGeneration(t *testing.T) {
	a, events, _ := embedTestApp(t)
	now := time.Unix(100, 0)
	nativeEmbedHooks.now = func() time.Time { return now }
	info, _ := a.EmbedSessionBegin("yt")
	_ = a.ReportEmbedPlaybackState(8, 10, true)
	now = now.Add(time.Second)
	s, ok := NativeAudioSnapshot(a)
	if !ok || s.Position != 9 || s.Duration != 10 || !s.Playing || s.Paused || s.Live || s.Generation != info.Generation {
		t.Fatalf("snapshot %+v", s)
	}
	now = now.Add(3 * time.Second)
	s, _ = NativeAudioSnapshot(a)
	if s.Position != 10 {
		t.Fatal(s)
	}
	_ = a.AudioPause()
	_ = a.AudioResume()
	unchanged, _ := NativeAudioSnapshot(a)
	if unchanged.Generation != info.Generation {
		t.Fatal("transport changed generation without seek", unchanged)
	}
	_ = a.AudioSeek(3)
	s, _ = NativeAudioSnapshot(a)
	if s.Position != 3 || s.Generation != info.Generation+1 {
		t.Fatal(s)
	}
	g := s.Generation
	_ = a.ReportEmbedPlaybackState(4, 10, false)
	s, _ = NativeAudioSnapshot(a)
	if s.Generation != g || !s.Paused || a.AudioIsPlaying() || !a.AudioIsPaused() {
		t.Fatal(s)
	}
	if a.AudioGetPosition() != 4 || a.AudioGetDuration() != 10 || a.AudioGetStatus()["position"] != 4.0 {
		t.Fatal("getter routing")
	}
	_ = a.AudioStop()
	data, _ := lastEmit(events, "embed-command")
	if data.(map[string]interface{})["action"] != "stop" {
		t.Fatal(data)
	}
	if _, active := a.nativeEmbedSnapshot(); active {
		t.Fatal("still active")
	}
	info2, _ := a.EmbedSessionBegin("yt")
	if info2.Generation <= g+1 {
		t.Fatal("teardown generation not advanced")
	}
	actions := []string{}
	for _, e := range *events {
		if e.name == "embed-command" {
			m := e.data.(map[string]interface{})
			if m["songId"] != "yt" {
				t.Fatal(m)
			}
			actions = append(actions, m["action"].(string))
		}
	}
	if strings.Join(actions, ",") != "pause,play,seek,stop" {
		t.Fatal(actions)
	}
}

func TestEmbedRemoteRoutingAndLegacy(t *testing.T) {
	a, events, _ := embedTestApp(t)
	ls := &LANServer{app: a}
	send := func(action string) {
		r := httptest.NewRequest("POST", "/", strings.NewReader(`{"action":"`+action+`","value":2}`))
		w := httptest.NewRecorder()
		ls.remoteCommandHandler(w, r)
		if w.Code != 200 {
			t.Fatal(w.Body.String())
		}
	}
	// Without a native session the original player path is retained.
	_ = a.AudioPause()
	_ = a.AudioSeek(2)
	if hasEmit(events, "embed-command") {
		t.Fatal("legacy routed")
	}
	setRelayActiveForTest(t, true)
	send("seek")
	if !hasEmit(events, "remote-embed-command") {
		t.Fatal("Wails event missing")
	}
	_, _ = a.EmbedSessionBegin("yt")
	_ = a.ReportEmbedPlaybackState(0, 10, true)
	send("toggle")
	data, _ := lastEmit(events, "embed-command")
	if data.(map[string]interface{})["action"] != "pause" {
		t.Fatal(data)
	}
}

func TestEmbedTransitionsAndError(t *testing.T) {
	a, events, calls := embedTestApp(t)
	_, _ = a.EmbedSessionBegin("yt")
	_, _ = a.EmbedStartAudioTap("yt")
	item, _ := a.ensureQueue().CurrentItem()
	_ = a.startQueueItem(item)
	if _, active := a.nativeEmbedSnapshot(); !active {
		t.Fatal("embed transition ended early")
	}
	if !hasEmit(events, "queue-play-embed") {
		t.Fatal("missing embed intent")
	}
	_, _ = a.EmbedSessionBegin("yt")
	if !strings.Contains(strings.Join(*calls, ","), "stop,live-stop,gain:1,relay:false") {
		t.Fatal(*calls)
	}
	_ = a.startQueueItem(playqueue.Item{ID: "local", Type: playqueue.ItemTypeLocal, Path: "/nonexistent"})
	if _, active := a.nativeEmbedSnapshot(); active {
		t.Fatal("local transition retained session")
	}
	if !hasEmit(events, "embed-command") {
		t.Fatal("missing stop")
	}
	_, _ = a.EmbedSessionBegin("yt")
	n := 0
	a.queueItemStarter = func(playqueue.Item) error { n++; return nil }
	_ = a.EmbedSessionEnd("yt")
	if n != 0 {
		t.Fatal("end advanced")
	}
	a.ensureQueue().SetQueue([]playqueue.Item{item, {ID: "next", Type: playqueue.ItemTypeLocal}}, 0)
	_, _ = a.EmbedSessionBegin("yt")
	_ = a.EmbedReportError("yt", 150)
	if n != 1 {
		t.Fatalf("starts %d", n)
	}
	data, _ := lastEmit(events, "show-notification")
	if data != "この動画は埋め込み再生できません（コード 150）。次の曲へ進みます。" {
		t.Fatal(data)
	}
	data, _ = lastEmit(events, "queue-advanced")
	if data.(map[string]interface{})["reason"] != "finished" {
		t.Fatal(data)
	}
}

func TestEmbedConcurrentReports(t *testing.T) {
	a, _, _ := embedTestApp(t)
	_, _ = a.EmbedSessionBegin("yt")
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				_ = a.ReportEmbedPlaybackState(float64(j), 200, true)
				NativeAudioSnapshot(a)
			}
		}()
	}
	wg.Wait()
}

func TestEmbedVideoID(t *testing.T) {
	for _, p := range []string{"https://www.youtube.com/watch?v=abcdefghijk", "https://youtu.be/abcdefghijk", "https://www.youtube.com/embed/abcdefghijk"} {
		if id, err := nativeEmbedVideoID(p); err != nil || id != "abcdefghijk" {
			t.Fatalf("%s %s %v", p, id, err)
		}
	}
	for _, p := range []string{"https://evil.test/watch?v=abcdefghijk", "https://youtube.com/watch?v=bad", "garbage"} {
		if _, err := nativeEmbedVideoID(p); err == nil {
			t.Fatal(p)
		}
	}
}

func TestEmbedEndedRetainsIdentityUntilNextBegin(t *testing.T) {
	a, events, _ := embedTestApp(t)
	item, _ := a.ensureQueue().CurrentItem()
	a.ensureQueue().SetQueue([]playqueue.Item{item, {ID: "next", Type: playqueue.ItemTypeYouTube, Path: item.Path}}, 0)
	_, _ = a.EmbedSessionBegin("yt")
	// Use the normal embed starter; ENDED must advance once and leave teardown
	// until the host begins the next embed, retaining the old song identity.
	_ = a.EmbedReportEnded("yt")
	_ = a.EmbedReportEnded("yt")
	current, ok := a.ensureQueue().CurrentItem()
	if !ok || current.ID != "next" {
		t.Fatal(current)
	}
	_ = a.AudioStop()
	data, _ := lastEmit(events, "embed-command")
	if data.(map[string]interface{})["songId"] != "yt" {
		t.Fatal(data)
	}
}

func TestEmbedReportRetainsLegacyBehaviourAfterEnd(t *testing.T) {
	a, _, _ := embedTestApp(t)
	_, _ = a.EmbedSessionBegin("yt")
	_ = a.EmbedSessionEnd("yt")
	if _, _, _, active := currentEmbedPlaybackReport.Get(); active {
		t.Fatal("teardown did not clear report")
	}
	withServerMode(t, ModeGUI)
	_ = a.ReportEmbedPlaybackState(9, 10, true)
	if _, _, _, active := currentEmbedPlaybackReport.Get(); !active {
		t.Fatal("legacy report changed without native session")
	}
	currentEmbedPlaybackReport.Clear()
}

func TestEmbedSnapshotDoesNotWaitForLoudness(t *testing.T) {
	a, _, _ := embedTestApp(t)
	release := make(chan struct{})
	started := make(chan struct{})
	fetched := make(chan struct{})
	nativeEmbedHooks.loudness = func(*App, string) YouTubeEmbedLoudness { <-release; close(fetched); return YouTubeEmbedLoudness{} }
	nativeEmbedHooks.tapStart = func(*App) error { close(started); return nil }
	_, _ = a.EmbedSessionBegin("yt")
	finished := make(chan struct{})
	go func() { defer close(finished); _, _ = a.EmbedStartAudioTap("yt") }()
	<-started
	// Snapshot must complete before releasing the blocked fetch.
	snapshotDone := make(chan struct{})
	go func() { NativeAudioSnapshot(a); close(snapshotDone) }()
	select {
	case <-snapshotDone:
	case <-time.After(time.Second):
		close(release)
		<-finished
		t.Fatal("snapshot blocked behind loudness")
	}
	close(release)
	<-fetched
	<-finished
	if n := testing.AllocsPerRun(100, func() { NativeAudioSnapshot(a) }); n != 0 {
		t.Fatalf("snapshot allocations %v", n)
	}
}

func TestEmbedSessionJSON(t *testing.T) {
	b, _ := json.Marshal(EmbedSessionInfo{SongID: "s", VideoID: "v", URL: "u", HasVideo: true, Title: "t", Artist: "a", Generation: 3})
	if string(b) != `{"songId":"s","videoId":"v","url":"u","hasVideo":true,"title":"t","artist":"a","generation":3}` {
		t.Fatal(string(b))
	}
	b, _ = json.Marshal(EmbedTapResult{Established: true})
	if string(b) != `{"established":true}` {
		t.Fatal(string(b))
	}
	b, _ = json.Marshal(EmbedTapResult{Reason: "stale"})
	if string(b) != `{"established":false,"reason":"stale"}` {
		t.Fatal(string(b))
	}
}

func TestEmbedPlayerGenerationAfterTeardown(t *testing.T) {
	a, _, _ := embedTestApp(t)
	a.audioPlayer = &audio.Player{}
	info, _ := a.EmbedSessionBegin("yt")
	_ = a.AudioStop()
	s, ok := NativeAudioSnapshot(a)
	if !ok || s.Generation <= info.Generation {
		t.Fatal(s)
	}
	next, _ := a.EmbedSessionBegin("yt")
	if next.Generation <= s.Generation {
		t.Fatal(next)
	}
	if math.IsNaN(s.Position) {
		t.Fatal(s)
	}
}

func TestEmbedTransportDoesNotTouchPlayerAndLegacyDoes(t *testing.T) {
	a, events, _ := embedTestApp(t)
	a.audioPlayer = &audio.Player{}
	oldPause, oldResume, oldSeek, oldStop := audioPausePlayer, audioResumePlayer, audioSeekPlayer, audioStopPlayer
	t.Cleanup(func() {
		audioPausePlayer, audioResumePlayer, audioSeekPlayer, audioStopPlayer = oldPause, oldResume, oldSeek, oldStop
	})
	calls := []string{}
	audioPausePlayer = func(*audio.Player) error { calls = append(calls, "pause"); return nil }
	audioResumePlayer = func(*audio.Player) error { calls = append(calls, "play"); return nil }
	audioSeekPlayer = func(_ *audio.Player, s float64) error {
		if s != 7 {
			t.Fatal(s)
		}
		calls = append(calls, "seek")
		return nil
	}
	audioStopPlayer = func(*audio.Player) error { calls = append(calls, "stop"); return nil }
	transport := func() { _ = a.AudioPause(); _ = a.AudioResume(); _ = a.AudioSeek(7); _ = a.AudioStop() }
	transport()
	if strings.Join(calls, ",") != "pause,play,seek,stop" || hasEmit(events, "embed-command") {
		t.Fatal(calls)
	}
	calls = nil
	_, _ = a.EmbedSessionBegin("yt")
	transport()
	if len(calls) != 0 {
		t.Fatal(calls)
	}
}

func TestEmbedTapPlayerSeamRetainsRemoteMute(t *testing.T) {
	a, _, _ := embedTestApp(t)
	a.audioPlayer = &audio.Player{}
	oldPIDs, oldPlay := webViewHelperPIDs, webViewPlayProcessTap
	t.Cleanup(func() { webViewHelperPIDs, webViewPlayProcessTap = oldPIDs, oldPlay })
	webViewHelperPIDs = func() ([]int, error) { return []int{42}, nil }
	webViewPlayProcessTap = func(_ *audio.Player, targets audio.ProcessTapTargets, gain float64) error {
		if len(targets.PIDs) != 1 || targets.PIDs[0] != 42 || gain != 1 {
			t.Fatal(targets, gain)
		}
		return nil
	}
	nativeEmbedHooks.tapStart = (*App).AudioStartWebViewTap
	_, _ = a.EmbedSessionBegin("yt")
	a.MarkNextPlaybackRemoteInitiated()
	r, _ := a.EmbedStartAudioTap("yt")
	if !r.Established || !a.AudioIsLocalMuted() {
		t.Fatal(r, "remote mute lost")
	}
	_ = a.EmbedSessionEnd("yt")
	if a.AudioIsLocalMuted() {
		t.Fatal("mute leaked")
	}
}

func TestEmbedConcurrentLifecycle(t *testing.T) {
	a, _, _ := embedTestApp(t)
	// The shared event spy is intentionally replaced: bridge callbacks can be
	// concurrent, and the event sink itself is outside the session's contract.
	a.playCountsEmitter = func(_ context.Context, _ string, _ interface{}) {}
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				switch worker {
				case 0:
					_, _ = a.EmbedSessionBegin("yt")
					_ = a.EmbedSessionEnd("yt")
				case 1:
					_ = a.ReportEmbedPlaybackState(2, 10, true)
					NativeAudioSnapshot(a)
				case 2:
					_ = a.AudioPause()
					_ = a.AudioResume()
					_ = a.AudioSeek(1)
				}
			}
		}(i)
	}
	wg.Wait()
}

func TestEmbedErrorUsesBoundedFailedStartSkip(t *testing.T) {
	a, events, _ := embedTestApp(t)
	item, _ := a.ensureQueue().CurrentItem()
	a.ensureQueue().SetQueue([]playqueue.Item{item, {ID: "bad", Type: playqueue.ItemTypeLocal}, {ID: "good", Type: playqueue.ItemTypeLocal}}, 0)
	starts := []string{}
	a.queueItemStarter = func(item playqueue.Item) error {
		starts = append(starts, item.ID)
		if item.ID == "bad" {
			return errors.New("failed start")
		}
		return nil
	}
	_, _ = a.EmbedSessionBegin("yt")
	_ = a.EmbedReportError("yt", 101)
	if strings.Join(starts, ",") != "bad,good" {
		t.Fatal(starts)
	}
	n := 0
	for _, e := range *events {
		if e.name == "queue-advanced" {
			n++
			if e.data.(map[string]interface{})["reason"] != "finished" {
				t.Fatal(e.data)
			}
		}
	}
	if n != 1 {
		t.Fatal(n)
	}
}

func TestEmbedQueueClearTearsDown(t *testing.T) {
	a, events, _ := embedTestApp(t)
	_, _ = a.EmbedSessionBegin("yt")
	_ = a.QueueSet(nil, 0)
	if _, active := a.nativeEmbedSnapshot(); active {
		t.Fatal("clear kept native session")
	}
	if !hasEmit(events, "embed-command") {
		t.Fatal("clear did not stop host")
	}
}

func TestEmbedEndPreservesMuteNotSetBySession(t *testing.T) {
	a, _, _ := embedTestApp(t)
	a.audioPlayer = &audio.Player{}
	a.audioPlayer.SetLocalMuted(true)
	_, _ = a.EmbedSessionBegin("yt")
	_ = a.EmbedSessionEnd("yt")
	if !a.AudioIsLocalMuted() {
		t.Fatal("begun session cleared another playback's mute")
	}
	a.audioPlayer.SetLocalMuted(false)
}

func TestEmbedToEmbedBeginsNextSession(t *testing.T) {
	a, events, calls := embedTestApp(t)
	first, _ := a.ensureQueue().CurrentItem()
	second := playqueue.Item{ID: "second", Type: playqueue.ItemTypeYouTube, Path: "https://youtu.be/lmnopqrstuv", Title: "Second"}
	a.ensureQueue().SetQueue([]playqueue.Item{first, second}, 0)
	_, _ = a.EmbedSessionBegin("yt")
	_, _ = a.EmbedStartAudioTap("yt")
	_ = a.EmbedReportEnded("yt")
	before := len(*calls)
	info, err := a.EmbedSessionBegin("second")
	if err != nil {
		t.Fatal(err)
	}
	if info.SongID != "second" || info.VideoID != "lmnopqrstuv" {
		t.Fatal(info)
	}
	if strings.Join((*calls)[before:], ",") != "stop,live-stop,gain:1,relay:false" {
		t.Fatal(*calls)
	}
	if r, _ := a.EmbedStartAudioTap("yt"); r.Reason != "stale" {
		t.Fatal(r)
	}
	if r, _ := a.EmbedStartAudioTap("second"); !r.Established {
		t.Fatal(r)
	}
	stops := 0
	for _, e := range *events {
		if e.name == "embed-command" {
			stops++
		}
	}
	if stops != 0 {
		t.Fatal("unexpected host stop during next begin")
	}
	_ = a.EmbedSessionEnd("second")
}

func TestEmbedSilentTapWatchdog(t *testing.T) {
	for _, scenario := range []string{"silent", "signal", "paused", "teardown", "new-session", "before-tap", "seek", "reports"} {
		t.Run(scenario, func(t *testing.T) {
			a, events, _ := embedTestApp(t)
			now := time.Unix(100, 0)
			signal := false
			nativeEmbedHooks.now = func() time.Time { return now }
			nativeEmbedHooks.signalSeen = func(*App) bool { return signal }
			var tick func()
			starts, stops := 0, 0
			nativeEmbedHooks.watch = func(check func()) func() {
				starts++
				tick = check
				return func() { stops++ }
			}
			begin := func() {
				t.Helper()
				if _, err := a.EmbedSessionBegin("yt"); err != nil {
					t.Fatal(err)
				}
			}
			start := func() {
				t.Helper()
				if r, err := a.EmbedStartAudioTap("yt"); err != nil || !r.Established {
					t.Fatalf("tap: %+v %v", r, err)
				}
			}
			advance := func(d time.Duration) { now = now.Add(d); tick() }
			begin()
			if scenario == "before-tap" {
				_ = a.ReportEmbedPlaybackState(0, 100, true)
				now = now.Add(time.Hour)
				if starts != 0 {
					t.Fatal("watch started before tap")
				}
			}
			start()
			start()
			if starts != 1 {
				t.Fatalf("watch starts: %d", starts)
			}
			_ = a.ReportEmbedPlaybackState(0, 100, true)
			advance(2 * time.Second)
			if hasEmit(events, "show-notification") {
				t.Fatal("guard fired early")
			}
			switch scenario {
			case "signal":
				signal = true
				tick()
				signal = false
				advance(time.Hour)
			case "paused":
				_ = a.ReportEmbedPlaybackState(2, 100, false)
				advance(time.Hour)
				if hasEmit(events, "show-notification") {
					t.Fatal("paused time accumulated")
				}
				_ = a.ReportEmbedPlaybackState(2, 100, true)
				advance(999 * time.Millisecond)
				if hasEmit(events, "show-notification") {
					t.Fatal("guard fired before three playing seconds")
				}
				advance(time.Millisecond)
			case "teardown":
				_ = a.EmbedSessionEnd("yt")
				advance(time.Hour)
			case "reports":
				now = now.Add(500 * time.Millisecond)
				_ = a.ReportEmbedPlaybackState(2.5, 100, false)
				now = now.Add(time.Hour)
				_ = a.ReportEmbedPlaybackState(2.5, 100, false)
				tick()
				if hasEmit(events, "show-notification") {
					t.Fatal("paused reports accumulated time")
				}
				_ = a.ReportEmbedPlaybackState(2.5, 100, true)
				advance(500 * time.Millisecond)
			case "seek":
				now = now.Add(500 * time.Millisecond)
				_ = a.AudioSeek(20)
				advance(500 * time.Millisecond)
			default:
				advance(time.Second)
			}
			want := 1
			if scenario == "signal" || scenario == "teardown" {
				want = 0
			}
			assertEvents := func(want int) {
				t.Helper()
				notifications, mutes := 0, 0
				for _, e := range *events {
					if e.name == "show-notification" {
						notifications++
						if e.data != "YouTube の音声を取り込めません。システム設定の「画面収録とシステムオーディオ録音」で UX Music Native の許可を確認してください。ミュートのまま再生を続けます。" {
							t.Fatal(e.data)
						}
					}
					if e.name == "embed-command" && e.data.(map[string]interface{})["action"] == "mute" {
						mutes++
						m := e.data.(map[string]interface{})
						if m["songId"] != "yt" || m["value"] != 0.0 {
							t.Fatal(m)
						}
					}
				}
				if notifications != want || mutes != want {
					t.Fatalf("notifications=%d mutes=%d, want %d", notifications, mutes, want)
				}
			}
			assertEvents(want)
			if stops != 1 {
				t.Fatalf("watch stops: %d", stops)
			}
			advance(time.Hour)
			assertEvents(want)
			if scenario != "teardown" {
				if _, active := a.nativeEmbedSnapshot(); !active {
					t.Fatal("guard ended session")
				}
			}
			if scenario == "new-session" {
				staleTick := tick
				begin()
				start()
				_ = a.ReportEmbedPlaybackState(0, 100, true)
				staleTick()
				advance(2999 * time.Millisecond)
				assertEvents(1)
				advance(time.Millisecond)
				assertEvents(2)
			}
		})
	}
}

func TestEmbedWatchdogConcurrentLifecycle(t *testing.T) {
	a, _, _ := embedTestApp(t)
	a.playCountsEmitter = func(context.Context, string, interface{}) {}
	var tick func()
	nativeEmbedHooks.watch = func(check func()) func() {
		tick = check
		return func() {}
	}
	_, _ = a.EmbedSessionBegin("yt")
	_, _ = a.EmbedStartAudioTap("yt")
	staleTick := tick
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				switch worker {
				case 0:
					staleTick()
				case 1:
					_ = a.ReportEmbedPlaybackState(1, 100, j%2 == 0)
				case 2:
					_ = a.EmbedSessionEnd("yt")
					_, _ = a.EmbedSessionBegin("yt")
					_, _ = a.EmbedStartAudioTap("yt")
				}
			}
		}(i)
	}
	wg.Wait()
}
