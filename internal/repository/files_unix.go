//go:build !windows

package repository

import (
	"fmt"
	"os"
)

func syncDirectory(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		// Syncing a regular file would succeed without persisting the
		// directory entry the caller means to make durable.
		return fmt.Errorf("sync target is not a directory: %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
