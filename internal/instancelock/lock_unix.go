//go:build !windows

package instancelock

import (
	"errors"
	"os"
	"syscall"
)

// lockFile takes a non-blocking exclusive flock. Closing the file releases it.
func lockFile(file *os.File) error {
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return errLockWouldBlock
		}
		return err
	}
	return nil
}
