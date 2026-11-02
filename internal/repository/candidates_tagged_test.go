//go:build repository_bench_candidates

package repository

import (
	"os"
	"path/filepath"
	"testing"
)

func candidateEngines() []engineCase {
	return []engineCase{{"json", OpenJSON, []CrashPoint{BeforeTempWrite, AfterTempWrite, AfterFileSync, AfterRename, BeforeDirectorySync}}}
}
func TestCrashRecoveryCorruptJSON(t *testing.T) {
	e := candidateEngines()[0]
	dir := t.TempDir()
	r := mustOpen(t, e, dir, Options{})
	if _, err := r.Commit(t.Context(), mixed("old")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Commit(t.Context(), mixed("new")); err != nil {
		t.Fatal(err)
	}
	r.Close()
	if err := os.WriteFile(filepath.Join(dir, "commit.json"), []byte(`{"corrupt":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	r = mustOpen(t, e, dir, Options{})
	assertMixed(t, mustSnapshot(t, r), "old", "1", 1)
	if _, err := r.Commit(t.Context(), mixed("repaired")); err != nil {
		t.Fatal(err)
	}
	r.Close()
	r = mustOpen(t, e, dir, Options{})
	assertMixed(t, mustSnapshot(t, r), "repaired", "2", 2)
}
