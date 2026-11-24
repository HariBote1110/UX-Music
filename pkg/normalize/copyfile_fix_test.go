package normalize

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCopyFileFailureLeavesNoPartialDestination(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "backup.bak")
	// A directory opens as a source but fails while copying.
	if err := copyFile(dir, dst); err == nil {
		t.Fatal("expected copying a directory to fail")
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("partial destination left behind: %v", err)
	}
}

func TestCopyFileCopiesContents(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.bin")
	dst := filepath.Join(dir, "dst.bin")
	if err := os.WriteFile(src, []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := copyFile(src, dst); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "payload" {
		t.Fatalf("copied contents: %q %v", got, err)
	}
}
