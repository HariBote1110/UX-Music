package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/instancelock"
	"ux-music-sidecar/internal/localipc"
)

// shortSocketDir returns a temporary data folder whose unix socket path stays
// within the platform limit.
func shortSocketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "uxh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// useDataFolder points the user data path at dir for the duration of the test.
func useDataFolder(t *testing.T, dir string) {
	t.Helper()
	previous := config.GetUserDataPath()
	config.SetUserDataPath(dir)
	t.Cleanup(func() { config.SetUserDataPath(previous) })
}

// startHandoffFakeIPC serves getIdentity and shutdownLocalInstance on the real
// IPC socket of dir, as a resident instance does. onShutdown (optional) runs
// when a shutdown arrives, before the socket closes. stop closes the socket.
func startHandoffFakeIPC(t *testing.T, dir string, roles []string, onShutdown func()) (*atomic.Int32, func()) {
	t.Helper()
	listener, err := localipc.Listen(filepath.Join(dir, "ipc", "api.sock"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	shutdowns := &atomic.Int32{}
	var stop func()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/identity", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"apiMajor": 1, "result": map[string]any{"roles": roles}})
	})
	mux.HandleFunc("POST /v1/local/shutdown", func(w http.ResponseWriter, r *http.Request) {
		shutdowns.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"apiMajor": 1, "result": map[string]any{}})
		if onShutdown != nil {
			onShutdown()
		}
		go stop()
	})
	go func() {
		defer close(done)
		_ = localipc.Serve(ctx, listener, mux)
	}()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			cancel()
			listener.Close()
			<-done
		})
	}
	t.Cleanup(stop)
	return shutdowns, stop
}

// handoffBootoutHook runs onBootout after the stubbed launchctl bootout, as the
// resident process exits and releases its IPC socket and lock.
type handoffBootoutHook struct {
	*stubLaunchAgentRunner
	onBootout func()
}

func (h handoffBootoutHook) Bootout(uid string, label string) error {
	err := h.stubLaunchAgentRunner.Bootout(uid, label)
	h.onBootout()
	return err
}

// withBootoutHook installs stub and runs onBootout after each bootout.
func withBootoutHook(t *testing.T, stub *stubLaunchAgentRunner, onBootout func()) {
	t.Helper()
	previous := currentLaunchAgentRunner
	currentLaunchAgentRunner = handoffBootoutHook{stubLaunchAgentRunner: stub, onBootout: onBootout}
	t.Cleanup(func() { currentLaunchAgentRunner = previous })
}

// The same-machine handoff must reach the resident instance over the IPC socket
// with the LAN disabled (UXM_NETWORK_ISOLATED=1).
func TestHandoffReachesResidentOverIPCWithLANDisabled(t *testing.T) {
	t.Setenv("UXM_NETWORK_ISOLATED", "1")
	t.Setenv("HOME", t.TempDir())
	dir := shortSocketDir(t)
	useDataFolder(t, dir)

	resident, err := instancelock.Acquire(dir, instancelock.Holder{App: "native", Mode: "serve"})
	if err != nil {
		t.Fatal(err)
	}
	var releaseOnce sync.Once
	releaseResident := func() { releaseOnce.Do(resident) }
	t.Cleanup(releaseResident)

	_, stopResident := startHandoffFakeIPC(t, dir, []string{"host"}, nil)
	stub := &stubLaunchAgentRunner{}
	withBootoutHook(t, stub, func() {
		releaseResident()
		stopResident()
	})

	gui, bootedOut, err := AcquireGUIInstanceLock(dir, "wails")
	if err != nil {
		t.Fatalf("GUI lock after IPC handoff: %v", err)
	}
	defer gui()
	if !bootedOut || len(stub.bootoutCalls) != 1 {
		t.Fatalf("IPC handoff did not take over the resident: bootedOut=%v bootouts=%v", bootedOut, stub.bootoutCalls)
	}
}

func TestPerformGUIHandoff_NoResidentInstance_ReturnsFalse(t *testing.T) {
	stub := &stubLaunchAgentRunner{}
	withStubLaunchAgentRunner(t, stub)
	useDataFolder(t, shortSocketDir(t))

	// Nothing listens on this data folder's IPC socket.
	if performGUIHandoff() {
		t.Fatalf("expected no takeover when nothing is reachable")
	}
	if len(stub.bootoutCalls) != 0 {
		t.Fatalf("expected no Bootout call, got %v", stub.bootoutCalls)
	}
}

func TestPerformGUIHandoff_ResidentHeadless_BootsOutViaLaunchctl(t *testing.T) {
	dir := shortSocketDir(t)
	useDataFolder(t, dir)
	_, stopResident := startHandoffFakeIPC(t, dir, []string{ModeHeadless}, nil)
	stub := &stubLaunchAgentRunner{}
	withBootoutHook(t, stub, stopResident)

	if !performGUIHandoff() {
		t.Fatalf("expected takeover to report true for a resident headless instance")
	}
	if len(stub.bootoutCalls) != 1 || stub.bootoutCalls[0] != launchAgentLabel {
		t.Fatalf("expected exactly one Bootout call with label %s, got %v", launchAgentLabel, stub.bootoutCalls)
	}
}

func TestPerformGUIHandoff_LaunchctlFails_FallsBackToLocalShutdown(t *testing.T) {
	dir := shortSocketDir(t)
	useDataFolder(t, dir)
	shutdowns, _ := startHandoffFakeIPC(t, dir, []string{ModeHeadless}, nil)
	stub := &stubLaunchAgentRunner{bootoutErr: errBootoutFailedForTest}
	withStubLaunchAgentRunner(t, stub)

	if !performGUIHandoff() {
		t.Fatalf("expected takeover to report true even via the fallback path")
	}
	if shutdowns.Load() != 1 {
		t.Fatalf("expected one shutdownLocalInstance over IPC when launchctl bootout fails, got %d", shutdowns.Load())
	}
}

