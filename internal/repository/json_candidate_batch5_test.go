//go:build repository_bench_candidates

package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// An unreadable commit.json must fail the open instead of silently rolling
// back to the previous generation, which a later commit would destroy.
func TestOpenJSONUnreadableCurrentGenerationFails(t *testing.T) {
	dir := t.TempDir()
	r, err := OpenJSON(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Commit(context.Background(), mixed("old")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Commit(context.Background(), mixed("new")); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(dir, "commit.json")
	if err := os.Remove(current); err != nil {
		t.Fatal(err)
	}
	// A directory at that path makes ReadFile fail with a non-NotExist error
	// for every user, including root.
	if err := os.Mkdir(current, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenJSON(dir, Options{}); err == nil {
		t.Fatal("open silently rolled back to the previous generation")
	}
}

// A state at the uint64 ceiling must hit the revision-exhausted guard
// instead of wrapping the next generation to zero.
func TestJSONCommitRejectsMaxUint64Revision(t *testing.T) {
	dir := t.TempDir()
	body := []byte(`{"Revision":18446744073709551615,"CollectionRevisions":{},"Entities":{},"Receipts":{},"Outbox":{},"Jobs":{},"Streams":{},"Log":[]}`)
	sum := sha256.Sum256(body)
	doc, err := json.Marshal(commitDocument{Version: 1, Generation: math.MaxUint64, Checksum: hex.EncodeToString(sum[:]), Body: body})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "commit.json"), doc, 0600); err != nil {
		t.Fatal(err)
	}
	r, err := OpenJSON(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := r.Commit(context.Background(), mixed("x")); err == nil {
		t.Fatal("commit wrapped the revision past the ceiling")
	}
}
