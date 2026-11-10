package scenarios

import (
	"context"
	"fmt"
	"strings"

	"ux-music-sidecar/tools/e2everify/fixture"
	"ux-music-sidecar/tools/e2everify/invoke"
	"ux-music-sidecar/tools/e2everify/matrix"
)

func init() { register(Scenario{Name: "80-pairing", Run: runPairingScenario}) }

// Candidate device ids. Each is paired once and revoked before the scenario ends.
const (
	pairDeviceA = "dev_e2everify_pair_a"
	pairDeviceB = "dev_e2everify_pair_b"
	pairDeviceC = "dev_e2everify_pair_c"
)

// runPairingScenario has two parts. The LAN part pairs device A by QR invitation over LAN, checks
// the pin and the Bearer rules, rotates its credential and revokes it. The IPC part runs the code
// session flow (start, approve, confirm), a rejected session, invitation list, get and cancel,
// device rename and revocation; the bridge transport carries all of these. Every paired device
// is revoked, so the device count returns to the baseline. If LAN pairing does not pass, the LAN
// operations are recorded with a note and the IPC part still runs.
func runPairingScenario(ctx context.Context, s *Session, m fixture.Manifest) []matrix.Assertion {
	var c checks
	tracks, err := listTrackIDs(ctx, s)
	if err != nil {
		c.expect("pairing.tracks", false, "", "listTracks over IPC failed: "+err.Error())
		return c.out
	}

	paired := []string{}
	if _, ok := pairOverLAN(ctx, s, &c, tracks); ok {
		paired = append(paired, pairDeviceA)
	} else {
		lanBlocked(s, lanPairingBlockedReason, "rotateCredential")
	}

	bID, sessionOK := pairCodeSession(ctx, s, &c)
	if sessionOK {
		paired = append(paired, bID)
	}
	rejectSession(ctx, s, &c)
	manageDevices(ctx, s, &c, paired, bID)
	return c.out
}

