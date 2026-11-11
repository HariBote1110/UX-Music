package server

import (
	"context"
	"fmt"
	"net"
	"strconv"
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

	want := fmt.Sprintf("127.0.0.1:%d", port)
	if len(*bindAddrs) != 1 || (*bindAddrs)[0] != want {
		t.Fatalf("loopback-only bind requests = %v, want [%s]", *bindAddrs, want)
	}
	status := GetLANServerStatus()
	if !status.Listening || status.Port != port {
		t.Fatalf("loopback-only server not listening on %d: %#v", port, status)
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
