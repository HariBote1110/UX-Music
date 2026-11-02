package store

import (
	"context"
	"encoding/json"
	"testing"

	"ux-music-sidecar/internal/config"
)

func TestRepositorySharesLegacyStore(t *testing.T) {
	previous := config.GetUserDataPath()
	config.SetUserDataPath(t.TempDir())
	t.Cleanup(func() { config.SetUserDataPath(previous) })
	s := &Store{}
	t.Cleanup(func() { s.Close() })
	first, err := s.Repository()
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Save("seam", map[string]string{"value": "shared"}); err != nil {
		t.Fatal(err)
	}
	second, err := s.Repository()
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatal("repository handle changed")
	}
	snap, err := first.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	raw, ok := snap.Get("legacy", "seam")
	if !ok {
		t.Fatal("legacy save not visible through repository")
	}
	var value map[string]string
	if err = json.Unmarshal(raw, &value); err != nil {
		t.Fatal(err)
	}
	if value["value"] != "shared" {
		t.Fatal(value)
	}
	if err = snap.Err(); err != nil {
		t.Fatal(err)
	}
}