// pairOverLAN runs the QR invitation over LAN for device A. It returns the paired device when
// the redeem passes, and records the pin, the Bearer and the unauthenticated checks on the way.
func pairOverLAN(ctx context.Context, s *Session, c *checks, tracks trackPage) (*lanDevice, bool) {
	invA := resultOf(s.Call(ctx, "createPairingInvitation", invoke.Input{Body: map[string]any{
		"mode": "qr", "grantedScopes": lanScopes, "candidate": candidateBody(pairDeviceA, "e2e receiver A"),
	}}))
	if invA == nil {
		c.expect("pairing.invitation", false, "", "createPairingInvitation did not pass")
		return nil, false
	}
	invAID, secretA, pin := str(invA, "invitationId"), str(invA, "secret"), str(invA, "spkiFingerprint")
	c.expect("pairing.invitation-carries-secret-and-pin", secretA != "" && pin != "", "invitation carries secret and SPKI pin", "invitation lacks secret or spkiFingerprint")

	addr, err := lanAddr(s)
	if err != nil {
		c.expect("pairing.lan-address", false, "", err.Error())
		cancelOpenInvitation(ctx, s, invAID)
		return nil, false
	}
	served, serr := invoke.ServedPin(addr)
	c.expect("pairing.pin-matches-served", serr == nil && served == pin, "published pin equals the SPKI SHA-256 of the served certificate", fmt.Sprintf("served %q, published %q, err %v", served, pin, serr))
	ns := resultOf(s.Call(ctx, "getNetworkStatus", invoke.Input{}))
	c.expect("pairing.pin-matches-network-status", ns != nil && str(ns, "spkiFingerprint") == pin, "network status publishes the same pin", "network status pin differs from the invitation pin")

	anon, err := invoke.NewLAN(addr, pin)
	if err != nil {
		c.expect("pairing.lan-invoker", false, "", err.Error())
		cancelOpenInvitation(ctx, s, invAID)
		return nil, false
	}
	wrong, _ := invoke.NewLAN(addr, strings.Repeat("A", 43))
	wrongRes := s.ProbeLAN(ctx, wrong, "getIdentity", invoke.Input{})
	c.expect("pairing.wrong-pin-rejected", wrongRes.TransportError != "" && strings.Contains(wrongRes.TransportError, "pin"), "a wrong pin fails the TLS handshake before any request", fmt.Sprintf("wrong pin was not rejected: %q", wrongRes.TransportError))

	// Redeem over LAN with the client's replacement token; the token is then the device's Bearer credential.
	tokenA := newToken()
	credA := resultOf(s.CallLAN(ctx, anon, "redeemPairingInvitation", invoke.Input{Body: map[string]any{
		"invitationId": invAID, "candidate": candidateBody(pairDeviceA, "e2e receiver A"),
		"secret": secretA, "replacementToken": tokenA, "nonce": newNonce(),
	}}))
	if credA == nil {
		c.expect("pairing.redeem", false, "", "redeemPairingInvitation over LAN did not pass")
		cancelOpenInvitation(ctx, s, invAID)
		return nil, false
	}
	c.expect("pairing.redeem", str(credA, "deviceId") == pairDeviceA, "redeem returned the candidate device credential", "redeem returned a different device")
	devA := &lanDevice{id: pairDeviceA, token: tokenA, invoker: anon.WithBearer(tokenA)}

	lanTracks := s.CallLAN(ctx, devA.invoker, "listTracks", invoke.Input{Query: map[string][]string{"limit": {maxPageLimit}}})
	lanIDs, lanOK := itemIDs(lanTracks.Decoded)
	c.expect("pairing.lan-token-reads-tracks", lanOK && len(lanIDs) == len(tracks.ids), fmt.Sprintf("LAN listTracks with the paired token returns %d tracks, as IPC does", len(lanIDs)), fmt.Sprintf("LAN listTracks returned %d items (ok=%t), IPC has %d", len(lanIDs), lanOK, len(tracks.ids)))

	un := s.ProbeLAN(ctx, anon, "listTracks", invoke.Input{Query: map[string][]string{"limit": {maxPageLimit}}})
	c.expect("pairing.lan-unauthenticated-rejected", rejectedWith(un, "unauthenticated", "permission_denied"), fmt.Sprintf("unauthenticated LAN listTracks rejected (%d %s)", un.Status, un.ErrorCode), fmt.Sprintf("unauthenticated LAN listTracks not rejected as expected: status %d code %q %s", un.Status, un.ErrorCode, un.Message))

	localOnly := s.ProbeLAN(ctx, devA.invoker, "listDevices", invoke.Input{})
	c.expect("pairing.local-only-over-lan-rejected", rejectedWith(localOnly, "not_found", "permission_denied", "unauthenticated"), fmt.Sprintf("local-only listDevices over LAN rejected (%d %s)", localOnly.Status, localOnly.ErrorCode), fmt.Sprintf("local-only listDevices over LAN not rejected: status %d code %q %s", localOnly.Status, localOnly.ErrorCode, localOnly.Message))

	second := s.ProbeLAN(ctx, anon, "redeemPairingInvitation", invoke.Input{Body: map[string]any{
		"invitationId": invAID, "candidate": candidateBody(pairDeviceA, "e2e receiver A"),
		"secret": secretA, "replacementToken": newToken(), "nonce": newNonce(),
	}})
	c.expect("pairing.second-redeem-rejected", second.Status != 200 && second.ErrorCode != "" && second.SchemaError == "", fmt.Sprintf("second redeem of the same invitation rejected (%d %s)", second.Status, second.ErrorCode), fmt.Sprintf("second redeem not rejected: status %d code %q %s", second.Status, second.ErrorCode, second.Message))

	// Rotation: the new token works, the old one does not.
	tokenA2 := newToken()
	rot := resultOf(s.CallLAN(ctx, devA.invoker, "rotateCredential", invoke.Input{Body: map[string]any{
		"replacementToken": tokenA2, "expectedGeneration": str(credA, "credentialGeneration"),
	}}))
	c.expect("pairing.rotate-advances-generation", rot != nil && str(rot, "credentialGeneration") != str(credA, "credentialGeneration"), "rotation advanced the credential generation", "rotation did not return a new generation")
	oldAfter := s.ProbeLAN(ctx, devA.invoker, "listTracks", invoke.Input{Query: map[string][]string{"limit": {maxPageLimit}}})
	c.expect("pairing.old-token-rejected-after-rotate", rejectedWith(oldAfter, "unauthenticated", "permission_denied", "credential_expired"), fmt.Sprintf("old token rejected after rotation (%d %s)", oldAfter.Status, oldAfter.ErrorCode), fmt.Sprintf("old token still accepted after rotation: status %d code %q", oldAfter.Status, oldAfter.ErrorCode))
	newOK := s.CallLAN(ctx, anon.WithBearer(tokenA2), "listTracks", invoke.Input{Query: map[string][]string{"limit": {maxPageLimit}}})
	c.expect("pairing.new-token-works-after-rotate", newOK.Outcome == invoke.OutcomePass, "new token reads tracks", "new token rejected after rotation: "+newOK.Message)
	return &lanDevice{id: pairDeviceA, token: tokenA2, invoker: anon.WithBearer(tokenA2)}, true
}

