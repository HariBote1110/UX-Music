package offline

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
	api "ux-music-sidecar/api/generated/go"
)

// Regenerate fixtures from actual plan construction, without hand-written hashes.
func TestWriteP4K3Fixtures(t *testing.T) {
	if os.Getenv("UXM_UPDATE_FIXTURES") != "1" {
		t.Skip("fixture update disabled")
	}
	f := setup(t, 3)
	f.now = time.Date(2026, 11, 5, 0, 0, 0, 0, time.UTC)
	p := must(f.plan("iPhone"))
	body := revisionBody(p, "entry_0", `[{"kind":"insertNext","source":{"kind":"inlineTrackIds","trackIds":["track_1"]}},{"kind":"append","source":{"kind":"inlineTrackIds","trackIds":["track_2"]}},{"kind":"move","entryId":"entry_2","beforeEntryId":null},{"kind":"remove","entryId":"entry_1"}]`)
	body.CurrentStateId = pointer(p.InitialState.StateId)
	revised := must(revise(f, p, body))
	ts := must(f.service.transitions(f.ctx, revised.PlanId))
	values := map[string]any{
		"plan": revised, "state": revised.InitialState, "transition": ts[0], "action": api.OfflineAction("restart"),
		"revision": body, "insert": must(body.Edits[0].AsOfflinePlanInsert()), "move": must(body.Edits[2].AsOfflinePlanMove()), "remove": must(body.Edits[3].AsOfflinePlanRemove()),
		"edit-insert": body.Edits[0], "edit-append": body.Edits[1], "edit-move": body.Edits[2], "edit-remove": body.Edits[3],
		"path": api.ReviseOfflinePlaybackPlanPath{Id: p.PlanId}, "request": api.ReviseOfflinePlaybackPlanRequest{Path: api.ReviseOfflinePlaybackPlanPath{Id: p.PlanId}, Body: body},
		"response":  api.ReviseOfflinePlaybackPlanResponse{ApiMajor: 1, RequestId: "fixture-request", Operation: "reviseOfflinePlaybackPlan", Result: revised, SnapshotCursor: revised.PlanId, EventWatermark: "1"},
		"operation": api.OperationId("reviseOfflinePlaybackPlan"),
	}
	for name, value := range values {
		b := must(json.MarshalIndent(value, "", "  "))
		if err := os.WriteFile(filepath.Join("../../api/fixtures", "p4-k3-"+name+".json"), append(b, '\n'), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

// Regenerate the playback.transitioned reason fixtures from the generated Go types.
func TestWriteP4K4Fixtures(t *testing.T) {
	if os.Getenv("UXM_UPDATE_FIXTURES") != "1" {
		t.Skip("fixture update disabled")
	}
	values := map[string]any{
		"transitioned-set-output": api.PlaybackTransitioned{
			Kind: api.PlaybackTransitionedKindPlaybackTransitioned, SessionId: "session_fixture", AuthorityEpoch: "2",
			EntryId: pointer(api.QueueEntryId("entry_0")), Reason: api.PlaybackTransitionedReasonSetPlaybackOutput,
		},
		"transitioned-no-playable": api.PlaybackTransitioned{
			Kind: api.PlaybackTransitionedKindPlaybackTransitioned, SessionId: "session_fixture", AuthorityEpoch: "3",
			Reason: api.PlaybackTransitionedReasonNoPlayableEntries,
		},
	}
	for name, value := range values {
		b := must(json.MarshalIndent(value, "", "  "))
		if err := os.WriteFile(filepath.Join("../../api/fixtures", "p4-k4-"+name+".json"), append(b, '\n'), 0644); err != nil {
			t.Fatal(err)
		}
	}
}
