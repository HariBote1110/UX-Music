package repository

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
)

// SecretRef is an opaque reference; repository records contain references only.
type SecretRef string
type SecretStore interface {
	Put(context.Context, []byte) (SecretRef, error)
	Get(context.Context, SecretRef) ([]byte, error)
	Delete(context.Context, SecretRef) error
}
type FileSecretStore struct{ directory string }

func OpenFileSecretStore(directory string) (*FileSecretStore, error) {
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	if err := os.Chmod(directory, 0700); err != nil {
		return nil, err
	}
	return &FileSecretStore{directory}, nil
}
func (s *FileSecretStore) path(ref SecretRef) (string, error) {
	raw, err := hex.DecodeString(string(ref))
	if err != nil || len(raw) != 32 || hex.EncodeToString(raw) != string(ref) {
		return "", errors.New("invalid secret reference")
	}
	return filepath.Join(s.directory, string(ref)), nil
}
func (s *FileSecretStore) Put(ctx context.Context, value []byte) (SecretRef, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		return "", err
	}
	ref := SecretRef(hex.EncodeToString(key[:]))
	path, _ := s.path(ref)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	ok := false
	defer func() {
		f.Close()
		if !ok {
			os.Remove(path)
		}
	}()
	if _, err = f.Write(value); err != nil {
		return "", err
	}
	if err = f.Sync(); err != nil {
		return "", err
	}
	if err = f.Close(); err != nil {
		return "", err
	}
	if err = syncDirectory(s.directory); err != nil {
		return "", err
	}
	ok = true
	return ref, nil
}
func (s *FileSecretStore) Get(ctx context.Context, ref SecretRef) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path, err := s.path(ref)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return nil, errors.New("secret file must be regular with mode 0600")
	}
	return os.ReadFile(path)
}
func (s *FileSecretStore) Delete(ctx context.Context, ref SecretRef) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	path, err := s.path(ref)
	if err != nil {
		return err
	}
	if err = os.Remove(path); err != nil {
		return err
	}
	return syncDirectory(s.directory)
}
