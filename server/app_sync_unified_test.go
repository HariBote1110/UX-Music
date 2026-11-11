package server

import (
	"path/filepath"
	"testing"

	"ux-music-sidecar/internal/store"
)

func TestGetUnifiedLibraryMarksLocalSongs(t *testing.T) {
	newTempSyncStore(t)
	localPath := filepath.Join(t.TempDir(), "local.flac")
	if err := store.Instance.Save("library", []map[string]interface{}{
		{"id": "local-1", "path": localPath, "title": "Local", "artist": "Artist", "album": "Album", "duration": 180.0},
	}); err != nil {
		t.Fatalf("seed library: %v", err)
	}

	result, err := NewApp().GetUnifiedLibrary()
	if err != nil {
		t.Fatalf("GetUnifiedLibrary: %v", err)
	}
	songs, _ := result["songs"].([]interface{})
	if len(songs) != 1 {
		t.Fatalf("expected one local song, got %#v", result)
	}
	song, _ := songs[0].(map[string]interface{})
	if song["syncAvailability"] != "local" || song["path"] != localPath {
		t.Fatalf("expected local availability, got %#v", song)
	}
}
