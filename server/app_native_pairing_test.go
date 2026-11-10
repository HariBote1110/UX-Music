package server

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"ux-music-sidecar/internal/nativebridge"
	"ux-music-sidecar/internal/uxsync"
)

// StartNative reaches this same server through App.startup; check its bind and
// HTTP routes without starting the audio player, tray or other native services.
func TestNativeLANPairingUsesAllInterfacesAndSharedRoutes(t *testing.T) {
	listeners, ports := occupyConsecutivePorts(t, 1)
	closeListeners(listeners)
	var boundAddress string
	advertisedPort := 0
	withLANServerTestSeams(t, ports, func(network, address string) (net.Listener, error) {
		boundAddress = address
		return net.Listen(network, address)
	}, func(info uxsync.MDNSAdvertiseInfo, port int) (*uxsync.MDNSAdvertisement, error) {
		advertisedPort = port
		return nil, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	lan := StartLANServer(ctx, lanTestApp(t))
	defer lan.server.Close()
	if boundAddress != net.JoinHostPort("0.0.0.0", strconv.Itoa(ports[0])) {
		t.Fatalf("LAN bind = %q; Tailscale peers require a wildcard bind", boundAddress)
	}
	if lan.listener == nil {
		t.Fatal("LAN listener was not started")
	}
	port := lan.listener.Addr().(*net.TCPAddr).Port
	if advertisedPort != port {
		t.Fatalf("mDNS port = %d, want %d", advertisedPort, port)
	}
	client := &http.Client{Timeout: 2 * time.Second}
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	response, err := client.Get(base + "/v1/identity")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("identity status = %d", response.StatusCode)
	}
	dispatcher := nativebridge.NewDispatcher(&App{}, LifecycleMethods...)
	var envelope struct {
		Result string `json:"result"`
	}
	if err := json.Unmarshal(dispatcher.Call("GetPairingURL", []byte("[]")), &envelope); err != nil || envelope.Result == "" {
		t.Fatalf("native pairing export failed: %v", err)
	}
	pairing, err := url.Parse(envelope.Result)
	if err != nil {
		t.Fatal(err)
	}
	query := pairing.Query()
	for _, host := range lanIPv4Addresses() {
		if !strings.Contains(","+query.Get("hosts")+",", ","+host+",") {
			t.Fatalf("QR omits interface address %s (including VPN/Tailscale addresses)", host)
		}
	}
	if query.Get("port") != strconv.Itoa(port) {
		t.Fatalf("QR port = %s", query.Get("port"))
	}
	body, _ := json.Marshal(map[string]string{"secret": query.Get("secret"), "deviceId": "native-pairing-test"})
	response, err = client.Post(base+"/v1/pairing/redeem", "application/json", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var redeemed pairingRedeemResponse
	if err := json.NewDecoder(response.Body).Decode(&redeemed); err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || redeemed.Token == "" {
		t.Fatalf("redeem status = %d, token missing = %v", response.StatusCode, redeemed.Token == "")
	}
}
