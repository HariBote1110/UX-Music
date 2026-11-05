package contracttest

import (
	"encoding/json"
	"testing"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/server"
)

func TestP4K3RevisionTransports(t *testing.T) {
	eachPhase2Transport(t, func(t *testing.T, tr transport) {
		f := phase2Fixture(t, server.APIRuntimeOptions{})
		e := newEndpoint(t, f, tr)
		id := newSession(t, e, "dev_contract", []string{"track_a", "track_b", "track_c"})
		g := attachFake(t, f, id, "eng_k3", e)
		job := invoke[api.Job](t, e, "createOfflinePlaybackPlan", map[string]any{"body": map[string]any{"sessionId": id, "targetDeviceId": "dev_contract", "targetKind": "iPhone", "source": map[string]any{"kind": "inlineTrackIds", "trackIds": []string{"track_a"}}, "engineProfile": api.EngineProfile{Kind: "iPhone", AcceptedProfiles: []string{"original"}, SupportedActions: []string{"prepare", "play", "pause", "stop", "activateOfflinePlan"}}}})
		job = awaitJob(t, e, job)
		if job.Result == nil {
			t.Fatal(job)
		}
		result, err := job.Result.AsOfflinePlanBuildResult()
		if err != nil {
			t.Fatal(err)
		}
		p := invoke[api.OfflinePlaybackPlan](t, e, "getOfflinePlaybackPlan", pathInput(result.PlanRef.Cursor, nil))
		es := invoke[api.OfflineManifestPage](t, e, "listOfflinePlanEntries", pathInput(p.PlanId, nil)).Items
		body := map[string]any{"planRevision": p.PlanRevision, "currentEntryId": p.InitialState.EntryId, "currentStateId": p.InitialState.StateId, "positionMs": 3001, "edits": []any{map[string]any{"kind": "append", "source": map[string]any{"kind": "inlineTrackIds", "trackIds": []string{"track_b"}}}}}
		request := pathInput(p.PlanId, body)
		response := e.call(t, "reviseOfflinePlaybackPlan", "k3-revision", jsonBytes(t, request))
		requireCode(t, response, "")
		var revised api.OfflinePlaybackPlan
		if err := json.Unmarshal(resultDTO(t, response.Result), &revised); err != nil {
			t.Fatal(err)
		}
		replay := e.call(t, "reviseOfflinePlaybackPlan", "k3-revision", jsonBytes(t, request))
		requireCode(t, replay, "")
		requireSame(t, "revision replay", resultDTO(t, response.Result), resultDTO(t, replay.Result))
		if revised.PlanId == p.PlanId || revised.InitialState.EntryId != p.InitialState.EntryId || revised.InitialState.PositionSeconds != 3.001 || revised.PreviousRestartThresholdMs != 3000 {
			t.Fatal(revised)
		}
		entries := invoke[api.OfflineManifestPage](t, e, "listOfflinePlanEntries", pathInput(revised.PlanId, nil)).Items
		if len(entries) != len(es)+1 || entries[0].EntryId != es[0].EntryId {
			t.Fatal(entries)
		}
		receipts := []api.AssetReceipt{}
		for _, entry := range entries {
			receipts = append(receipts, api.AssetReceipt{AssetId: entry.AssetId, Sha256: entry.Sha256, ByteSize: entry.ByteSize})
		}
		invoke[api.OfflinePlanTransferState](t, g.endpoint, "ackOfflinePlaybackPlan", pathInput(revised.PlanId, api.OfflinePlanAck{ManifestHash: revised.ManifestHash, ExecutionEpoch: revised.ExecutionEpoch, AssetReceipts: receipts}))
		invoke[api.CommandReceipt](t, e, "activateOfflinePlaybackPlan", pathInput(revised.PlanId, api.OfflinePlanActivate{ExpectedRevision: revised.PlanRevision, TargetDeviceId: revised.TargetDeviceId}))
		requireCode(t, e.call(t, "reviseOfflinePlaybackPlan", "k3-stale", jsonBytes(t, request)), "precondition_failed")
		invalid := pathInput(revised.PlanId, map[string]any{"planRevision": revised.PlanRevision, "currentEntryId": revised.InitialState.EntryId, "positionMs": 0, "edits": []any{map[string]any{"kind": "remove", "entryId": revised.InitialState.EntryId}}})
		requireCode(t, e.call(t, "reviseOfflinePlaybackPlan", "k3-remove-current", jsonBytes(t, invalid)), "invalid_request")
	})
}
