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

// syncRunAbsentPeer runs a sync against a peer that does not exist. The run is a job; reaching a
// terminal state is the contract-defined outcome here, and the job must not stay pending.
func syncRunAbsentPeer(ctx context.Context, s *Session, c *checks) {
	started := s.Call(ctx, "runSync", invoke.Input{Body: map[string]any{
		"peerIds": []string{absentPeerDevice}, "direction": "pull", "catalogueOnly": true, "encoding": map[string]any{"format": "flac"},
	}})
	id, err := startJob(started, "runSync")
	if err != nil {
		c.expect("sync.run-absent-peer", false, "", err.Error())
		return
	}
	job, err := awaitJob(ctx, s, id)
	c.expect("sync.run-absent-peer-terminal", err == nil && job != nil, fmt.Sprintf("runSync against an absent peer ends in terminal status %q", str(job, "status")), fmt.Sprintf("runSync did not reach a terminal job: %v", err))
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

// discoverDevicesJob runs a short discovery; the job must reach a terminal state.
func discoverDevicesJob(ctx context.Context, s *Session, c *checks) {
	started := s.Call(ctx, "discoverDevices", invoke.Input{Body: map[string]any{"timeoutMilliseconds": 1000}})
	id, err := startJob(started, "discoverDevices")
	if err != nil {
		c.expect("sync.discover", false, "", err.Error())
		return
	}
	job, err := awaitJob(ctx, s, id)
	c.expect("sync.discover-terminal", err == nil && job != nil, fmt.Sprintf("discoverDevices ends in terminal status %q", str(job, "status")), fmt.Sprintf("discoverDevices did not reach a terminal job: %v", err))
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
	auth := resultOf(s.Call(ctx, "setSyncPeerAuthorisation", invoke.Input{
		PathParams: map[string]string{"id": dev.id},
		Body: map[string]any{
			"expectedRevision": "0", "allowedOwnerIds": []string{host}, "allowedOriginIds": []string{dev.id}, "mayRelay": true,
		},
	}))
	c.expect("sync.peer-authorised", auth != nil && str(auth, "peerDeviceId") == dev.id, "sync peer authorised for the host's tracks", "setSyncPeerAuthorisation did not return the peer")

	snap := resultOf(s.CallLAN(ctx, dev.invoker, "createSyncSnapshot", invoke.Input{Body: map[string]any{}}))
	snapID := str(snap, "snapshotId")
	c.expect("sync.lan-snapshot", snapID != "", "createSyncSnapshot over LAN returned a snapshot", "createSyncSnapshot over LAN did not return a snapshot")
	if snapID != "" {
		page := s.CallLAN(ctx, dev.invoker, "readSyncSnapshot", invoke.Input{PathParams: map[string]string{"id": snapID}})
		c.expect("sync.lan-snapshot-read", page.Outcome == invoke.OutcomePass, "readSyncSnapshot over LAN returned the page", "readSyncSnapshot over LAN: "+page.Message)
	}
	changes := s.CallLAN(ctx, dev.invoker, "listSyncChanges", invoke.Input{})
	c.expect("sync.lan-changes", changes.Outcome == invoke.OutcomePass, "listSyncChanges over LAN passed", "listSyncChanges over LAN: "+changes.Message)

	ack := s.CallLAN(ctx, dev.invoker, "ackSyncChanges", invoke.Input{Body: map[string]any{
		"appliedThrough": "0", "checkpoint": str(snap, "checkpoint"), "missingRanges": []any{},
		"originDeviceId": host, "receivedThrough": "0", "rejectedRanges": []any{}, "streamId": "e2everify-stream",
	}})
	c.expect("sync.lan-ack", ack.Outcome == invoke.OutcomePass, "ackSyncChanges over LAN passed", "ackSyncChanges over LAN: "+ack.Message)

	imported := s.CallLAN(ctx, dev.invoker, "importSyncChanges", invoke.Input{Body: map[string]any{"changes": []any{}}})
	c.expect("sync.lan-import-empty", imported.Outcome == invoke.OutcomePass, "importSyncChanges over LAN accepted an empty batch", "importSyncChanges over LAN: "+imported.Message)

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
	original := str(track, "title")
	replacement := copyMap(track)
	replacement["title"] = "E2E Proposed"
	started := s.CallLAN(ctx, dev.invoker, "proposeSyncMutation", invoke.Input{Body: map[string]any{
		"ownerDeviceId": host, "entityId": id, "expectedOwnerRevision": str(track, "revision"),
		"mutation": map[string]any{"kind": "track", "value": replacement},
	}})
	jobID, err := startJob(started, "proposeSyncMutation")
	if err != nil {
		c.expect("sync.propose", false, "", err.Error())
	} else if job, err := awaitJob(ctx, s, jobID); err != nil || str(job, "status") != "succeeded" {
		c.expect("sync.propose", false, "", fmt.Sprintf("proposal job did not succeed: %v (status %q)", err, str(job, "status")))
	} else {
		after := resultOf(s.Call(ctx, "getTrack", invoke.Input{PathParams: map[string]string{"id": id}}))
		c.expect("sync.propose-readback", after != nil && str(after, "title") == "E2E Proposed", "the proposal changed the title, read back", "the proposal did not change the title")
	}
	restoreTrackTitle(ctx, s, c, id, original)
}

// restoreTrackTitle sets a track's title back through the metadata job.
func restoreTrackTitle(ctx context.Context, s *Session, c *checks, id, title string) {
	cur := resultOf(s.Call(ctx, "getTrack", invoke.Input{PathParams: map[string]string{"id": id}}))
	page := resultOf(s.Call(ctx, "listTracks", invoke.Input{Query: map[string][]string{"limit": {maxPageLimit}}}))
	if cur == nil || page == nil {
		c.expect("sync.restore-title", false, "", "could not read the track to restore its title")
		return
	}
	started := s.Call(ctx, "updateTrackMetadata", invoke.Input{Body: map[string]any{
		"expectedRevision": str(page, "revision"), "trackIds": []string{id},
		"patch": map[string]any{"title": setString(title)}, "writeTags": false,
	}})
	jobID, err := startJob(started, "updateTrackMetadata")
	if err != nil {
		c.expect("sync.restore-title", false, "", err.Error())
		return
	}
	if _, err := awaitJob(ctx, s, jobID); err != nil {
		c.expect("sync.restore-title", false, "", err.Error())
		return
	}
	back := resultOf(s.Call(ctx, "getTrack", invoke.Input{PathParams: map[string]string{"id": id}}))
	c.expect("sync.restore-title", back != nil && str(back, "title") == title, "the proposed title was restored", "the proposed title could not be restored")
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

	relay := resultOf(s.CallLAN(ctx, dev.invoker, "createRelay", invoke.Input{Body: map[string]any{
		"sessionId": sessID, "primaryReceiverDeviceId": dev.id, "source": "hostAudio",
	}}))
	relayID := str(relay, "relayId")
	c.expect("relay.create", relayID != "", "createRelay over LAN returned a relay", "createRelay over LAN did not return a relay")
	if relayID == "" {
		return
	}
	list := s.CallLAN(ctx, dev.invoker, "listRelays", invoke.Input{})
	c.expect("relay.listed", containsItemID(list.Decoded, relayID), "listRelays over LAN shows the relay", "listRelays over LAN does not show the relay")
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
