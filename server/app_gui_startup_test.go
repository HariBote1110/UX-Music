package server

import (
	"context"
	"reflect"
	"testing"

	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/pkg/audio"
)

// Keep the real startup orchestration whilst replacing device and GUI effects.
func guiStartupSpies(t *testing.T, a *App) (*audio.Player, *int, *int) {
	t.Helper()
	oldNew, oldFinished := newGUIAudioPlayer, setGUIAudioOnFinished
	oldServices, oldWire := startGUIAppServices, wireWailsGUI
	oldEmit, oldUnload, oldReload := eventsEmitFunc, windowUnloadWebViewFunc, windowReloadWebViewFunc
	oldShow, oldQuit := trayShowWindowFunc, trayQuitFunc
	t.Cleanup(func() {
		newGUIAudioPlayer, setGUIAudioOnFinished = oldNew, oldFinished
		startGUIAppServices, wireWailsGUI = oldServices, oldWire
		eventsEmitFunc, windowUnloadWebViewFunc, windowReloadWebViewFunc = oldEmit, oldUnload, oldReload
		trayShowWindowFunc, trayQuitFunc = oldShow, oldQuit
	})
	p := &audio.Player{}
	created, registered := 0, 0
	newGUIAudioPlayer = func() (*audio.Player, error) { created++; return p, nil }
	setGUIAudioOnFinished = func(player *audio.Player, callback func()) {
		registered++
		if player != p || callback == nil {
			t.Fatal("legacy callback did not receive the constructed player")
		}
		player.SetOnFinished(callback)
	}
	wireWailsGUI = func(*App) {}
	startGUIAppServices = func(app *App, _ context.Context) {
		if app != a || app.apiRuntime == nil {
			t.Fatal("GUI services started before runtime construction")
		}
		if created != 1 || registered != 1 || app.audioPlayer != p {
			t.Errorf("GUI services: players=%d callbacks=%d samePlayer=%v", created, registered, app.audioPlayer == p)
		}
	}
	return p, &created, &registered
}

func TestGUIStartupAudioOrder(t *testing.T) {
	for _, path := range []string{"wails", "native", "native-v2"} {
		for _, mode := range []string{"1", "0", ""} {
			t.Run(path+"/mode="+mode, func(t *testing.T) {
				runtimeData(t)
				previousMode := CurrentServerMode()
				SetServerMode(ModeGUI)
				t.Cleanup(func() { SetServerMode(previousMode) })
				t.Setenv("UXM_HOST_EXECUTOR", mode)
				if err := store.Instance.Save("settings", map[string]any{"volume": 0.37}); err != nil {
					t.Fatal(err)
				}
				settings, err := store.Instance.LoadMap("settings")
				if err != nil {
					t.Fatal(err)
				}
				wantVolume, _ := resolveInitialVolume(settings)
				a := &App{}
				p, created, registered := guiStartupSpies(t, a)
				initialVolume := -1.0
				oldVolume, oldHost := setGUIAudioVolume, audioHostPlayerForApp
				t.Cleanup(func() { setGUIAudioVolume, audioHostPlayerForApp = oldVolume, oldHost })
				setGUIAudioVolume = func(player *audio.Player, volume float64) {
					if *registered != 1 {
						t.Error("volume applied before legacy callback")
					}
					initialVolume = volume
					player.SetVolume(volume)
				}
				audioHostPlayerForApp = func(player *audio.Player) HostPlayer {
					if player != p || initialVolume != wantVolume || *registered != 1 {
						t.Error("ownership transferred before audio initialisation")
					}
					return oldHost(player)
				}
				ctx := context.Background()
				defer func() {
					if a.apiRuntime != nil {
						a.apiRuntime.Close()
					}
				}()
				check := func() {
					t.Helper()
					if *created != 1 || *registered != 1 || a.audioPlayer != p {
						t.Errorf("players=%d callbacks=%d samePlayer=%v", *created, *registered, a.audioPlayer == p)
					}
					if a.apiRuntime == nil {
						t.Fatal("runtime missing")
					}
					if got := a.apiRuntime.host != nil; got != (mode == "1") {
						t.Errorf("host attached=%v mode=%q", got, mode)
					}
					if a.apiRuntime.host != nil {
						owned := a.apiRuntime.host.player.(*appHostPlayer)
						if owned.HostPlayer.(AudioHostPlayer).Player != p {
							t.Error("executor replaced the App player")
						}
					}
					if got := initialVolume; got != wantVolume {
						t.Errorf("volume=%v want saved %v", got, wantVolume)
					}
				}
				if path == "wails" {
					bindings := WailsBindings(a)
					check()
					r := a.apiRuntime
					if len(bindings) != 3 || bindings[1] != r.Wails(nil) {
						t.Fatal("binding runtime differs")
					}
					a.Startup(ctx)
					if a.apiRuntime != r {
						t.Error("Startup replaced the binding runtime")
					}
					WailsBindings(a)
				} else {
					if path == "native-v2" {
						NativeAPIRuntime(a, ctx, nil)
						check()
					}
					StartNative(a, ctx, nil, headlessDialogProvider{})
				}
				check()
			})
		}
	}
}

func TestGUIStartupHeadlessHasNoPlayer(t *testing.T) {
	runtimeData(t)
	previousMode := CurrentServerMode()
	SetServerMode(ModeHeadless)
	t.Cleanup(func() { SetServerMode(previousMode) })
	t.Setenv("UXM_HOST_EXECUTOR", "1")
	a := &App{}
	_, created, registered := guiStartupSpies(t, a)
	a.startAPIRuntime(context.Background())
	if a.apiRuntime == nil {
		t.Fatal("runtime missing")
	}
	defer a.apiRuntime.Close()
	if *created != 0 || *registered != 0 || a.audioPlayer != nil || a.apiRuntime.host != nil {
		t.Fatalf("headless created audio: players=%d callbacks=%d player=%v host=%v", *created, *registered, a.audioPlayer, a.apiRuntime.host)
	}
}

func TestGUIAudioInitialisationDoesNotOverwriteExecutorCallback(t *testing.T) {
	runtimeData(t)
	t.Setenv("UXM_HOST_EXECUTOR", "1")
	previousMode := CurrentServerMode()
	SetServerMode(ModeGUI)
	t.Cleanup(func() { SetServerMode(previousMode) })
	a := &App{}
	p, _, registered := guiStartupSpies(t, a)
	WailsBindings(a)
	if a.apiRuntime == nil {
		t.Fatal("runtime missing")
	}
	defer a.apiRuntime.Close()
	// Installing an executor callback simulates a play directive between Bind and Startup.
	callback := func() {}
	p.SetOnFinished(callback)
	before := reflect.ValueOf(p).Elem().FieldByName("onFinished").Pointer()
	a.Startup(context.Background())
	after := reflect.ValueOf(p).Elem().FieldByName("onFinished").Pointer()
	if *registered != 1 || before != after {
		t.Fatalf("Startup overwrote executor callback: registrations=%d", *registered)
	}
}
