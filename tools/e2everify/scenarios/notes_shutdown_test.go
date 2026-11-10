package scenarios

import "testing"

func TestNoteIfUnsetKeepsTheScenarioNote(t *testing.T) {
	s := NewSession(nil)
	s.setNote("createRelay", "scenario reason")
	s.noteIfUnset("createRelay", "smoke reason")
	if got := s.Note("createRelay"); got != "scenario reason" {
		t.Fatalf("note = %q, want the scenario reason kept", got)
	}
	s.noteIfUnset("listRelays", "smoke reason")
	if got := s.Note("listRelays"); got != "smoke reason" {
		t.Fatalf("note = %q, want the smoke reason when none was set", got)
	}
}

func TestShutdownAssertionsRecordExitAndSocket(t *testing.T) {
	got := shutdownAssertions(true, true, true)
	if len(got) != 2 {
		t.Fatalf("assertions = %d, want 2 (exit, socket)", len(got))
	}
	for _, a := range got {
		if !a.Pass {
			t.Fatalf("assertion %s failed: %s", a.Name, a.Message)
		}
	}
	bad := shutdownAssertions(false, false, false)
	for _, a := range bad {
		if a.Pass {
			t.Fatalf("assertion %s passed with the process still running", a.Name)
		}
	}
}
