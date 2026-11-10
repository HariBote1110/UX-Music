package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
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
	app := lanTestApp(t)
	lan := StartLANServer(ctx, app)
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
	status := invokeRuntime(t, app.apiRuntime, "getNetworkStatus", "lan-pairing-status", map[string]any{})
	statusBody := status.Body.(apicore.ResponseEnvelope).Result.(api.NetworkStatus)
	if statusBody.SpkiFingerprint == nil || *statusBody.SpkiFingerprint == "" {
		t.Fatal("getNetworkStatus returned no SPKI pin")
	}
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{TLSClientConfig: pinnedTLSConfig(string(*statusBody.SpkiFingerprint))}}
	base := "https://127.0.0.1:" + strconv.Itoa(port)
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
	// The LAN /v1/pairing/redeem route is served by the contract (PairingRedeem),
	// so redeem a real invitation with the contract body over the pinned TLS client.
	invitation := invokeRuntime(t, app.apiRuntime, "createPairingInvitation", "lan-pairing-invite", api.CreatePairingInvitationRequest{Body: api.PairingInvitationCreate{Mode: "qr"}})
	invite := invitation.Body.(apicore.ResponseEnvelope).Result.(api.PairingInvitation)
	if invite.Secret == nil || *invite.Secret == "" {
		t.Fatal("invitation has no secret to redeem")
	}
	replacement := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
	body, _ := json.Marshal(api.PairingRedeem{
		InvitationId:     invite.InvitationId,
		Candidate:        api.DeviceCandidate{DeviceId: "dev_native_pairing", DisplayName: "Native pairing test", Roles: []api.DeviceCandidateRoles{"receiver", "syncPeer"}},
		Nonce:            "nonce",
		Secret:           *invite.Secret,
		ReplacementToken: replacement,
	})
	response, err = client.Post(base+"/v1/pairing/redeem", "application/json", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(response.Body)
	var envelopeBody struct {
		Result api.DeviceCredential `json:"result"`
	}
	if err := json.Unmarshal(raw, &envelopeBody); err != nil {
		t.Fatalf("redeem body is not a response envelope: status=%d body=%q err=%v", response.StatusCode, raw, err)
	}
	if response.StatusCode != http.StatusOK || envelopeBody.Result.DeviceId != "dev_native_pairing" {
		t.Fatalf("redeem status = %d, deviceId = %q, body=%q", response.StatusCode, envelopeBody.Result.DeviceId, raw)
	}
}
