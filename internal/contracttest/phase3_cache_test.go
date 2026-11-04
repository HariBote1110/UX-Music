package contracttest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"testing"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func TestPhase3CacheLeaseGuard(t *testing.T) {
	for _, tr := range transports {
		if !allows(t, tr, "getCache") {
			continue
		}
		t.Run(string(tr), func(t *testing.T) {
			f, e, track := scannedLibrary(t, tr)
			state := invoke[api.CacheState](t, e, "getCache", map[string]any{})
			invoke[api.CacheState](t, e, "setCachePolicy", map[string]any{"body": map[string]any{"expectedRevision": state.Revision, "minimumFreeBytes": map[string]any{"kind": "set", "value": "0"}}})
			body := []byte("cached audio")
			sum := sha256.Sum256(body)
			u := invoke[api.Upload](t, e, "createUpload", map[string]any{"body": api.UploadCreate{Purpose: "lyrics", ByteSize: fmt.Sprint(len(body)), Sha256: hex.EncodeToString(sum[:]), ContentType: "audio/flac"}})
			e.uploadChunk(t, u.UploadId, 0, body)
			asset := invoke[api.Asset](t, e, "commitUpload", pathInput(u.UploadId, api.UploadCommit{ExpectedByteSize: fmt.Sprint(len(body)), Sha256: hex.EncodeToString(sum[:])}))
			track.Source.FromFileTrackSource(api.FileTrackSource{Kind: "file", AssetId: &asset.AssetId})
			put(t, f, entity(t, storage.Tracks, track.Id, track), entity(t, storage.CacheEntries, asset.AssetId, api.CacheEntryRecord{AssetId: asset.AssetId, ByteSize: asset.ByteSize, State: "ready", LastAccessedAt: fixedTime}))
			if _, err := f.repo.Commit(context.Background(), repository.CommitRequest{Entities: []repository.EntityChange{{Collection: storage.FileLocators, ID: track.Id, Delete: true}}}); err != nil {
				t.Fatal(err)
			}
			if !invoke[api.Track](t, e, "getTrack", pathInput(track.Id, nil)).Availability.LocalAudio {
				t.Fatal("cached replica unavailable")
			}
			id := newSession(t, e, devicePrincipal().DeviceID, []string{track.Id})
			plan := invoke[api.TransferPlan](t, e, "planPrefetch", map[string]any{"body": api.PrefetchPlanCreate{SessionId: id}})
			lanPlan := invoke[api.TransferPlan](t, newEndpoint(t, f, lan), "planPrefetch", map[string]any{"body": api.PrefetchPlanCreate{SessionId: id}})
			if len(lanPlan.Items) != len(plan.Items) {
				t.Fatal("LAN prefetch differs")
			}
			if len(plan.Items) != 1 {
				t.Fatal("prefetch lost local media")
			}
			var resource api.MediaResource
			resource.FromTrackMediaRef(api.TrackMediaRef{Kind: "track", TrackId: track.Id})
			resolution := invoke[api.MediaResolution](t, e, "resolveMedia", map[string]any{"body": api.MediaResolve{Resource: resource, AcceptedProfiles: []string{"original"}, Purpose: "download"}})
			ready, err := resolution.AsMediaReady()
			if err != nil || ready.Kind != "ready" {
				t.Fatal("media not ready")
			}

			j := invoke[api.Job](t, e, "evictCache", map[string]any{"body": api.CacheEviction{ExpectedRevision: fmt.Sprint(snapshot(t, f.repo).revision), TargetFreeBytes: "1", TrackIds: ptr([]string{track.Id})}})
			awaitJob(t, e, j)
			if !f.runtime.Media.ActiveLease(ready.AssetId) {
				t.Fatal("active lease lost during eviction")
			}
			reader := e
			if reader.client == nil {
				reader = newEndpoint(t, f, ipc)
			}
			res, err := reader.client.Get(reader.base + ready.Lease.Url)
			if err != nil {
				t.Fatal("leased cache read failed")
			}
			data, err := io.ReadAll(res.Body)
			res.Body.Close()
			if err != nil || res.StatusCode != http.StatusOK || string(data) != string(body) {
				t.Fatal("eviction removed leased bytes")
			}
			httpResponseSchema(t, "readMedia", 200, "application/octet-stream")
		})
	}
}
