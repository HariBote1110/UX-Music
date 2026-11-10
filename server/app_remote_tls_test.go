package server

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"net/http"
	"strconv"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/uxsync"
)

// lanTestApp returns an App with a running API runtime. The LAN listener needs
// the runtime for its TLS identity, so LAN tests must not use a bare App.
func lanTestApp(t *testing.T) *App {
	t.Helper()
	runtimeData(t)
	a := &App{ctx: context.Background()}
	a.startAPIRuntime(a.ctx)
	if a.apiRuntime == nil {
		t.Fatal("runtime was not constructed")
	}
	t.Cleanup(a.apiRuntime.Close)
	return a
}

// startTLSLANRuntime starts the API runtime and the LAN listener on a free test
// port. It never touches the fixed production port 8765.
func startTLSLANRuntime(t *testing.T) (*App, int) {
	t.Helper()
	t.Setenv("UXM_NETWORK_ISOLATED", "")
	port := freeLANTestPort(t)
	withLANServerTestSeams(t, []int{port}, nil, func(uxsync.MDNSAdvertiseInfo, int) (*uxsync.MDNSAdvertisement, error) {
		return nil, nil
	})
	a := lanTestApp(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	lan := StartLANServer(ctx, a)
	t.Cleanup(func() {
		if lan.server != nil {
			lan.server.Close()
		}
	})
	status := GetLANServerStatus()
	if !status.Listening || status.Port != port {
		t.Fatalf("LAN server not listening on test port %d: %#v", port, status)
	}
	return a, port
}

// pinnedTLSConfig accepts any chain only to read the leaf, then requires the
// leaf SPKI SHA-256 to equal the expected pin. Test-only; product code never
// skips verification.
func pinnedTLSConfig(pin string) *tls.Config {
	return &tls.Config{
		MinVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true,
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 {
				return errNoPeerCertificate
			}
			leaf, err := x509.ParseCertificate(raw[0])
			if err != nil {
				return err
			}
			sum := sha256.Sum256(leaf.RawSubjectPublicKeyInfo)
			if got := base64.RawURLEncoding.EncodeToString(sum[:]); got != pin {
				return errPinMismatch
			}
			return nil
		},
	}
}

type tlsTestError string

func (e tlsTestError) Error() string { return string(e) }

const (
	errNoPeerCertificate = tlsTestError("no peer certificate")
	errPinMismatch       = tlsTestError("served SPKI pin differs from the advertised pin")
)

func TestLANListenerServesPinnedTLSOnly(t *testing.T) {
	a, port := startTLSLANRuntime(t)
	status := invokeRuntime(t, a.apiRuntime, "getNetworkStatus", "lan-tls-status", map[string]any{})
	body := status.Body.(apicore.ResponseEnvelope).Result.(api.NetworkStatus)
	if body.SpkiFingerprint == nil || *body.SpkiFingerprint == "" {
		t.Fatal("getNetworkStatus returned no SPKI pin")
	}
	pin := string(*body.SpkiFingerprint)

	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: pinnedTLSConfig(pin)}}
	resp, err := client.Get("https://127.0.0.1:" + strconv.Itoa(port) + "/v1/identity")
	if err != nil {
		t.Fatalf("pinned TLS 1.3 GET /v1/identity failed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pinned TLS GET /v1/identity status=%d, want 200", resp.StatusCode)
	}

	plain := &http.Client{Timeout: 5 * time.Second}
	if resp, err := plain.Get("http://127.0.0.1:" + strconv.Itoa(port) + "/v1/identity"); err == nil {
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Fatal("plain HTTP request to the LAN listener succeeded; want TLS only")
		}
	}
}

func TestLANServedPinEqualsInvitationPin(t *testing.T) {
	a, port := startTLSLANRuntime(t)
	inv := invokeRuntime(t, a.apiRuntime, "createPairingInvitation", "lan-tls-invite", api.CreatePairingInvitationRequest{Body: api.PairingInvitationCreate{Mode: "qr"}})
	invitation := inv.Body.(apicore.ResponseEnvelope).Result.(api.PairingInvitation)
	pin := string(invitation.SpkiFingerprint)
	if pin == "" {
		t.Fatal("invitation has no spkiFingerprint")
	}

	var served string
	conf := pinnedTLSConfig("")
	conf.VerifyPeerCertificate = func(raw [][]byte, _ [][]*x509.Certificate) error {
		leaf, err := x509.ParseCertificate(raw[0])
		if err != nil {
			return err
		}
		sum := sha256.Sum256(leaf.RawSubjectPublicKeyInfo)
		served = base64.RawURLEncoding.EncodeToString(sum[:])
		return nil
	}
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: conf}}
	resp, err := client.Get("https://127.0.0.1:" + strconv.Itoa(port) + "/v1/identity")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if served != pin {
		t.Fatalf("served pin=%q, invitation spkiFingerprint=%q", served, pin)
	}
}
