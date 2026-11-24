package server

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

func metadataCanonicalPath(p string) string {
	if !filepath.IsAbs(p) {
		// Make the path absolute WITHOUT filepath.Abs: Abs lexically
		// cleans ".." components, which resolves a symlink followed by
		// ".." differently from the OS and can canonicalize to the wrong
		// file. EvalSymlinks below walks the components itself.
		if wd, err := os.Getwd(); err == nil {
			p = wd + string(filepath.Separator) + p
		}
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved
	}
	// Resolve existing parents too, including destinations not yet created.
	parent := filepath.Dir(p)
	if parent != p {
		return filepath.Join(metadataCanonicalPath(parent), filepath.Base(p))
	}
	return filepath.Clean(p)
}
func metadataPathWithin(p, root string) bool {
	if p == "" || root == "" {
		return false
	}
	rel, err := filepath.Rel(metadataCanonicalPath(root), metadataCanonicalPath(p))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

var metadataBusy = struct {
	sync.Mutex
	paths map[string]bool
}{paths: map[string]bool{}}

// reserveMetadataPaths also accepts directories for writers with dynamic filenames.
// Acquiring and checking are atomic in both directions.
func reserveMetadataPaths(paths ...string) (func(), error) {
	metadataBusy.Lock()
	defer metadataBusy.Unlock()
	keys := map[string]bool{}
	for _, p := range paths {
		if p != "" {
			keys[metadataCanonicalPath(p)] = true
		}
	}
	for key := range keys {
		for active := range metadataBusy.paths {
			if metadataPathWithin(key, active) || metadataPathWithin(active, key) {
				return nil, fmt.Errorf("このファイルは別の処理で使用中です。")
			}
		}
	}
	for key := range keys {
		metadataBusy.paths[key] = true
	}
	return func() {
		metadataBusy.Lock()
		defer metadataBusy.Unlock()
		for key := range keys {
			delete(metadataBusy.paths, key)
		}
	}, nil
}
