package server

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"ux-music-sidecar/internal/instancelock"
	"ux-music-sidecar/internal/wailsapi"
)

func TestProductionLocalIPCLifetime(t *testing.T) {
	for _, stopRuntime := range []bool{false, true} {
		t.Run(map[bool]string{false: "app context", true: "runtime shutdown"}[stopRuntime], func(t *testing.T) {
			// A short repository-local path also fits Darwin's Unix socket limit.
			dir, err := os.MkdirTemp("../progress/api-redesign/p4-a1", "ipc-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.RemoveAll(dir) })
			dir, err = filepath.Abs(dir)
			if err != nil {
				t.Fatal(err)
			}
			runtimeData(t)
			r := runtimeFor(t, APIRuntimeOptions{DataDir: dir})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			app := &App{apiRuntime: r}
			done := app.startLocalIPC(ctx)
			if done == nil {
				t.Fatal("IPC did not start")
			}
			path := filepath.Join(dir, "ipc", "api.sock")
			for name, mode := range map[string]os.FileMode{filepath.Dir(path): 0700, path: 0600} {
				info, err := os.Stat(name)
				if err != nil {
					t.Fatal(err)
				}
				if info.Mode().Perm() != mode {
					t.Fatalf("%s: mode %v", name, info.Mode())
				}
			}
			transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", path)
			}}
			defer transport.CloseIdleConnections()
			client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
			resp, err := client.Get("http://ipc/v1/local/settings")
			if err != nil {
				t.Fatal(err)
			}
			var body map[string]any
			err = json.NewDecoder(resp.Body).Decode(&body)
			resp.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != http.StatusOK || body["operation"] == nil {
				t.Fatalf("IPC: %d %+v", resp.StatusCode, body)
			}
			if stopRuntime {
				r.Close()
			} else {
				cancel()
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("IPC did not stop")
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("socket remains: %v", err)
			}
		})
	}
}

func TestProductionContractIdentityHandoff(t *testing.T) {
	dir := runtimeData(t)
	r := runtimeFor(t, APIRuntimeOptions{DataDir: dir, Headless: true})
	identity := httptest.NewRecorder()
	r.LANHandler().ServeHTTP(identity, httptest.NewRequest(http.MethodGet, "/v1/identity", nil))
	if identity.Code != http.StatusOK {
		t.Fatalf("identity: %d %s", identity.Code, identity.Body)
	}
	residentRelease, err := instancelock.Acquire(dir, instancelock.Holder{App: "native", Mode: "serve"})
	if err != nil {
		t.Fatal(err)
	}
	defer residentRelease()
	stub := &stubLaunchAgentRunner{bootoutErr: errBootoutFailedForTest}
	withStubLaunchAgentRunner(t, stub)
	var stopped atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if stopped.Load() {
			http.NotFound(w, req)
			return
		}
		if req.URL.Path == localShutdownPath && req.Method == http.MethodPost {
			stopped.Store(true)
			residentRelease()
			return
		}
		w.Write(identity.Body.Bytes())
	}))
	defer srv.Close()
	withHandoffProbeTargets(t, []string{srv.URL})
	// A contract host without a headless lock must never trigger takeover.
	if performGUIHandoff() || len(stub.bootoutCalls) != 0 {
		t.Fatal("contract identity alone triggered takeover")
	}
	release, bootedOut, err := acquireGUIInstanceLock(dir, "wails", 200*time.Millisecond)
	if release != nil {
		defer release()
	}
	if err != nil || !bootedOut || !stopped.Load() {
		t.Fatalf("contract handoff: bootedOut=%v stopped=%v err=%v", bootedOut, stopped.Load(), err)
	}
}

func TestProductionWailsBindings(t *testing.T) {
	dir := runtimeData(t)
	r := runtimeFor(t, APIRuntimeOptions{DataDir: dir})
	app := &App{apiRuntime: r, ctx: context.Background()}
	bindings := WailsBindings(app)
	if len(bindings) != 3 || bindings[0] != app {
		t.Fatalf("bindings: %#v", bindings)
	}
	facade, ok := bindings[1].(*wailsapi.Facade)
	if !ok || facade != r.Wails(nil) {
		t.Fatalf("runtime facade missing: %#v", bindings)
	}
	adapter, ok := bindings[2].(*WailsAPI)
	if !ok {
		t.Fatalf("Wails context adapter missing: %#v", bindings)
	}
	raw := `{"requestId":"binding-check","operationId":"getIdentity","input":{}}`
	want, err := facade.Invoke(context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	got, err := adapter.Invoke(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("adapter response %s; facade response %s", got, want)
	}
	file, err := parser.ParseFile(token.NewFileSet(), "../main.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	ast.Inspect(file, func(n ast.Node) bool {
		kv, ok := n.(*ast.KeyValueExpr)
		if !ok {
			return true
		}
		key, ok := kv.Key.(*ast.Ident)
		if !ok || key.Name != "Bind" {
			return true
		}
		call, ok := kv.Value.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		pkg, ok := sel.X.(*ast.Ident)
		found = ok && pkg.Name == "server" && sel.Sel.Name == "WailsBindings"
		return true
	})
	if !found {
		t.Fatal("main Bind does not use the tested production bindings")
	}
}

func TestProductionWailsAndIPCNilRuntime(t *testing.T) {
	app := &App{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	bindings := wailsBindings(ctx, app)
	if len(bindings) != 1 || bindings[0] != app {
		t.Fatalf("fallback bindings: %#v", bindings)
	}
	if done := app.startLocalIPC(ctx); done != nil {
		t.Fatal("nil runtime opened IPC")
	}
}

func TestProductionLocalIPCReplacesStaleSocket(t *testing.T) {
	// A short /tmp path keeps the socket under Darwin's length limit.
	dir, err := os.MkdirTemp("/tmp", "ipc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	runtimeData(t)
	r := runtimeFor(t, APIRuntimeOptions{DataDir: dir})
	path := filepath.Join(dir, "ipc", "api.sock")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	stale.SetUnlinkOnClose(false)
	stale.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app := &App{apiRuntime: r}
	done := app.startLocalIPC(ctx)
	if done == nil {
		t.Fatal("IPC did not start over a stale socket")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("IPC did not stop")
	}
}
