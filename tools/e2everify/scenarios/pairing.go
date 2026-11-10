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

// runPairingScenario pairs devices over LAN with the invitation flow and the session flow,
// checks the TLS pin and the Bearer rules, rotates a credential, rejects a session,
// manages devices, and revokes everything it created so the baseline holds.
func runPairingScenario(ctx context.Context, s *Session, m fixture.Manifest) []matrix.Assertion {
	var c checks
	tracks, err := listTrackIDs(ctx, s)
	if err != nil {
		c.expect("pairing.tracks", false, "", "listTracks over IPC failed: "+err.Error())
		return c.out
	}

	// Invitation flow (QR): the host creates it locally; the pin and secret come from the invitation.
	invA := resultOf(s.Call(ctx, "createPairingInvitation", invoke.Input{Body: map[string]any{
		"mode": "qr", "grantedScopes": lanScopes, "candidate": candidateBody(pairDeviceA, "e2e receiver A"),
	}}))
	if invA == nil {
		c.expect("pairing.invitation", false, "", "createPairingInvitation did not pass")
		return c.out
	}
	invAID, secretA, pin := str(invA, "invitationId"), str(invA, "secret"), str(invA, "spkiFingerprint")
	// Until the redeem passes, the invitation is open; an early return must cancel it.
	invAOpen := true
	defer func() {
		if invAOpen {
			cancelOpenInvitation(ctx, s, invAID)
		}
	}()
	c.expect("pairing.invitation-carries-secret-and-pin", secretA != "" && pin != "", "invitation carries secret and SPKI pin", "invitation lacks secret or spkiFingerprint")

	addr, err := lanAddr(s)
	if err != nil {
		c.expect("pairing.lan-address", false, "", err.Error())
		return c.out
	}
	served, serr := invoke.ServedPin(addr)
	c.expect("pairing.pin-matches-served", serr == nil && served == pin, "published pin equals the SPKI SHA-256 of the served certificate", fmt.Sprintf("served %q, published %q, err %v", served, pin, serr))
	ns := resultOf(s.Call(ctx, "getNetworkStatus", invoke.Input{}))
	c.expect("pairing.pin-matches-network-status", ns != nil && str(ns, "spkiFingerprint") == pin, "network status publishes the same pin", "network status pin differs from the invitation pin")

	anon, err := invoke.NewLAN(addr, pin)
	if err != nil {
		c.expect("pairing.lan-invoker", false, "", err.Error())
		return c.out
	}
	wrong, _ := invoke.NewLAN(addr, strings.Repeat("A", 43))
	wrongRes := s.ProbeLAN(ctx, wrong, "getIdentity", invoke.Input{})
	c.expect("pairing.wrong-pin-rejected", wrongRes.TransportError != "" && strings.Contains(wrongRes.TransportError, "pin"), "a wrong pin fails the TLS handshake before any request", fmt.Sprintf("wrong pin was not rejected: %q", wrongRes.TransportError))

	// Redeem over LAN with the client's replacement token. The token is then the device's Bearer credential.
	tokenA := newToken()
	credA := resultOf(s.CallLAN(ctx, anon, "redeemPairingInvitation", invoke.Input{Body: map[string]any{
		"invitationId": invAID, "candidate": candidateBody(pairDeviceA, "e2e receiver A"),
		"secret": secretA, "replacementToken": tokenA, "nonce": newNonce(),
	}}))
	if credA == nil {
		c.expect("pairing.redeem", false, "", "redeemPairingInvitation over LAN did not pass")
		lanBlocked(s, lanPairingBlockedReason, "rotateCredential", "startPairingSession", "confirmPairingSession")
		return c.out
	}
	invAOpen = false
	c.expect("pairing.redeem", str(credA, "deviceId") == pairDeviceA, "redeem returned the candidate device credential", "redeem returned a different device")
	devA := anon.WithBearer(tokenA)

	lanTracks := s.CallLAN(ctx, devA, "listTracks", invoke.Input{Query: map[string][]string{"limit": {maxPageLimit}}})
	lanIDs, lanOK := itemIDs(lanTracks.Decoded)
	c.expect("pairing.lan-token-reads-tracks", lanOK && len(lanIDs) == len(tracks.ids), fmt.Sprintf("LAN listTracks with the paired token returns %d tracks, as IPC does", len(lanIDs)), fmt.Sprintf("LAN listTracks returned %d items (ok=%t), IPC has %d", len(lanIDs), lanOK, len(tracks.ids)))

	un := s.ProbeLAN(ctx, anon, "listTracks", invoke.Input{Query: map[string][]string{"limit": {maxPageLimit}}})
	c.expect("pairing.lan-unauthenticated-rejected", rejectedWith(un, "unauthenticated", "permission_denied"), fmt.Sprintf("unauthenticated LAN listTracks rejected (%d %s)", un.Status, un.ErrorCode), fmt.Sprintf("unauthenticated LAN listTracks not rejected as expected: status %d code %q %s", un.Status, un.ErrorCode, un.Message))

	localOnly := s.ProbeLAN(ctx, devA, "listDevices", invoke.Input{})
	c.expect("pairing.local-only-over-lan-rejected", rejectedWith(localOnly, "not_found", "permission_denied", "unauthenticated"), fmt.Sprintf("local-only listDevices over LAN rejected (%d %s)", localOnly.Status, localOnly.ErrorCode), fmt.Sprintf("local-only listDevices over LAN not rejected: status %d code %q %s", localOnly.Status, localOnly.ErrorCode, localOnly.Message))

	second := s.ProbeLAN(ctx, anon, "redeemPairingInvitation", invoke.Input{Body: map[string]any{
		"invitationId": invAID, "candidate": candidateBody(pairDeviceA, "e2e receiver A"),
		"secret": secretA, "replacementToken": newToken(), "nonce": newNonce(),
	}})
	c.expect("pairing.second-redeem-rejected", second.Status != 200 && second.ErrorCode != "" && second.SchemaError == "", fmt.Sprintf("second redeem of the same invitation rejected (%d %s)", second.Status, second.ErrorCode), fmt.Sprintf("second redeem not rejected: status %d code %q %s", second.Status, second.ErrorCode, second.Message))

	// Rotation: the new token works, the old one does not.
	tokenA2 := newToken()
	rot := resultOf(s.CallLAN(ctx, devA, "rotateCredential", invoke.Input{Body: map[string]any{
		"replacementToken": tokenA2, "expectedGeneration": str(credA, "credentialGeneration"),
	}}))
	c.expect("pairing.rotate-advances-generation", rot != nil && str(rot, "credentialGeneration") != str(credA, "credentialGeneration"), "rotation advanced the credential generation", "rotation did not return a new generation")
	oldAfter := s.ProbeLAN(ctx, devA, "listTracks", invoke.Input{Query: map[string][]string{"limit": {maxPageLimit}}})
	c.expect("pairing.old-token-rejected-after-rotate", rejectedWith(oldAfter, "unauthenticated", "permission_denied", "credential_expired"), fmt.Sprintf("old token rejected after rotation (%d %s)", oldAfter.Status, oldAfter.ErrorCode), fmt.Sprintf("old token still accepted after rotation: status %d code %q", oldAfter.Status, oldAfter.ErrorCode))
	devA2 := anon.WithBearer(tokenA2)
	newOK := s.CallLAN(ctx, devA2, "listTracks", invoke.Input{Query: map[string][]string{"limit": {maxPageLimit}}})
	c.expect("pairing.new-token-works-after-rotate", newOK.Outcome == invoke.OutcomePass, "new token reads tracks", "new token rejected after rotation: "+newOK.Message)

	// Session flow (code): start over LAN, approve locally, confirm over LAN with the displayed code.
	invB := resultOf(s.Call(ctx, "createPairingInvitation", invoke.Input{Body: map[string]any{
		"mode": "code", "grantedScopes": lanScopes, "candidate": candidateBody(pairDeviceB, "e2e receiver B"),
	}}))
	if invB == nil {
		c.expect("pairing.session-invitation", false, "", "createPairingInvitation (code) did not pass")
		return c.out
	}
	invBID, codeB := str(invB, "invitationId"), str(invB, "code")
	listed := s.Call(ctx, "listPairingInvitations", invoke.Input{})
	c.expect("pairing.invitation-listed", containsItemID(listed.Decoded, invBID), "listPairingInvitations shows the new invitation", "listPairingInvitations does not show the new invitation")
	got := resultOf(s.Call(ctx, "getPairingInvitation", invoke.Input{PathParams: map[string]string{"id": invBID}}))
	c.expect("pairing.invitation-get", got != nil && str(got, "state") == "awaitingCandidate", "getPairingInvitation reports awaitingCandidate", "getPairingInvitation did not report awaitingCandidate")

	sessB := resultOf(s.CallLAN(ctx, anon, "startPairingSession", invoke.Input{Body: map[string]any{
		"candidate": candidateBody(pairDeviceB, "e2e receiver B"), "invitationId": invBID, "nonce": newNonce(),
	}}))
	sessBID := str(sessB, "sessionId")
	if sessBID == "" {
		c.expect("pairing.session-start", false, "", "startPairingSession over LAN did not return a session")
		return c.out
	}
	tokenB := newToken()
	early := s.ProbeLAN(ctx, anon, "confirmPairingSession", invoke.Input{
		PathParams: map[string]string{"id": sessBID},
		Body:       map[string]any{"code": codeB, "replacementToken": tokenB, "sessionId": sessBID},
	})
	c.expect("pairing.confirm-before-approval-rejected", early.Outcome != invoke.OutcomePass, fmt.Sprintf("confirm before local approval rejected (%d %s)", early.Status, early.ErrorCode), "confirm succeeded before local approval")
	approved := resultOf(s.Call(ctx, "approvePairingSession", invoke.Input{PathParams: map[string]string{"id": sessBID}}))
	c.expect("pairing.session-approved", approved != nil && str(approved, "state") == "approved", "local approval moved the session to approved", "approvePairingSession did not return approved")
	credB := s.CallLAN(ctx, anon, "confirmPairingSession", invoke.Input{
		PathParams: map[string]string{"id": sessBID},
		Body:       map[string]any{"code": codeB, "replacementToken": tokenB, "sessionId": sessBID},
	})
	c.expect("pairing.session-confirm", credB.Outcome == invoke.OutcomePass, "confirm over LAN returned a device credential", "confirm over LAN did not pass: "+credB.Message)
	devB := anon.WithBearer(tokenB)
	bReads := s.CallLAN(ctx, devB, "listTracks", invoke.Input{Query: map[string][]string{"limit": {maxPageLimit}}})
	c.expect("pairing.session-token-reads", bReads.Outcome == invoke.OutcomePass, "session-paired token reads tracks", "session-paired token rejected: "+bReads.Message)

	// Reject path: a session the host rejects must not confirm.
	invC := resultOf(s.Call(ctx, "createPairingInvitation", invoke.Input{Body: map[string]any{
		"mode": "code", "grantedScopes": lanScopes, "candidate": candidateBody(pairDeviceC, "e2e receiver C"),
	}}))
	invCID, codeC := str(invC, "invitationId"), str(invC, "code")
	sessC := resultOf(s.CallLAN(ctx, anon, "startPairingSession", invoke.Input{Body: map[string]any{
		"candidate": candidateBody(pairDeviceC, "e2e receiver C"), "invitationId": invCID, "nonce": newNonce(),
	}}))
	sessCID := str(sessC, "sessionId")
	rejected := resultOf(s.Call(ctx, "rejectPairingSession", invoke.Input{PathParams: map[string]string{"id": sessCID}}))
	c.expect("pairing.session-rejected", rejected != nil && str(rejected, "state") != "approved", "rejectPairingSession moved the session out of approved", "rejectPairingSession did not reject")
	afterReject := s.ProbeLAN(ctx, anon, "confirmPairingSession", invoke.Input{
		PathParams: map[string]string{"id": sessCID},
		Body:       map[string]any{"code": codeC, "replacementToken": newToken(), "sessionId": sessCID},
	})
	c.expect("pairing.confirm-after-reject-rejected", afterReject.Outcome != invoke.OutcomePass, fmt.Sprintf("confirm after reject rejected (%d %s)", afterReject.Status, afterReject.ErrorCode), "confirm succeeded after reject")
	cur := resultOf(s.Call(ctx, "getPairingInvitation", invoke.Input{PathParams: map[string]string{"id": invCID}}))
	cancelled := resultOf(s.Call(ctx, "cancelPairingInvitation", invoke.Input{
		PathParams: map[string]string{"id": invCID},
		Body:       map[string]any{"expectedRevision": str(cur, "revision")},
	}))
	c.expect("pairing.invitation-cancelled", cancelled != nil && str(cancelled, "state") == "cancelled", "cancelPairingInvitation cancelled the invitation", "cancelPairingInvitation did not return cancelled")

	// Device management and revocation. Every paired device is revoked, so the count returns to zero.
	devices := resultOf(s.Call(ctx, "listDevices", invoke.Input{}))
	c.expect("pairing.devices-listed", devices != nil && len(itemObjects(devices)) == 2, "two paired devices are listed", fmt.Sprintf("expected two paired devices, got %d", len(itemObjects(devices))))
	revA := deviceRevision(devices, pairDeviceA)
	renamed := resultOf(s.Call(ctx, "updateDevice", invoke.Input{
		PathParams: map[string]string{"id": pairDeviceA},
		Body:       map[string]any{"expectedRevision": revA, "displayName": setString("e2e receiver A renamed")},
	}))
	c.expect("pairing.device-renamed", renamed != nil && str(renamed, "displayName") == "e2e receiver A renamed", "updateDevice renamed the device", "updateDevice did not rename the device")

	for _, id := range []string{pairDeviceA, pairDeviceB} {
		rev := s.Call(ctx, "revokeDevice", invoke.Input{PathParams: map[string]string{"id": id}, Body: map[string]any{"id": id}})
		c.expect("pairing.revoke-"+id, rev.Outcome == invoke.OutcomePass, "revokeDevice passed", "revokeDevice did not pass: "+rev.Message)
	}
	revoked := s.ProbeLAN(ctx, devA2, "listTracks", invoke.Input{Query: map[string][]string{"limit": {maxPageLimit}}})
	c.expect("pairing.revoked-token-rejected", rejectedWith(revoked, "unauthenticated", "permission_denied", "credential_expired"), fmt.Sprintf("revoked token rejected (%d %s)", revoked.Status, revoked.ErrorCode), "revoked token still reads tracks")
	revokedB := s.ProbeLAN(ctx, devB, "listTracks", invoke.Input{Query: map[string][]string{"limit": {maxPageLimit}}})
	c.expect("pairing.revoked-session-token-rejected", rejectedWith(revokedB, "unauthenticated", "permission_denied", "credential_expired"), fmt.Sprintf("revoked session token rejected (%d %s)", revokedB.Status, revokedB.ErrorCode), "revoked session token still reads tracks")
	left := resultOf(s.Call(ctx, "listDevices", invoke.Input{}))
	c.expect("pairing.devices-back-to-baseline", left != nil && (len(itemObjects(left)) == 0 || deviceRevoked(left)), "device list is at baseline after revocation", "device list not at baseline after revocation")
	return c.out
}

// containsItemID reports whether result.items of a page carries an item with the given id.
func containsItemID(decoded any, id string) bool {
	ids, ok := itemIDs(decoded)
	if !ok {
		return false
	}
	for _, got := range ids {
		if got == id {
			return true
		}
	}
	return false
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
