//go:build !uxm_abi_v2

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/instancelock"
)

func TestStartConflictReturnsHolder(t *testing.T) {
	t.Setenv("UXM_USER_DATA_PATH", t.TempDir())
	initialise()
	old := config.GetUserDataPath()
	t.Cleanup(func() { config.SetUserDataPath(old) })
	for _, mode := range []string{"gui", "headless"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			config.SetUserDataPath(dir)
			holderMode := "gui"
			if mode == "headless" {
				holderMode = "serve"
			}
			release, err := instancelock.Acquire(dir, instancelock.Holder{App: "wails", Mode: holderMode})
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			var code int32
			if mode == "gui" {
				code = startGUI()
			} else {
				code = runHeadless()
			}
			if code != 2 {
				t.Fatalf("code %d", code)
			}
			var h instancelock.Holder
			if err := json.Unmarshal(instanceLockHolderJSON(), &h); err != nil {
				t.Fatal(err)
			}
			if h.App != "wails" || h.Mode != holderMode || h.PID != os.Getpid() || h.StartedAt.IsZero() {
				t.Fatalf("holder %+v", h)
			}
			uxm_shutdown()
		})
	}
}

func TestCoreLockReleaseAndFailure(t *testing.T) {
	old := config.GetUserDataPath()
	t.Cleanup(func() { config.SetUserDataPath(old) })
	dir := t.TempDir()
	config.SetUserDataPath(dir)
	if code := acquireInstanceLock("gui"); code != 0 {
		t.Fatal(code)
	}
	if instanceLockHolderJSON() != nil {
		t.Fatal("unexpected holder")
	}
	if _, err := instancelock.Acquire(dir, instancelock.Holder{}); err == nil {
		t.Fatal("core did not hold lock")
	}
	uxm_shutdown()
	release, err := instancelock.Acquire(dir, instancelock.Holder{})
	if err != nil {
		t.Fatal(err)
	}
	release()
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	config.SetUserDataPath(file)
	if code := acquireInstanceLock("headless"); code != 1 {
		t.Fatal(code)
	}
	if instanceLockHolderJSON() != nil {
		t.Fatal("failure retained holder")
	}
}

func TestGUIAcquireRetainsResidentHandoff(t *testing.T) {
	oldPath := config.GetUserDataPath()
	config.SetUserDataPath(t.TempDir())
	t.Cleanup(func() { config.SetUserDataPath(oldPath) })
	oldAcquire := acquireGUIInstanceLock
	t.Cleanup(func() { acquireGUIInstanceLock = oldAcquire })
	calls := 0
	acquireGUIInstanceLock = func(dir, app string) (func(), bool, error) {
		calls++
		release, err := instancelock.Acquire(dir, instancelock.Holder{App: app, Mode: "gui"})
		return release, true, err
	}
	if code := acquireInstanceLock("gui"); code != 0 {
		t.Fatalf("code %d", code)
	}
	defer releaseInstanceLock()
	state.RLock()
	bootedOut := state.bootedOutResidentAgent
	state.RUnlock()
	if calls != 1 || !bootedOut {
		t.Fatalf("calls=%d bootedOut=%v", calls, bootedOut)
	}
}

func TestGUIHandoffTimeoutReturnsResidentHolder(t *testing.T) {
	t.Setenv("UXM_USER_DATA_PATH", t.TempDir())
	oldPath := config.GetUserDataPath()
	t.Cleanup(func() { config.SetUserDataPath(oldPath) })
	oldAcquire := acquireGUIInstanceLock
	t.Cleanup(func() { acquireGUIInstanceLock = oldAcquire })
	holder := &instancelock.Holder{App: "wails", Mode: "serve", PID: os.Getpid()}
	acquireGUIInstanceLock = func(dir, app string) (func(), bool, error) {
		return nil, true, &instancelock.ConflictError{Holder: holder}
	}
	if code := startGUI(); code != 2 {
		t.Fatalf("code %d", code)
	}
	var got instancelock.Holder
	if err := json.Unmarshal(instanceLockHolderJSON(), &got); err != nil {
		t.Fatal(err)
	}
	if got != *holder {
		t.Fatalf("holder %+v", got)
	}
}
