package server

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
)

// pairingInvitationWire runs createPairingInvitation (QR mode) and returns the typed result together with
// the wire JSON object, so the test checks the `pairingUri` field name a client actually receives.
func pairingInvitationWire(t *testing.T, a *App, requestID string) (api.PairingInvitation, map[string]any) {
	t.Helper()
	res := invokeRuntime(t, a.apiRuntime, "createPairingInvitation", requestID, api.CreatePairingInvitationRequest{Body: api.PairingInvitationCreate{Mode: "qr"}})
	result := res.Body.(apicore.ResponseEnvelope).Result
	typed := result.(api.PairingInvitation)
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	return typed, wire
}

func networkStatusForPairingURI(t *testing.T, a *App) api.NetworkStatus {
	t.Helper()
	res := invokeRuntime(t, a.apiRuntime, "getNetworkStatus", "pairing-uri-status", map[string]any{})
	return res.Body.(apicore.ResponseEnvelope).Result.(api.NetworkStatus)
}

// The v2 payload is generated once, in Go, from the createPairingInvitation result: its hosts, port and
// SPKI pin must agree with getNetworkStatus, and it carries no legacy host= parameter.
func TestCreatePairingInvitationCarriesV2PairingURI(t *testing.T) {
	a, port := startTLSLANRuntime(t)
	status := networkStatusForPairingURI(t, a)
	if len(status.Addresses) == 0 {
		t.Skip("this host has no LAN IPv4 address, so hosts= cannot be checked")
	}
	if status.SpkiFingerprint == nil || *status.SpkiFingerprint == "" {
		t.Fatal("getNetworkStatus returned no SPKI pin")
	}

	inv, wire := pairingInvitationWire(t, a, "pairing-uri-v2")
	uri, _ := wire["pairingUri"].(string)
	if uri == "" {
		t.Fatalf("createPairingInvitation returned no pairingUri while the LAN listens on %d: %#v", port, wire)
	}
	parsed, err := url.Parse(uri)
	if err != nil {
		t.Fatalf("pairingUri %q does not parse: %v", uri, err)
	}
	if parsed.Scheme != "uxmusic" || parsed.Host != "pair" {
		t.Fatalf("pairingUri scheme/host = %s://%s, want uxmusic://pair", parsed.Scheme, parsed.Host)
	}
	q := parsed.Query()
	if got := q.Get("v"); got != "2" {
		t.Fatalf("v=%q, want 2", got)
	}
	if _, legacy := q["host"]; legacy {
		t.Fatalf("v2 payload must not carry host=: %s", uri)
	}
	if got, want := q.Get("hosts"), strings.Join(status.Addresses, ","); got != want {
		t.Fatalf("hosts=%q, want %q", got, want)
	}
	if got, want := q.Get("port"), strconv.Itoa(status.Port); got != want || got != strconv.Itoa(port) {
		t.Fatalf("port=%q, want %q (LAN port %d)", got, want, port)
	}
	if got := q.Get("invitation"); got != string(inv.InvitationId) {
		t.Fatalf("invitation=%q, want %q", got, inv.InvitationId)
	}
	if inv.Secret == nil || q.Get("secret") != *inv.Secret {
		t.Fatalf("secret does not match the invitation secret")
	}
	if got := q.Get("spki"); got != *status.SpkiFingerprint || got != string(inv.SpkiFingerprint) {
		t.Fatalf("spki=%q, getNetworkStatus pin=%q, invitation pin=%q", got, *status.SpkiFingerprint, inv.SpkiFingerprint)
	}
}

// With the LAN listener off there is no address or port to put in the payload, so pairingUri is omitted and
// the rest of the invitation is unchanged.
func TestCreatePairingInvitationOmitsPairingURIWhenLANOff(t *testing.T) {
	t.Setenv("UXM_NETWORK_ISOLATED", "1")
	setLANServerStatus(false, 0, lanServerPreferredPort, nil)
	a := lanTestApp(t)

	inv, wire := pairingInvitationWire(t, a, "pairing-uri-off")
	if _, present := wire["pairingUri"]; present {
		t.Fatalf("pairingUri must be omitted while the LAN is off: %#v", wire["pairingUri"])
	}
	if inv.Secret == nil || inv.SpkiFingerprint == "" {
		t.Fatal("invitation lost its secret or pin while the LAN is off")
	}
}
