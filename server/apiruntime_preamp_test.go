package server

import (
	"context"
	"encoding/json"
	"testing"
	"ux-music-sidecar/internal/phase3adapters"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func TestP4K2StoredPreampMigration(t *testing.T) {
	dir := t.TempDir()
	repo, err := repository.Open(dir, repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	raw, _ := json.Marshal(runtimeDefaultSettings())
	var old map[string]any
	_ = json.Unmarshal(raw, &old)
	eq := old["playback"].(map[string]any)["equaliser"].(map[string]any)
	delete(eq, "preampDb")
	raw, _ = json.Marshal(old)
	if _, err = repo.Commit(context.Background(), repository.CommitRequest{Entities: []repository.EntityChange{{Collection: storage.Settings, ID: storage.SingletonID, Value: raw}}}); err != nil {
		t.Fatal(err)
	}
	r := runtimeFor(t, APIRuntimeOptions{DataDir: dir, Phase3: phase3adapters.Options{Repository: repo}})
	snap, err := repo.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	raw, _ = snap.Get(storage.Settings, storage.SingletonID)
	var migrated map[string]any
	_ = json.Unmarshal(raw, &migrated)
	eq = migrated["playback"].(map[string]any)["equaliser"].(map[string]any)
	if eq["preampDb"] == nil {
		t.Fatalf("stored settings not migrated: %s", raw)
	}
	settings := playbackCall(t, r, "getSettings", map[string]any{})
	encoded, _ := json.Marshal(settings)
	var current map[string]any
	_ = json.Unmarshal(encoded, &current)
	if eq["preampDb"] != current["playback"].(map[string]any)["equaliser"].(map[string]any)["preampDb"] {
		t.Fatal("stored default differs from service")
	}
}
