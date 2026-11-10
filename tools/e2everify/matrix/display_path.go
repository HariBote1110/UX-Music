package matrix

import (
	"path/filepath"
	"strings"
)

// DisplayPath returns p relative to the repository root (slash-separated) when p lies inside
// it, and otherwise only the base name, so that generated outputs never name the user's home.
// A relative p is taken to be relative to root already.
func DisplayPath(root, p string) string {
	if p == "" {
		return ""
	}
	abs := p
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(root, p)
	}
	rel, err := filepath.Rel(root, abs)
	if err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(rel)
	}
	return filepath.Base(p)
}
