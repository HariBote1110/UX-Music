package scenarios

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"regexp"

	"ux-music-sidecar/tools/e2everify/invoke"
)

// lanListenLine is the product's startup line for the LAN listener. The port is its only capture.
var lanListenLine = regexp.MustCompile(`\[LAN\] HTTPS server listening on :(\d+)`)

// lanScopes is every feature scope granted to the devices that the LAN scenarios pair.
var lanScopes = []any{
	"history.append", "library.read", "library.write", "media.read",
	"playback.control", "playback.read", "receiver.report", "sync.read", "sync.write",
}

// parseLANPort returns the port of the last LAN listener line in the process log text.
func parseLANPort(logText string) (string, error) {
	all := lanListenLine.FindAllStringSubmatch(logText, -1)
	if len(all) == 0 {
		return "", errors.New("process log has no LAN listener line")
	}
	return all[len(all)-1][1], nil
}

// lanAddr returns the loopback host:port of the product's LAN listener, read from the process log.
func lanAddr(s *Session) (string, error) {
	raw, err := os.ReadFile(s.LogPath())
	if err != nil {
		return "", fmt.Errorf("read process log: %w", err)
	}
	port, err := parseLANPort(string(raw))
	if err != nil {
		return "", err
	}
	return "127.0.0.1:" + port, nil
}

// newToken returns a fresh replacement token: 32 random bytes, unpadded base64url (43 characters).
func newToken() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// newNonce returns a fresh request nonce for pairing calls.
func newNonce() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// candidateBody builds a DeviceCandidate request fragment.
func candidateBody(deviceID, displayName string) map[string]any {
	return map[string]any{"deviceId": deviceID, "displayName": displayName, "roles": []any{"receiver"}}
}

// rejectedWith reports whether res is a documented failure with one of the given error codes
// and a schema-valid body. A transport error, a pass or an unavailable result never counts.
func rejectedWith(res invoke.Result, codes ...string) bool {
	if res.Outcome != invoke.OutcomeFail || res.TransportError != "" || res.SchemaError != "" || res.Status == 0 {
		return false
	}
	for _, c := range codes {
		if res.ErrorCode == c {
			return true
		}
	}
	return false
}

// lanDevice is a device paired over LAN during a scenario: its Bearer invoker and the
// cleanup that revokes it, so the baseline device count holds.
type lanDevice struct {
	id      string
	token   string
	invoker *invoke.Invoker
}

// pairLANDevice pairs one device through the QR invitation flow. The host creates the
// invitation locally; the pin is taken from it, checked against the served certificate,
// and the device redeems over LAN with a fresh replacement token.
func pairLANDevice(ctx context.Context, s *Session, deviceID, displayName string) (lanDevice, error) {
	inv := resultOf(s.Call(ctx, "createPairingInvitation", invoke.Input{Body: map[string]any{
		"mode": "qr", "grantedScopes": lanScopes, "candidate": candidateBody(deviceID, displayName),
	}}))
	if inv == nil {
		return lanDevice{}, errors.New("createPairingInvitation did not pass")
	}
	invID, secret, pin := str(inv, "invitationId"), str(inv, "secret"), str(inv, "spkiFingerprint")
	addr, err := lanAddr(s)
	if err != nil {
		return lanDevice{}, err
	}
	served, err := invoke.ServedPin(addr)
	if err != nil || served != pin {
		return lanDevice{}, fmt.Errorf("published pin %q does not match served %q (%v)", pin, served, err)
	}
	anon, err := invoke.NewLAN(addr, pin)
	if err != nil {
		return lanDevice{}, err
	}
	token := newToken()
	cred := resultOf(s.CallLAN(ctx, anon, "redeemPairingInvitation", invoke.Input{Body: map[string]any{
		"invitationId": invID, "candidate": candidateBody(deviceID, displayName),
		"secret": secret, "replacementToken": token, "nonce": newNonce(),
	}}))
	if cred == nil {
		cancelOpenInvitation(ctx, s, invID)
		return lanDevice{}, errors.New("redeemPairingInvitation over LAN did not pass")
	}
	return lanDevice{id: deviceID, token: token, invoker: anon.WithBearer(token)}, nil
}

// revokeLANDevice revokes a device paired by pairLANDevice. Best effort; failures are visible in the matrix.
func revokeLANDevice(ctx context.Context, s *Session, d lanDevice) {
	s.Call(ctx, "revokeDevice", invoke.Input{PathParams: map[string]string{"id": d.id}, Body: map[string]any{"id": d.id}})
}

// lanBlocked records why LAN operations were not reached in this run. Only operations
// with no recorded call get the note, so a call that did happen keeps its own result.
func lanBlocked(s *Session, reason string, opIDs ...string) {
	for _, id := range opIDs {
		if len(s.Outcomes(id)) == 0 {
			s.setNote(id, reason)
		}
	}
}

// lanPairingBlockedReason is the note used when the LAN pairing step does not pass.
const lanPairingBlockedReason = "未到達: LAN でのペアリングが通らず（redeemPairingInvitation 失敗）、この LAN 操作を呼べなかった。製品の LAN リスナーが TLS を配線していない（REPORT の pairing.pin-matches-served を参照）"

// sha256Hex returns the lowercase hex SHA-256 of data, as the contract's Sha256 pattern requires.
func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// mapField returns a nested JSON object field, or nil when it is absent or not an object.
func mapField(m map[string]any, key string) map[string]any {
	v, _ := m[key].(map[string]any)
	return v
}
