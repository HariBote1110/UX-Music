package apihttp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/events"
)

func TestCanonicalMapping(t *testing.T) {
	d := dispatcher(t)
	var got *apicore.Request
	for _, id := range []string{"listTracks", "getTrack", "readEventBatch", "readMedia"} {
		d.Register(id, func(_ context.Context, r *apicore.Request) (apicore.Result, error) {
			copy := *r
			got = &copy
			return apicore.Result{Status: 202, Body: map[string]bool{"ok": true}}, nil
		})
	}
	h := router(t, RouterOptions{Dispatcher: d, Verifier: verifierFunc(device), Bytes: bytesSource{}})
	cases := []struct {
		method, path string
		headers      map[string]string
		want         string
	}{{"GET", "/v1/tracks?limit=23&snapshotRevision=9007199254740993&unknown=x", nil, `{"query":{"limit":23,"snapshotRevision":"9007199254740993"}}`}, {"GET", "/v1/tracks/track%20one", nil, `{"path":{"id":"track one"}}`}, {"GET", "/v1/event-batches?topics=library&topics=playback&limit=2", nil, `{"query":{"topics":["library","playback"],"limit":2}}`}, {"GET", "/v1/assets/a/renditions/r", map[string]string{"Range": "bytes=1-2", "If-Range": "etag", "X-Unlisted": "secret"}, `{"path":{"id":"a","renditionId":"r"},"headers":{"Range":"bytes=1-2","If-Range":"etag"}}`}}
	for _, tt := range cases {
		r := httptest.NewRequest(tt.method, tt.path, nil)
		r.Header.Set("Authorization", "Bearer token")
		r.Header.Set("X-Request-Id", "from-client")
		for k, v := range tt.headers {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if got == nil {
			t.Fatal(w.Code, w.Body.String())
		}
		var actual, want any
		json.Unmarshal(got.Input, &actual)
		json.Unmarshal([]byte(tt.want), &want)
		if !reflect.DeepEqual(actual, want) {
			t.Fatalf("got %s want %s", got.Input, tt.want)
		}
		if got.RequestID != "from-client" {
			t.Fatal(got.RequestID)
		}
	}
}
func TestInspectHeadersWithoutByteSource(t *testing.T) {
	d := dispatcher(t)
	d.Register("inspectMedia", func(context.Context, *apicore.Request) (apicore.Result, error) {
		return apicore.Result{Status: 200, Body: apitypes.MediaHeaders{Etag: `"header"`, ContentLength: "10", AcceptRanges: "bytes", ContentType: "audio/aac"}}, nil
	})
	h := router(t, RouterOptions{Dispatcher: d, Verifier: verifierFunc(device)})
	w := request(h, "HEAD", "/v1/assets/a/renditions/r", "", "valid")
	if w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("ETag") != `"header"` || w.Header().Get("Content-Length") != "10" {
		t.Fatal(w.Code, w.Header(), w.Body.String())
	}
}
func TestCredentialAuthentication(t *testing.T) {
	d := dispatcher(t)
	d.Register("getTrack", func(context.Context, *apicore.Request) (apicore.Result, error) {
		return apicore.Result{Status: 200, Body: map[string]bool{"ok": true}}, nil
	})
	v := verifierFunc(func(_ context.Context, token string) (apicore.Principal, error) {
		switch token {
		case "expired":
			return apicore.Principal{}, apicore.CredentialExpired()
		case "local":
			return apicore.LocalPrincipal(), nil
		default:
			return apicore.Principal{}, errors.New("invalid")
		}
	})
	h := router(t, RouterOptions{Dispatcher: d, Verifier: v})
	for _, token := range []string{"expired", "local", "invalid", ""} {
		w := request(h, "GET", "/v1/tracks/a?token=valid", "", token)
		if w.Code != 401 {
			t.Fatal(token, w.Code)
		}
		if token == "expired" && !strings.Contains(w.Body.String(), "credential_expired") {
			t.Fatal(w.Body.String())
		}
	}
}

type leaseFunc func(context.Context, string, *apicore.Request) (LeaseGrant, error)

func (f leaseFunc) VerifyLease(c context.Context, s string, r *apicore.Request) (LeaseGrant, error) {
	return f(c, s, r)
}
func TestLeaseAuthentication(t *testing.T) {
	d := dispatcher(t)
	d.Register("readMedia", func(context.Context, *apicore.Request) (apicore.Result, error) {
		return apicore.Result{Status: 200}, nil
	})
	var checked bool
	now := time.Now()
	h := router(t, RouterOptions{Dispatcher: d, Bytes: bytesSource{}, Clock: func() time.Time { return now }, Leases: leaseFunc(func(_ context.Context, token string, r *apicore.Request) (LeaseGrant, error) {
		if r.OperationID != "readMedia" || !strings.Contains(string(r.Input), `"renditionId":"r"`) {
			t.Fatal("missing resource binding")
		}
		checked = true
		p, _ := device(context.Background(), "")
		if token == "expired" {
			return LeaseGrant{Principal: p, ExpiresAt: now.Add(-time.Second)}, nil
		}
		return LeaseGrant{Principal: p, ExpiresAt: now.Add(time.Minute)}, nil
	})})
	w := request(h, "GET", "/v1/assets/a/renditions/r?lease=short", "", "")
	if w.Code != 200 || !checked {
		t.Fatal(w.Code, w.Body.String())
	}
	w = request(h, "GET", "/v1/assets/a/renditions/r?lease=expired", "", "")
	if w.Code != 401 || !strings.Contains(w.Body.String(), "credential_expired") {
		t.Fatal(w.Code, w.Body.String())
	}
	w = request(h, "GET", "/v1/assets/a/renditions/r?token=long-lived", "", "")
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
}

type uploadFunc func(context.Context, *apicore.Request, io.Reader) (apicore.Result, error)

func (f uploadFunc) Write(c context.Context, r *apicore.Request, b io.Reader) (apicore.Result, error) {
	return f(c, r, b)
}
func TestUploadOffset(t *testing.T) {
	d, err := apicore.NewDispatcher(apicore.Options{Envelope: envelopeSource{}, ValidateResponses: true})
	if err != nil {
		t.Fatal(err)
	}
	authorised := false
	d.Register("writeUpload", func(_ context.Context, r *apicore.Request) (apicore.Result, error) {
		authorised = true
		return apicore.Result{Status: 200}, nil
	})
	h := router(t, RouterOptions{Dispatcher: d, Verifier: verifierFunc(device), Uploads: uploadFunc(func(_ context.Context, r *apicore.Request, b io.Reader) (apicore.Result, error) {
		if !authorised {
			t.Fatal("sink before dispatcher")
		}
		var v map[string]any
		json.Unmarshal(r.Input, &v)
		if !reflect.DeepEqual(v["transfer"], map[string]any{"offset": "9007199254740993", "byteSize": "3"}) {
			t.Fatal(string(r.Input))
		}
		raw, _ := io.ReadAll(b)
		if string(raw) != "abc" {
			t.Fatal(string(raw))
		}
		return apicore.Result{Status: 200, Body: map[string]string{"offset": "9007199254740996"}}, nil
	})})
	r := httptest.NewRequest("PUT", "/v1/uploads/u/content", strings.NewReader("abc"))
	r.Header.Set("Authorization", "Bearer valid")
	r.Header.Set("Upload-Offset", "9007199254740993")
	r.Header.Set("X-Request-Id", "upload-id")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var envelope struct {
		Result         map[string]string `json:"result"`
		EventWatermark string            `json:"eventWatermark"`
		RequestID      string            `json:"requestId"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Result["offset"] != "9007199254740996" || envelope.EventWatermark != "3" || envelope.RequestID != "upload-id" {
		t.Fatal(w.Body.String())
	}
}
func TestBrokerAdapter(t *testing.T) {
	b, e := events.NewBroker(events.Options{})
	if e != nil {
		t.Fatal(e)
	}
	defer b.Close()
	p, _ := device(context.Background(), "")
	s, e := (BrokerSource{Broker: b}).Subscribe(context.Background(), events.SubscribeRequest{Principal: p, Topics: []string{"library"}, Lanes: []events.Lane{events.Invalidation}})
	if e != nil {
		t.Fatal(e)
	}
	s.Close()
	select {
	case <-s.Done():
	case <-time.After(time.Second):
		t.Fatal("broker subscription leaked")
	}
}
func TestRetryAfter(t *testing.T) {
	d := dispatcher(t)
	d.Register("getTrack", func(context.Context, *apicore.Request) (apicore.Result, error) {
		e := apicore.RateLimited()
		e.RetryAfter = 1500 * time.Millisecond
		return apicore.Result{}, e
	})
	h := router(t, RouterOptions{Dispatcher: d, Verifier: verifierFunc(device)})
	w := request(h, "GET", "/v1/tracks/a", "", "valid")
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "2" {
		t.Fatal(w.Code, w.Header())
	}
}

type relaySource struct{ reader *relayReader }

func (s relaySource) OpenRelay(context.Context, *apicore.Request) (FrameReader, error) {
	return s.reader, nil
}

type relayReader struct {
	first  bool
	closed chan struct{}
}

func (r *relayReader) Next(ctx context.Context) ([]byte, error) {
	if !r.first {
		r.first = true
		return []byte{0xff, 0xf1, 0x50, 0x80, 0x01, 0x3f, 0xfc, 0x00, 0x00}, nil
	}
	<-ctx.Done()
	return nil, ctx.Err()
}
func (r *relayReader) Close() error { close(r.closed); return nil }
func TestRelayAndLeaseCancellation(t *testing.T) {
	for _, revoke := range []bool{false, true} {
		t.Run(map[bool]string{false: "disconnect", true: "lease revoked"}[revoke], func(t *testing.T) {
			d := dispatcher(t)
			d.Register("readRelay", func(context.Context, *apicore.Request) (apicore.Result, error) {
				return apicore.Result{Status: 200}, nil
			})
			reader := &relayReader{closed: make(chan struct{})}
			revoked := make(chan struct{})
			p, _ := device(context.Background(), "")
			h := router(t, RouterOptions{Dispatcher: d, Relay: relaySource{reader}, Leases: leaseFunc(func(context.Context, string, *apicore.Request) (LeaseGrant, error) {
				return LeaseGrant{Principal: p, Done: revoked, ExpiresAt: time.Now().Add(time.Minute)}, nil
			})})
			rangeReq := httptest.NewRequest("GET", "/v1/relays/r/stream?lease=short", nil)
			rangeReq.Header.Set("Range", "bytes=0-")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, rangeReq)
			if w.Code != 400 || !strings.Contains(w.Body.String(), "range_not_supported") {
				t.Fatal(w.Code, w.Body.String())
			}
			finished := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { defer close(finished); h.ServeHTTP(w, r) }))
			defer server.Close()
			client := server.Client()
			client.Timeout = time.Second * 3
			resp, e := client.Get(server.URL + "/v1/relays/r/stream?lease=short")
			if e != nil {
				t.Fatal(e)
			}
			defer resp.Body.Close()
			if resp.StatusCode != 200 || resp.Header.Get("Accept-Ranges") != "none" || resp.Header.Get("Content-Type") != "audio/aac" {
				t.Fatal(resp.StatusCode, resp.Header)
			}
			frame := make([]byte, 9)
			if _, e := io.ReadFull(resp.Body, frame); e != nil {
				t.Fatal(e)
			}
			if revoke {
				close(revoked)
			} else {
				resp.Body.Close()
			}
			select {
			case <-reader.closed:
			case <-time.After(time.Second):
				t.Fatal("relay reader leaked")
			}
			select {
			case <-finished:
			case <-time.After(time.Second):
				t.Fatal("relay handler leaked")
			}
		})
	}
}

func TestLocalMediaLeaseUsesRestrictedDevicePrincipal(t *testing.T) {
	d := dispatcher(t)
	d.Register("readMedia", func(_ context.Context, r *apicore.Request) (apicore.Result, error) {
		if r.Principal.Kind != apicore.Device || !r.Principal.Scopes.Has("media.read") || r.Principal.Scopes.Has("local") {
			t.Error("lease elevated local access")
		}
		return apicore.Result{Status: 200}, nil
	})
	h := router(t, RouterOptions{Dispatcher: d, Leases: leaseFunc(func(context.Context, string, *apicore.Request) (LeaseGrant, error) {
		p := apicore.LocalPrincipal()
		p.DeviceID = "dev_host"
		return LeaseGrant{Principal: p}, nil
	})})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/v1/assets/asset/renditions/original?lease=opaque", nil))
	if w.Code == 401 {
		t.Fatal("local lease rejected")
	}
}
