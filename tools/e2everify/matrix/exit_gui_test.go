package matrix

import "testing"

func TestExitCodeForGUIIgnoresUncalled(t *testing.T) {
	ops := []OperationResult{{ID: "a", Classification: Uncalled}, {ID: "b", Classification: Pass}}
	if got := ExitCodeFor(ModeGUI, ops, nil); got != 0 {
		t.Errorf("gui with only uncalled operations: got %d, want 0", got)
	}
}

func TestExitCodeForGUIFailsOnFailOperation(t *testing.T) {
	ops := []OperationResult{{ID: "a", Classification: Fail}}
	if got := ExitCodeFor(ModeGUI, ops, nil); got != 1 {
		t.Errorf("gui with a fail operation: got %d, want 1", got)
	}
}

func TestExitCodeForGUIFailsOnFailedAssertion(t *testing.T) {
	ops := []OperationResult{{ID: "a", Classification: Pass}}
	asserts := []Assertion{{Name: "gui.play", Pass: false}}
	if got := ExitCodeFor(ModeGUI, ops, asserts); got != 1 {
		t.Errorf("gui with a failed assertion: got %d, want 1", got)
	}
}