// pairCodeSession runs the code session flow over IPC: create a code invitation, start a
// session, confirm before approval (rejected), approve, then confirm with the displayed code.
func pairCodeSession(ctx context.Context, s *Session, c *checks) (deviceID string, ok bool) {
	invB := resultOf(s.Call(ctx, "createPairingInvitation", invoke.Input{Body: map[string]any{
		"mode": "code", "grantedScopes": lanScopes, "candidate": candidateBody(pairDeviceB, "e2e receiver B"),
	}}))
	if invB == nil {
		c.expect("pairing.session-invitation", false, "", "createPairingInvitation (code) did not pass")
		return "", false
	}
	invBID, codeB := str(invB, "invitationId"), str(invB, "code")
	listed := s.Call(ctx, "listPairingInvitations", invoke.Input{})
	c.expect("pairing.invitation-listed", containsItemKey(listed.Decoded, "invitationId", invBID), "listPairingInvitations shows the new invitation", "listPairingInvitations does not show the new invitation")
	got := resultOf(s.Call(ctx, "getPairingInvitation", invoke.Input{PathParams: map[string]string{"id": invBID}}))
	c.expect("pairing.invitation-get", got != nil && str(got, "state") == "awaitingCandidate", "getPairingInvitation reports awaitingCandidate", "getPairingInvitation did not report awaitingCandidate")

	sessB := resultOf(s.Call(ctx, "startPairingSession", invoke.Input{Body: map[string]any{
		"candidate": candidateBody(pairDeviceB, "e2e receiver B"), "invitationId": invBID, "nonce": newNonce(),
	}}))
	sessBID := str(sessB, "sessionId")
	if sessBID == "" {
		c.expect("pairing.session-start", false, "", "startPairingSession did not return a session")
		cancelOpenInvitation(ctx, s, invBID)
		return "", false
	}
	got2 := resultOf(s.Call(ctx, "getPairingSession", invoke.Input{PathParams: map[string]string{"id": sessBID}}))
	c.expect("pairing.session-get", got2 != nil && str(got2, "state") == "awaitingCode", "getPairingSession reports awaitingCode", "getPairingSession did not report awaitingCode")

	tokenB := newToken()
	early := s.Probe(ctx, "confirmPairingSession", invoke.Input{
		PathParams: map[string]string{"id": sessBID},
		Body:       map[string]any{"code": codeB, "replacementToken": tokenB, "sessionId": sessBID},
	})
	c.expect("pairing.confirm-before-approval-rejected", early.Outcome != invoke.OutcomePass, fmt.Sprintf("confirm before local approval rejected (%d %s)", early.Status, early.ErrorCode), "confirm succeeded before local approval")

	approved := resultOf(s.Call(ctx, "approvePairingSession", invoke.Input{PathParams: map[string]string{"id": sessBID}}))
	c.expect("pairing.session-approved", approved != nil && str(approved, "state") == "approved", "local approval moved the session to approved", "approvePairingSession did not return approved")
	credB := s.Call(ctx, "confirmPairingSession", invoke.Input{
		PathParams: map[string]string{"id": sessBID},
		Body:       map[string]any{"code": codeB, "replacementToken": tokenB, "sessionId": sessBID},
	})
	c.expect("pairing.session-confirm", credB.Outcome == invoke.OutcomePass, "confirm returned a device credential", "confirm did not pass: "+credB.Message)
	if credB.Outcome != invoke.OutcomePass {
		return "", false
	}
	return pairDeviceB, true
}

