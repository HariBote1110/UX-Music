package repository

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Copy the durable database and WAL while the writer is quiescent. Leaving the
// reader open prevents a clean-close checkpoint from hiding WAL recovery.
func TestCrashRecoveryWAL(t *testing.T) {
	e := engines()[0]
	dir := t.TempDir()
	armed := false
	crash := errors.New("simulated crash after WAL commit")
	r := mustOpen(t, e, dir, Options{CrashHook: func(p CrashPoint) error {
		if armed && p == AfterCommit {
			return crash
		}
		return nil
	}})
	if _, err := r.Commit(t.Context(), mixed("old")); err != nil {
		t.Fatal(err)
	}
	pin := mustSnapshot(t, r)
	armed = true
	if _, err := r.Commit(t.Context(), mixed("new")); !errors.Is(err, crash) {
		t.Fatal(err)
	}
	recoveredDir := t.TempDir()
	for _, name := range []string{"repository.sqlite", "repository.sqlite-wal"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if len(data) == 0 {
			t.Fatal("empty durable file", name)
		}
		if err = os.WriteFile(filepath.Join(recoveredDir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	recovered := mustOpen(t, e, recoveredDir, Options{})
	elapsed := time.Since(start)
	assertMixed(t, mustSnapshot(t, recovered), "new", "2", 2)
	assertMixed(t, pin, "old", "1", 1)
	t.Logf("WAL recovery: %s", elapsed)
}
