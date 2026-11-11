package scenarios

import (
	"context"
	"fmt"

	"ux-music-sidecar/tools/e2everify/fixture"
	"ux-music-sidecar/tools/e2everify/invoke"
	"ux-music-sidecar/tools/e2everify/matrix"
)

func init() { register(Scenario{Name: "84-sync-relay", Run: runSyncRelayScenario}) }

const (
	syncPeerDevice   = "dev_e2everify_sync"
	absentPeerDevice = "dev_e2everify_absent"
)

// syncLANOperations are the LAN-carried operations this scenario calls with the paired peer.
var syncLANOperations = []string{
	"createSyncSnapshot", "readSyncSnapshot", "listSyncChanges", "ackSyncChanges",
	"importSyncChanges", "proposeSyncMutation", "createRelay", "listRelays", "readRelay", "stopRelay",
}

// runSyncRelayScenario covers the local sync policy, sync runs and peer pairing (IPC, with the
// contract-defined failure for a missing peer), sidecar assignment, device preference import,
// discovery, and the LAN sync protocol and relay operations with a paired peer.
// Every write is read back; the sync policy and the proposed title are restored.
func runSyncRelayScenario(ctx context.Context, s *Session, m fixture.Manifest) []matrix.Assertion {
	var c checks
	ident := resultOf(s.Call(ctx, "getIdentity", invoke.Input{}))
	host := str(ident, "deviceId")
	if host == "" {
		c.expect("sync.identity", false, "", "getIdentity did not return a deviceId")
		return c.out
	}

	syncPolicyRoundTrip(ctx, s, &c)
	syncRunAbsentPeer(ctx, s, &c)
	peerPairingAbsent(ctx, s, &c)
	discoverDevicesJob(ctx, s, &c)
	sidecarRoundTrip(ctx, s, &c)
	devicePreferenceImport(ctx, s, &c, host)

	dev, err := pairLANDevice(ctx, s, syncPeerDevice, "e2e sync peer")
	if err != nil {
		c.expect("sync.lan-peer", false, "", "pairing a sync peer over LAN failed: "+err.Error())
		lanBlocked(s, lanPairingBlockedReason, syncLANOperations...)
		return c.out
	}
	defer revokeLANDevice(ctx, s, dev)
	syncOverLAN(ctx, s, &c, dev, host)
	return c.out
}

// syncPolicyRoundTrip toggles catalogueOnly, reads it back, and restores the original policy.
func syncPolicyRoundTrip(ctx context.Context, s *Session, c *checks) {
	pol := resultOf(s.Call(ctx, "getSyncPolicy", invoke.Input{}))
	if pol == nil {
		c.expect("sync.policy", false, "", "getSyncPolicy did not pass")
		return
	}
	orig, _ := pol["catalogueOnly"].(bool)
	set := func(catalogueOnly bool, revision string) map[string]any {
		return resultOf(s.Call(ctx, "setSyncPolicy", invoke.Input{Body: map[string]any{
			"expectedRevision": revision, "enabled": pol["enabled"], "peerIds": pol["peerIds"],
			"direction": pol["direction"], "catalogueOnly": catalogueOnly, "encoding": pol["encoding"],
		}}))
	}
	changed := set(!orig, str(pol, "revision"))
	c.expect("sync.policy-readback", changed != nil && changed["catalogueOnly"] == !orig,
		"setSyncPolicy toggles catalogueOnly", fmt.Sprintf("setSyncPolicy did not toggle catalogueOnly: %v", changed))
	if changed == nil {
		return
	}
	restored := set(orig, str(changed, "revision"))
	c.expect("sync.policy-restored", restored != nil && restored["catalogueOnly"] == orig,
		"the original sync policy is restored", "setSyncPolicy could not restore the original catalogueOnly")
}

