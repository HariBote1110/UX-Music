package scenarios

import (
	"encoding/base64"
	"testing"
)

func TestParseLANPortTakesTheLastListenerLine(t *testing.T) {
	logText := "starting\n[LAN] HTTPS server listening on :8765\nnoise\n[LAN] HTTPS server listening on :8766\n"
	got, err := parseLANPort(logText)
	if err != nil {
		t.Fatalf("parseLANPort: %v", err)
	}
	if got != "8766" {
		t.Fatalf("port = %q, want 8766", got)
	}
}

func TestParseLANPortFailsWithoutListenerLine(t *testing.T) {
	if _, err := parseLANPort("no listener here\n"); err == nil {
		t.Fatal("want an error when the log has no LAN listener line")
	}
}

func TestNewTokenIsAtLeast43Base64URLCharacters(t *testing.T) {
	tok := newToken()
	if len(tok) < 43 {
		t.Fatalf("token %q has %d characters, want at least 43", tok, len(tok))
	}
	raw, err := base64.RawURLEncoding.DecodeString(tok)
	if err != nil || len(raw) != 32 {
		t.Fatalf("token %q is not 32 bytes of unpadded base64url (%v)", tok, err)
	}
	if newToken() == tok {
		t.Fatal("two tokens were equal")
	}
}
