package server

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"ux-music-sidecar/internal/store"
)

func TestListSyncDevicesDoesNotProbeKnownPeers(t *testing.T) {
	newTempSyncStore(t)
	var probeCount int
	var probeMu sync.Mutex
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		probeMu.Lock()
		probeCount++
		probeMu.Unlock()
		writeJSON(w, syncIdentityResponse{DeviceID: "dev_remote", ProtocolVersion: syncProtocolVersion})
	}))
	defer remote.Close()
	if err := store.Instance.Save("settings", map[string]interface{}{
		syncKnownPeersSettingsKey: []syncKnownPeerRecord{{
			DeviceID: "dev_remote",
			BaseURL:  remote.URL,
		}},
	}); err != nil {
		t.Fatalf("seed settings: %v", err)
	}

	if _, err := (&App{}).ListSyncDevices(); err != nil {
		t.Fatalf("list sync devices: %v", err)
	}
	probeMu.Lock()
	got := probeCount
	probeMu.Unlock()
	if got != 0 {
		t.Fatalf("ListSyncDevices performed %d network probes", got)
	}
}

// A stale stored port is not recovered from an unpinned peer: the legacy
// sync path has no SPKI pin, so the system-root client must refuse the
// self-signed peer and the stored record must stay unchanged.
func TestSyncContactDoesNotRecoverUnpinnedStalePeerPort(t *testing.T) {
	newTempSyncStore(t)
	const remoteID = "dev_remote"
	// Own both endpoints: an already running desktop may occupy 8765 and
	// answer identity successfully, so it cannot stand in for a stale peer.
	var listeners []net.Listener
	for _, port := range lanServerCandidatePorts() {
		listener, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
		if err == nil {
			listeners = append(listeners, listener)
			if len(listeners) == 2 {
				break
			}
		}
	}
	defer closeListeners(listeners)
	if len(listeners) != 2 {
		t.Skip("two free candidate ports are required for the recovery fixture")
	}
	preferredPort := listeners[0].Addr().(*net.TCPAddr).Port
	stale := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "stale endpoint", http.StatusServiceUnavailable)
	}))
	stale.Listener = listeners[0]
	stale.StartTLS()
	defer stale.Close()
	remote := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/identity":
			writeJSON(w, syncIdentityResponse{DeviceID: remoteID, ProtocolVersion: syncProtocolVersion})
		default:
			http.NotFound(w, r)
		}
	}))
	remote.Listener = listeners[1]
	remote.StartTLS()
	defer remote.Close()

	if err := store.Instance.Save("settings", map[string]interface{}{
		syncDeviceIDSettingsKey:     "dev_local",
		deviceAuthTokensSettingsKey: map[string]interface{}{remoteID: "tok_remote"},
		syncKnownPeersSettingsKey: []syncKnownPeerRecord{{
			DeviceID: remoteID,
			BaseURL:  "https://127.0.0.1:" + strconv.Itoa(preferredPort),
		}},
	}); err != nil {
		t.Fatalf("seed settings: %v", err)
	}

	devices, err := (&App{}).ListSyncDevices()
	if err != nil {
		t.Fatalf("list sync devices: %v", err)
	}
	if len(devices) != 1 || devices[0].BaseURL != "https://127.0.0.1:"+strconv.Itoa(preferredPort) {
		t.Fatalf("ListSyncDevices should keep the stored URL, got %#v", devices)
	}

	if _, err := (&App{}).AutoSyncPairedDevices(); err != nil {
		t.Fatalf("auto sync: %v", err)
	}
	settings, err := store.Instance.LoadMap("settings")
	if err != nil {
		t.Fatalf("load settings: %v", err)
	}
	known := decodeSyncKnownPeerRecords(settings[syncKnownPeersSettingsKey])
	if len(known) != 1 || known[0].BaseURL != "https://127.0.0.1:"+strconv.Itoa(preferredPort) {
		raw, _ := json.Marshal(known)
		t.Fatalf("an unpinned self-signed peer must not replace the stored URL, got %s", raw)
	}
}

func TestSyncBaseURLBuildersUseHTTPS(t *testing.T) {
	if got := syncLocalBaseURL(); !strings.HasPrefix(got, "https://") {
		t.Fatalf("syncLocalBaseURL must use https, got %q", got)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/pairing/start", nil)
	req.RemoteAddr = "192.0.2.10:5555"
	if got := syncRemoteBaseURL(req); !strings.HasPrefix(got, "https://192.0.2.10:") {
		t.Fatalf("syncRemoteBaseURL must use https, got %q", got)
	}
}