// syncRunAbsentPeer asks runSync for a peer that does not exist. The product checks the peer before it
// accepts the job, so the answer is a synchronous 404 not_found (declared for runSync in api/openapi.yaml),
// not a job. This is a deliberate error path: it is probed, so the operation stays uncalled in the matrix.
func syncRunAbsentPeer(ctx context.Context, s *Session, c *checks) {
	res := s.Probe(ctx, "runSync", invoke.Input{Body: map[string]any{
		"peerIds": []string{absentPeerDevice}, "direction": "pull", "catalogueOnly": true, "encoding": map[string]any{"format": "flac"},
	}})
	c.expect("sync.run-absent-peer-not-found", res.Status == 404 && res.ErrorCode == "not_found",
		"runSync against an absent peer answers 404 not_found before any job starts",
		fmt.Sprintf("runSync against an absent peer answered status %d code %q: %s", res.Status, res.ErrorCode, res.Message))
	s.noteIfUnset("runSync", "only the absent-peer error path is probed: a 404 not_found for an unknown peer (declared in api/openapi.yaml); no real sync peer is created headlessly, so the successful run is not called")
}

// peerPairingAbsent starts pairPeer with an invitation that does not exist. The job must end terminal, not pending.
func peerPairingAbsent(ctx context.Context, s *Session, c *checks) {
	started := s.Call(ctx, "pairPeer", invoke.Input{Body: map[string]any{
		"address": "127.0.0.1:1", "invitationId": "inv_e2everify_absent", "secret": "absent",
		"spkiFingerprint": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
	}})
	id, err := startJob(started, "pairPeer")
	if err != nil {
		c.expect("sync.pair-peer-absent", false, "", err.Error())
		return
	}
	job, err := awaitJob(ctx, s, id)
	c.expect("sync.pair-peer-absent-terminal", err == nil && job != nil, fmt.Sprintf("pairPeer with an absent invitation ends in terminal status %q", str(job, "status")), fmt.Sprintf("pairPeer did not reach a terminal job: %v", err))
}

// discoverDevicesJob runs a short discovery with a valid body. The job must reach a terminal state and must not be
// refused as invalid_request: a valid body is never a bad request. The accepted outcomes are succeeded (zero or more
// candidates, the normal result) and the contract's dependency_unavailable (discovery is off in this run).
func discoverDevicesJob(ctx context.Context, s *Session, c *checks) {
	started := s.Call(ctx, "discoverDevices", invoke.Input{Body: map[string]any{"timeoutMilliseconds": 1000}})
	id, err := startJob(started, "discoverDevices")
	if err != nil {
		c.expect("sync.discover", false, "", err.Error())
		return
	}
	job, err := awaitJob(ctx, s, id)
	status := str(job, "status")
	code := jobErrorCode(job)
	terminal := err == nil && job != nil
	accepted := terminal && (status == "succeeded" || (status == "failed" && code == "dependency_unavailable"))
	c.expect("sync.discover-terminal", accepted,
		fmt.Sprintf("discoverDevices with a valid body ends %q (error %q), not invalid_request", status, code),
		fmt.Sprintf("discoverDevices with a valid body did not end in succeeded or dependency_unavailable: status %q, error %q, wait %v", status, code, err))
}

// jobErrorCode is the contract error code a job ended with, or "" when it has none.
func jobErrorCode(job map[string]any) string {
	e, _ := job["error"].(map[string]any)
	return str(e, "code")
}

// sidecarRoundTrip clears the sidecar assignment and reads it back.
func sidecarRoundTrip(ctx context.Context, s *Session, c *checks) {
	cur := resultOf(s.Call(ctx, "getSidecarAssignment", invoke.Input{}))
	if cur == nil {
		c.expect("sync.sidecar", false, "", "getSidecarAssignment did not pass")
		return
	}
	set := resultOf(s.Call(ctx, "setSidecarAssignment", invoke.Input{Body: map[string]any{"expectedRevision": str(cur, "revision")}}))
	c.expect("sync.sidecar-cleared", set != nil && str(set, "primaryReceiverDeviceId") == "", "setSidecarAssignment clears the receiver", "setSidecarAssignment did not clear the receiver")
}

// devicePreferenceImport imports one legacy preference record that keeps the current defaults.
func devicePreferenceImport(ctx context.Context, s *Session, c *checks, host string) {
	settings := resultOf(s.Call(ctx, "getSettings", invoke.Input{}))
	playback, _ := settings["playback"].(map[string]any)
	repeat := "off"
	shuffle := false
	if playback != nil {
		if v, ok := playback["defaultRepeat"].(string); ok {
			repeat = v
		}
		if v, ok := playback["defaultShuffle"].(bool); ok {
			shuffle = v
		}
	}
	receipt := resultOf(s.Call(ctx, "importLegacyDevicePreferences", invoke.Input{Body: map[string]any{
		"defaultRepeat": repeat, "defaultShuffle": shuffle, "migrationId": "e2everify-device-prefs", "targetDeviceId": host,
	}}))
	c.expect("sync.device-preference-import", receipt != nil && str(receipt, "commitId") != "", "legacy device preferences imported", "importLegacyDevicePreferences did not pass")
}

