package main

import (
	"testing"

	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/nativebridge"
	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/server"
)

// N-05: uxm_v2_shutdown must clear v2HostClock and v2HostFFT before closing the runtime
// so concurrent uxm_read_clock / uxm_read_fft callers never read into a closing runtime.
func TestV2ShutdownClearsClockAndFFTBeforeClosingRuntime(t *testing.T) {
	oldPath := config.GetUserDataPath()
	config.SetUserDataPath(t.TempDir())
	t.Cleanup(func() { store.Instance.Close(); config.SetUserDataPath(oldPath) })

	if got := int32(v2Start(nil, 0, true)); got != nativebridge.OK {
		t.Fatalf("headless start=%d", got)
	}
	v2HostClock.Store(&nativebridge.Clock{})
	v2HostFFT.Store(&nativebridge.FFT{})

	oldClose := closeV2Runtime
	t.Cleanup(func() { closeV2Runtime = oldClose })

	var closeCalled bool
	var clockWasNil bool
	var fftWasNil bool
	closeV2Runtime = func(r *server.APIRuntime) {
		closeCalled = true
		clockWasNil = v2HostClock.Load() == nil
		fftWasNil = v2HostFFT.Load() == nil
		r.Close()
	}

	if rc := int32(uxm_v2_shutdown(5000)); rc != nativebridge.OK {
		t.Fatalf("shutdown=%d", rc)
	}
	if !closeCalled {
		t.Fatalf("expected runtime close to be called")
	}
	if !clockWasNil || !fftWasNil {
		t.Fatalf("expected clock and FFT pointers to be cleared before runtime.Close() (clockNil=%v, fftNil=%v)", clockWasNil, fftWasNil)
	}
}
