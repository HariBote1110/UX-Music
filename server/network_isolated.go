package server

import (
	"context"
	"errors"
	"io"
	"os"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/deviceservice"
	"ux-music-sidecar/internal/phase3adapters"
)

// networkIsolated reports whether UXM_NETWORK_ISOLATED=1 is set. A verification
// run against a copy of a real data folder sets it so the process neither
// listens on the LAN, advertises or browses mDNS, nor dials paired peers. The
// local IPC socket and local operations are unaffected.
func networkIsolated() bool { return os.Getenv("UXM_NETWORK_ISOLATED") == "1" }

// loopbackOnly reports whether UXM_LAN_LOOPBACK_ONLY=1 is set. A verification run
// sets it so the LAN listener binds 127.0.0.1 only and no mDNS advertisement is
// made. Discovery is unaffected. Without the switch the default is unchanged.
func loopbackOnly() bool { return os.Getenv("UXM_LAN_LOOPBACK_ONLY") == "1" }

// lanBindHost is the host the LAN listener binds: loopback under the switch, all interfaces otherwise.
func lanBindHost() string {
	if loopbackOnly() {
		return "127.0.0.1"
	}
	return "0.0.0.0"
}

// errNetworkIsolated is the LAN status error recorded while isolated; it takes
// the same path as a failed bind, so the status shape stays unchanged.
var errNetworkIsolated = errors.New("network isolated: LAN, mDNS and sync are disabled")

// applyNetworkIsolation replaces the peer seams of the runtime with inert
// implementations while isolated: discovery finds nothing and every peer
// request fails with the contract's dependency_unavailable error, so no
// connection to a paired device is ever initiated.
func applyNetworkIsolation(o *phase3adapters.Options) {
	if !networkIsolated() {
		return
	}
	inert := isolatedPeers{}
	o.Discoverer = inert
	o.DevicePeers = inert
	o.SyncPeers = inert
	o.MediaPeers = inert
}

type isolatedPeers struct{}

func isolatedPeerError() error { return apicore.DependencyUnavailable() }

func (isolatedPeers) Discover(context.Context, time.Duration) ([]deviceservice.Host, error) {
	return nil, nil
}

func (isolatedPeers) Fingerprint(context.Context, string) (string, error) {
	return "", isolatedPeerError()
}

func (isolatedPeers) Redeem(context.Context, string, string, api.PairingRedeem) (deviceservice.Peer, error) {
	return deviceservice.Peer{}, isolatedPeerError()
}

func (isolatedPeers) CreateSyncSnapshot(context.Context, string, application.Caller, api.CreateSyncSnapshotRequest) (api.SyncSnapshot, error) {
	return api.SyncSnapshot{}, isolatedPeerError()
}

func (isolatedPeers) ReadSyncSnapshot(context.Context, string, application.Caller, api.ReadSyncSnapshotRequest) (api.SyncSnapshotPage, error) {
	return api.SyncSnapshotPage{}, isolatedPeerError()
}

func (isolatedPeers) ListSyncChanges(context.Context, string, application.Caller, api.ListSyncChangesRequest) (api.SyncChangePage, error) {
	return api.SyncChangePage{}, isolatedPeerError()
}

func (isolatedPeers) ImportSyncChanges(context.Context, string, application.Caller, api.ImportSyncChangesRequest) (api.SyncImportResult, error) {
	return api.SyncImportResult{}, isolatedPeerError()
}

func (isolatedPeers) AckSyncChanges(context.Context, string, application.Caller, api.AckSyncChangesRequest) (api.MutationReceipt, error) {
	return api.MutationReceipt{}, isolatedPeerError()
}

func (isolatedPeers) CreateUpload(context.Context, string, application.Caller, api.CreateUploadRequest) (api.Upload, error) {
	return api.Upload{}, isolatedPeerError()
}

func (isolatedPeers) WriteUpload(context.Context, string, application.Caller, api.WriteUploadRequest, io.Reader) (api.UploadOffset, error) {
	return api.UploadOffset{}, isolatedPeerError()
}

func (isolatedPeers) CommitUpload(context.Context, string, application.Caller, api.CommitUploadRequest) (api.Asset, error) {
	return api.Asset{}, isolatedPeerError()
}

func (isolatedPeers) Resolve(context.Context, string, string) (api.MediaReady, error) {
	return api.MediaReady{}, isolatedPeerError()
}

func (isolatedPeers) Read(context.Context, string, api.MediaReady, int64) (io.ReadCloser, error) {
	return nil, isolatedPeerError()
}