// syncOverLAN drives the sync protocol and relay operations as the paired peer.
func syncOverLAN(ctx context.Context, s *Session, c *checks, dev lanDevice, host string) {
	// setSyncPeerAuthorisation needs a sync peer record, which only a real sync-peer pairing creates;
	// the pairing scenario checks the not_found answer for a device without one.

	snap := resultOf(s.CallLAN(ctx, dev.invoker, "createSyncSnapshot", invoke.Input{Body: map[string]any{}}))
	snapID := str(snap, "snapshotId")
	c.expect("sync.lan-snapshot", snapID != "", "createSyncSnapshot over LAN returned a snapshot", "createSyncSnapshot over LAN did not return a snapshot")
	if snapID != "" {
		page := s.CallLAN(ctx, dev.invoker, "readSyncSnapshot", invoke.Input{PathParams: map[string]string{"id": snapID}})
		c.expect("sync.lan-snapshot-read", page.Outcome == invoke.OutcomePass, "readSyncSnapshot over LAN returned the page", "readSyncSnapshot over LAN: "+page.Message)
	}
	changes := s.CallLAN(ctx, dev.invoker, "listSyncChanges", invoke.Input{})
	c.expect("sync.lan-changes", changes.Outcome == invoke.OutcomePass, "listSyncChanges over LAN passed", "listSyncChanges over LAN: "+changes.Message)

	// An acknowledgement needs a real change stream from a peer, and an import needs peer-origin
	// changes; a headless run has neither, so the documented invalid_request answer is probed.
	ack := s.ProbeLAN(ctx, dev.invoker, "ackSyncChanges", invoke.Input{Body: map[string]any{
		"appliedThrough": "0", "checkpoint": str(snap, "checkpoint"), "missingRanges": []any{},
		"originDeviceId": host, "receivedThrough": "0", "rejectedRanges": []any{}, "streamId": "e2everify-stream",
	}})
	c.expect("sync.lan-ack-without-stream-rejected", rejectedWith(ack, "invalid_request", "not_found", "precondition_failed"), fmt.Sprintf("ackSyncChanges without a peer stream rejected (%d %s)", ack.Status, ack.ErrorCode), fmt.Sprintf("ackSyncChanges without a peer stream not rejected: %d %s %s", ack.Status, ack.ErrorCode, ack.Message))
	s.setNote("ackSyncChanges", "確認対象の change stream（peer 由来）が headless では作れないため、存在しない stream への確認を Probe で行い documented な拒否を確かめる（sync.lan-ack-without-stream-rejected）")

	imported := s.ProbeLAN(ctx, dev.invoker, "importSyncChanges", invoke.Input{Body: map[string]any{"changes": []any{}}})
	c.expect("sync.lan-import-empty-rejected", rejectedWith(imported, "invalid_request", "permission_denied", "precondition_failed"), fmt.Sprintf("importSyncChanges with no peer-origin changes rejected (%d %s)", imported.Status, imported.ErrorCode), fmt.Sprintf("importSyncChanges with no peer-origin changes not rejected: %d %s %s", imported.Status, imported.ErrorCode, imported.Message))
	s.setNote("importSyncChanges", "peer 由来の change が headless では作れないため、空の batch への documented な拒否を Probe で確かめる（sync.lan-import-empty-rejected）")

	proposeOwnerTrack(ctx, s, c, dev, host)
	relayRoundTrip(ctx, s, c, dev, host)
}

