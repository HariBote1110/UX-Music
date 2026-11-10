package server

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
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

func identityStub(t *testing.T, roles []string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/identity", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]interface{}{"roles": roles})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestPerformGUIHandoff_NoResidentInstance_ReturnsFalse(t *testing.T) {
	stub := &stubLaunchAgentRunner{}
	withStubLaunchAgentRunner(t, stub)
	withHandoffProbeTargets(t, []string{"http://127.0.0.1:1"})

	// Nothing listening at this base URL at all.
	tookOver := performGUIHandoff()
	if tookOver {
		t.Fatalf("expected no takeover when nothing is reachable")
	}
	if len(stub.bootoutCalls) != 0 {
		t.Fatalf("expected no Bootout call, got %v", stub.bootoutCalls)
	}
}

func TestPerformGUIHandoff_ResidentHeadless_BootsOutViaLaunchctl(t *testing.T) {
	stub := &stubLaunchAgentRunner{}
	withStubLaunchAgentRunner(t, stub)

	callCount := 0
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/identity", func(w http.ResponseWriter, r *http.Request) {
		callCount++
		if callCount == 1 {
			json.NewEncoder(w).Encode(map[string]interface{}{"roles": []string{"headless"}})
			return
		}
		// Simulate the resident instance having gone away after bootout.
		http.Error(w, "connection refused", http.StatusServiceUnavailable)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	withHandoffProbeTargets(t, []string{srv.URL})

	tookOver := performGUIHandoff()
	if !tookOver {
		t.Fatalf("expected takeover to report true for a resident headless instance")
	}
	if len(stub.bootoutCalls) != 1 || stub.bootoutCalls[0] != launchAgentLabel {
		t.Fatalf("expected exactly one Bootout call with label %s, got %v", launchAgentLabel, stub.bootoutCalls)
	}
}

func TestPerformGUIHandoff_LaunchctlFails_FallsBackToLocalShutdown(t *testing.T) {
	stub := &stubLaunchAgentRunner{bootoutErr: errBootoutFailedForTest}
	withStubLaunchAgentRunner(t, stub)

	shutdownCalled := false
	callCount := 0
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/identity", func(w http.ResponseWriter, r *http.Request) {
		callCount++
		if callCount == 1 {
			json.NewEncoder(w).Encode(map[string]interface{}{"roles": []string{"headless"}})
			return
		}
		http.Error(w, "connection refused", http.StatusServiceUnavailable)
	})
	mux.HandleFunc("/v1/local/shutdown", func(w http.ResponseWriter, r *http.Request) {
		shutdownCalled = true
		w.WriteHeader(http.StatusOK)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	withHandoffProbeTargets(t, []string{srv.URL})

	tookOver := performGUIHandoff()
	if !tookOver {
		t.Fatalf("expected takeover to report true even via the fallback path")
	}
	if !shutdownCalled {
		t.Fatalf("expected /v1/local/shutdown fallback to be called when launchctl bootout fails")
	}
}

func TestPerformGUIHandoff_AnotherGUIRunning_DoesNotTakeOver(t *testing.T) {
	stub := &stubLaunchAgentRunner{}
	withStubLaunchAgentRunner(t, stub)

	srv := identityStub(t, []string{"gui"})
	withHandoffProbeTargets(t, []string{srv.URL})

	tookOver := performGUIHandoff()
	if tookOver {
		t.Fatalf("must not attempt takeover when another GUI instance holds the port")
	}
	if len(stub.bootoutCalls) != 0 {
		t.Fatalf("expected no Bootout call when another GUI instance is running, got %v", stub.bootoutCalls)
	}
}

func TestPerformGUIHandoff_FindsHeadlessOnNonPreferredCandidateAlongsideSlowListener(t *testing.T) {
	stub := &stubLaunchAgentRunner{}
	withStubLaunchAgentRunner(t, stub)

	slowListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen slow probe: %v", err)
	}
	defer slowListener.Close()
	var acceptWG sync.WaitGroup
	acceptWG.Add(1)
	go func() {
		defer acceptWG.Done()
		for {
			conn, acceptErr := slowListener.Accept()
			if acceptErr != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				buffer := make([]byte, 1)
				_, _ = conn.Read(buffer)
			}(conn)
		}
	}()

	callCount := 0
	var callMu sync.Mutex
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/identity", func(w http.ResponseWriter, r *http.Request) {
		callMu.Lock()
		callCount++
		current := callCount
		callMu.Unlock()
		if current == 1 {
			json.NewEncoder(w).Encode(map[string]interface{}{"roles": []string{"headless"}})
			return
		}
		http.Error(w, "gone", http.StatusServiceUnavailable)
	})
	resident := httptest.NewServer(mux)
	defer resident.Close()

	withHandoffProbeTargets(t, []string{resident.URL, "http://" + slowListener.Addr().String()})
	started := time.Now()
	tookOver := performGUIHandoff()
	elapsed := time.Since(started)
	if !tookOver {
		t.Fatal("expected takeover from non-preferred candidate")
	}
	if elapsed > handoffHTTPTimeout+700*time.Millisecond {
		t.Fatalf("concurrent probes took too long: %v", elapsed)
	}
	slowListener.Close()
	acceptWG.Wait()
}

