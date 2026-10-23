package server

import (
	"context"
	"ux-music-sidecar/pkg/audio"
)

var LifecycleMethods = []string{"Startup", "Shutdown", "BeforeClose"}

func StartNative(a *App, ctx context.Context, emit func(string, interface{}), dialogs DialogProvider) {
	a.startup(ctx, func() { wireNativeRuntime(a, emit, dialogs) })
}

func wireNativeRuntime(a *App, emit func(string, interface{}), dialogs DialogProvider) {
	eventsEmitFunc = func(_ context.Context, name string, data interface{}) {
		if emit != nil {
			emit(name, data)
		}
	}
	windowUnloadWebViewFunc = func(context.Context) {}
	windowReloadWebViewFunc = func(context.Context) {}
	trayShowWindowFunc = func(context.Context) {
		if emit != nil {
			emit("native-tray-show", nil)
		}
	}
	trayQuitFunc = func(context.Context) {
		if emit != nil {
			emit("native-tray-quit", nil)
		}
	}
	a.dialogs = dialogs
}

func NativeAudioSnapshot(a *App) (audio.PlaybackSnapshot, bool) {
	if a == nil {
		return audio.PlaybackSnapshot{}, false
	}
	embed, active := a.nativeEmbedSnapshot()
	if active {
		return embed, true
	}
	if a.audioPlayer == nil {
		return audio.PlaybackSnapshot{}, false
	}
	snapshot := a.audioPlayer.Snapshot()
	snapshot.Generation += embed.Generation
	snapshot.Position = sanitizeFiniteFloat64(snapshot.Position)
	snapshot.Duration = sanitizeFiniteFloat64(snapshot.Duration)
	return snapshot, true
}
func NativeAudioCopyFFT(a *App, dst []uint8) int {
	if a == nil || a.audioPlayer == nil {
		return 0
	}
	return a.audioPlayer.CopyFrequencyData(dst)
}
