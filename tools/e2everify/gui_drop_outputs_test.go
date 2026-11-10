package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestAddedIDsReturnsOnlyNewIDsInOrder(t *testing.T) {
	got := addedIDs([]string{"a", "b"}, []string{"b", "c", "a", "d"})
	if want := []string{"c", "d"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("addedIDs = %v, want %v", got, want)
	}
	if got := addedIDs(nil, []string{"x"}); !reflect.DeepEqual(got, []string{"x"}) {
		t.Fatalf("addedIDs from empty = %v", got)
	}
	if got := addedIDs([]string{"a"}, []string{"a"}); len(got) != 0 {
		t.Fatalf("addedIDs with no change = %v, want none", got)
	}
}

func TestFilesWithDigestFindsEveryIdenticalFile(t *testing.T) {
	root := t.TempDir()
	payload := []byte("same bytes")
	for _, rel := range []string{"drop/tone.wav", "Music/copy.wav"} {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, payload, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "other.wav"), []byte("different"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := filesWithDigest(root, sha256Hex(payload))
	want := []string{filepath.Join(root, "Music", "copy.wav"), filepath.Join(root, "drop", "tone.wav")}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("filesWithDigest = %v, want %v", got, want)
	}
}
