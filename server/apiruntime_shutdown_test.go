package server

import (
	"context"
	"sync/atomic"
	"testing"

	apitypes "ux-music-sidecar/api/generated/go"
)

// The headless host answers shutdownLocalInstance through the same stop path as
// SIGTERM and POST /v1/local/shutdown. The stop function is injected through the
// headlessShutdownTrigger seam so the test process never exits.
func TestHeadlessRuntimeShutdownLocalInstanceInvokesStopOnce(t *testing.T) {
	t.Setenv("UXM_NETWORK_ISOLATED", "1")
	previousMode := CurrentServerMode()
	SetServerMode(ModeHeadless)
	t.Cleanup(func() { SetServerMode(previousMode) })
	var stops atomic.Int32
	restore := setHeadlessShutdownTrigger(func() { stops.Add(1) })
	t.Cleanup(restore)

	runtimeData(t)
	a := &App{ctx: context.Background()}
	a.startAPIRuntime(a.ctx)
	if a.apiRuntime == nil {
		t.Fatal("runtime was not constructed")
	}
	t.Cleanup(a.apiRuntime.Close)

	result := invokeRuntime(t, a.apiRuntime, "shutdownLocalInstance", "headless-shutdown", apitypes.ShutdownLocalInstanceRequest{Body: apitypes.ShutdownRequest{DrainDeadlineMilliseconds: 2000}})
	if result.Status != 200 {
		t.Fatalf("shutdownLocalInstance status=%d, want 200", result.Status)
	}
	if n := stops.Load(); n != 1 {
		t.Fatalf("stop function invoked %d times, want exactly 1", n)
	}
}