func TestPerformGUIHandoff_AnotherGUIRunning_DoesNotTakeOver(t *testing.T) {
	dir := shortSocketDir(t)
	useDataFolder(t, dir)
	_, _ = startHandoffFakeIPC(t, dir, []string{ModeGUI}, nil)
	stub := &stubLaunchAgentRunner{}
	withStubLaunchAgentRunner(t, stub)

	if performGUIHandoff() {
		t.Fatalf("must not attempt takeover when another GUI instance holds the socket")
	}
	if len(stub.bootoutCalls) != 0 {
		t.Fatalf("expected no Bootout call when another GUI instance is running, got %v", stub.bootoutCalls)
	}
}

// errBootoutFailedForTest is a sentinel error used only by tests to simulate
// a launchctl bootout failure.
var errBootoutFailedForTest = &stubError{"simulated launchctl bootout failure"}

type stubError struct{ msg string }

func (e *stubError) Error() string { return e.msg }

func TestAppShutdown_RestoresResidentAgentIfBootedOut(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	stub := &stubLaunchAgentRunner{}
	withStubLaunchAgentRunner(t, stub)

	a := NewApp()
	a.bootedOutResidentAgent = true
	a.Shutdown(nil)

	if len(stub.bootstrapCalls) != 1 {
		t.Fatalf("expected Shutdown to re-bootstrap the resident agent, got %v", stub.bootstrapCalls)
	}
}

func TestAppShutdown_DoesNotRestoreAgentWhenNotBootedOut(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	stub := &stubLaunchAgentRunner{}
	withStubLaunchAgentRunner(t, stub)

	a := NewApp()
	a.Shutdown(nil)

	if len(stub.bootstrapCalls) != 0 {
		t.Fatalf("expected no Bootstrap call when we never booted out the resident agent, got %v", stub.bootstrapCalls)
	}
}

// Exercise the pre-startup path without starting audio, GUI or launchd.
func TestAcquireGUIInstanceLock_ResidentHandoff(t *testing.T) {
	for _, mode := range []string{"serve", "headless"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			dir := shortSocketDir(t)
			useDataFolder(t, dir)
			residentRelease, err := instancelock.Acquire(dir, instancelock.Holder{App: "native", Mode: mode})
			if err != nil {
				t.Fatal(err)
			}
			defer residentRelease()
			stub := &stubLaunchAgentRunner{bootoutErr: errBootoutFailedForTest}
			withStubLaunchAgentRunner(t, stub)
			var stopped atomic.Bool
			released := make(chan struct{})
			startHandoffFakeIPC(t, dir, []string{"host"}, func() {
				stopped.Store(true)
				go func() {
					// The IPC socket disappears before process teardown releases flock.
					time.Sleep(50 * time.Millisecond)
					residentRelease()
					close(released)
				}()
			})
			release, bootedOut, err := AcquireGUIInstanceLock(dir, "wails")
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			if !bootedOut || len(stub.bootoutCalls) != 1 || !stopped.Load() {
				t.Fatalf("handoff: bootedOut=%v calls=%v stopped=%v", bootedOut, stub.bootoutCalls, stopped.Load())
			}
			<-released
			if other, err := instancelock.Acquire(dir, instancelock.Holder{}); err == nil {
				other()
				t.Fatal("GUI must own the lock")
			}
			a := NewAppWithResidentHandoff(bootedOut)
			// Startup's second probe sees no resident; it must retain the first result.
			a.performGUIHandoff()
			if !a.bootedOutResidentAgent {
				t.Fatal("startup lost pre-startup handoff")
			}
			a.Shutdown(nil)
			if len(stub.bootstrapCalls) != 1 {
				t.Fatalf("Shutdown bootstrap calls: %v", stub.bootstrapCalls)
			}
		})
	}
}

func TestAcquireGUIInstanceLock_TimeoutAndGUIConflict(t *testing.T) {
	for _, mode := range []string{"serve", "gui"} {
		t.Run(mode, func(t *testing.T) {
			dir := shortSocketDir(t)
			useDataFolder(t, dir)
			held, err := instancelock.Acquire(dir, instancelock.Holder{App: "wails", Mode: mode})
			if err != nil {
				t.Fatal(err)
			}
			defer held()
			stub := &stubLaunchAgentRunner{}
			_, stopResident := startHandoffFakeIPC(t, dir, []string{"host"}, nil)
			withBootoutHook(t, stub, stopResident)
			started := time.Now()
			release, _, err := acquireGUIInstanceLock(dir, "native", 30*time.Millisecond)
			if release != nil {
				release()
				t.Fatal("acquired held lock")
			}
			var conflict *instancelock.ConflictError
			if !errors.As(err, &conflict) || conflict.Holder == nil || conflict.Holder.Mode != mode {
				t.Fatalf("expected holder conflict, got %v", err)
			}
			if mode == "gui" {
				if len(stub.bootoutCalls) != 0 {
					t.Fatal("GUI conflict attempted handoff")
				}
			} else {
				if len(stub.bootoutCalls) != 1 {
					t.Fatal("resident handoff was not attempted")
				}
				if time.Since(started) < 30*time.Millisecond || time.Since(started) > time.Second {
					t.Fatal("retry did not respect bounded wait")
				}
			}
		})
	}
}
