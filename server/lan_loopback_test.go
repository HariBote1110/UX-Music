package server

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"

	"ux-music-sidecar/internal/uxsync"
)

// freeLoopbackPort returns a port that was free on 127.0.0.1 a moment ago. It never returns 8765,
// the port of the running product, because the seams below only ever bind the loopback address.
func freeLoopbackPort(t *testing.T) int {
	t.Helper()
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("probe free port: %v", err)
	}
	defer probe.Close()
	return probe.Addr().(*net.TCPAddr).Port
}

// recordingLANSeams records the address each LAN bind asks for and binds the loopback address
// instead, so the test never exposes a socket on the real network. It counts mDNS advertisements.
func recordingLANSeams(t *testing.T, port int) (bindAddrs *[]string, advertiseCalls *int) {
	t.Helper()
	var addrs []string
	calls := 0
	withLANServerTestSeams(t, []int{port}, func(network, address string) (net.Listener, error) {
		addrs = append(addrs, address)
		_, p, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		return net.Listen(network, net.JoinHostPort("127.0.0.1", p))
	}, func(uxsync.MDNSAdvertiseInfo, int) (*uxsync.MDNSAdvertisement, error) {
		calls++
		return nil, nil
	})
	return &addrs, &calls
}

// With UXM_LAN_LOOPBACK_ONLY=1 the LAN listener asks for 127.0.0.1 only and no mDNS advertisement is made.
func TestLoopbackOnlyBindsLoopbackAndAdvertisesNothing(t *testing.T) {
	t.Setenv("UXM_NETWORK_ISOLATED", "")
	t.Setenv("UXM_LAN_LOOPBACK_ONLY", "1")
	port := freeLoopbackPort(t)
	bindAddrs, advertiseCalls := recordingLANSeams(t, port)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	lan := StartLANServer(ctx, lanTestApp(t))
	defer lan.server.Close()

	if len(*bindAddrs) != 1 || (*bindAddrs)[0] != "127.0.0.1:0" {
		t.Fatalf("loopback-only bind requests = %v, want [127.0.0.1:0]", *bindAddrs)
	}
	status := GetLANServerStatus()
	if !status.Listening || status.Port != lan.port || status.Port == port {
		t.Fatalf("loopback-only server status %#v does not report its own listener port %d", status, lan.port)
	}
	if *advertiseCalls != 0 {
		t.Fatalf("mDNS advertise called %d times under UXM_LAN_LOOPBACK_ONLY=1, want 0", *advertiseCalls)
	}
	if lan.syncMDNS != nil {
		t.Fatal("loopback-only server kept an mDNS advertisement")
	}
}

// Without the switch the default is unchanged: all interfaces, and one mDNS advertisement.
func TestLoopbackOnlyOffKeepsAllInterfacesAndAdvertises(t *testing.T) {
	t.Setenv("UXM_NETWORK_ISOLATED", "")
	t.Setenv("UXM_LAN_LOOPBACK_ONLY", "")
	port := freeLoopbackPort(t)
	bindAddrs, advertiseCalls := recordingLANSeams(t, port)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	lan := StartLANServer(ctx, lanTestApp(t))
	defer lan.server.Close()

	want := net.JoinHostPort("0.0.0.0", strconv.Itoa(port))
	if len(*bindAddrs) != 1 || (*bindAddrs)[0] != want {
		t.Fatalf("default bind requests = %v, want [%s]", *bindAddrs, want)
	}
	if *advertiseCalls != 1 {
		t.Fatalf("default mDNS advertise calls = %d, want 1", *advertiseCalls)
	}
}

