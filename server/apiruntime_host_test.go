package server

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/pkg/audio"
	"ux-music-sidecar/pkg/playqueue"
)

func TestAppHostExecutorMode(t *testing.T) {
	for _, tc := range []struct {
		name, mode, optIn string
		player, attached  bool
	}{
		{"default", ModeGUI, "", true, false},
		{"off", ModeGUI, "0", true, false},
		{"explicit only", ModeGUI, "true", true, false},
		{"on", ModeGUI, "1", true, true},
		{"no player", ModeGUI, "1", false, false},
		{"headless", ModeHeadless, "1", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtimeData(t)
			previous := CurrentServerMode()
			SetServerMode(tc.mode)
			t.Cleanup(func() { SetServerMode(previous) })
			t.Setenv("UXM_HOST_EXECUTOR", tc.optIn)
			a := &App{ctx: context.Background()}
			if tc.player {
				a.audioPlayer = &audio.Player{}
				a.audioPlayer.SetOnFinished(a.handlePlaybackFinished)
			}
			a.startAPIRuntime(a.ctx)
			if a.apiRuntime == nil {
				t.Fatal("runtime was not constructed")
			}
			t.Cleanup(a.apiRuntime.Close)
			if got := a.apiRuntime.host != nil; got != tc.attached {
				t.Fatalf("host attached = %t, want %t", got, tc.attached)
			}
			if tc.attached {
				owned := a.apiRuntime.host.player.(*appHostPlayer)
				if owned.HostPlayer.(AudioHostPlayer).Player != a.audioPlayer {
					t.Fatal("production adapter replaced the App's player")
				}
			}
			r := a.apiRuntime
			t.Setenv("UXM_HOST_EXECUTOR", "1")
			if tc.attached {
				t.Setenv("UXM_HOST_EXECUTOR", "0")
			}
			a.startAPIRuntime(a.ctx)
			if a.apiRuntime != r || (a.apiRuntime.host != nil) != tc.attached {
				t.Fatal("mode changed after runtime construction")
			}
		})
	}
}

type transferAppHostPlayer struct {
	*testHostPlayer
	legacyDone <-chan struct{}
	stopCalled chan struct{}
	overlapped bool
}

func (p *transferAppHostPlayer) Stop() error {
	select {
	case <-p.legacyDone:
	default:
		p.overlapped = true
	}
	close(p.stopCalled)
	return p.testHostPlayer.Stop()
}

func TestAppHostExecutorWaitsForLegacyPlayerCall(t *testing.T) {
	previousPause, previousFactory := audioPausePlayer, audioHostPlayerForApp
	t.Cleanup(func() {
		audioPausePlayer, audioHostPlayerForApp = previousPause, previousFactory
	})
	a := &App{audioPlayer: &audio.Player{}}
	entered, proceed, legacyDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	audioPausePlayer = func(*audio.Player) error {
		close(entered)
		<-proceed
		close(legacyDone)
		return nil
	}
	p := &transferAppHostPlayer{testHostPlayer: &testHostPlayer{}, legacyDone: legacyDone, stopCalled: make(chan struct{})}
	factoryEntered := make(chan struct{})
	audioHostPlayerForApp = func(*audio.Player) HostPlayer {
		close(factoryEntered)
		return p
	}
	paused := make(chan error, 1)
	go func() { paused <- a.AudioPause() }()
	<-entered
	acquired := make(chan *appHostPlayer, 1)
	failures := make(chan error, 1)
	go func() {
		player, err := a.acquireHostPlayback()
		if err != nil {
			failures <- err
			return
		}
		acquired <- player
	}()
	<-factoryEntered
	select {
	case <-p.stopCalled:
		close(proceed)
		player := <-acquired
		player.releasePlayback()
		t.Fatal("executor did not wait for the legacy call")
	case <-time.After(20 * time.Millisecond):
	}
	close(proceed)
	if err := <-paused; err != nil {
		t.Fatal(err)
	}
	select {
	case player := <-acquired:
		defer player.releasePlayback()
		if p.overlapped {
			t.Fatal("executor stopped the player during a legacy call")
		}
		if err := a.AudioPause(); !errors.Is(err, errHostExecutorOwnsPlayback) {
			t.Fatalf("legacy pause after transfer = %v", err)
		}
	case err := <-failures:
		t.Fatal(err)
	case <-time.After(5 * time.Second):
		t.Fatal("ownership transfer did not complete")
	}
}

