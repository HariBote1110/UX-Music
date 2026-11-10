package server

import (
	"context"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/deviceservice"
	"ux-music-sidecar/internal/phase3adapters"
	"ux-music-sidecar/internal/uxsync"
)

func TestNetworkIsolatedSwitchOnlyEnabledByExactlyOne(t *testing.T) {
	for value, want := range map[string]bool{"": false, "0": false, "true": false, "yes": false, "1": true} {
		t.Setenv("UXM_NETWORK_ISOLATED", value)
		if got := networkIsolated(); got != want {
			t.Fatalf("UXM_NETWORK_ISOLATED=%q: networkIsolated()=%v, want %v", value, got, want)
		}
	}
}

// Guards 1 and 2 (call site: StartLANServer, the only LAN bind and its mDNS
// advertisement): with the switch on, no candidate port is bound and mDNS is
// never advertised.
func TestNetworkIsolatedStartLANServerBindsNothingAndAdvertisesNothing(t *testing.T) {
	t.Setenv("UXM_NETWORK_ISOLATED", "1")
	listenCalls, advertiseCalls := 0, 0
	withLANServerTestSeams(t, []int{8765, 8766}, func(network, address string) (net.Listener, error) {
		listenCalls++
		return nil, net.UnknownNetworkError("isolated test: listen must not be called")
	}, func(uxsync.MDNSAdvertiseInfo, int) (*uxsync.MDNSAdvertisement, error) {
		advertiseCalls++
		return nil, nil
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	lan := StartLANServer(ctx, &App{})

	if listenCalls != 0 {
		t.Fatalf("LAN listen attempted %d time(s) while isolated", listenCalls)
	}
	if advertiseCalls != 0 {
		t.Fatalf("mDNS advertised %d time(s) while isolated", advertiseCalls)
	}
	if lan.server != nil || lan.listener != nil {
		t.Fatalf("isolated LAN server must hold no listener: %#v", lan)
	}
	if status := GetLANServerStatus(); status.Listening || GetLANServerAddress() != "" {
		t.Fatalf("isolated LAN server must not report a listening address: %#v", status)
	}
}

// Guard 2, defence in depth (call site: startSyncMDNS): even when a listener
// status is present, the advertisement itself is skipped while isolated.
func TestNetworkIsolatedStartSyncMDNSIsSkipped(t *testing.T) {
	t.Setenv("UXM_NETWORK_ISOLATED", "1")
	advertiseCalls := 0
	withLANServerTestSeams(t, []int{8765}, nil, func(uxsync.MDNSAdvertiseInfo, int) (*uxsync.MDNSAdvertisement, error) {
		advertiseCalls++
		return nil, nil
	})
	setLANServerStatus(true, 8765, lanServerPreferredPort, nil)
	t.Cleanup(func() { setLANServerStatus(false, 0, lanServerPreferredPort, nil) })

	(&LANServer{}).startSyncMDNS()

	if advertiseCalls != 0 {
		t.Fatalf("startSyncMDNS advertised %d time(s) while isolated", advertiseCalls)
	}
}

// Guard 3 (discovery, paired-device requests, sync runner peers and media
// peers): the real seams are replaced by inert implementations.
func TestNetworkIsolatedReplacesPeerSeamsWithInertOnes(t *testing.T) {
	t.Setenv("UXM_NETWORK_ISOLATED", "1")
	spy := &recordingPeers{}
	o := phase3adapters.Options{Discoverer: spy, DevicePeers: spy, SyncPeers: spy, MediaPeers: spy}
	applyNetworkIsolation(&o)

	if o.Discoverer == spy || o.DevicePeers == spy || o.SyncPeers == spy || o.MediaPeers == spy {
		t.Fatal("isolated options still reference the real peer seams")
	}
	hosts, err := o.Discoverer.Discover(context.Background(), time.Second)
	if err != nil || len(hosts) != 0 {
		t.Fatalf("isolated discovery: hosts=%v err=%v, want none", hosts, err)
	}
	if _, err := o.DevicePeers.Fingerprint(context.Background(), "192.0.2.1:8765"); err == nil {
		t.Fatal("isolated device peer client must refuse to dial")
	}
	if _, err := o.SyncPeers.ListSyncChanges(context.Background(), "dev_peer", application.Caller{}, api.ListSyncChangesRequest{}); err == nil {
		t.Fatal("isolated sync peer must refuse to dial")
	}
	if _, err := o.MediaPeers.Resolve(context.Background(), "dev_peer", "asset"); err == nil {
		t.Fatal("isolated media peer must refuse to dial")
	}
	if spy.calls.Load() != 0 {
		t.Fatalf("real peer seam was called %d time(s)", spy.calls.Load())
	}
}

func TestNetworkIsolatedOffKeepsPeerSeams(t *testing.T) {
	t.Setenv("UXM_NETWORK_ISOLATED", "")
	spy := &recordingPeers{}
	o := phase3adapters.Options{Discoverer: spy, DevicePeers: spy, SyncPeers: spy, MediaPeers: spy}
	applyNetworkIsolation(&o)
	if o.Discoverer != spy || o.DevicePeers != spy || o.SyncPeers != spy || o.MediaPeers != spy {
		t.Fatal("without the switch the peer seams must be left untouched")
	}
}

// Guard 3 at the call site (NewAPIRuntime): a discovery job run through the
// runtime reaches the real seam only when the switch is off. The "off" case is
// a positive control proving the observation works.
func TestNetworkIsolatedRuntimeDiscoveryReachesSeamOnlyWhenOff(t *testing.T) {
	for _, tc := range []struct {
		name      string
		env       string
		wantCalls bool
	}{{"off", "", true}, {"isolated", "1", false}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("UXM_NETWORK_ISOLATED", tc.env)
			dir := runtimeData(t)
			spy := &recordingPeers{}
			r := runtimeFor(t, APIRuntimeOptions{DataDir: dir, Headless: true, Phase3: phase3adapters.Options{Discoverer: spy}})
			invokeRuntime(t, r, "discoverDevices", "discover-"+tc.name, map[string]any{"body": map[string]any{"timeoutMilliseconds": 50}})
			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) && spy.calls.Load() == 0 {
				time.Sleep(20 * time.Millisecond)
			}
			if tc.wantCalls && spy.calls.Load() == 0 {
				t.Fatal("positive control: discovery never reached the real seam while the switch was off")
			}
			if !tc.wantCalls && spy.calls.Load() != 0 {
				t.Fatalf("real discovery seam was called %d time(s) while isolated", spy.calls.Load())
			}
		})
	}
}

