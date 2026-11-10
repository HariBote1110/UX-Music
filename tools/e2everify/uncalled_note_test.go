package main

import (
	"testing"

	"ux-music-sidecar/api/generated/registry"
)

func TestUncalledNotePrefersScenarioNote(t *testing.T) {
	op := registry.Operation{ID: "createRelay", Method: "POST", CallClass: registry.Command}
	const note = "required body needs a paired peer"
	if got := uncalledNote(op, note); got != note {
		t.Fatalf("uncalledNote = %q, want the scenario note %q", got, note)
	}
}

func TestUncalledNoteFallsBackToMethodReason(t *testing.T) {
	op := registry.Operation{ID: "createRelay", Method: "POST", CallClass: registry.Command}
	if got := uncalledNote(op, ""); got == "" {
		t.Fatal("uncalledNote with no scenario note returned empty text")
	}
}