func TestAppHostExecutorPlaybackOwnership(t *testing.T) {
	runtimeData(t)
	t.Setenv("UXM_HOST_EXECUTOR", "1")
	previousMode := CurrentServerMode()
	SetServerMode(ModeGUI)
	t.Cleanup(func() { SetServerMode(previousMode) })
	p := &testHostPlayer{}
	a := &App{ctx: context.Background(), audioPlayer: &audio.Player{}, queue: playqueue.New()}
	previousFactory := audioHostPlayerForApp
	audioHostPlayerForApp = func(player *audio.Player) HostPlayer {
		if player != a.audioPlayer {
			t.Fatal("executor received a different player")
		}
		return p
	}
	t.Cleanup(func() { audioHostPlayerForApp = previousFactory })
	var emitted []string
	a.playCountsEmitter = func(_ context.Context, name string, _ interface{}) { emitted = append(emitted, name) }
	a.queue.SetQueue([]playqueue.Item{{ID: "old-a"}, {ID: "old-b"}}, 0)
	a.startAPIRuntime(a.ctx)
	if a.apiRuntime == nil || a.apiRuntime.host == nil {
		t.Fatal("executor was not attached")
	}
	r := a.apiRuntime
	t.Cleanup(r.Close)
	paths := seedHostTracks(t, r)
	id := hostSession(t, r, r.hostDeviceID)
	hostCommand(t, r, id, "play", "app-play", nil)
	waitHost(t, func() bool { p.mu.Lock(); defer p.mu.Unlock(); return len(p.paths) > 0 })
	p.mu.Lock()
	firstPath := p.paths[0]
	stopsBefore, normalisationBefore, volumesBefore := p.stops, p.normalisation, len(p.volumes)
	p.mu.Unlock()
	if firstPath != paths[0] {
		t.Fatalf("first play = %s, want %s", firstPath, paths[0])
	}
	waitHost(t, func() bool { s := playbackSession(t, r, id); return s.AckedDirectiveWatermark == s.DirectiveWatermark })
	beforeQueue := a.QueueGetState()
	for name, call := range map[string]func() error{
		"play":  func() error { return a.AudioPlay(paths[0], 1) },
		"pause": a.AudioPause, "resume": a.AudioResume, "stop": a.AudioStop,
		"seek":      func() error { return a.AudioSeek(1) },
		"tap start": a.AudioStartWebViewTap, "tap stop": a.AudioStopWebViewTap,
		"device": func() error { return a.AudioSetDevice("default") },
		"next":   a.QueueNext, "previous": a.QueuePrev,
		"jump":        func() error { return a.QueueJump(1) },
		"set":         func() error { return a.QueueSet(nil, 0) },
		"shuffle set": func() error { return a.QueueSetWithShuffle(nil, 0, true) },
		"collection":  func() error { return a.QueueStartCollection(nil, 0, "", "") },
		"resolved":    func() error { return a.startResolvedQueueItem(playqueue.Item{}) },
		"current":     a.playCurrentQueueItem,
	} {
		t.Run(name, func(t *testing.T) {
			err := call()
			if !errors.Is(err, errHostExecutorOwnsPlayback) || !strings.Contains(err.Error(), "host executor owns playback") {
				t.Fatalf("ownership error = %v", err)
			}
		})
	}
	a.QueueAdvanceFinished()
	a.handlePlaybackFinished()
	a.autoAdvanceQueue()
	a.AudioSetVolume(0.2)
	a.AudioSetNormalisationGain(2)
	a.AudioSetEqualizer(AudioEqualizerSettings{Active: true})
	if !reflect.DeepEqual(a.QueueGetState(), beforeQueue) || len(emitted) != 0 {
		t.Fatalf("legacy callbacks changed queue or emitted events: %v", emitted)
	}
	if got := a.audioPlayer.GetNormalisationGain(); got != (&audio.Player{}).GetNormalisationGain() {
		t.Fatalf("legacy gain changed: %v", got)
	}
	wantSnapshot := a.audioPlayer.Snapshot()
	status := a.AudioGetStatus()
	if status["position"] != wantSnapshot.Position || status["duration"] != wantSnapshot.Duration || status["playing"] != wantSnapshot.Playing || status["paused"] != wantSnapshot.Paused {
		t.Fatalf("legacy status unavailable: %+v", status)
	}
	if a.AudioGetPosition() != a.audioPlayer.GetPosition() || a.AudioGetDuration() != a.audioPlayer.GetDuration() || a.AudioIsPlaying() != a.audioPlayer.IsPlaying() || a.AudioIsPaused() != a.audioPlayer.IsPaused() || !reflect.DeepEqual(a.AudioGetFrequencyData(), a.audioPlayer.GetFrequencyData()) || a.AudioGetCurrentDevice() != a.audioPlayer.GetCurrentDevice() {
		t.Fatal("legacy read access changed")
	}
	previousDevices := audioListDevicesPlayer
	devices := []audio.Device{{ID: "test", Name: "Test output"}}
	audioListDevicesPlayer = func(player *audio.Player) ([]audio.Device, error) {
		if player != a.audioPlayer {
			t.Fatal("device query received a different player")
		}
		return devices, nil
	}
	t.Cleanup(func() { audioListDevicesPlayer = previousDevices })
	if got, err := a.AudioListDevices(); err != nil || !reflect.DeepEqual(got, devices) {
		t.Fatalf("legacy devices = %+v, %v", got, err)
	}
	previousFollow := audioFollowSystemDefaultPlayer
	// A host-owned executor still follows the system default on the Player,
	// which guards itself. The host queue and host player must stay untouched.
	var followed []string
	audioFollowSystemDefaultPlayer = func(player *audio.Player, name string) (bool, error) {
		if player != a.audioPlayer {
			t.Fatal("follow received a different player")
		}
		followed = append(followed, name)
		return true, nil
	}
	t.Cleanup(func() { audioFollowSystemDefaultPlayer = previousFollow })
	a.handleDefaultOutputChange("Test output")
	if !reflect.DeepEqual(followed, []string{"Test output"}) {
		t.Fatalf("owned default change follow calls = %v", followed)
	}
	if !reflect.DeepEqual(emitted, []string{"audio-default-device-changed"}) {
		t.Fatalf("device notification = %v", emitted)
	}
	p.mu.Lock()
	legacyTouched := len(p.paths) != 1 || p.pauses != 0 || p.resumes != 0 || p.stops != stopsBefore || len(p.seeks) != 0 || len(p.volumes) != volumesBefore || p.normalisation != normalisationBefore
	p.mu.Unlock()
	if legacyTouched {
		t.Fatal("legacy calls reached the host player")
	}
	p.finish()
	waitHost(t, func() bool { p.mu.Lock(); defer p.mu.Unlock(); return len(p.paths) == 2 && p.paths[1] == paths[1] })
	history := playbackCall(t, r, "listPlayHistory", map[string]any{}).(api.PlayHistoryPage)
	if len(history.Items) != 1 || history.Items[0].Observation.FinishReason != "ended" {
		t.Fatalf("finish report = %+v", history)
	}
	r.Close()
	if err := a.AudioStop(); err != nil {
		t.Fatalf("legacy ownership was not released: %v", err)
	}
}