// Guard 4 (local IPC and local operations keep working while isolated).
func TestNetworkIsolatedRuntimeKeepsLocalOperations(t *testing.T) {
	t.Setenv("UXM_NETWORK_ISOLATED", "1")
	dir := runtimeData(t)
	r := runtimeFor(t, APIRuntimeOptions{DataDir: dir, Headless: true})
	result := invokeRuntime(t, r, "getIdentity", "isolated-identity", map[string]any{})
	if result.Status != 200 {
		t.Fatalf("getIdentity while isolated: status=%d body=%+v", result.Status, result.Body)
	}
}

// recordingPeers implements every real peer seam and counts calls, so a test
// can prove the inert replacements, not these, handled each request.
type recordingPeers struct{ calls atomic.Int32 }

func (r *recordingPeers) Discover(context.Context, time.Duration) ([]deviceservice.Host, error) {
	r.calls.Add(1)
	return []deviceservice.Host{{DeviceID: "dev_peer"}}, nil
}

func (r *recordingPeers) Fingerprint(context.Context, string) (string, error) {
	r.calls.Add(1)
	return "fp", nil
}

func (r *recordingPeers) Redeem(context.Context, string, string, api.PairingRedeem) (deviceservice.Peer, error) {
	r.calls.Add(1)
	return deviceservice.Peer{}, nil
}

func (r *recordingPeers) CreateSyncSnapshot(context.Context, string, application.Caller, api.CreateSyncSnapshotRequest) (api.SyncSnapshot, error) {
	r.calls.Add(1)
	return api.SyncSnapshot{}, nil
}

func (r *recordingPeers) ReadSyncSnapshot(context.Context, string, application.Caller, api.ReadSyncSnapshotRequest) (api.SyncSnapshotPage, error) {
	r.calls.Add(1)
	return api.SyncSnapshotPage{}, nil
}

func (r *recordingPeers) ListSyncChanges(context.Context, string, application.Caller, api.ListSyncChangesRequest) (api.SyncChangePage, error) {
	r.calls.Add(1)
	return api.SyncChangePage{}, nil
}

func (r *recordingPeers) ImportSyncChanges(context.Context, string, application.Caller, api.ImportSyncChangesRequest) (api.SyncImportResult, error) {
	r.calls.Add(1)
	return api.SyncImportResult{}, nil
}

func (r *recordingPeers) AckSyncChanges(context.Context, string, application.Caller, api.AckSyncChangesRequest) (api.MutationReceipt, error) {
	r.calls.Add(1)
	return api.MutationReceipt{}, nil
}

func (r *recordingPeers) CreateUpload(context.Context, string, application.Caller, api.CreateUploadRequest) (api.Upload, error) {
	r.calls.Add(1)
	return api.Upload{}, nil
}

func (r *recordingPeers) WriteUpload(context.Context, string, application.Caller, api.WriteUploadRequest, io.Reader) (api.UploadOffset, error) {
	r.calls.Add(1)
	return api.UploadOffset{}, nil
}

func (r *recordingPeers) CommitUpload(context.Context, string, application.Caller, api.CommitUploadRequest) (api.Asset, error) {
	r.calls.Add(1)
	return api.Asset{}, nil
}

func (r *recordingPeers) Resolve(context.Context, string, string) (api.MediaReady, error) {
	r.calls.Add(1)
	return api.MediaReady{}, nil
}

func (r *recordingPeers) Read(context.Context, string, api.MediaReady, int64) (io.ReadCloser, error) {
	r.calls.Add(1)
	return nil, nil
}
