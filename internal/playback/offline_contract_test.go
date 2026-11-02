package playback

import (
	"encoding/json"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/storage"
)

func TestActivateOfflineExecutionModeContract(t *testing.T) {
	f := setup(t)
	s := f.playing()
	plan := api.OfflinePlaybackPlan{PlanId: "plan_contract", SessionId: s.SessionId, TargetDeviceId: s.TargetDeviceId, TargetKind: "iPhone", AuthorityEpoch: s.AuthorityEpoch, QueueRevision: s.QueueRevision, ExecutionEpoch: "1"}
	activated, err := f.c.ActivateOffline(f.ctx, f.call(), s.SessionId, plan, "1")
	if err != nil {
		t.Fatal(err)
	}
	if activated.ExecutionMode != "offlineExecuting" {
		t.Errorf("returned executionMode = %q, want offlineExecuting", activated.ExecutionMode)
	}

	snap := must(f.repo.Snapshot(f.ctx))
	defer snap.Close()
	raw, ok := snap.Get(storage.PlaybackSessions, s.SessionId)
	if err := snap.Err(); err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("activated session was not persisted")
	}
	var persisted api.PlaybackSession
	if err := json.Unmarshal(raw, &persisted); err != nil {
		t.Fatal(err)
	}
	if persisted.ExecutionMode != "offlineExecuting" {
		t.Errorf("persisted executionMode = %q, want offlineExecuting", persisted.ExecutionMode)
	}

	// Validate the actual entity using the schema assigned to its collection.
	spec, err := openapi3.NewLoader().LoadFromData(registry.Spec)
	if err != nil {
		t.Fatal(err)
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatal(err)
	}
	if err := spec.Components.Schemas[storage.Schemas[storage.PlaybackSessions]].Value.VisitJSON(value); err != nil {
		t.Errorf("persisted session violates its storage schema: %v", err)
	}
	position := f.runtime(s.SessionId).PositionSeconds
	rejectedPosition := 999.0
	ack := f.report(s.SessionId, api.EngineReport{Kind: "position", EngineInstanceId: *activated.EngineInstanceId, AuthorityEpoch: activated.AuthorityEpoch, DeviceSequence: "1", PositionSeconds: &rejectedPosition})
	if ack.ReportReceipts == nil || len(*ack.ReportReceipts) != 1 || (*ack.ReportReceipts)[0].Status != "rejected" {
		t.Fatalf("online position report was not rejected during offline execution: %+v", ack)
	}
	if f.runtime(s.SessionId).PositionSeconds != position {
		t.Fatal("online position report changed offline state")
	}

}
