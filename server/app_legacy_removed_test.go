package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"

	"ux-music-sidecar/internal/apicore"
)

// The removed legacy sync and pairing routes must not reach any handler on the
// LAN listener, while the contract identity keeps answering.
func TestProductionLANRemovedLegacySyncPathsAreNotFound(t *testing.T) {
	dir := runtimeData(t)
	r := runtimeFor(t, APIRuntimeOptions{DataDir: dir, Verifier: runtimeVerifier{apicore.DevicePrincipal("dev_lan", apicore.ScopeSet{"library.read": {}})}})
	handler := NewLANHTTPHandler(&App{apiRuntime: r})
	token := ensureDeviceAuthToken("dev_legacy")
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/v1/pairing/start"},
		{http.MethodPost, "/v1/pairing/confirm"},
		{http.MethodGet, "/v1/sync/discover"},
		{http.MethodGet, "/v1/sync/library/snapshot"},
		{http.MethodPost, "/v1/sync/library/import"},
		{http.MethodGet, "/v1/sync/assets/track-id"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s %s: got %d %s; want 404", tc.method, tc.path, rec.Code, rec.Body)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/v1/identity", nil)
	req.Header.Set("Authorization", "Bearer contract-only")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || body["apiMajor"] == nil {
		t.Fatalf("contract identity: %d %s", rec.Code, rec.Body)
	}
}

// The advertised mDNS roles come from the same source as the contract identity
// roles, and only use values the contract allows.
func TestSyncMDNSAdvertisedRolesMatchContractIdentity(t *testing.T) {
	dir := runtimeData(t)
	r := runtimeFor(t, APIRuntimeOptions{DataDir: dir, Verifier: runtimeVerifier{apicore.DevicePrincipal("dev_lan", apicore.ScopeSet{"library.read": {}})}})
	req := httptest.NewRequest(http.MethodGet, "/v1/identity", nil)
	req.Header.Set("Authorization", "Bearer contract-only")
	rec := httptest.NewRecorder()
	r.LANHandler().ServeHTTP(rec, req)
	var identity struct {
		Result struct {
			Roles []string `json:"roles"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &identity); err != nil {
		t.Fatal(err)
	}
	info := syncMDNSAdvertiseInfo("dev_123", "Mac mini")
	if !slices.Equal(info.Roles, identity.Result.Roles) {
		t.Fatalf("advertised roles %v; contract identity roles %v", info.Roles, identity.Result.Roles)
	}
	allowed := map[string]bool{"host": true, "receiver": true, "syncPeer": true}
	for _, role := range info.Roles {
		if !allowed[role] {
			t.Fatalf("advertised role %q is outside the contract enum", role)
		}
	}
}

// The Wails bindings are generated from App methods, so the removed legacy
// methods must not exist on App.
func TestAppHasNoRemovedLegacySyncOrPairingMethods(t *testing.T) {
	typ := reflect.TypeOf(&App{})
	for _, name := range []string{
		"DiscoverSyncDevices",
		"StartSyncPairing",
		"ConfirmSyncPairing",
		"PullSyncLibraryAssets",
		"PushSyncLibraryAssets",
		"PushSyncLibraryAssetsWithOptions",
		"GetPairingQRDataURL",
		"GetPairingURL",
	} {
		if _, ok := typ.MethodByName(name); ok {
			t.Errorf("App.%s must be removed", name)
		}
	}
}
