package server

import (
	"context"
	"net"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/uxsync"
)

// freeLANTestPort returns a port that is free right now, so the test never
// depends on the preferred LAN port 8765 being available on this machine.
func freeLANTestPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// networkStatusFromStartedRuntime builds the runtime through App.startAPIRuntime,
// the same path the GUI and headless starts use, and invokes getNetworkStatus.
func networkStatusFromStartedRuntime(t *testing.T) (int, api.NetworkStatus) {
	t.Helper()
	runtimeData(t)
	a := &App{ctx: context.Background()}
	a.startAPIRuntime(a.ctx)
	if a.apiRuntime == nil {
		t.Fatal("runtime was not constructed")
	}
	t.Cleanup(a.apiRuntime.Close)
	return networkStatusFromRuntime(t, a)
}

// networkStatusFromRuntime invokes getNetworkStatus on the runtime of a.
func networkStatusFromRuntime(t *testing.T, a *App) (int, api.NetworkStatus) {
	t.Helper()
	result := invokeRuntime(t, a.apiRuntime, "getNetworkStatus", "network-status", map[string]any{})
	if result.Status != 200 {
		return result.Status, api.NetworkStatus{}
	}
	return result.Status, result.Body.(apicore.ResponseEnvelope).Result.(api.NetworkStatus)
}

func TestNetworkStatusReportsRunningLANServerPort(t *testing.T) {
	t.Setenv("UXM_NETWORK_ISOLATED", "")
	port := freeLANTestPort(t)
	withLANServerTestSeams(t, []int{port}, nil, func(uxsync.MDNSAdvertiseInfo, int) (*uxsync.MDNSAdvertisement, error) {
		return nil, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app := lanTestApp(t)
	StartLANServer(ctx, app)
	if status := GetLANServerStatus(); !status.Listening || status.Port != port {
		t.Fatalf("LAN server not listening on test port %d: %#v", port, status)
	}

	status, body := networkStatusFromRuntime(t, app)
	if status != 200 {
		t.Fatalf("getNetworkStatus status=%d, want 200", status)
	}
	if body.Port != port {
		t.Fatalf("getNetworkStatus port=%d, want the listening port %d", body.Port, port)
	}
	if !body.TlsRequired {
		t.Fatal("getNetworkStatus tlsRequired=false, want true")
	}
}

func TestNetworkStatusReportsNotListeningWhenIsolated(t *testing.T) {
	t.Setenv("UXM_NETWORK_ISOLATED", "1")
	withLANServerTestSeams(t, []int{freeLANTestPort(t)}, func(string, string) (net.Listener, error) {
		return nil, net.UnknownNetworkError("isolated test: listen must not be called")
	}, func(uxsync.MDNSAdvertiseInfo, int) (*uxsync.MDNSAdvertisement, error) {
		return nil, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	StartLANServer(ctx, &App{})

	status, body := networkStatusFromStartedRuntime(t)
	if status != 200 {
		t.Fatalf("getNetworkStatus while isolated status=%d, want 200", status)
	}
	if len(body.Addresses) != 0 || body.Port != 0 {
		t.Fatalf("getNetworkStatus while isolated reported addresses=%v port=%d, want none", body.Addresses, body.Port)
	}
	if !body.TlsRequired {
		t.Fatal("getNetworkStatus tlsRequired=false, want true")
	}
}
