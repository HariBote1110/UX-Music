package server

import "context"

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

func NativeAudioSnapshot(a *App) (position, duration float64, playing, paused, ok bool) {
	if a == nil || a.audioPlayer == nil {
		return
	}
	p := a.audioPlayer
	return sanitizeFiniteFloat64(p.GetPosition()), sanitizeFiniteFloat64(p.GetDuration()), p.IsPlaying(), p.IsPaused(), true
}
func NativeAudioFFT(a *App) []uint8 {
	if a == nil || a.audioPlayer == nil {
		return nil
	}
	return a.audioPlayer.GetFrequencyData()
}