// rejectSession starts a session on a third invitation, rejects it, and checks that confirm fails and that the invitation can be cancelled.
func rejectSession(ctx context.Context, s *Session, c *checks) {
	invC := resultOf(s.Call(ctx, "createPairingInvitation", invoke.Input{Body: map[string]any{
		"mode": "code", "grantedScopes": lanScopes, "candidate": candidateBody(pairDeviceC, "e2e receiver C"),
	}}))
	invCID, codeC := str(invC, "invitationId"), str(invC, "code")
	if invCID == "" {
		c.expect("pairing.reject-invitation", false, "", "createPairingInvitation for the reject path did not pass")
		return
	}
	sessC := resultOf(s.Call(ctx, "startPairingSession", invoke.Input{Body: map[string]any{
		"candidate": candidateBody(pairDeviceC, "e2e receiver C"), "invitationId": invCID, "nonce": newNonce(),
	}}))
	sessCID := str(sessC, "sessionId")
	rejected := resultOf(s.Call(ctx, "rejectPairingSession", invoke.Input{PathParams: map[string]string{"id": sessCID}}))
	c.expect("pairing.session-rejected", rejected != nil && str(rejected, "state") != "approved", "rejectPairingSession moved the session out of approved", "rejectPairingSession did not reject")
	afterReject := s.Probe(ctx, "confirmPairingSession", invoke.Input{
		PathParams: map[string]string{"id": sessCID},
		Body:       map[string]any{"code": codeC, "replacementToken": newToken(), "sessionId": sessCID},
	})
	c.expect("pairing.confirm-after-reject-rejected", afterReject.Outcome != invoke.OutcomePass, fmt.Sprintf("confirm after reject rejected (%d %s)", afterReject.Status, afterReject.ErrorCode), "confirm succeeded after reject")
	cancelOpenInvitation(ctx, s, invCID)
	cur := resultOf(s.Call(ctx, "getPairingInvitation", invoke.Input{PathParams: map[string]string{"id": invCID}}))
	c.expect("pairing.invitation-cancelled", cur != nil && str(cur, "state") == "cancelled", "cancelPairingInvitation cancelled the invitation", "the invitation is not cancelled")
}

