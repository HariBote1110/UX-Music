//go:build darwin

package repository

import "syscall"

// Darwin reports ru_maxrss in bytes; this is the process lifetime high-water mark.
func residentBytes() uint64 {
	var usage syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &usage) != nil {
		return 0
	}
	return uint64(usage.Maxrss)
}
