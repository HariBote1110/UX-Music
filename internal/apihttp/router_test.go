package apihttp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
)

type verifierFunc func(context.Context, string) (apicore.Principal, error)

func (f verifierFunc) Verify(c context.Context, s string) (apicore.Principal, error) { return f(c, s) }
func dispatcher(t *testing.T) *apicore.Dispatcher {
	t.Helper()
	d, e := apicore.NewDispatcher(apicore.Options{})
	if e != nil {
		t.Fatal(e)
	}
	return d
}
func router(t *testing.T, o RouterOptions) http.Handler {
	t.Helper()
	if o.Dispatcher == nil {
		o.Dispatcher = dispatcher(t)
	}
	h, e := NewRouter(o)
	if e != nil {
		t.Fatal(e)
	}
	return h
}
func request(h http.Handler, method, path, body, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func device(context.Context, string) (apicore.Principal, error) {
	return apicore.DevicePrincipal("device", apicore.DefaultDeviceGrant()), nil
}
func TestHTTPExposure(t *testing.T) {
	h := router(t, RouterOptions{}).(*Router)
	var want []string
	for _, o := range registry.Operations {
		if slices.Contains(o.Transports, registry.LAN) {
			if slices.Contains(o.Scopes, "local") || slices.Contains(o.Scopes, "devices.manage") {
				t.Fatalf("local scope exposed: %s", o.ID)
			}
			want = append(want, o.Method+" "+o.Path)
		}
	}
	got := h.Routes()
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("routes differ: %v", got)
	}
	for _, p := range got {
		if strings.Contains(p, "/v1/local") {
			t.Fatal(p)
		}
	}
	for _, o := range registry.Operations {
		if !slices.Contains(o.Transports, registry.LAN) {
			continue
		}
		p := strings.ReplaceAll(strings.ReplaceAll(o.Path, "{id}", "x"), "{renditionId}", "r")
		w := request(h, o.Method, p, "", " ")
		if w.Code == 404 {
			t.Fatalf("missing route %s", o.ID)
		}
	}
}
func TestLocalIsolation(t *testing.T) {
	d := dispatcher(t)
	d.Register("getSettings", func(_ context.Context, r *apicore.Request) (apicore.Result, error) {
		if r.Transport != registry.Bridge || r.Principal.Kind != apicore.Local {
			t.Error("incorrect local identity")
		}
		return apicore.Result{Status: 200, Body: map[string]any{"ok": true}}, nil
	})
	o := RouterOptions{Dispatcher: d, Verifier: verifierFunc(device)}
	if w := request(router(t, o), "GET", "/v1/local/settings", "", "valid"); w.Code != 404 {
		t.Fatal(w.Code)
	}
	h, e := NewBridgeRouter(o)
	if e != nil {
		t.Fatal(e)
	}
	if w := request(h, "GET", "/v1/local/settings", "", ""); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
}
func TestFailureEnvelope(t *testing.T) {
	doc, e := openapi3.NewLoader().LoadFromData(registry.Spec)
	if e != nil {
		t.Fatal(e)
	}
	d := dispatcher(t)
	d.Register("getTrack", func(_ context.Context, r *apicore.Request) (apicore.Result, error) {
		return apicore.Result{}, apicore.PermissionDenied()
	})
	h := router(t, RouterOptions{Dispatcher: d, Verifier: verifierFunc(device)})
	tests := []struct {
		method, path, body, token string
		status                    int
	}{{"GET", "/missing", "", "", 404}, {"PUT", "/v1/tracks/a", "", "", 405}, {"GET", "/v1/tracks/a", "", "", 401}, {"GET", "/v1/tracks/a", "", "yes", 403}, {"GET", "/v1/albums?limit=bad", "", "yes", 400}, {"GET", "/v1/artists", "", "yes", 409}, {"POST", "/v1/track-metadata/query", strings.Repeat("x", 1048577), "yes", 413}}
	for _, tt := range tests {
		w := request(h, tt.method, tt.path, tt.body, tt.token)
		if w.Code != tt.status {
			t.Fatalf("%s: %d %s", tt.path, w.Code, w.Body.String())
		}
		var v any
		if e := json.Unmarshal(w.Body.Bytes(), &v); e != nil {
			t.Fatal(e)
		}
		if e := doc.Components.Schemas["FailureResponse"].Value.VisitJSON(v); e != nil {
			t.Fatal(e, w.Body.String())
		}
		if tt.status == 405 && w.Header().Get("Allow") == "" {
			t.Fatal("missing Allow")
		}
		if tt.status == 400 && v.(map[string]any)["error"].(map[string]any)["details"] == nil {
			t.Fatal("missing details")
		}
	}
}

type envelopeSource struct{}

func (envelopeSource) Watermark(context.Context) (string, error)      { return "3", nil }
func (envelopeSource) SnapshotCursor(context.Context) (string, error) { return "snapshot", nil }

func TestSuccessEnvelopeRouting(t *testing.T) {
	d, err := apicore.NewDispatcher(apicore.Options{Envelope: envelopeSource{}})
	if err != nil {
		t.Fatal(err)
	}
	if err = d.Register("getIdentity", func(context.Context, *apicore.Request) (apicore.Result, error) {
		return apicore.Result{Status: 200, Body: map[string]any{"value": "identity"}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, local := range []bool{false, true} {
		var h http.Handler
		if local {
			h, err = NewBridgeRouter(RouterOptions{Dispatcher: d})
		} else {
			h = router(t, RouterOptions{Dispatcher: d})
		}
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("GET", "/v1/identity", nil)
		req.Header.Set("X-Request-Id", "http-id")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		want := `{"apiMajor":1,"requestId":"http-id","operation":"getIdentity","result":{"value":"identity"},"snapshotCursor":"snapshot","eventWatermark":"3"}`
		var gotValue, wantValue any
		if err = json.Unmarshal(w.Body.Bytes(), &gotValue); err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal([]byte(want), &wantValue); err != nil {
			t.Fatal(err)
		}
		got, _ := json.Marshal(gotValue)
		expected, _ := json.Marshal(wantValue)
		if string(got) != string(expected) {
			t.Fatalf("got %s want %s", got, expected)
		}
	}
}