// With UXM_LAN_LOOPBACK_ONLY=1 the LAN listener never requests the 8765-8774 production range. It
// binds 127.0.0.1:0, and the logged and reported port are the port the listener really got.
func TestLoopbackOnlyUsesEphemeralPortOutsideProductionRange(t *testing.T) {
	t.Setenv("UXM_NETWORK_ISOLATED", "")
	t.Setenv("UXM_LAN_LOOPBACK_ONLY", "1")
	var requested []string
	withLANServerTestSeams(t, lanServerCandidatePorts(), func(network, address string) (net.Listener, error) {
		requested = append(requested, address)
		_, p, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		n, _ := strconv.Atoi(p)
		if n >= lanServerPreferredPort && n < lanServerPreferredPort+lanServerPortRange {
			// Refuse without binding: the production range must never be touched by a test.
			return nil, fmt.Errorf("production port %d requested", n)
		}
		return net.Listen(network, net.JoinHostPort("127.0.0.1", p))
	}, noOpAdvertiseMDNS)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe stdout: %v", err)
	}
	oldStdout := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = oldStdout }()
	lan := StartLANServer(ctx, lanTestApp(t))
	os.Stdout = oldStdout
	_ = w.Close()
	logged, _ := io.ReadAll(r)
	defer lan.server.Close()

	if len(requested) != 1 || requested[0] != "127.0.0.1:0" {
		t.Fatalf("loopback-only bind requests = %v, want [127.0.0.1:0]", requested)
	}
	if lan.listener == nil {
		t.Fatalf("loopback-only server has no listener: status=%#v", GetLANServerStatus())
	}
	real := lan.listener.Addr().(*net.TCPAddr).Port
	if real >= lanServerPreferredPort && real < lanServerPreferredPort+lanServerPortRange {
		t.Fatalf("loopback-only listener took production port %d", real)
	}
	status := GetLANServerStatus()
	if !status.Listening || status.Port != real || lan.port != real {
		t.Fatalf("reported port mismatch: listener=%d status=%#v lan.port=%d", real, status, lan.port)
	}
	wantLog := fmt.Sprintf("[LAN] HTTPS server listening on :%d\n", real)
	if !strings.Contains(string(logged), wantLog) {
		t.Fatalf("log output %q does not contain %q", logged, wantLog)
	}
}

// With UXM_LAN_LOOPBACK_ONLY=1 every advertised address is loopback: getNetworkStatus reports
// 127.0.0.1 and the real bound port, the QR pairing URI names 127.0.0.1, and the legacy LAN status
// reports 127.0.0.1:<port>, not hopped and without a port-moved message.
func TestLoopbackOnlyAdvertisesOnlyLoopback(t *testing.T) {
	t.Setenv("UXM_NETWORK_ISOLATED", "")
	t.Setenv("UXM_LAN_LOOPBACK_ONLY", "1")
	port := freeLoopbackPort(t)
	recordingLANSeams(t, port)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	lan := StartLANServer(ctx, lanTestApp(t))
	defer lan.server.Close()
	if lan.listener == nil {
		t.Fatalf("loopback-only server has no listener: status=%#v", GetLANServerStatus())
	}
	real := lan.listener.Addr().(*net.TCPAddr).Port

	ns, err := lanNetworkProbe{}.Status(ctx)
	if err != nil {
		t.Fatalf("network status: %v", err)
	}
	if strings.Join(ns.Addresses, ",") != "127.0.0.1" {
		t.Fatalf("loopback-only network status addresses = %v, want [127.0.0.1]", ns.Addresses)
	}
	if ns.Port != real {
		t.Fatalf("loopback-only network status port = %d, want real port %d", ns.Port, real)
	}
	if ns.PortMoveReason != nil {
		t.Fatalf("loopback-only network status reports a port move: %q", *ns.PortMoveReason)
	}

	legacy := GetLANServerStatus()
	if legacy.Hopped {
		t.Fatalf("loopback-only legacy status is hopped: %#v", legacy)
	}
	if legacy.Error != "" {
		t.Fatalf("loopback-only legacy status has error %q", legacy.Error)
	}
	wantAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(real))
	if legacy.Address != wantAddr {
		t.Fatalf("loopback-only legacy address = %q, want %q", legacy.Address, wantAddr)
	}

	pairing, err := url.Parse(BuildPairingURL())
	if err != nil {
		t.Fatalf("parse pairing URL: %v", err)
	}
	q := pairing.Query()
	if q.Get("hosts") != "127.0.0.1" || q.Get("host") != "127.0.0.1" {
		t.Fatalf("loopback-only pairing hosts=%q host=%q, want 127.0.0.1", q.Get("hosts"), q.Get("host"))
	}
	if q.Get("port") != strconv.Itoa(real) {
		t.Fatalf("loopback-only pairing port = %q, want %d", q.Get("port"), real)
	}
}
