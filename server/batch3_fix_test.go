package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// F517: a stored playback.equaliser of JSON null must not panic the preamp
// migration (nil map assignment).
func TestMigrateEqualiserPreampNullEqualiser(t *testing.T) {
	dir := t.TempDir()
	repo, err := repository.Open(dir, repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	raw := []byte(`{"playback":{"equaliser":null}}`)
	if _, err = repo.Commit(context.Background(), repository.CommitRequest{Entities: []repository.EntityChange{{Collection: storage.Settings, ID: storage.SingletonID, Value: raw}}}); err != nil {
		t.Fatal(err)
	}
	if err := migrateEqualiserPreamp(context.Background(), repo); err != nil {
		t.Fatal(err)
	}
	snap, err := repo.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	got, _ := snap.Get(storage.Settings, storage.SingletonID)
	var settings map[string]any
	if err := json.Unmarshal(got, &settings); err != nil {
		t.Fatal(err)
	}
	eq := settings["playback"].(map[string]any)["equaliser"].(map[string]any)
	if eq["preampDb"] == nil {
		t.Fatalf("preampDb not migrated: %s", got)
	}
}

// F505: removing one playlist entry must not emit PlaylistChanged with
// Deleted=true for the parent playlist.
func TestRuntimeInvalidationEntryDeletionIsNotPlaylistDeletion(t *testing.T) {
	envelope, err := runtimeInvalidation(repository.Entity{Collection: storage.PlaylistEntries, ID: "pl1/e1", Value: nil}, "2", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	changed, err := envelope.Payload.AsPlaylistChanged()
	if err != nil {
		t.Fatal(err)
	}
	if changed.Deleted {
		t.Fatal("entry deletion reported as playlist deletion")
	}
	if changed.PlaylistId != "pl1" {
		t.Fatalf("playlist id=%q", changed.PlaylistId)
	}
	envelope, err = runtimeInvalidation(repository.Entity{Collection: storage.Playlists, ID: "pl1", Value: nil}, "2", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	changed, err = envelope.Payload.AsPlaylistChanged()
	if err != nil {
		t.Fatal(err)
	}
	if !changed.Deleted {
		t.Fatal("playlist deletion not reported as deleted")
	}
}

// F576: an empty service CLI invocation is a usage error, not a panic.
func TestRunServiceCLIEmptyArgs(t *testing.T) {
	if err := runServiceCLI(context.Background(), nil, nil, nil, nil); err == nil {
		t.Fatal("expected an error for empty args")
	}
}

// F566: canonicalisation must resolve a symlink followed by ".." the way
// the OS does (the parent of the symlink TARGET), not lexically.
func TestMetadataCanonicalPathSymlinkDotDot(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real")
	if err := os.MkdirAll(filepath.Join(real, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(real, "song.mp3")
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(filepath.Join(real, "sub"), link); err != nil {
		t.Fatal(err)
	}
	// Build the path by concatenation: filepath.Join would Clean the ".."
	// away before the function under test ever sees it.
	got := metadataCanonicalPath(link + "/../song.mp3")
	want, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("canonical=%q want %q", got, want)
	}
}

// F568: the metadata backup must be an independent copy — editing the
// original in place must not change the backup.
func TestMetadataBackupIsIndependentCopy(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "song.mp3")
	if err := os.WriteFile(path, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	backup, err := metadataBackupFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(backup)
	if err := os.WriteFile(path, []byte("modified in place"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(backup)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "original" {
		t.Fatalf("backup content=%q, want the original bytes", got)
	}
}

// F557: a failed copy must not leave a partial destination behind.
func TestCopyFileRemovesPartialDestination(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "out.mp3")
	// Reading a directory fails mid-copy after the destination is created.
	if err := copyFile(dir, dst); err == nil {
		t.Fatal("expected a copy error")
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("partial destination left behind: %v", err)
	}
}

// F591: a remote (sourceURL) song must not shadow the local song with the
// same id in byID; album resolution must use the local entry.
func TestBuildLibraryCollectionsRemoteTwinDoesNotShadowLocal(t *testing.T) {
	songs := []map[string]interface{}{
		{"id": "x", "album": "Alb", "artist": "Art", "albumartist": "Art", "path": "/x.flac"},
		{"id": "x", "album": "Alb", "artist": "Art", "sourceURL": "https://example.test/watch?v=x"},
	}
	got := buildLibraryCollections(songs)
	if len(got.Albums) != 1 || len(got.Albums[0].SongIDs) != 1 || got.Albums[0].SongIDs[0] != "x" {
		t.Fatalf("albums=%+v", got.Albums)
	}
	if len(got.Artists) != 1 || len(got.Artists[0].AlbumKeys) != 1 {
		t.Fatalf("artists=%+v", got.Artists)
	}
}

// F513: one Emit call must produce exactly one frontend event, including
// the zero-payload and multi-payload cases.
func TestAppAPIEmitterForwardsSingleEvent(t *testing.T) {
	var calls []any
	app := &App{ctx: context.Background(), playCountsEmitter: func(_ context.Context, _ string, data interface{}) {
		calls = append(calls, data)
	}}
	e := appAPIEmitter{app: app}
	e.Emit(context.Background(), "evt")
	e.Emit(context.Background(), "evt", "one")
	e.Emit(context.Background(), "evt", "a", "b")
	if len(calls) != 3 {
		t.Fatalf("emitted %d events for 3 Emit calls", len(calls))
	}
	if calls[0] != nil || calls[1] != "one" {
		t.Fatalf("calls=%v", calls)
	}
	if multi, ok := calls[2].([]any); !ok || len(multi) != 2 {
		t.Fatalf("multi-payload call forwarded as %T %v", calls[2], calls[2])
	}
}

// F588 (verification record): every local-only contract path must classify
// as absent on LAN with the current registry — no LAN pattern shadows it.
func TestLanOperationAbsentForLocalPaths(t *testing.T) {
	for _, path := range []string{"/v1/local/settings", "/v1/local/cache", "/v1/local/sync/policy", "/v1/local/pairing-invitations/inv1"} {
		req, err := http.NewRequest(http.MethodGet, path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !lanOperationAbsent(req) {
			t.Fatalf("%s not classified as LAN-absent", path)
		}
	}
}
