//go:build windows

package instancelock

import (
	"os"
	"syscall"
	"unsafe"
)

var procLockFileEx = syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")

// errorLockViolation is ERROR_LOCK_VIOLATION: the locked range conflicts with
// a lock held through another handle.
const errorLockViolation = 33

// lockFile takes a non-blocking exclusive lock on the first byte of the file
// via LockFileEx. Closing the file (the release path) drops the lock, matching
// the Unix flock behaviour.
func lockFile(file *os.File) error {
	const (
		lockfileExclusiveLock   = 0x00000002
		lockfileFailImmediately = 0x00000001
	)
	var overlapped syscall.Overlapped
	r, _, callErr := procLockFileEx.Call(
		file.Fd(),
		uintptr(lockfileExclusiveLock|lockfileFailImmediately),
		0,
		1,
		0,
		uintptr(unsafe.Pointer(&overlapped)),
	)
	if r != 0 {
		return nil
	}
	if errno, ok := callErr.(syscall.Errno); ok && errno == errorLockViolation {
		return errLockWouldBlock
	}
	return callErr
}
