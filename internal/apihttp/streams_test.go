package apihttp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/events"
)

type bytesSource struct{}

func (bytesSource) Open(context.Context, *apicore.Request) (Rendition, error) {
	return Rendition{Content: bytes.NewReader([]byte("0123456789")), ETag: `"test"`, ContentType: "audio/aac"}, nil
}
func TestTransfer(t *testing.T) {
	d := dispatcher(t)
	for _, id := range []string{"readMedia", "inspectMedia"} {
		d.Register(id, func(context.Context, *apicore.Request) (apicore.Result, error) {
			return apicore.Result{Status: 200}, nil
		})
	}
	h := router(t, RouterOptions{Dispatcher: d, Verifier: verifierFunc(device), Bytes: bytesSource{}})
	for _, tt := range []struct {
		method, header, value string
		status                int
		body                  string
	}{{"GET", "Range", "bytes=2-4", 206, "234"}, {"GET", "If-None-Match", `"test"`, 304, ""}, {"GET", "Range", "bytes=20-", 416, ""}, {"HEAD", "", "", 200, ""}, {"GET", "Range", "bytes=0-1,4-5", 200, "0123456789"}, {"GET", "If-Range", `"wrong"`, 200, "0123456789"}} {
		r := httptest.NewRequest(tt.method, "/v1/assets/a/renditions/r", nil)
		r.Header.Set("Authorization", "Bearer valid")
		if tt.header != "" {
			r.Header.Set(tt.header, tt.value)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tt.status {
			t.Fatalf("%+v: %d %s", tt, w.Code, w.Body.String())
		}
		if tt.status != 416 && w.Body.String() != tt.body {
			t.Fatal(w.Body.String())
		}
		if w.Header().Get("ETag") != `"test"` {
			t.Fatal("missing ETag")
		}
	}
}

type testSubscription struct {
	frames chan events.Frame
	done   chan struct{}
	once   sync.Once
}

func (s *testSubscription) Next(ctx context.Context) (events.Frame, error) {
	select {
	case f := <-s.frames:
		return f, nil
	case <-ctx.Done():
		return events.Frame{}, ctx.Err()
	}
}
func (s *testSubscription) Close()                { s.once.Do(func() { close(s.done) }) }
func (s *testSubscription) Done() <-chan struct{} { return s.done }
func (s *testSubscription) Cursor() string        { return "cursor-test" }

type eventSource struct{ s *testSubscription }

func (e eventSource) Subscribe(context.Context, events.SubscribeRequest) (Subscription, error) {
	return e.s, nil
}
func TestSSEDisconnect(t *testing.T) {
	for _, terminal := range []bool{false, true} {
		t.Run(map[bool]string{false: "disconnect", true: "terminal"}[terminal], func(t *testing.T) {
			s := &testSubscription{frames: make(chan events.Frame, 1), done: make(chan struct{})}
			cursor := "cursor-test"
			s.frames <- events.Frame{Envelope: &apitypes.EventEnvelope{Cursor: &cursor, Lane: "invalidation", Kind: "library.changed"}}
			d := dispatcher(t)
			d.Register("subscribeEvents", func(context.Context, *apicore.Request) (apicore.Result, error) {
				return apicore.Result{Status: 200}, nil
			})
			h := router(t, RouterOptions{Dispatcher: d, Verifier: verifierFunc(device), Events: eventSource{s}, HeartbeatInterval: time.Millisecond * 5})
			finished := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { defer close(finished); h.ServeHTTP(w, r) }))
			defer server.Close()
			req, _ := http.NewRequest("GET", server.URL+"/v1/events?topics=library", nil)
			req.Header.Set("Authorization", "Bearer valid")
			resp, e := server.Client().Do(req)
			if e != nil {
				t.Fatal(e)
			}
			defer resp.Body.Close()
			if resp.StatusCode != 200 {
				b, _ := io.ReadAll(resp.Body)
				t.Fatal(resp.StatusCode, string(b))
			}
			rd := bufio.NewReader(resp.Body)
			var data strings.Builder
			for !strings.Contains(data.String(), ": heartbeat\n\n") {
				line, e := rd.ReadString('\n')
				if e != nil {
					t.Fatal(e)
				}
				data.WriteString(line)
			}
			if !strings.Contains(data.String(), "id: cursor-test\nevent: invalidation\ndata: ") {
				t.Fatal(data.String())
			}
			if terminal {
				s.frames <- events.Frame{Error: apicore.ResyncRequired()}
				b, e := io.ReadAll(rd)
				if e != nil || !strings.Contains(string(b), "resync_required") {
					t.Fatal(string(b), e)
				}
			} else {
				resp.Body.Close()
			}
			select {
			case <-s.done:
			case <-time.After(time.Second):
				t.Fatal("subscription leaked")
			}
			select {
			case <-finished:
			case <-time.After(time.Second):
				t.Fatal("handler leaked")
			}
		})
	}
}
func TestTLSPinning(t *testing.T) {
	dir := t.TempDir()
	id, e := LoadOrCreateIdentity(dir)
	if e != nil {
		t.Fatal(e)
	}
	if len(id.SPKIPin()) != 43 {
		t.Fatal(id.SPKIPin())
	}
	s, e := os.Stat(filepath.Join(dir, "key.pem"))
	if e != nil || s.Mode().Perm() != 0600 {
		t.Fatal(s, e)
	}
	var calls atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(204) }))
	server.TLS = TLSConfig(id)
	server.StartTLS()
	defer server.Close()
	client := func(pin string) *http.Client {
		return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true, VerifyConnection: func(c tls.ConnectionState) error {
			sum := sha256.Sum256(c.PeerCertificates[0].RawSubjectPublicKeyInfo)
			if base64.RawURLEncoding.EncodeToString(sum[:]) != pin {
				return errors.New("pin mismatch")
			}
			return nil
		}}}}
	}
	good := client(id.SPKIPin())
	defer good.CloseIdleConnections()
	r, e := good.Get(server.URL)
	if e != nil {
		t.Fatal(e)
	}
	r.Body.Close()
	bad := client("wrong")
	defer bad.CloseIdleConnections()
	if _, e := bad.Get(server.URL); e == nil {
		t.Fatal("wrong pin accepted")
	}
	if calls.Load() != 1 {
		t.Fatal("request sent before pin verification")
	}
	old := id.SPKIPin()
	if e := id.RotateCertificate(); e != nil {
		t.Fatal(e)
	}
	again, e := LoadOrCreateIdentity(dir)
	if e != nil || again.SPKIPin() != old {
		t.Fatal("pin changed", e)
	}
	cert, e := x509.ParseCertificate(again.Certificate.Certificate[0])
	if e != nil || cert.PublicKeyAlgorithm != x509.ECDSA {
		t.Fatal(e)
	}
}
