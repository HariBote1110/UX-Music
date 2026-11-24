package server

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

type metadataFileChange struct {
	path   string
	backup string
}

// Keep an independent copy of the original bytes until the batch's library
// save succeeds. A hard link is NOT a backup here: the tag writer edits the
// file in place, so a linked backup would change along with the original
// and the rollback rename would restore nothing.
func metadataBackupFile(path string) (string, error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".ux-metadata-backup-*")
	if err != nil {
		return "", err
	}
	backup := f.Name()
	if err = f.Close(); err != nil {
		os.Remove(backup)
		return "", err
	}
	if err = os.Remove(backup); err != nil {
		return "", err
	}
	if err = copyFile(path, backup); err != nil {
		os.Remove(backup)
		return "", err
	}
	info, err := os.Stat(path)
	if err == nil {
		err = os.Chmod(backup, info.Mode().Perm())
	}
	if err != nil {
		os.Remove(backup)
		return "", err
	}
	if runtime.GOOS == "darwin" {
		_ = exec.Command("/bin/cp", "-p", path, backup).Run()
	}
	f, err = os.OpenFile(backup, os.O_RDWR, 0)
	if err != nil {
		os.Remove(backup)
		return "", err
	}
	err = f.Sync()
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(backup)
		return "", err
	}
	return backup, nil
}
func metadataFinishFiles(changes []metadataFileChange, committed bool) error {
	var result error
	for i := len(changes) - 1; i >= 0; i-- {
		change := changes[i]
		var err error
		if committed {
			err = os.Remove(change.backup)
		} else {
			err = os.Rename(change.backup, change.path)
		}
		if err != nil {
			// Keep a failed restoration's backup available for recovery.
			result = fmt.Errorf("退避ファイルの処理に失敗しました (%s): %w", change.backup, err)
		}
		if dir, e := os.Open(filepath.Dir(change.path)); e == nil {
			_ = dir.Sync()
			_ = dir.Close()
		}
	}
	return result
}
