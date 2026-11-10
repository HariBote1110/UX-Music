package pairingservice

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"math/big"
	"strings"
	"testing"

	api "ux-music-sidecar/api/generated/go"
)

// fixedVerificationPin is a fixed SPKI pin shared with the iOS and Mac clients, which must show the same phrase.
const fixedVerificationPin = "-zYmWDlmX5OgHENRZDNt6S_TQj4h3KlpDKHBjjJ3BwU"

// referenceVerificationPhrase is an independent derivation for the tests. It uses math/big, not the uint64
// path used by VerificationPhrase, so the two can disagree if the production code is wrong.
func referenceVerificationPhrase(t *testing.T, pin string) string {
	t.Helper()
	b, e := base64.RawURLEncoding.DecodeString(pin)
	if e != nil || len(b) != 32 {
		t.Fatalf("reference pin is not 32 bytes: %v (%d)", e, len(b))
	}
	n := new(big.Int).SetBytes(b[:6])
	n.Mod(n, new(big.Int).Exp(big.NewInt(10), big.NewInt(12), nil))
	digits := n.String()
	digits = strings.Repeat("0", 12-len(digits)) + digits
	return digits[0:4] + " " + digits[4:8] + " " + digits[8:12]
}

func pinFromBytes(b []byte) string {
	return base64.RawURLEncoding.EncodeToString(b)
}

func TestVerificationPhraseMatchesReference(t *testing.T) {
	pad := func(head ...byte) []byte {
		b := make([]byte, 32)
		copy(b, head)
		return b
	}
	pins := []string{
		fixedVerificationPin,
		pinFromBytes(pad()),                                         // all zero: 0 must be padded to twelve zeros
		pinFromBytes(pad(0, 0, 0, 5, 0xf5, 0xe1)),                   // 10^8 (< 10^11): leading zeros in the first group
		pinFromBytes(pad(0, 0, 0, 0, 1, 0)),                         // 256: small value, padded
		pinFromBytes(pad(0xff, 0xff, 0xff, 0xff, 0xff, 0xff)),       // 2^48-1, largest six-byte value
		pinFromBytes(pad(0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01)), // trailing bytes must not matter
	}
	for i := 0; i < 8; i++ {
		h := sha256.Sum256([]byte(fmt.Sprint("case-", i)))
		pins = append(pins, pinFromBytes(h[:]))
	}
	for _, pin := range pins {
		got, e := VerificationPhrase(pin)
		if e != nil {
			t.Fatalf("VerificationPhrase(%q): %v", pin, e)
		}
		want := referenceVerificationPhrase(t, pin)
		if got != want {
			t.Fatalf("VerificationPhrase(%q) = %q, want %q", pin, got, want)
		}
		if len(got) != 14 || got[4] != ' ' || got[9] != ' ' {
			t.Fatalf("phrase %q is not 4-4-4 grouped", got)
		}
	}
}

func TestVerificationPhraseZeroPadsSmallValues(t *testing.T) {
	b := make([]byte, 32)
	copy(b, []byte{0, 0, 0, 5, 0xf5, 0xe1}) // 100000000
	got, e := VerificationPhrase(pinFromBytes(b))
	if e != nil {
		t.Fatal(e)
	}
	if want := "0001 0000 0000"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestVerificationPhraseFixedPin(t *testing.T) {
	got, e := VerificationPhrase(fixedVerificationPin)
	if e != nil {
		t.Fatal(e)
	}
	if want := "2099 9012 1830"; got != want {
		t.Fatalf("fixed pin phrase = %q want %q", got, want)
	}
}

func TestVerificationPhraseRejectsMalformedPin(t *testing.T) {
	for _, bad := range []string{
		"",
		"not base64!",
		fixedVerificationPin + "=",
		pinFromBytes(make([]byte, 31)),
		pinFromBytes(make([]byte, 33)),
	} {
		if _, e := VerificationPhrase(bad); e == nil {
			t.Fatalf("VerificationPhrase(%q) accepted a malformed pin", bad)
		}
	}
}

func TestCreatePairingInvitationCarriesPhrase(t *testing.T) {
	f := newFixture(t)
	for _, mode := range []string{"qr", "code"} {
		t.Run(mode, func(t *testing.T) {
			v := f.invite(t, mode)
			want, e := VerificationPhrase(v.SpkiFingerprint)
			if e != nil {
				t.Fatal(e)
			}
			if v.VerificationPhrase != want {
				t.Fatalf("create phrase = %q want %q", v.VerificationPhrase, want)
			}
			if v.VerificationPhrase == "UX Music" {
				t.Fatal("placeholder phrase is still returned")
			}
			got, e := f.s.GetPairingInvitation(ctx, f.caller(true), api.GetPairingInvitationRequest{Path: api.GetPairingInvitationPath{Id: v.InvitationId}})
			if e != nil {
				t.Fatal(e)
			}
			if got.VerificationPhrase != want {
				t.Fatalf("get phrase = %q want %q", got.VerificationPhrase, want)
			}
		})
	}
}
