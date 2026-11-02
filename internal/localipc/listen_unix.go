//go:build !windows

package localipc

import (
	"errors"
	"net"
	"os"
	"path/filepath"
)

func Listen(path string) (net.Listener, error) {
	dir := filepath.Dir(path)
	if dir == "." || dir == string(filepath.Separator) {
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
