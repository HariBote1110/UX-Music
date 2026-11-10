package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ux-music-sidecar/internal/apicore"
)

func TestProductionLANContractAndLegacy(t *testing.T) {
	dir := runtimeData(t)
	r := runtimeFor(t, APIRuntimeOptions{DataDir: dir, Verifier: runtimeVerifier{apicore.DevicePrincipal("dev_lan", apicore.ScopeSet{"library.read": {}})}})
	app := &App{apiRuntime: r}
	legacy := NewLANHTTPHandler(&App{})
	handler := NewLANHTTPHandler(app)
	token := ensureDeviceAuthToken("dev_legacy")
	request := func(h http.Handler, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		if path == "/v1/identity" || path == "/v1/tracks" {
			// A contract credential must not pass through legacy authentication.
			req.Header.Set("Authorization", "Bearer contract-only")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	for _, path := range []string{"/v1/identity", "/v1/tracks"} {
		t.Run(path, func(t *testing.T) {
			want, got := request(r.LANHandler(), path), request(handler, path)
			var expected, actual map[string]any
			if err := json.Unmarshal(want.Body.Bytes(), &expected); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(got.Body.Bytes(), &actual); err != nil {
				t.Fatal(err)
			}
			if got.Code != want.Code || actual["apiMajor"] == nil || actual["apiMajor"] != expected["apiMajor"] || actual["operation"] != expected["operation"] {
				t.Fatalf("contract response: %d %s; direct router: %d %s", got.Code, got.Body, want.Code, want.Body)
			}
		})
	}
	for _, path := range []string{"/v1/remote/state", "/unknown"} {
		want, got := request(legacy, path), request(handler, path)
		if got.Code != want.Code || got.Body.String() != want.Body.String() {
			t.Fatalf("legacy route %s: %d %s; want %d %s", path, got.Code, got.Body, want.Code, want.Body)
		}
		if path == "/unknown" && got.Code != http.StatusNotFound {
			t.Fatal("unknown route did not return 404")
		}
	}
}

func TestProductionLANExactMethodAndPath(t *testing.T) {
	var destination string
	contract := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { destination = "contract" })
	legacy := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { destination = "legacy" })
	handler := routeLANContract(contract, legacy)
	for _, tc := range []struct{ method, path, destination string }{
		{http.MethodGet, "/v1/identity", "contract"},
		{http.MethodPost, "/v1/pairing/redeem", "contract"},
		{http.MethodGet, "/v1/tracks/track%20id", "contract"},
		{http.MethodPut, "/v1/tracks/track-id/lyrics", "contract"},
		{http.MethodGet, "/v1/local/settings", "legacy"},
		{http.MethodHead, "/v1/identity", "legacy"},
		{http.MethodPost, "/v1/identity", "legacy"},
		{http.MethodGet, "/v1/pairing/start", "legacy"},
		{http.MethodPost, "/v1/pairing/confirm", "legacy"},
		{http.MethodGet, "/v1/sync/library/snapshot", "legacy"},
		{http.MethodGet, "/v1/sync/assets/track-id", "legacy"},
		{http.MethodGet, "/v1/sync/discover", "legacy"},
		{http.MethodPost, "/v1/local/shutdown", "legacy"},
		{http.MethodGet, "/unknown", "legacy"},
	} {
		t.Run(strings.Join([]string{tc.method, tc.path}, " "), func(t *testing.T) {
			destination = ""
			handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(tc.method, tc.path, nil))
			if destination != tc.destination {
				t.Fatalf("reached %q; want %q", destination, tc.destination)
			}
		})
	}
}

func TestProductionLANNilRuntime(t *testing.T) {
	newTempSyncStore(t)
	app := &App{}
	handler := NewLANHTTPHandler(app)
	token := ensureDeviceAuthToken("dev_legacy")
	for _, path := range []string{"/v1/identity", "/v1/remote/state", "/v1/tracks", "/unknown"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		got := httptest.NewRecorder()
		handler.ServeHTTP(got, req)
		if path == "/v1/tracks" || path == "/unknown" {
			if got.Code != http.StatusNotFound {
				t.Fatalf("%s: %d %s", path, got.Code, got.Body)
			}
			continue
		}
		var body map[string]any
		if err := json.Unmarshal(got.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if got.Code != http.StatusOK || body["apiMajor"] != nil {
			t.Fatalf("expected legacy response: %d %s", got.Code, got.Body)
		}
	}
}

func TestProductionLANUnknownPathWithoutCredentials(t *testing.T) {
	dir := runtimeData(t)
	r := runtimeFor(t, APIRuntimeOptions{DataDir: dir})
	for _, app := range []*App{{}, {apiRuntime: r}} {
		rec := httptest.NewRecorder()
		NewLANHTTPHandler(app).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/unknown", nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("unknown path: %d %s", rec.Code, rec.Body)
		}
	}
}

// Local-only operations (x-transports without lan) are not registered on the LAN
// listener. Called over LAN they must get the contract not_found FailureResponse,
// not the legacy plain-text 404.
func TestProductionLANLocalOnlyOperationReturnsContractFailure(t *testing.T) {
	dir := runtimeData(t)
	r := runtimeFor(t, APIRuntimeOptions{DataDir: dir, Verifier: runtimeVerifier{apicore.DevicePrincipal("dev_lan", apicore.ScopeSet{"library.read": {}})}})
	handler := NewLANHTTPHandler(&App{apiRuntime: r})
	for _, authorization := range []string{"", "Bearer " + ensureDeviceAuthToken("dev_legacy")} {
		req := httptest.NewRequest(http.MethodGet, "/v1/local/devices", nil)
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		var failure struct {
			APIMajor int `json:"apiMajor"`
			Error    struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &failure); err != nil {
			t.Fatalf("local-only over LAN: body is not a FailureResponse: %d %q (%v)", rec.Code, rec.Body, err)
		}
		if rec.Code != http.StatusNotFound || failure.APIMajor != 1 || failure.Error.Code != "not_found" {
			t.Fatalf("local-only over LAN: status=%d apiMajor=%d code=%q body=%s", rec.Code, failure.APIMajor, failure.Error.Code, rec.Body)
		}
	}
}
