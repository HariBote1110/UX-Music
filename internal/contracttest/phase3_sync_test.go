package contracttest

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/phase3adapters"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/internal/syncrunner"
	"ux-music-sidecar/server"
)

type phase3Peer struct {
	syncrunner.PeerSync
	t         *testing.T
	e         *endpoint
	expired   atomic.Bool
	snapshots atomic.Int64
}

func peerInvoke[T any](p *phase3Peer, id string, input any) (T, error) {
	r := p.e.call(p.t, id, fmt.Sprintf("peer_%d", phase2Requests.Add(1)), jsonBytes(p.t, input))
	var out T
	if r.Error != nil {
		return out, &apicore.APIError{Code: r.code()}
	}
	return out, json.Unmarshal(resultDTO(p.t, r.Result), &out)
}
func (p *phase3Peer) CreateSyncSnapshot(_ context.Context, _ string, _ application.Caller, q api.CreateSyncSnapshotRequest) (api.SyncSnapshot, error) {
	p.snapshots.Add(1)
	return peerInvoke[api.SyncSnapshot](p, "createSyncSnapshot", q)
}
func (p *phase3Peer) ReadSyncSnapshot(_ context.Context, _ string, _ application.Caller, q api.ReadSyncSnapshotRequest) (api.SyncSnapshotPage, error) {
	return peerInvoke[api.SyncSnapshotPage](p, "readSyncSnapshot", q)
}
func (p *phase3Peer) ListSyncChanges(_ context.Context, _ string, _ application.Caller, q api.ListSyncChangesRequest) (api.SyncChangePage, error) {
	if p.expired.Swap(false) {
		return api.SyncChangePage{}, apicore.CursorExpired()
	}
	return peerInvoke[api.SyncChangePage](p, "listSyncChanges", q)
}
func (p *phase3Peer) ImportSyncChanges(_ context.Context, _ string, _ application.Caller, q api.ImportSyncChangesRequest) (api.SyncImportResult, error) {
	return peerInvoke[api.SyncImportResult](p, "importSyncChanges", q)
}
func (p *phase3Peer) AckSyncChanges(_ context.Context, _ string, _ application.Caller, q api.AckSyncChangesRequest) (api.MutationReceipt, error) {
	return peerInvoke[api.MutationReceipt](p, "ackSyncChanges", q)
}
func (p *phase3Peer) Resolve(_ context.Context, _ string, id string) (api.MediaReady, error) {
	var resource api.MediaResource
	resource.FromTrackMediaRef(api.TrackMediaRef{Kind: "track", TrackId: id})
	resolution, err := peerInvoke[api.MediaResolution](p, "resolveMedia", api.ResolveMediaRequest{Body: api.MediaResolve{Resource: resource, AcceptedProfiles: []string{"original"}, Purpose: "download"}})
	if err != nil {
		return api.MediaReady{}, err
	}
	return resolution.AsMediaReady()
}
func (p *phase3Peer) Read(ctx context.Context, _ string, ready api.MediaReady, offset int64) (io.ReadCloser, error) {
	recordInvocation("readMedia", p.e.tr)
	req, err := http.NewRequestWithContext(ctx, "GET", p.e.base+ready.Lease.Url, nil)
	if err != nil {
		return nil, err
	}
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	res, err := p.e.client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 200 && res.StatusCode != 206 {
		res.Body.Close()
		p.t.Errorf("peer media HTTP status=%d", res.StatusCode)
		return nil, apicore.DependencyUnavailable()
	}
	httpResponseSchema(p.t, "readMedia", 200, "application/octet-stream")
	return res.Body, nil
}
func syncPeerSeed(t *testing.T, f *fixture, id string) {
	seedReceiver(t, f, id)
	rec := api.PeerAuthorisationRecord{DeviceId: id, Roles: []string{}, UpdatedAt: fixedTime}
	rec.Reachability.Addresses = []string{}
	put(t, f, entity(t, storage.PeerAuthorisations, id, rec))
}
func TestPhase3SyncCatalogueAndMedia(t *testing.T) {
	for _, tr := range transports {
		if !allows(t, tr, "runSync") {
			continue
		}
		t.Run(string(tr), func(t *testing.T) {
			// The peer boundary is fake; both ends retain the real runtime, protocol and media service.
			b, be, source := scannedLibrary(t, ipc)
			bid := invoke[api.Identity](t, be, "getIdentity", map[string]any{}).DeviceId
			peer := &phase3Peer{t: t, e: be}
			repo, err := repository.Open(t.TempDir(), repository.Options{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { repo.Close() })
			a := newFixture(t, server.APIRuntimeOptions{Phase3: phase3adapters.Options{Repository: repo, SyncPeers: peer, MediaPeers: peer}})
			ae := newEndpoint(t, a, tr)
			aid := invoke[api.Identity](t, ae, "getIdentity", map[string]any{}).DeviceId
			syncPeerSeed(t, a, bid)
			syncPeerSeed(t, b, aid)
			for _, v := range []struct {
				e  *endpoint
				id string
			}{{ae, bid}, {be, aid}} {
				invoke[api.PeerAuthorisation](t, v.e, "setSyncPeerAuthorisation", pathInput(v.id, api.PeerAuthorisationSet{ExpectedRevision: "0", AllowedOwnerIds: []string{bid, aid}, AllowedOriginIds: []string{bid, aid}, MayRelay: true}))
			}
			policy := invoke[api.SyncPolicy](t, ae, "getSyncPolicy", map[string]any{})
			invoke[api.SyncPolicy](t, ae, "setSyncPolicy", map[string]any{"body": api.SyncPolicySet{ExpectedRevision: policy.Revision, Enabled: true, PeerIds: []string{bid}, Direction: "pull", CatalogueOnly: true, Encoding: api.DiscEncoding{Format: "flac"}}})
			run := func() {
				j := invoke[api.Job](t, ae, "runSync", map[string]any{"body": api.SyncRunCreate{PeerIds: []string{bid}, Direction: "pull", CatalogueOnly: true, Encoding: api.DiscEncoding{Format: "flac"}}})
				awaitJob(t, ae, j)
			}
			run()
			track := invoke[api.Track](t, ae, "getTrack", pathInput(source.Id, nil))
			if track.Title != source.Title {
				t.Fatal("catalogue pull differs")
			}
			j := invoke[api.Job](t, ae, "downloadTracks", map[string]any{"body": api.DownloadCreate{TargetDeviceId: aid, TrackIds: []string{track.Id}}})
			awaitJob(t, ae, j)
			receiver := newEndpoint(t, a, lan)
			cached := invoke[api.Job](t, receiver, "downloadTracks", map[string]any{"body": api.DownloadCreate{TargetDeviceId: aid, TrackIds: []string{track.Id}}})
			awaitJob(t, receiver, cached)
			local := invoke[api.Track](t, ae, "getTrack", pathInput(track.Id, nil))
			if !local.Availability.LocalAudio || local.Availability.State != "local" {
				t.Fatalf("cached replica availability=%s", local.Availability.State)
			}
			// Expired delta cursors model compaction at the external peer boundary.
			peer.expired.Store(true)
			run()
			if peer.snapshots.Load() < 2 {
				t.Fatal("snapshot recovery not used")
			}
		})
	}
}

func TestPhase3SyncProposal(t *testing.T) {
	for _, tr := range transports {
		t.Run(string(tr), func(t *testing.T) {
			if tr != lan {
				if allows(t, tr, "proposeSyncMutation") {
					t.Error("peer proposal exposed on local transport")
				}
				f := newFixture(t, server.APIRuntimeOptions{})
				e := newEndpoint(t, f, tr)
				requireCode(t, e.call(t, "proposeSyncMutation", "proposal-exposure", []byte(`{}`)), "not_found")
				return
			}
			f, e, track := scannedLibrary(t, tr)
			local := newEndpoint(t, f, ipc)
			host := invoke[api.Identity](t, local, "getIdentity", map[string]any{}).DeviceId
			syncPeerSeed(t, f, "dev_contract")
			invoke[api.PeerAuthorisation](t, local, "setSyncPeerAuthorisation", pathInput("dev_contract", api.PeerAuthorisationSet{ExpectedRevision: "0", AllowedOwnerIds: []string{host}, AllowedOriginIds: []string{"dev_contract"}}))
			replacement := track
			replacement.Title = "Proposed"
			var mutation api.SyncEntityPayload
			mutation.FromSyncTrackPayload(api.SyncTrackPayload{Kind: "track", Value: replacement})
			j := invoke[api.Job](t, e, "proposeSyncMutation", map[string]any{"body": api.SyncMutationProposal{OwnerDeviceId: host, EntityId: track.Id, ExpectedOwnerRevision: track.Revision, Mutation: mutation}})
			j = awaitJob(t, e, j)
			if invoke[api.Track](t, e, "getTrack", pathInput(track.Id, nil)).Title != "Proposed" {
				t.Fatal("proposal not applied")
			}
			cancelled := invoke[api.Job](t, e, "cancelJob", pathInput(j.JobId, api.JobCancel{ExpectedRevision: j.Revision}))
			if cancelled.CancelOutcome == nil || *cancelled.CancelOutcome != "tooLate" {
				t.Fatal("applied proposal cancellation lost tooLate")
			}
		})
	}
}
