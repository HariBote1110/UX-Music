package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/repository"
)

func TestStoreAdapterImportOneCommit(t *testing.T) {
	s := newTempStore(t)
	writeJSON(t, "one", `[1]`)
	writeJSON(t, "two", `{"two":2}`)
	if _, err := s.Load("one"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := repository.Open(config.GetUserDataPath(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	snap, err := r.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	if snap.Revision() != "1" {
		t.Fatal(snap.Revision())
	}
	rows, _ := snap.List("legacy", repository.ListOptions{Limit: 100})
	if len(rows) != 2 {
		t.Fatal(rows)
	}
	for _, name := range []string{"one", "two"} {
		if _, err := os.Stat(s.GetPath(name)); err != nil {
			t.Fatal(err)
		}
	}
}
func TestStoreAdapterSaveDurable(t *testing.T) {
	s := newTempStore(t)
	defer s.Close()
	if err := s.Save("settings", map[string]interface{}{"ok": true}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	r, err := repository.Open(config.GetUserDataPath(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	snap, err := r.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snap.Revision() != "1" {
		t.Fatal(snap.Revision())
	}
	if _, ok := snap.Get("legacy", "settings"); !ok {
		t.Fatal("missing durable value")
	}
	snap.Close()
	r.Close()
	if err := os.WriteFile(filepath.Join(config.GetUserDataPath(), "settings.json"), []byte(`{"ok":false}`), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadMap("settings")
	if err != nil || got["ok"] != true {
		t.Fatalf("repository not authoritative: %v %v", got, err)
	}
	if got, err := s.Load("missing"); got != nil || err != nil {
		t.Fatal(got, err)
	}
	a, err := s.LoadSlice("missing")
	if a == nil || err != nil {
		t.Fatal(a, err)
	}
	m, err := s.LoadMap("missing")
	if m == nil || err != nil {
		t.Fatal(m, err)
	}
}

func TestStoreAdapterInvalidImportIsAtomic(t *testing.T) {
	s := newTempStore(t)
	defer s.Close()
	writeJSON(t, "a", `[1]`)
	writeJSON(t, "z", `broken`)
	if _, err := s.Load("a"); err == nil {
		t.Fatal("invalid import accepted")
	}
	r, err := repository.Open(config.GetUserDataPath(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	snap, err := r.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	rows, _ := snap.List("legacy", repository.ListOptions{Limit: 100})
	if snap.Revision() != "0" || len(rows) != 0 {
		t.Fatal("partial legacy import")
	}
}
func TestStoreAdapterPathAndReadIsolation(t *testing.T) {
	s := newTempStore(t)
	defer s.Close()
	if err := s.Save("data", map[string]interface{}{"value": "old"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.LoadMap("data")
	if err != nil {
		t.Fatal(err)
	}
	got["value"] = "mutated"
	got, err = s.LoadMap("data")
	if err != nil || got["value"] != "old" {
		t.Fatal(got, err)
	}
	config.SetUserDataPath(t.TempDir())
	if got, err := s.Load("data"); got != nil || err != nil {
		t.Fatal("path not switched", got, err)
	}
}
