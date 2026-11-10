package parity

import (
	"os"
	"path/filepath"
	"testing"
)

func mkfile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestResolveLegacyDirUnmigratedUsesDataFolder(t *testing.T) {
	dir := t.TempDir()
	mkfile(t, filepath.Join(dir, "library.json"), "[]")
	got, err := ResolveLegacyDir(dir)
	if err != nil || got != dir {
		t.Fatalf("ResolveLegacyDir = %q, %v; want the data folder", got, err)
	}
}

func TestResolveLegacyDirMigratedUsesBackup(t *testing.T) {
	dir := t.TempDir()
	// The rewritten top-level JSON must be ignored in favour of the pre-migration backup.
	mkfile(t, filepath.Join(dir, "library.json"), `[{"id":"rewritten"}]`)
	mkfile(t, filepath.Join(dir, "migration-backup", "migration_abc", "library.json"), `[{"id":"original"}]`)
	got, err := ResolveLegacyDir(dir)
	want := filepath.Join(dir, "migration-backup", "migration_abc")
	if err != nil || got != want {
		t.Fatalf("ResolveLegacyDir = %q, %v; want %q", got, err, want)
	}
}

func TestResolveLegacyDirRefusesAmbiguousBackups(t *testing.T) {
	dir := t.TempDir()
	mkfile(t, filepath.Join(dir, "migration-backup", "migration_a", "library.json"), "[]")
	mkfile(t, filepath.Join(dir, "migration-backup", "migration_b", "library.json"), "[]")
	if _, err := ResolveLegacyDir(dir); err == nil {
		t.Fatal("two migration backups: want an error")
	}
}

func TestLoadReadsLegacyRootsAndPlaylists(t *testing.T) {
	dir := t.TempDir()
	mkfile(t, filepath.Join(dir, "library.json"), `[{"id":"t1","title":"Song","artist":"A","album":"B","duration":12.5,"path":"Music/s.wav"}]`)
	mkfile(t, filepath.Join(dir, "settings.json"), `{"volume":0.5}`)
	mkfile(t, filepath.Join(dir, "playcounts.json"), `{"Music/s.wav":{"count":4}}`)
	mkfile(t, filepath.Join(dir, "Playlists", "Mix.m3u8"), "#EXTM3U\nMusic/s.wav\n")
	mkfile(t, filepath.Join(dir, "Lyrics", "s.lrc"), "[00:01.00]x")
	mkfile(t, filepath.Join(dir, "Artworks", "cover.png"), "png")
	mkfile(t, filepath.Join(dir, "Artworks", "thumbnails", "cover.png"), "png")

	snap, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Library) != 1 || snap.Library[0].ID != "t1" || !snap.Library[0].HasDuration || snap.Library[0].Duration != 12.5 {
		t.Fatalf("library = %+v", snap.Library)
	}
	if n, ok := snap.LegacyCount(snap.Library[0]); !ok || n != 4 {
		t.Errorf("LegacyCount = %d, %t; want 4, true", n, ok)
	}
	if len(snap.Playlists) != 1 || snap.Playlists[0].Name != "Mix" || len(snap.Playlists[0].Entries) != 1 {
		t.Errorf("playlists = %+v", snap.Playlists)
	}
	if snap.Lyrics["s.lrc"] != "[00:01.00]x" {
		t.Errorf("lyrics = %v", snap.Lyrics)
	}
	if snap.ArtworkCount != 1 {
		t.Errorf("ArtworkCount = %d, want 1 (thumbnails excluded)", snap.ArtworkCount)
	}
	if snap.Settings["volume"] != 0.5 {
		t.Errorf("settings = %v", snap.Settings)
	}
}

func TestDiskPathResolvesAgainstDataFolderNotBackup(t *testing.T) {
	// Pre-migration inputs live in migration-backup/<id>/, but audio paths are relative to the data folder.
	snap := &Snapshot{Dir: "/data/migration-backup/migration_x", DiskBase: "/data"}
	got := snap.DiskPath(LegacyTrack{Path: "Music/a.wav"})
	if got != "/data/Music/a.wav" {
		t.Errorf("DiskPath = %q, want /data/Music/a.wav", got)
	}
	abs := snap.DiskPath(LegacyTrack{Path: "/elsewhere/b.wav"})
	if abs != "/elsewhere/b.wav" {
		t.Errorf("absolute DiskPath = %q", abs)
	}
}

// The old app shows the playcounts root even after the base migration marker:
// recalculateAllSyncPlayCounts rebuilds it as base + counted events on every change.
// The base root is an intermediate value and must not be what "legacy" means.
func TestLegacyCountIsWhatOldAppDisplaysAfterBaseMigration(t *testing.T) {
	dir := t.TempDir()
	mkfile(t, filepath.Join(dir, "library.json"), `[{"id":"t1","title":"Song","artist":"A","album":"B","duration":12.5,"path":"Music/s.wav"}]`)
	mkfile(t, filepath.Join(dir, "playcounts-base-migration.json"), `{"migrated":true}`)
	mkfile(t, filepath.Join(dir, "playcounts-base.json"), `{"Music/s.wav":{"count":3}}`)
	mkfile(t, filepath.Join(dir, "playcounts.json"), `{"Music/s.wav":{"count":5}}`)

	snap, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if n, ok := snap.LegacyCount(snap.Library[0]); !ok || n != 5 {
		t.Errorf("LegacyCount = %d, %t; want 5 (the displayed playcounts root), true", n, ok)
	}
}
