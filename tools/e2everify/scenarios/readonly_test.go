package scenarios

import (
	"context"
	"errors"
	"strings"
	"testing"

	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/tools/e2everify/fixture"
	"ux-music-sidecar/tools/e2everify/invoke"
	"ux-music-sidecar/tools/e2everify/matrix"
)

func methodOf(t *testing.T, opID string) string {
	t.Helper()
	for _, op := range registry.Operations {
		if op.ID == opID {
			return op.Method
		}
	}
	t.Fatalf("operation %q is not in the registry", opID)
	return ""
}

func TestReadOnlyDecisionByMethod(t *testing.T) {
	cases := []struct {
		op      string
		allowed bool
	}{
		{"listTracks", true},      // GET
		{"readMedia", true},       // GET
		{"inspectMedia", true},    // HEAD
		{"resolveMedia", true},    // POST, on the allow-list
		{"createPlaybackSession", false},
		{"replaceQueue", false},
		{"addPlaylistEntries", false},
		{"noSuchOperation", false},
	}
	for _, c := range cases {
		err := readOnlyDecision(c.op)
		if c.allowed && err != nil {
			t.Errorf("%s: want allowed, got %v", c.op, err)
		}
		if !c.allowed {
			var v *ReadOnlyViolation
			if !errors.As(err, &v) {
				t.Errorf("%s: want *ReadOnlyViolation, got %v", c.op, err)
			}
		}
	}
}

func TestReadOnlyAllowListIsNonGETAndKnown(t *testing.T) {
	for opID, why := range copyAllowedNonGET {
		if strings.TrimSpace(why) == "" {
			t.Errorf("%s: allow-list entry has no justification", opID)
		}
		if m := methodOf(t, opID); m == "GET" || m == "HEAD" {
			t.Errorf("%s: allow-list entry is %s; only non-GET operations belong here", opID, m)
		}
	}
}

func TestSessionRejectsWriteBeforeSending(t *testing.T) {
	s := NewSession(nil) // no invoker: a rejected call must never reach it
	s.SetReadOnly(true)
	var got *ReadOnlyViolation
	func() {
		defer func() {
			r := recover()
			got, _ = r.(*ReadOnlyViolation)
		}()
		s.Call(context.Background(), "createPlaybackSession", invoke.Input{})
	}()
	if got == nil || got.OperationID != "createPlaybackSession" {
		t.Fatalf("want a ReadOnlyViolation for createPlaybackSession, got %v", got)
	}
	if len(s.Calls("createPlaybackSession")) != 0 {
		t.Errorf("rejected call was recorded as sent")
	}
}

func TestRunOneTurnsViolationIntoAssertion(t *testing.T) {
	s := NewSession(nil)
	s.SetReadOnly(true)
	sc := Scenario{Name: "99-write", Run: func(ctx context.Context, s *Session, _ fixture.Manifest) []matrix.Assertion {
		s.Probe(ctx, "replaceQueue", invoke.Input{})
		return nil
	}}
	out := runOne(context.Background(), s, fixture.Manifest{}, sc)
	if len(out) != 1 || out[0].Name != "copy.write-attempted" || out[0].Pass {
		t.Fatalf("want one failed copy.write-attempted assertion, got %+v", out)
	}
}
