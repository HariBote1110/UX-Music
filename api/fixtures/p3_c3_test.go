package fixtures_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	api "ux-music-sidecar/api/generated/go"
)

func TestP3C3SchemaRoundTrip(t *testing.T) {
	d, err := openapi3.NewLoader().LoadFromFile(filepath.Join("..", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err = d.Validate(context.Background()); err != nil {
		t.Fatal(err)
	}
	pin := sha256.Sum256([]byte("p3-c3-public-key"))
	fingerprint := base64.RawURLEncoding.EncodeToString(pin[:])
	watermark := map[string]any{"originDeviceId": "dev_origin", "sequence": "17"}
	release := map[string]any{"releaseId": "release_test", "title": "Album", "artist": "Artist", "year": float64(2026), "trackCount": float64(2), "provider": "test"}
	thumbnail := map[string]any{"url": "https://i.ytimg.com/vi/video/default.jpg", "width": float64(120), "height": float64(90)}
	networkInterface := map[string]any{"name": "en0", "addresses": []any{"192.0.2.1"}}
	networkPeer := map[string]any{"deviceId": "dev_peer", "addresses": []any{"192.0.2.2"}, "spkiFingerprint": fingerprint, "reachable": true, "lastSeenAt": "2026-11-03T00:00:00Z"}
	target := map[string]any{"storageId": "storage_test", "folderEntryId": "entry_test"}
	transfer := map[string]any{"kind": "syncTransferItemResult", "peerDeviceId": "dev_peer", "direction": "pull", "imported": float64(2), "deferred": float64(1), "rejected": float64(1), "pauseReason": "peerUnreachable", "rejections": []any{map[string]any{"entityId": "trk_test", "code": "permission_denied"}}}
	proposal := map[string]any{"kind": "syncProposalItemResult", "entityId": "trk_test", "appliedOwnerRevision": "2", "cancelOutcome": "tooLate"}
	metadata := map[string]any{"artistText": "Artist", "albumArtistText": "Artist", "genreText": "", "composerText": "", "genres": []any{}, "composers": []any{}, "originalTechnicalMetadata": map[string]any{"format": "wav", "formatLabel": "CD-DA"}}
	track := map[string]any{"trackNumber": float64(1), "durationSeconds": float64(60), "title": "Song", "metadata": metadata}
	lease := map[string]any{"leaseId": "lease_test", "expiresAt": "2026-11-03T00:05:00Z", "ttlSeconds": float64(300), "url": "/v1/relays/relay_test/stream?lease=opaque", "renewable": true, "assetId": "asset_test", "renditionId": "live", "subjectDeviceId": "dev_peer", "credentialGeneration": "1", "etag": "etag"}
	cases := []struct {
		name  string
		value map[string]any
		model func() any
	}{
		{"NetworkStatus", map[string]any{"revision": "1", "addresses": []any{}, "port": float64(443), "tlsRequired": true, "spkiFingerprint": fingerprint, "interfaces": []any{networkInterface}, "peers": []any{networkPeer}}, func() any { return &api.NetworkStatus{} }},
		{"NetworkInterface", networkInterface, func() any { return &api.NetworkInterface{} }},
		{"NetworkPeer", networkPeer, func() any { return &api.NetworkPeer{} }},
		{"SidecarAssignmentSet", map[string]any{"expectedRevision": "1"}, func() any { return &api.SidecarAssignmentSet{} }},
		{"SidecarAssignment", map[string]any{"revision": "1"}, func() any { return &api.SidecarAssignment{} }},
		{"SidecarAssignmentRecord", map[string]any{"revision": "1"}, func() any { return &api.SidecarAssignmentRecord{} }},
		{"YouTubeThumbnail", thumbnail, func() any { return &api.YouTubeThumbnail{} }},
		{"YouTubeResolutionResult", map[string]any{"kind": "youTubeResolutionResult", "videoId": "video", "title": "Video", "canonicalUrl": "https://www.youtube.com/watch?v=video", "captions": []any{}, "thumbnails": []any{thumbnail}}, func() any { return &api.YouTubeResolutionResult{} }},
		{"Dependency", map[string]any{"name": "ffmpeg", "available": false, "problem": "probeFailed"}, func() any { return &api.Dependency{} }},
		{"MtpTransferTarget", target, func() any { return &api.MtpTransferTarget{} }},
		{"MtpTransferPlanCreate", map[string]any{"sessionId": "session_test", "direction": "upload", "trackIds": []any{"trk_test"}, "target": target, "preserveHierarchy": true, "duplicatePolicy": "rename"}, func() any { return &api.MtpTransferPlanCreate{} }},
		{"MtpPlanItemResult", map[string]any{"kind": "mtpPlanItemResult", "unmatchedReason": "missingLocalFile", "duplicateReason": "alreadyOnDevice"}, func() any { return &api.MtpPlanItemResult{} }},
		{"ListMtpStoragesQuery", map[string]any{"limit": float64(100), "cursor": "opaque", "snapshotRevision": "1"}, func() any { return &api.ListMtpStoragesQuery{} }},
		{"MtpStorageQuery", map[string]any{"limit": float64(100), "cursor": "opaque", "snapshotRevision": "1"}, func() any { return &api.MtpStorageQuery{} }},
		{"ListMtpStoragesRequest", map[string]any{"path": map[string]any{"id": "session_test"}, "query": map[string]any{"limit": float64(100)}}, func() any { return &api.ListMtpStoragesRequest{} }},
		{"DiscRelease", release, func() any { return &api.DiscRelease{} }},
		{"DiscMetadataSearchResult", map[string]any{"kind": "discMetadataSearchResult", "releases": []any{release}, "providers": []any{"test"}, "errors": []any{}}, func() any { return &api.DiscMetadataSearchResult{} }},
		{"DiscMetadata", map[string]any{"releaseId": "release_test", "title": "Album", "revision": "1", "tracks": []any{track}}, func() any { return &api.DiscMetadata{} }},
		{"DiscTrack", track, func() any { return &api.DiscTrack{} }},
		{"FileSelection", map[string]any{"status": "timedOut", "grants": []any{}}, func() any { return &api.FileSelection{} }},
		{"SyncCheckpointRecord", map[string]any{"checkpointId": "checkpoint_test", "peerDeviceId": "dev_peer", "revision": "1", "createdAt": "2026-11-03T00:00:00Z", "expiresAt": "2026-11-03T00:15:00Z", "pageCount": float64(0), "kind": "pullCursor", "cursor": "opaque", "direction": "pull"}, func() any { return &api.SyncCheckpointRecord{} }},
		{"OriginWatermark", watermark, func() any { return &api.OriginWatermark{} }},
		{"SyncSnapshot", map[string]any{"snapshotId": "snapshot_test", "checkpoint": "opaque", "ownerWatermarks": []any{}, "originWatermarks": []any{watermark}, "expiresAt": "2026-11-03T00:15:00Z"}, func() any { return &api.SyncSnapshot{} }},
		{"SyncSnapshotPage", map[string]any{"items": []any{}, "revision": "1", "eventWatermark": "17", "snapshotCursor": "opaque", "snapshotId": "snapshot_test", "checkpoint": "opaque", "ownerWatermarks": []any{}, "originWatermarks": []any{watermark}}, func() any { return &api.SyncSnapshotPage{} }},
		{"SyncRunResult", map[string]any{"kind": "syncRunResult", "pauseReason": "peerUnreachable", "resumable": true, "transfersRef": map[string]any{"cursor": "opaque", "resource": "/jobs/job_test/items", "snapshotRevision": "1"}}, func() any { return &api.SyncRunResult{} }},
		{"SyncTransferItemResult", transfer, func() any { return &api.SyncTransferItemResult{} }},
		{"SyncProposalItemResult", proposal, func() any { return &api.SyncProposalItemResult{} }},
		{"JobItemResult", transfer, func() any { return &api.JobItemResult{} }},
		{"JobItemResult", proposal, func() any { return &api.JobItemResult{} }},
		{"RelayStreamDescriptor", map[string]any{"relayId": "relay_test", "generation": "1", "contentType": "audio/aac", "lease": lease}, func() any { return &api.RelayStreamDescriptor{} }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			schema := d.Components.Schemas[c.name].Value
			if e := schema.VisitJSON(c.value); e != nil {
				t.Fatal(e)
			}
			raw, e := json.Marshal(c.value)
			if e != nil {
				t.Fatal(e)
			}
			dto := c.model()
			if e = json.Unmarshal(raw, dto); e != nil {
				t.Fatal(e)
			}
			encoded, e := json.Marshal(dto)
			if e != nil {
				t.Fatal(e)
			}
			var got any
			if e = json.Unmarshal(encoded, &got); e != nil {
				t.Fatal(e)
			}
			if !reflect.DeepEqual(got, c.value) {
				t.Fatalf("round trip changed fields:\n got %s\nwant %s", encoded, raw)
			}
			if e = schema.VisitJSON(got); e != nil {
				t.Fatal(e)
			}
		})
	}
}
