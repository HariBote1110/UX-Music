package contracttest

import (
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/server"
)

// getSidecarAssignment is declared for LAN with playback.read. A paired device
// holding that scope must read it over LAN, and one without it must be refused
// by the scope check rather than by a local-only guard in the handler.
func TestSidecarAssignmentLANReadScope(t *testing.T) {
	if !allows(t, lan, "getSidecarAssignment") {
		t.Fatal("registry no longer exposes getSidecarAssignment on LAN")
	}
	f := phase2Fixture(t, server.APIRuntimeOptions{})
	observer := newEndpoint(t, f, lan)
	observer.token = "observer"
	got := invoke[api.SidecarAssignment](t, observer, "getSidecarAssignment", map[string]any{})
	if got.Revision == "" {
		t.Fatal(got)
	}
	blind := newEndpoint(t, f, lan)
	blind.token = "blind"
	requireCode(t, blind.call(t, "getSidecarAssignment", "blind_sidecar", []byte(`{}`)), "permission_denied")
}
