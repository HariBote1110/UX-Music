package main

import (
	"os"
	"testing"

	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/nativebridge"
	"ux-music-sidecar/internal/store"
)

// The GUI start must opt in to the host executor from Go. Swift's setenv is not
// visible to Go's own environment copy, so the opt-in cannot come from the caller.
func TestV2GUIStartOptsIntoHostExecutor(t *testing.T) {
	t.Setenv("UXM_HOST_EXECUTOR", "")
	// Make startGUIWithPlatform refuse at once ("already started") so no real GUI starts.
	state.Lock()
	oldStarting := state.starting
	state.starting = true
	state.Unlock()
	t.Cleanup(func() { state.Lock(); state.starting = oldStarting; state.Unlock() })

	if _, code := startV2GUI(nil); code == nativebridge.OK {
		t.Fatalf("expected GUI start to be refused, got OK")
	}
	if got := os.Getenv("UXM_HOST_EXECUTOR"); got != "1" {
		t.Fatalf("GUI start did not opt in to host executor: UXM_HOST_EXECUTOR=%q", got)
	}
}

// Headless start must never opt in to the host executor.
func TestV2HeadlessStartDoesNotOptIntoHostExecutor(t *testing.T) {
	oldPath := config.GetUserDataPath()
	config.SetUserDataPath(t.TempDir())
	t.Cleanup(func() { store.Instance.Close(); config.SetUserDataPath(oldPath) })
	t.Setenv("UXM_HOST_EXECUTOR", "")
	defer uxm_v2_shutdown(0)
	if got := int32(v2Start(nil, 0, true)); got != nativebridge.OK {
		t.Fatalf("headless start=%d", got)
	}
	if got := os.Getenv("UXM_HOST_EXECUTOR"); got != "" {
		t.Fatalf("headless start opted in to host executor: UXM_HOST_EXECUTOR=%q", got)
	}
}
