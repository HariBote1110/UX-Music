//go:build windows

package repository

import (
	"fmt"
	"os"
)

// syncDirectory is a no-op on Windows: FlushFileBuffers is not valid for
// directory handles there (a read-only handle cannot flush), and NTFS
// journals directory metadata, so there is no equivalent call to make.
func syncDirectory(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("sync target is not a directory: %s", path)
	}
	return nil
}
