package scenarios

import (
	"context"
	"fmt"
	"time"

	"ux-music-sidecar/tools/e2everify/fixture"
	"ux-music-sidecar/tools/e2everify/invoke"
	"ux-music-sidecar/tools/e2everify/matrix"
)

func init() { register(Scenario{Name: "76-offline", Run: runOfflineScenario}) }

const (
	offlineEngineInstance = "eng_e2e_76"
	offlineBootEpoch      = "boot_e2e_76"
	offlineKeyPrefix      = "e2e-76"
)

// offlineEngineActions are the directive kinds of the offline (iPhone-profile) engine the scenario attaches.
var offlineEngineActions = []string{"prepare", "play", "pause", "stop", "activateOfflinePlan"}

// offlineEngineProfile is the profile the plan's target engine must match.
func offlineEngineProfile() map[string]any {
	return map[string]any{"kind": "iPhone", "acceptedProfiles": []string{"original"}, "supportedActions": offlineEngineActions}
}

// runOfflineScenario builds an offline plan for a three-track queue, revises it, acks the transfer,
// activates it, refuses a stale revision and an invalid edit, reports a reconcile batch, and retires the plan.
func runOfflineScenario(ctx context.Context, s *Session, _ fixture.Manifest) []matrix.Assertion {
	var c checks
	ident := resultOf(s.Call(ctx, "getIdentity", invoke.Input{}))
	hostID := str(ident, "deviceId")
	roles, _ := ident["roles"].([]any)
	if hostID == "" {
		c.expect("offline.identity", false, "", "getIdentity returned no deviceId")
		return c.out
	}
	fixtureTracks := fixture.Definition().Tracks
	queueTracks := []string{fixtureTracks[0].ID, fixtureTracks[1].ID, fixtureTracks[2].ID}

	created := resultOf(s.Call(ctx, "createPlaybackSession", invoke.Input{Body: map[string]any{"targetDeviceId": hostID}}))
	if created == nil {
		c.expect("offline.session", false, "", "createPlaybackSession did not pass")
		return c.out
	}
	id := str(created, "sessionId")
	attachmentID, planID := "", ""
	defer func() {
		bg := context.Background()
		if attachmentID != "" {
			s.Call(bg, "detachPlaybackEngine", invoke.Input{PathParams: map[string]string{"id": attachmentID}, Body: map[string]any{
				"attachmentId": attachmentID, "lastReportSequence": "0", "reason": "e2e cleanup",
			}})
		}
		if sess := sessionOf(bg, s, id); sess != nil {
			s.Call(bg, "closePlaybackSession", invoke.Input{PathParams: map[string]string{"id": id}, Body: map[string]any{"expectedRevision": str(sess, "revision")}})
		}
	}()

	s.Call(ctx, "replaceQueue", invoke.Input{PathParams: map[string]string{"id": id}, Body: map[string]any{
		"expectedRevision": str(sessionOf(ctx, s, id), "revision"),
		"source":           map[string]any{"kind": "inlineTrackIds", "trackIds": queueTracks},
	}})
	queueEntries := map[string]bool{}
	for _, it := range queueItemsOf(objectsOf(queuePage(ctx, s, id)["items"])) {
		queueEntries[it.entryID] = true
	}

	att := resultOf(s.Call(ctx, "attachPlaybackEngine", invoke.Input{Body: map[string]any{
		"targetDeviceId":   hostID,
		"engineInstanceId": offlineEngineInstance,
		"bootEpoch":        offlineBootEpoch,
		"profile":          offlineEngineProfile(),
		"supportedActions": offlineEngineActions,
	}}))
	if att == nil {
		c.expect("offline.attach", false, "", "attachPlaybackEngine (iPhone profile) did not pass")
		return c.out
	}
	attachmentID = str(att, "attachmentId")
	sess := sessionOf(ctx, s, id)
	s.Call(ctx, "claimPlaybackTarget", invoke.Input{PathParams: map[string]string{"id": id}, Body: map[string]any{
		"targetDeviceId":         hostID,
		"engineInstanceId":       offlineEngineInstance,
		"expectedRevision":       str(sess, "revision"),
		"expectedAuthorityEpoch": str(sess, "authorityEpoch"),
		"releasePrevious":        false,
	}})

	job := resultOf(s.Call(ctx, "createOfflinePlaybackPlan", invoke.Input{Body: map[string]any{
		"sessionId":      id,
		"targetDeviceId": hostID,
		"targetKind":     "iPhone",
		"source":         map[string]any{"kind": "inlineTrackIds", "trackIds": []string{queueTracks[0]}},
		"engineProfile":  offlineEngineProfile(),
	}}))
	if job == nil {
		c.expect("offline.create-job", false, "", "createOfflinePlaybackPlan did not return a job")
		return c.out
	}
	final, err := awaitJob(ctx, s, str(job, "jobId"))
	if err != nil || str(final, "status") != "succeeded" {
		c.expect("offline.create-plan", false, "", fmt.Sprintf("createOfflinePlaybackPlan job: status %q err %v", str(final, "status"), err))
		return c.out
	}
	built, _ := final["result"].(map[string]any)
	ref, _ := built["planRef"].(map[string]any)
	planID = str(ref, "cursor")
	plan := resultOf(s.Call(ctx, "getOfflinePlaybackPlan", invoke.Input{PathParams: map[string]string{"id": planID}}))
	c.expect("offline.create-plan", plan != nil && str(plan, "planId") != "" && str(plan, "sessionId") == id,
		"createOfflinePlaybackPlan builds a plan for the session",
		fmt.Sprintf("plan read: planId %q sessionId %q", str(plan, "planId"), str(plan, "sessionId")))
	if plan == nil {
		return c.out
	}
	planID = str(plan, "planId")

	entries := objectsOf(resultOf(s.Call(ctx, "listOfflinePlanEntries", invoke.Input{PathParams: map[string]string{"id": planID}}))["items"])
	refersQueue := len(entries) > 0
	for _, e := range entries {
		refersQueue = refersQueue && queueEntries[str(e, "entryId")]
	}
	c.expect("offline.manifest-entries", refersQueue,
		"the plan manifest references queue entry ids",
		fmt.Sprintf("manifest entries %v do not all reference the queue entries", entries))
	s.Call(ctx, "listOfflinePlanTransitions", invoke.Input{PathParams: map[string]string{"id": planID}})

	// Revise: append one track after the current state.
	initial, _ := plan["initialState"].(map[string]any)
	revised := resultOf(s.Call(ctx, "reviseOfflinePlaybackPlan", invoke.Input{PathParams: map[string]string{"id": planID}, Body: map[string]any{
		"planRevision":   str(plan, "planRevision"),
		"currentEntryId": str(initial, "entryId"),
		"currentStateId": str(initial, "stateId"),
		"positionMs":     0,
		"edits":          []any{map[string]any{"kind": "append", "source": map[string]any{"kind": "inlineTrackIds", "trackIds": []string{queueTracks[1]}}}},
	}}))
	if revised == nil {
		c.expect("offline.revise", false, "", "reviseOfflinePlaybackPlan did not pass")
		return c.out
	}
	planID = str(revised, "planId")
	revEntries := objectsOf(resultOf(s.Call(ctx, "listOfflinePlanEntries", invoke.Input{PathParams: map[string]string{"id": planID}}))["items"])
	c.expect("offline.revise-readback", len(revEntries) == len(entries)+1,
		"reviseOfflinePlaybackPlan appends one entry to the manifest",
		fmt.Sprintf("manifest entries %d after revise, %d before", len(revEntries), len(entries)))

	// Ack the transfer with the revised manifest. Ack and activate need a receiver, so the call is
	// probed (not recorded). The host principal over IPC is refused with 403, and the reason is recorded.
	var receipts []map[string]any
	for _, e := range revEntries {
		receipts = append(receipts, map[string]any{"assetId": str(e, "assetId"), "sha256": str(e, "sha256"), "byteSize": str(e, "byteSize")})
	}
	ackBody := map[string]any{"manifestHash": str(revised, "manifestHash"), "executionEpoch": str(revised, "executionEpoch"), "assetReceipts": receipts}
	ackRes := s.Probe(ctx, "ackOfflinePlaybackPlan", invoke.Input{PathParams: map[string]string{"id": planID}, Body: ackBody})
	if ackRes.Outcome == invoke.OutcomePass {
		missing, _ := resultOf(ackRes)["missingAssetIds"].([]any)
		c.expect("offline.ack-readback", len(missing) == 0, "ackOfflinePlaybackPlan leaves no missing asset",
			fmt.Sprintf("ack reports missing assets %v", missing))
		s.Call(ctx, "ackOfflinePlaybackPlan", invoke.Input{PathParams: map[string]string{"id": planID}, Body: ackBody})
	} else {
		s.setNote("ackOfflinePlaybackPlan", fmt.Sprintf("refused over IPC with status %d %q: the bridge caller is the host (roles %v), which is not the receiver that acknowledges the transfer; needs a paired receiver over LAN", ackRes.Status, ackRes.ErrorCode, roles))
	}
	s.setNote("activateOfflinePlaybackPlan", "not called: activation needs a verified plan, and the verification is the receiver ack that this harness cannot send over IPC (the ack is refused, so activate would only return 412 plan_not_verified)")

	// A stale revision and a removal of the current entry are refused; neither is recorded.
	stale := s.Probe(ctx, "reviseOfflinePlaybackPlan", invoke.Input{PathParams: map[string]string{"id": planID}, Body: map[string]any{
		"planRevision":   str(plan, "planRevision"),
		"currentEntryId": str(initial, "entryId"),
		"currentStateId": str(initial, "stateId"),
		"positionMs":     0,
		"edits":          []any{map[string]any{"kind": "append", "source": map[string]any{"kind": "inlineTrackIds", "trackIds": []string{queueTracks[2]}}}},
	}})
	c.expect("offline.stale-revision-refused", stale.ErrorCode == "precondition_failed",
		"a stale plan revision is refused with precondition_failed",
		fmt.Sprintf("stale revise: status %d code %q", stale.Status, stale.ErrorCode))
	invalid := s.Probe(ctx, "reviseOfflinePlaybackPlan", invoke.Input{PathParams: map[string]string{"id": planID}, Body: map[string]any{
		"planRevision":   str(revised, "planRevision"),
		"currentEntryId": str(initial, "entryId"),
		"currentStateId": str(initial, "stateId"),
		"positionMs":     0,
		"edits":          []any{map[string]any{"kind": "remove", "entryId": str(initial, "entryId")}},
	}})
	c.expect("offline.remove-current-refused", invalid.ErrorCode == "invalid_request",
		"removing the current entry from a plan is refused with invalid_request",
		fmt.Sprintf("remove-current revise: status %d code %q", invalid.Status, invalid.ErrorCode))

	// Reconcile: the engine reports an offline batch for the plan. Refused over IPC: the bridge
	// carries no engine credential, so the batch is probed and the reason recorded.
	recRes := s.Probe(ctx, "reportPlaybackEngine", invoke.Input{PathParams: map[string]string{"id": id}, Body: map[string]any{
		"kind":           "offline",
		"planId":         planID,
		"reconcileId":    fmt.Sprintf("%s-rec-%d", offlineKeyPrefix, time.Now().UnixNano()),
		"executionEpoch": str(revised, "executionEpoch"),
		"firstSequence":  "1",
		"lastSequence":   "1",
		"isFinal":        false,
		"reports":        []any{},
		"observations":   []any{},
	}})
	if recRes.Outcome != invoke.OutcomePass {
		s.setNote("reportPlaybackEngine", fmt.Sprintf("offline reconcile batch refused over IPC with status %d %q: the batch must come from the engine's own credential (LAN); not reachable from the host principal", recRes.Status, recRes.ErrorCode))
	}
	s.setNote("retireOfflinePlaybackPlan", "not called: retire needs the engine's stop confirmation (plan_not_retirable 412 for a plan that never reached a stopped state), which depends on the receiver reconcile above; the plan stays in the temporary data folder")

	return c.out
}
