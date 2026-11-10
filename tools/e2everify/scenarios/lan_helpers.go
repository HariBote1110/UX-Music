package scenarios

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"regexp"

	"ux-music-sidecar/tools/e2everify/invoke"
)

// lanListenLine is the product's startup line for the LAN listener. The port is its only capture.
var lanListenLine = regexp.MustCompile(`\[LAN\] HTTP server listening on :(\d+)`)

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
