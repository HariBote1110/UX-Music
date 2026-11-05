package deviceservice

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
)

func TestP4K2PairingWaits(t *testing.T) {
	var confirms atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/identity":
			json.NewEncoder(w).Encode(api.GetIdentityResponse{Result: peerIdentity()})
		case r.URL.Path == "/v1/pairing/sessions":
			json.NewEncoder(w).Encode(api.StartPairingSessionResponse{Result: api.PairingSession{SessionId: "pending", ExpiresAt: time.Now().Add(time.Second)}})
		default:
			if confirms.Add(1) < 3 {
				w.WriteHeader(http.StatusConflict)
				json.NewEncoder(w).Encode(apicore.ResourceBusy().ToDTO("confirm"))
				return
			}
			json.NewEncoder(w).Encode(api.ConfirmPairingSessionResponse{Result: api.DeviceCredential{DeviceId: "candidate"}})
		}
	}))
	defer server.Close()
	p := NewPinningClient()
	peer, e := p.Redeem(context.Background(), strings.TrimPrefix(server.URL, "https://"), fingerprint(server.Certificate()), api.PairingRedeem{Secret: "123456"})
	if e != nil || peer.Credential.DeviceId != "candidate" || confirms.Load() < 3 {
		t.Fatalf("peer=%+v error=%v confirms=%d", peer, e, confirms.Load())
	}
}
func TestP4K2PairingErrors(t *testing.T) {
	for name, failure := range apicore.ErrorConstructors {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusConflict)
				json.NewEncoder(w).Encode(failure().ToDTO("request"))
			}))
			defer server.Close()
			_, e := NewPinningClient().Identity(context.Background(), strings.TrimPrefix(server.URL, "https://"), fingerprint(server.Certificate()))
			code(t, e, name)
			var mapped *apicore.APIError
			if !errors.As(e, &mapped) {
				t.Fatal(e)
			}
			if mapped.ErrorDTO().Details != nil {
				t.Fatal("absent error details became present")
			}
		})
	}
}

func TestP4K2PairingWaitEnds(t *testing.T) {
	for _, mode := range []string{"expiry", "cancel", "rejected", "wrongStatus"} {
		t.Run(mode, func(t *testing.T) {
			requestCtx, cancel := context.WithCancel(context.Background())
			defer cancel()
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/identity":
					json.NewEncoder(w).Encode(api.GetIdentityResponse{Result: peerIdentity()})
				case "/v1/pairing/sessions":
					json.NewEncoder(w).Encode(api.StartPairingSessionResponse{Result: api.PairingSession{SessionId: "pending", ExpiresAt: time.Now().Add(150 * time.Millisecond)}})
				default:
					if mode == "cancel" {
						cancel()
					}
					status := http.StatusConflict
					if mode == "wrongStatus" {
						status = http.StatusBadRequest
					}
					w.WriteHeader(status)
					failure := apicore.ResourceBusy()
					if mode == "rejected" {
						failure = apicore.PreconditionFailed()
					}
					json.NewEncoder(w).Encode(failure.ToDTO("confirm"))
				}
			}))
			defer server.Close()
			_, err := NewPinningClient().Redeem(requestCtx, strings.TrimPrefix(server.URL, "https://"), fingerprint(server.Certificate()), api.PairingRedeem{Secret: "123456"})
			want := map[string]string{"expiry": "deadline_exceeded", "cancel": "cancelled", "rejected": "precondition_failed", "wrongStatus": "resource_busy"}[mode]
			code(t, err, want)
		})
	}
}
