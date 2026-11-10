package matrix

import "testing"

func TestExitCodeForSyntheticMatchesExitCode(t *testing.T) {
	ops := []OperationResult{{ID: "a", Classification: Uncalled}}
	if got := ExitCodeFor(ModeSynthetic, ops, nil); got != 1 {
		t.Errorf("synthetic uncalled: got %d, want 1", got)
	}
	if got := ExitCodeFor(ModeSynthetic, ops, nil); got != ExitCode(ops, nil) {
		t.Errorf("synthetic mode must match ExitCode")
	}
}

func TestExitCodeForCopyIgnoresUncalled(t *testing.T) {
	ops := []OperationResult{{ID: "a", Classification: Uncalled}, {ID: "b", Classification: Pass}}
	if got := ExitCodeFor(ModeCopy, ops, nil); got != 0 {
		t.Errorf("copy with only uncalled operations: got %d, want 0", got)
	}
}

func TestExitCodeForCopyFailsOnFailOperation(t *testing.T) {
	ops := []OperationResult{{ID: "a", Classification: Fail}}
	if got := ExitCodeFor(ModeCopy, ops, nil); got != 1 {
		t.Errorf("copy with a fail operation: got %d, want 1", got)
	}
}

func TestExitCodeForCopyFailsOnFailedAssertion(t *testing.T) {
	ops := []OperationResult{{ID: "a", Classification: Pass}}
	asserts := []Assertion{{Name: "parity.tracks", Pass: false}}
	if got := ExitCodeFor(ModeCopy, ops, asserts); got != 1 {
		t.Errorf("copy with a failed assertion: got %d, want 1", got)
	}
}

func TestExitCodeForUnknownModeIsRejected(t *testing.T) {
	if got := ExitCodeFor("other", nil, nil); got != 2 {
		t.Errorf("unknown mode: got %d, want 2", got)
	}
}
