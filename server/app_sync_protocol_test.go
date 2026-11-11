package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFetchSyncIdentitySendsProtocolNegotiationHeaders(t *testing.T) {
	newTempSyncStore(t)
	var observedVersion string
	var observedCapabilities string
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		observedVersion = r.Header.Get(syncProtocolVersionHeader)
		observedCapabilities = r.Header.Get(syncCapabilitiesHeader)
		writeJSON(w, syncIdentityResponse{
			DeviceID:        "dev_remote",
			DisplayName:     "Remote",
			ProtocolVersion: syncProtocolVersion,
			SchemaVersion:   syncSchemaVersion,
		})
	}))
	defer remote.Close()

	identity, err := fetchSyncIdentity(context.Background(), remote.URL)
	if err != nil {
		t.Fatalf("fetch identity: %v", err)
	}
	if identity.DeviceID != "dev_remote" {
		t.Fatalf("unexpected identity: %#v", identity)
	}
	if observedVersion != syncProtocolVersion {
		t.Fatalf("expected protocol version header %q, got %q", syncProtocolVersion, observedVersion)
	}
	if !containsCSVToken(observedCapabilities, "library.import.v1") {
		t.Fatalf("expected capabilities header to include import support, got %q", observedCapabilities)
	}
}

func TestFetchSyncIdentityRejectsIncompatibleProtocolMajor(t *testing.T) {
	newTempSyncStore(t)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, syncIdentityResponse{
			DeviceID:        "dev_future",
			DisplayName:     "Future Device",
			ProtocolVersion: "2.0",
			SchemaVersion:   "2099-01-01",
		})
	}))
	defer remote.Close()

	if _, err := fetchSyncIdentity(context.Background(), remote.URL); err == nil {
		t.Fatal("expected incompatible protocol major to be rejected")
	}
}