type failingAppHostPlayer struct {
	*testHostPlayer
	stopError error
}

func (p failingAppHostPlayer) Stop() error { return p.stopError }

func TestAppHostExecutorConstructionFailureReleasesOwnership(t *testing.T) {
	for _, failure := range []string{"cancelled runtime", "stop failure"} {
		t.Run(failure, func(t *testing.T) {
			runtimeData(t)
			t.Setenv("UXM_HOST_EXECUTOR", "1")
			previousMode := CurrentServerMode()
			SetServerMode(ModeGUI)
			t.Cleanup(func() { SetServerMode(previousMode) })
			p := &testHostPlayer{}
			previousFactory := audioHostPlayerForApp
			audioHostPlayerForApp = func(*audio.Player) HostPlayer {
				if failure == "stop failure" {
					return failingAppHostPlayer{p, errors.New("stop failed")}
				}
				return p
			}
			t.Cleanup(func() { audioHostPlayerForApp = previousFactory })
			a := &App{ctx: context.Background(), audioPlayer: &audio.Player{}}
			ctx, cancel := context.WithCancel(a.ctx)
			cancel()
			a.startAPIRuntime(ctx)
			if a.apiRuntime != nil {
				t.Cleanup(a.apiRuntime.Close)
				t.Fatal("runtime was constructed after failure")
			}
			if err := a.AudioStop(); err != nil {
				t.Fatalf("failed construction retained ownership: %v", err)
			}
			var emitted []string
			a.playCountsEmitter = func(_ context.Context, name string, _ interface{}) { emitted = append(emitted, name) }
			p.finish()
			if !reflect.DeepEqual(emitted, []string{"audio-playback-finished"}) {
				t.Fatalf("legacy callback was not restored: %v", emitted)
			}
		})
	}
}
