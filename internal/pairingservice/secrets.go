package pairingservice

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
)

var secretRefPattern = regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)

type FileSecretStore struct{ dir string }

func NewFileSecretStore(dir string) (*FileSecretStore, error) {
	if e := os.MkdirAll(dir, 0700); e != nil {
		return nil, e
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
		return nil, errors.New("invalid secret file")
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