// manageDevices checks the device list against the devices paired in this run, renames one,
// sets sync authorisation for it, and revokes each one. The list must be back to baseline at the end.
func manageDevices(ctx context.Context, s *Session, c *checks, paired []string, renameID string) {
	devices := resultOf(s.Call(ctx, "listDevices", invoke.Input{}))
	c.expect("pairing.devices-listed", devices != nil && len(itemObjects(devices)) == len(paired), fmt.Sprintf("%d paired device(s) listed", len(paired)), fmt.Sprintf("expected %d paired device(s), got %d", len(paired), len(itemObjects(devices))))
	if renameID != "" {
		rev := deviceRevision(devices, renameID)
		renamed := resultOf(s.Call(ctx, "updateDevice", invoke.Input{
			PathParams: map[string]string{"id": renameID},
			Body:       map[string]any{"expectedRevision": rev, "displayName": setString("e2e receiver B renamed")},
		}))
		c.expect("pairing.device-renamed", renamed != nil && str(renamed, "displayName") == "e2e receiver B renamed", "updateDevice renamed the device", "updateDevice did not rename the device")
		// A sync peer record exists only after a real sync-peer pairing, which a headless run cannot make,
		// so the contract's not_found for an unknown peer is the defined answer checked here.
		unknown := s.Probe(ctx, "setSyncPeerAuthorisation", invoke.Input{
			PathParams: map[string]string{"id": renameID},
			Body:       map[string]any{"expectedRevision": "0", "allowedOwnerIds": []string{renameID}, "allowedOriginIds": []string{renameID}, "mayRelay": false},
		})
		s.setNote("setSyncPeerAuthorisation", "sync peer record は実際の同期ペア作成（pairPeer、headless では不可）でしか生まれない。この run では未登録端末に対する not_found だけを Probe で確認（pairing.peer-authorisation-unknown-not-found）")
		c.expect("pairing.peer-authorisation-unknown-not-found", rejectedWith(unknown, "not_found"), "setSyncPeerAuthorisation for a device without a sync peer record answers not_found", fmt.Sprintf("setSyncPeerAuthorisation answered %d %s: %s", unknown.Status, unknown.ErrorCode, unknown.Message))
	}
	for _, id := range paired {
		rev := s.Call(ctx, "revokeDevice", invoke.Input{PathParams: map[string]string{"id": id}, Body: map[string]any{"id": id}})
		c.expect("pairing.revoke-"+id, rev.Outcome == invoke.OutcomePass, "revokeDevice passed", "revokeDevice did not pass: "+rev.Message)
	}
	left := resultOf(s.Call(ctx, "listDevices", invoke.Input{}))
	c.expect("pairing.devices-back-to-baseline", left != nil && (len(itemObjects(left)) == 0 || deviceRevoked(left)), "device list is at baseline after revocation", "device list not at baseline after revocation")
}

// cancelOpenInvitation cancels an invitation that is still awaiting its candidate. It is
// best effort: the scenario's own assertions have already recorded any failure.
func cancelOpenInvitation(ctx context.Context, s *Session, invitationID string) {
	cur := resultOf(s.Call(ctx, "getPairingInvitation", invoke.Input{PathParams: map[string]string{"id": invitationID}}))
	if cur == nil {
		return
	}
	s.Call(ctx, "cancelPairingInvitation", invoke.Input{
		PathParams: map[string]string{"id": invitationID},
		Body:       map[string]any{"expectedRevision": str(cur, "revision")},
	})
}

// containsItemKey reports whether result.items of a page carries an item whose key field equals id.
func containsItemKey(decoded any, key, id string) bool {
	for _, obj := range itemObjectsOf(decoded) {
		if str(obj, key) == id {
			return true
		}
	}
	return false
}

// itemObjectsOf returns the result.items objects of a decoded page envelope, or nil.
func itemObjectsOf(decoded any) []map[string]any {
	result, ok := resultObject(decoded)
	if !ok {
		return nil
	}
	return itemObjects(result)
}

// itemObjects returns result.items as maps, or nil.
func itemObjects(page map[string]any) []map[string]any {
	raw, _ := page["items"].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		if obj, ok := item.(map[string]any); ok {
			out = append(out, obj)
		}
	}
	return out
}

// deviceRevision returns the revision of one device in a DevicePage.
func deviceRevision(page map[string]any, deviceID string) string {
	for _, obj := range itemObjects(page) {
		if str(obj, "deviceId") == deviceID {
			return str(obj, "revision")
		}
	}
	return ""
}

// deviceRevoked reports whether every device in the page carries revokedAt.
func deviceRevoked(page map[string]any) bool {
	items := itemObjects(page)
	if len(items) == 0 {
		return false
	}
	for _, obj := range items {
		if str(obj, "revokedAt") == "" {
			return false
		}
	}
	return true
}
