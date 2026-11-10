package matrix

import (
	"path/filepath"
	"testing"
)

func TestDisplayPathIsRelativeInsideRepository(t *testing.T) {
	root := filepath.FromSlash("/Users/someone/repo")
	abs := filepath.Join(root, "UX-Music-Mac", "build", "UX Music Native.app")
	if got, want := DisplayPath(root, abs), "UX-Music-Mac/build/UX Music Native.app"; got != want {
		t.Fatalf("DisplayPath(inside) = %q, want %q", got, want)
	}
}

func TestDisplayPathFallsBackToBaseNameOutsideRepository(t *testing.T) {
	root := filepath.FromSlash("/Users/someone/repo")
	outside := filepath.FromSlash("/private/tmp/uxvbin-123/uxm")
	if got, want := DisplayPath(root, outside), "uxm"; got != want {
		t.Fatalf("DisplayPath(outside) = %q, want %q", got, want)
	}
}

func TestDisplayPathDoesNotMatchSiblingPrefix(t *testing.T) {
	root := filepath.FromSlash("/Users/someone/repo")
	sibling := filepath.FromSlash("/Users/someone/repo-other/file.txt")
	if got, want := DisplayPath(root, sibling), "file.txt"; got != want {
		t.Fatalf("DisplayPath(sibling) = %q, want %q", got, want)
	}
}