func withHandoffProbeTargets(t *testing.T, targets []string) {
	t.Helper()
	old := handoffProbeBaseURLsFunc
	handoffProbeBaseURLsFunc = func() []string { return append([]string(nil), targets...) }
	t.Cleanup(func() { handoffProbeBaseURLsFunc = old })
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
			dir := t.TempDir()
			residentRelease, err := instancelock.Acquire(dir, instancelock.Holder{App: "native", Mode: mode})
			if err != nil {
				t.Fatal(err)
			}
			defer residentRelease()
			stub := &stubLaunchAgentRunner{bootoutErr: errBootoutFailedForTest}
			withStubLaunchAgentRunner(t, stub)
			var stopped atomic.Bool
			released := make(chan struct{})
			mux := http.NewServeMux()
			mux.HandleFunc("/v1/identity", func(w http.ResponseWriter, r *http.Request) {
				if stopped.Load() {
					http.Error(w, "gone", http.StatusServiceUnavailable)
					return
				}
				json.NewEncoder(w).Encode(map[string]interface{}{"roles": []string{ModeHeadless}})
			})
			mux.HandleFunc("/v1/local/shutdown", func(w http.ResponseWriter, r *http.Request) {
				stopped.Store(true)
				go func() {
					// The HTTP endpoint disappears before process teardown releases flock.
					time.Sleep(50 * time.Millisecond)
					residentRelease()
					close(released)
				}()
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()
			withHandoffProbeTargets(t, []string{srv.URL})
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
			dir := t.TempDir()
			held, err := instancelock.Acquire(dir, instancelock.Holder{App: "wails", Mode: mode})
			if err != nil {
				t.Fatal(err)
			}
			defer held()
			stub := &stubLaunchAgentRunner{}
			withStubLaunchAgentRunner(t, stub)
			var probes atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if probes.Add(1) == 1 {
					json.NewEncoder(w).Encode(map[string]interface{}{"roles": []string{ModeHeadless}})
				} else {
					http.Error(w, "gone", http.StatusServiceUnavailable)
				}
			}))
			defer srv.Close()
			withHandoffProbeTargets(t, []string{srv.URL})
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
				if probes.Load() != 0 || len(stub.bootoutCalls) != 0 {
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

// startHandoffFakeIPC serves getIdentity and shutdownLocalInstance on the real
// IPC socket of dir, as a resident instance does. stop closes the socket.
func startHandoffFakeIPC(t *testing.T, dir string, roles []string) (*atomic.Int32, func()) {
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

// The same-machine handoff must reach the resident instance over the IPC socket
// with the LAN disabled (UXM_NETWORK_ISOLATED=1).
func TestHandoffReachesResidentOverIPCWithLANDisabled(t *testing.T) {
	t.Setenv("UXM_NETWORK_ISOLATED", "1")
	t.Setenv("HOME", t.TempDir())
	// Red-phase guard: the HTTP candidate ports must not be probed, so the running app on 8765 is never called.
	withHandoffProbeTargets(t, nil)

	dir := shortSocketDir(t)
	previousPath := config.GetUserDataPath()
	config.SetUserDataPath(dir)
	t.Cleanup(func() { config.SetUserDataPath(previousPath) })

	resident, err := instancelock.Acquire(dir, instancelock.Holder{App: "native", Mode: "serve"})
	if err != nil {
		t.Fatal(err)
	}
	var releaseOnce sync.Once
	releaseResident := func() { releaseOnce.Do(resident) }
	t.Cleanup(releaseResident)

	_, stopResident := startHandoffFakeIPC(t, dir, []string{"host"})
	stub := &stubLaunchAgentRunner{}
	previousRunner := currentLaunchAgentRunner
	currentLaunchAgentRunner = handoffBootoutHook{stubLaunchAgentRunner: stub, onBootout: func() {
		releaseResident()
		stopResident()
	}}
	t.Cleanup(func() { currentLaunchAgentRunner = previousRunner })

	gui, bootedOut, err := AcquireGUIInstanceLock(dir, "wails")
	if err != nil {
		t.Fatalf("GUI lock after IPC handoff: %v", err)
	}
	defer gui()
	if !bootedOut || len(stub.bootoutCalls) != 1 {
		t.Fatalf("IPC handoff did not take over the resident: bootedOut=%v bootouts=%v", bootedOut, stub.bootoutCalls)
	}
}
