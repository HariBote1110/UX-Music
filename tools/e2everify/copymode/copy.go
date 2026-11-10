// Package copymode prepares a private copy of a real data folder for the
// verification harness. The source is only ever opened for reading; every write
// goes into a fresh destination directory.
package copymode

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ErrMissing reports that the input folder does not exist.
var ErrMissing = errors.New("データフォルダが見つかりません")

// ErrNotRecognised reports that the folder has neither library.json nor a migrated store.
var ErrNotRecognised = errors.New("旧の library.json も、移行後のストア（repository.sqlite や migration-backup/）もありません")

const (
	lockName        = ".instance.lock"
	ipcDirName      = "ipc"
	copyingSuffix   = ".copying"
	legacyLibrary   = "library.json"
	migratedStore   = "repository.sqlite"
	migrationBackup = "migration-backup"
)

// Stats describes a finished copy.
type Stats struct {
	Files    int
	Bytes    int64
	Duration time.Duration
}

// Excluded reports whether a slash-separated path relative to the data folder is
// left out of the copy: the instance lock, the IPC socket folder and partial
// `.copying` leftovers. Matching is by exact name at the top level only.
func Excluded(rel string) bool {
	rel = filepath.ToSlash(rel)
	switch {
	case rel == lockName:
		return true
	case rel == ipcDirName || strings.HasPrefix(rel, ipcDirName+"/"):
		return true
	case strings.HasSuffix(rel, copyingSuffix):
		return true
	}
	return false
}

// ValidateInput refuses a folder that cannot be a legacy or migrated data folder.
func ValidateInput(dir string) error {
	info, err := os.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %s", ErrMissing, dir)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: %s はフォルダではありません", ErrMissing, dir)
	}
	if fileExists(filepath.Join(dir, legacyLibrary)) || fileExists(filepath.Join(dir, migratedStore)) || dirExists(filepath.Join(dir, migrationBackup)) {
		return nil
	}
	return fmt.Errorf("%w: %s", ErrNotRecognised, dir)
}

// Copy duplicates src into dst, skipping Excluded entries. dst must not exist or be empty.
// Only regular files are copied; symbolic links and other special entries are skipped.
func Copy(src, dst string) (Stats, error) {
	started := time.Now()
	if err := requireEmptyOrMissing(dst); err != nil {
		return Stats{}, err
	}
	var stats Stats
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(dst, 0o755)
		}
		if Excluded(rel) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		n, err := copyFile(path, target)
		if err != nil {
			return err
		}
		stats.Files++
		stats.Bytes += n
		return nil
	})
	stats.Duration = time.Since(started)
	return stats, err
}

// copyFile reads src with os.Open (never written) and creates target exclusively.
func copyFile(src, target string) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return 0, err
	}
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return 0, err
	}
	n, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return n, copyErr
	}
	return n, closeErr
}

func requireEmptyOrMissing(dst string) error {
	entries, err := os.ReadDir(dst)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		return fmt.Errorf("コピー先が空ではありません: %s", dst)
	}
	return nil
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
