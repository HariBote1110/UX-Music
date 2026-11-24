package pairingservice

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
)

var secretRefPattern = regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)

// errInvalidSecretFile reports a stored secret whose file is not a regular
// file, so the entry is unusable rather than merely missing.
var errInvalidSecretFile = errors.New("invalid secret file")

type FileSecretStore struct{ dir string }

func NewFileSecretStore(dir string) (*FileSecretStore, error) {
	if e := os.MkdirAll(dir, 0700); e != nil {
		return nil, e
	}
	// MkdirAll and Chmod both follow symlinks, so a planted symlink at dir
	// would make the Chmod below tighten an arbitrary directory instead.
	info, e := os.Lstat(dir)
	if e != nil {
		return nil, e
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, errors.New("secret store path is not a directory")
	}
	if e := os.Chmod(dir, 0700); e != nil {
		return nil, e
	}
	return &FileSecretStore{dir: dir}, nil
}
func (s *FileSecretStore) path(ref string) (string, error) {
	if !secretRefPattern.MatchString(ref) {
		return "", errors.New("invalid secret reference")
	}
	return filepath.Join(s.dir, ref), nil
}
func (s *FileSecretStore) Put(ref string, data []byte) error {
	path, e := s.path(ref)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(s.dir, ".secret-")
	if e != nil {
		return e
	}
	name := f.Name()
	defer os.Remove(name)
	if e = f.Chmod(0600); e == nil {
		_, e = f.Write(data)
	}
	if e == nil {
		e = f.Sync()
	}
	closeError := f.Close()
	if e != nil {
		return e
	}
	if closeError != nil {
		return closeError
	}
	if e = os.Rename(name, path); e != nil {
		return e
	}
	directory, e := os.Open(s.dir)
	if e != nil {
		return e
	}
	defer directory.Close()
	return directory.Sync()
}
func (s *FileSecretStore) Get(ref string) ([]byte, error) {
	path, e := s.path(ref)
	if e != nil {
		return nil, e
	}
	info, e := os.Lstat(path)
	if e != nil {
		return nil, e
	}
	if !info.Mode().IsRegular() {
		return nil, errInvalidSecretFile
	}
	return os.ReadFile(path)
}
func (s *FileSecretStore) Delete(ref string) error {
	path, e := s.path(ref)
	if e != nil {
		return e
	}
	e = os.Remove(path)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	return e
}
