package contracttest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/instancelock"
	"ux-music-sidecar/internal/localipc"
	"ux-music-sidecar/server"
)

// Re-execute only the public CLI entry point, without the GUI or audio startup.
func TestP4K2CLIProcess(t *testing.T) {
	if os.Getenv("UXM_K2_CLI_HELPER") != "1" {
		return
	}
	config.SetUserDataPath(os.Getenv("UXM_K2_CLI_DATA"))
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv("UXM_K2_CLI_ARGS")), &args); err != nil {
		t.Fatal(err)
	}
	handled, err := server.RunSyncCLI(args)
	if err != nil || !handled {
		t.Fatalf("handled=%t error=%v", handled, err)
	}
}
func TestP4K2CLIApprovalEndToEnd(t *testing.T) {
	dir := t.TempDir()
	f := newFixture(t, server.APIRuntimeOptions{DataDir: dir, Headless: true, Clock: time.Now})
	local := newEndpoint(t, f, bridge)
	invitation := invoke[api.PairingInvitation](t, local, "createPairingInvitation", map[string]any{"body": api.PairingInvitationCreate{Mode: "code"}})
	var confirms atomic.Int32
	handler := f.runtime.LANHandler()
	tlsServer := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/confirm") {
			confirms.Add(1)
		}
		handler.ServeHTTP(w, r)
	}))
	var err error
	tlsServer.TLS, err = f.runtime.TLSConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	tlsServer.StartTLS()
	defer tlsServer.Close()
	release, err := instancelock.Acquire(dir, instancelock.Holder{App: "k2-test", Mode: "serve"})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	listener, err := localipc.Listen(filepath.Join(dir, "ipc", "api.sock"))
	if err != nil {
		t.Fatal(err)
	}
	ipcCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ipcDone := make(chan struct{})
	go func() { defer close(ipcDone); _ = f.runtime.ServeLocalIPC(ipcCtx, listener) }()
	defer func() { cancel(); listener.Close(); <-ipcDone }()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cli := func(data string, args ...string) *exec.Cmd {
		raw, _ := json.Marshal(args)
		command := exec.CommandContext(ipcCtx, executable, "-test.run=^TestP4K2CLIProcess$", "-test.timeout=2m")
		command.Env = append(os.Environ(), "UXM_USER_DATA_PATH="+data, "UXM_K2_CLI_HELPER=1", "UXM_K2_CLI_DATA="+data, "UXM_K2_CLI_ARGS="+string(raw))
		return command
	}
	candidateDir := t.TempDir()
	pair := cli(candidateDir, "--sync-pair", tlsServer.URL)
	hash := sha256.Sum256(tlsServer.Certificate().RawSubjectPublicKeyInfo)
	pair.Stdin = strings.NewReader(base64.RawURLEncoding.EncodeToString(hash[:]) + "\n" + invitation.InvitationId + "\n" + *invitation.Code + "\n")
	var output bytes.Buffer
	pair.Stdout = &output
	pair.Stderr = &output
	if err := pair.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- pair.Wait() }()
	defer func() { _ = pair.Process.Kill() }()
	deadline := time.Now().Add(time.Minute)
	for confirms.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if confirms.Load() == 0 {
		t.Fatal("CLI did not submit confirmation")
	}
	select {
	case err := <-done:
		t.Fatalf("CLI exited before local approval: %v %s", err, output.String())
	default:
	}
	pending := invoke[api.PairingSessionPage](t, local, "listPairingSessions", map[string]any{})
	if len(pending.Items) != 1 {
		t.Fatal("CLI candidate missing")
	}
	approve := cli(dir, "--pairing-approve", pending.Items[0].SessionId)
	approval, err := approve.CombinedOutput()
	if err != nil {
		t.Fatalf("approve CLI: %v %s", err, approval)
	}
	select {
	case err := <-done:
		if err != nil || !strings.Contains(output.String(), "Authorised peer:") {
			t.Fatalf("pair CLI: %v %s", err, output.String())
		}
	case <-time.After(30 * time.Second):
		t.Fatal("CLI did not finish after local approval")
	}
}
