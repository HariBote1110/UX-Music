//go:build !windows

package localipc

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

func Listen(path string) (net.Listener, error) {
	dir := filepath.Dir(path)
	// The directory is chmod'ed to 0700 below, so it must be a dedicated
	// directory: a relative path would tighten a parent ("." or ".."), and a
	// socket placed directly in the shared temp directory would tighten that.
	if !filepath.IsAbs(dir) || dir == string(filepath.Separator) || dir == filepath.Clean(os.TempDir()) {
		return nil, errors.New("private socket directory required")
	}
	if e := os.MkdirAll(dir, 0700); e != nil {
		return nil, e
	}
	s, e := os.Lstat(dir)
	if e != nil {
		return nil, e
	}
	if !s.IsDir() || s.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("socket directory must be a real directory")
	}
	if e := os.Chmod(dir, 0700); e != nil {
		return nil, e
	}
	if e := claimSocketPath(path); e != nil {
		return nil, e
	}
	l, e := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if e != nil {
		return nil, e
	}
	if e = os.Chmod(path, 0600); e != nil {
		_ = l.Close()
		return nil, e
	}
	return l, nil
}

// claimSocketPath clears a stale socket left by a process that was killed
// before it could unlink its socket. A live listener is never displaced: when
// a connection succeeds the path is left for bind to report as in use. Any
// non-socket file is refused and left untouched.
func claimSocketPath(path string) error {
	s, e := os.Lstat(path)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	if s.Mode().Type() != os.ModeSocket {
		return fmt.Errorf("%s exists and is not a socket", path)
	}
	c, e := net.DialTimeout("unix", path, time.Second)
	if e == nil {
		_ = c.Close()
		return nil
	}
	if errors.Is(e, syscall.ECONNREFUSED) || os.IsNotExist(e) {
		if e := os.Remove(path); e != nil && !os.IsNotExist(e) {
			return e
		}
		return nil
	}
	return e
}
