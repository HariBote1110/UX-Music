package repository

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSecretStore(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFileSecretStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	value := []byte("credential")
	ref, err := s.Put(context.Background(), value)
	if err != nil {
		t.Fatal(err)
	}
	value[0] = 'X'
	got, err := s.Get(context.Background(), ref)
	if err != nil || string(got) != "credential" {
		t.Fatal(string(got), err)
	}
	info, err := os.Stat(filepath.Join(dir, string(ref)))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	s2, err := OpenFileSecretStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err = s2.Get(context.Background(), ref)
	if err != nil || string(got) != "credential" {
		t.Fatal(err)
	}
	if _, err = s.Get(context.Background(), SecretRef("../escape")); err == nil {
		t.Fatal("unsafe ref accepted")
	}
	if err = s.Delete(context.Background(), ref); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Get(context.Background(), ref); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = s.Put(ctx, []byte("cancelled")); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
