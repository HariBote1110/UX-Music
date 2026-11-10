package fixture

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ux-music-sidecar/internal/migration"
)

func TestDefinitionMeetsMinimumShape(t *testing.T) {
	spec := Definition()
	if len(spec.Tracks) < 6 {
		t.Fatalf("tracks = %d, want at least 6", len(spec.Tracks))
	}
	if n := distinct(spec.Tracks, func(tr Track) string { return tr.Album }); n < 2 {
		t.Fatalf("albums = %d, want at least 2", n)
	}
	if n := distinct(spec.Tracks, func(tr Track) string { return tr.Artist }); n < 2 {
		t.Fatalf("artists = %d, want at least 2", n)
	}
	if len(spec.Playlists) < 1 {
		t.Fatalf("playlists = %d, want at least 1", len(spec.Playlists))
	}
	if len(spec.Artworks) < 1 {
		t.Fatalf("artworks = %d, want at least 1", len(spec.Artworks))
	}
}

func TestGenerateWritesManifestCountsDerivedFromDefinition(t *testing.T) {
	dir := t.TempDir()
	spec := Definition()
	m, err := Generate(dir)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if m.TrackCount != len(spec.Tracks) {
		t.Errorf("TrackCount = %d, want %d", m.TrackCount, len(spec.Tracks))
	}
	if want := distinct(spec.Tracks, func(tr Track) string { return tr.Album }); m.AlbumCount != want {
		t.Errorf("AlbumCount = %d, want %d", m.AlbumCount, want)
	}
	if want := distinct(spec.Tracks, func(tr Track) string { return tr.Artist }); m.ArtistCount != want {
		t.Errorf("ArtistCount = %d, want %d", m.ArtistCount, want)
	}
	if m.PlaylistCount != len(spec.Playlists) {
		t.Errorf("PlaylistCount = %d, want %d", m.PlaylistCount, len(spec.Playlists))
	}
	if m.LyricsCount != len(spec.Tracks) {
		t.Errorf("LyricsCount = %d, want %d (one per track)", m.LyricsCount, len(spec.Tracks))
	}
	if m.ArtworkCount != len(spec.Artworks) {
		t.Errorf("ArtworkCount = %d, want %d", m.ArtworkCount, len(spec.Artworks))
	}
}

func TestGenerateWritesLegacyLayoutOnDisk(t *testing.T) {
	dir := t.TempDir()
	spec := Definition()
	if _, err := Generate(dir); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	for _, tr := range spec.Tracks {
		info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(tr.Path())))
		if err != nil {
			t.Fatalf("audio file for %s: %v", tr.ID, err)
		}
		if info.Size() <= 44 {
			t.Errorf("audio file for %s has no samples (%d bytes)", tr.ID, info.Size())
		}
		if _, err := os.Stat(filepath.Join(dir, "Lyrics", tr.Stem+".lrc")); err != nil {
			t.Errorf("lyrics for %s: %v", tr.ID, err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, "library.json"))
	if err != nil {
		t.Fatalf("library.json: %v", err)
	}
	var entries []map[string]any
	if err := json.Unmarshal(raw, &entries); err != nil {
		t.Fatalf("library.json is not an array: %v", err)
	}
	if len(entries) != len(spec.Tracks) {
		t.Errorf("library.json entries = %d, want %d", len(entries), len(spec.Tracks))
	}
	for _, p := range spec.Playlists {
		if _, err := os.Stat(filepath.Join(dir, "Playlists", p.Title+".m3u8")); err != nil {
			t.Errorf("playlist %s: %v", p.Title, err)
		}
	}
	for _, a := range spec.Artworks {
		if _, err := os.Stat(filepath.Join(dir, "Artworks", a)); err != nil {
			t.Errorf("artwork %s: %v", a, err)
		}
	}
}

func TestMigrationReaderAcceptsGeneratedFixture(t *testing.T) {
	dir := t.TempDir()
	spec := Definition()
	if _, err := Generate(dir); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	result, err := migration.Plan(context.Background(), dir)
	if err != nil {
		t.Fatalf("migration.Plan rejected the fixture: %v", err)
	}
	migrated := 0
	for key := range result.IDMappings {
		if strings.HasPrefix(key, "track:library:") {
			migrated++
		}
	}
	if migrated != len(spec.Tracks) {
		t.Errorf("migrated library tracks = %d, want %d", migrated, len(spec.Tracks))
	}
}

func distinct(tracks []Track, key func(Track) string) int {
	seen := map[string]bool{}
	for _, tr := range tracks {
		seen[key(tr)] = true
	}
	return len(seen)
}
