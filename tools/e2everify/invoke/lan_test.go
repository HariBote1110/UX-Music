package invoke

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// selfSignedTLS returns a TLS server config with a fresh self-signed ECDSA P-256 certificate.
func selfSignedTLS(t *testing.T) (*tls.Certificate, *x509.Certificate) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "uxm-test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  nil,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}, leaf
}

// tlsServer starts an httptest TLS server with a fresh certificate and returns its
// host:port, the expected SPKI pin, and the recorder of Authorization headers.
func tlsServer(t *testing.T, h http.HandlerFunc) (addr, pin string, auth *authRecorder) {
	t.Helper()
	cert, leaf := selfSignedTLS(t)
	srv := httptest.NewUnstartedServer(h)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{*cert}, MinVersion: tls.VersionTLS13}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	sum := sha256.Sum256(leaf.RawSubjectPublicKeyInfo)
	pin = base64.RawURLEncoding.EncodeToString(sum[:])
	auth = &authRecorder{}
	return strings.TrimPrefix(srv.URL, "https://"), pin, auth
}

type authRecorder struct {
	mu     sync.Mutex
	values []string
}

func (a *authRecorder) add(v string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.values = append(a.values, v)
}

func TestSPKIPinIsUnpaddedBase64URLOfSPKISHA256(t *testing.T) {
	_, leaf := selfSignedTLS(t)
	sum := sha256.Sum256(leaf.RawSubjectPublicKeyInfo)
	want := base64.RawURLEncoding.EncodeToString(sum[:])
	if got := SPKIPin(leaf.Raw); got != want {
		t.Fatalf("SPKIPin = %q, want %q", got, want)
	}
	if len(want) != 43 || strings.ContainsAny(want, "+/=") {
		t.Fatalf("pin %q must be 43 unpadded base64url characters", want)
	}
}

func TestLANCorrectPinCompletesHandshake(t *testing.T) {
	addr, pin, _ := tlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	inv, err := NewLAN(addr, pin)
	if err != nil {
		t.Fatalf("NewLAN: %v", err)
	}
	res := inv.Invoke(context.Background(), "getIdentity", Input{})
	if res.TransportError != "" {
		t.Fatalf("correct pin: transport error %q", res.TransportError)
	}
	if res.Status != http.StatusOK {
		t.Fatalf("correct pin: status %d, want 200", res.Status)
	}
	if res.Transport != "lan" {
		t.Fatalf("Transport = %q, want lan", res.Transport)
	}
}

func TestLANWrongPinFailsHandshake(t *testing.T) {
	addr, _, _ := tlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("request reached the server despite a wrong pin")
	})
	wrong := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	inv, err := NewLAN(addr, wrong)
	if err != nil {
		t.Fatalf("NewLAN: %v", err)
	}
	res := inv.Invoke(context.Background(), "getIdentity", Input{})
	if res.TransportError == "" {
		t.Fatal("wrong pin: want a transport error, got none")
	}
	if res.Outcome != OutcomeFail {
		t.Fatalf("wrong pin: outcome %q, want fail", res.Outcome)
	}
	if !strings.Contains(res.TransportError, "pin") {
		t.Fatalf("wrong pin: error %q does not name the pin", res.TransportError)
	}
}

func TestLANBearerTokenIsSent(t *testing.T) {
	var got []string
	var mu sync.Mutex
	addr, pin, _ := tlsServer(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.Header.Get("Authorization"))
		mu.Unlock()
		w.WriteHeader(http.StatusUnauthorized)
	})
	base, err := NewLAN(addr, pin)
	if err != nil {
		t.Fatalf("NewLAN: %v", err)
	}
	withToken := base.WithBearer("tok-123")
	withToken.Invoke(context.Background(), "getIdentity", Input{})
	base.Invoke(context.Background(), "getIdentity", Input{})
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 {
		t.Fatalf("server saw %d requests, want 2", len(got))
	}
	if got[0] != "Bearer tok-123" {
		t.Fatalf("Authorization with token = %q, want %q", got[0], "Bearer tok-123")
	}
	if got[1] != "" {
		t.Fatalf("Authorization without token = %q, want none (WithBearer must not mutate the base)", got[1])
	}
}

func TestServedPinMatchesCertificate(t *testing.T) {
	addr, pin, _ := tlsServer(t, func(w http.ResponseWriter, r *http.Request) {})
	served, err := ServedPin(addr)
	if err != nil {
		t.Fatalf("ServedPin: %v", err)
	}
	if served != pin {
		t.Fatalf("ServedPin = %q, want %q", served, pin)
	}
}
