package main

import (
	"context"
	"testing"

	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/nativebridge"
	"ux-music-sidecar/internal/platformservice"
	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/server"
)

func TestV2GUIUsesAppRuntime(t *testing.T) {
	oldPath := config.GetUserDataPath()
	config.SetUserDataPath(t.TempDir())
	t.Cleanup(func() { store.Instance.Close(); config.SetUserDataPath(oldPath) })
	r, err := server.NewAPIRuntime(context.Background(), server.APIRuntimeOptions{Headless: true})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	oldStart := startNativeGUI
	t.Cleanup(func() { startNativeGUI = oldStart })
	calls := 0
	startNativeGUI = func(dialogs platformservice.DialogPresenter) (*server.APIRuntime, int32) {
		calls++
		if _, ok := dialogs.(*v2Dialogs); !ok {
			t.Errorf("native dialog presenter=%T", dialogs)
		}
		return r, nativebridge.OK
	}
	defer uxm_v2_shutdown(0)
	if got := int32(v2Start(nil, 0, false)); got != nativebridge.OK {
		t.Fatalf("start=%d", got)
	}
	if calls != 1 || v2.runtime != r || v2Current() != r.NativeBridge() || v2.dispatcher != r.Dispatcher {
		t.Fatalf("v2 created a separate runtime: GUI starts=%d sameRuntime=%v", calls, v2.runtime == r)
	}
	if got := int32(v2Start(nil, 0, false)); got != nativebridge.Invalid || calls != 1 {
		t.Fatalf("duplicate start=%d calls=%d", got, calls)
	}
}

func TestV2HeadlessDoesNotStartGUI(t *testing.T) {
	oldPath := config.GetUserDataPath()
	config.SetUserDataPath(t.TempDir())
	t.Cleanup(func() { store.Instance.Close(); config.SetUserDataPath(oldPath) })
	t.Setenv("UXM_HOST_EXECUTOR", "1")
	oldStart := startNativeGUI
	t.Cleanup(func() { startNativeGUI = oldStart })
	startNativeGUI = func(platformservice.DialogPresenter) (*server.APIRuntime, int32) {
		t.Fatal("headless started GUI audio")
		return nil, nativebridge.Failed
	}
	defer uxm_v2_shutdown(0)
	if got := int32(v2Start(nil, 0, true)); got != nativebridge.OK {
		t.Fatalf("headless start=%d", got)
	}
	if v2.runtime == nil {
		t.Fatal("headless runtime missing")
	}
}