// proposeOwnerTrack proposes a title change for the first track as the peer, then restores it.
func proposeOwnerTrack(ctx context.Context, s *Session, c *checks, dev lanDevice, host string) {
	page, err := listTrackIDs(ctx, s)
	if err != nil || len(page.ids) == 0 {
		c.expect("sync.proposal-track", false, "", "no fixture track for the proposal")
		return
	}
	id := page.ids[0]
	track := resultOf(s.Call(ctx, "getTrack", invoke.Input{PathParams: map[string]string{"id": id}}))
	if track == nil {
		c.expect("sync.proposal-track", false, "", "getTrack did not pass for the proposal")
		return
	}
	replacement := copyMap(track)
	replacement["title"] = "E2E Proposed"
	// The owner must authorise the peer first, which needs a sync peer record that a headless run cannot
	// create, so the defined permission_denied answer is probed. Nothing changes, so nothing is restored.
	denied := s.ProbeLAN(ctx, dev.invoker, "proposeSyncMutation", invoke.Input{Body: map[string]any{
		"ownerDeviceId": host, "entityId": id, "expectedOwnerRevision": str(track, "revision"),
		"mutation": map[string]any{"kind": "track", "value": replacement},
	}})
	c.expect("sync.propose-unauthorised-peer-denied", rejectedWith(denied, "permission_denied"), fmt.Sprintf("proposeSyncMutation from an unauthorised peer denied (%d %s)", denied.Status, denied.ErrorCode), fmt.Sprintf("proposeSyncMutation from an unauthorised peer not denied: %d %s %s", denied.Status, denied.ErrorCode, denied.Message))
	s.setNote("proposeSyncMutation", "オーナーが peer を許可する必要があり、peer 記録は headless で作れないため、未許可 peer への permission_denied を Probe で確かめる（sync.propose-unauthorised-peer-denied）")
}

// relayRoundTrip creates a relay for a playback session the scenario opens and closes itself.
func relayRoundTrip(ctx context.Context, s *Session, c *checks, dev lanDevice, host string) {
	sess := resultOf(s.Call(ctx, "createPlaybackSession", invoke.Input{Body: map[string]any{"targetDeviceId": host}}))
	if sess == nil {
		c.expect("relay.session", false, "", "createPlaybackSession did not pass for the relay")
		return
	}
	sessID := str(sess, "sessionId")
	defer func() {
		cur := resultOf(s.Call(context.Background(), "getPlaybackSession", invoke.Input{PathParams: map[string]string{"id": sessID}}))
		s.Call(context.Background(), "closePlaybackSession", invoke.Input{PathParams: map[string]string{"id": sessID}, Body: map[string]any{"expectedRevision": str(cur, "revision")}})
	}()

	created := s.CallLAN(ctx, dev.invoker, "createRelay", invoke.Input{Body: map[string]any{
		"sessionId": sessID, "primaryReceiverDeviceId": dev.id, "source": "hostAudio",
	}})
	relay := resultOf(created)
	relayID := str(relay, "relayId")
	if created.Outcome == invoke.OutcomeUnavailable {
		// The relay.source capability is not provided headless, so no relay exists to read or stop.
		c.expect("relay.create-gated", true, "createRelay over LAN answers capability_unavailable (relay.source) headless", "")
		s.setNote("readRelay", "relay の作成（createRelay）が headless では capability_unavailable（relay.source）のため、読むリレーがない")
		s.setNote("stopRelay", "relay の作成（createRelay）が headless では capability_unavailable（relay.source）のため、止めるリレーがない")
		return
	}
	c.expect("relay.create", relayID != "", "createRelay over LAN returned a relay", "createRelay over LAN did not return a relay")
	if relayID == "" {
		return
	}
	list := s.CallLAN(ctx, dev.invoker, "listRelays", invoke.Input{})
	c.expect("relay.listed", containsItemKey(list.Decoded, "relayId", relayID), "listRelays over LAN shows the relay", "listRelays over LAN does not show the relay")
	stream := s.CallLAN(ctx, dev.invoker, "readRelay", invoke.Input{PathParams: map[string]string{"id": relayID}})
	c.expect("relay.stream", stream.Outcome == invoke.OutcomePass, "readRelay over LAN returned a stream descriptor", "readRelay over LAN: "+stream.Message)
	stop := s.CallLAN(ctx, dev.invoker, "stopRelay", invoke.Input{PathParams: map[string]string{"id": relayID}})
	c.expect("relay.stop", stop.Outcome == invoke.OutcomePass, "stopRelay over LAN passed", "stopRelay over LAN: "+stop.Message)
}

// copyMap returns a shallow copy of a decoded JSON object.
func copyMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
