// Package parity compares the legacy data folder with what the contract API returns
// for the same library. The legacy readers here are deliberately small: the
// migration package keeps its readers unexported, so the field names and the
// lyrics matching rule are copied from internal/migration (legacy.go, identities.go,
// history.go, lyrics.go, settings.go, playlists in identities.go) and kept pure.
package parity

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	migrationBackupDir = "migration-backup"
	migrationPrefix    = "migration_"
)

// LegacyTrack is one entry of the legacy library.json.
type LegacyTrack struct {
	ID     string
	Title  string
	Artist string
	Album  string
	Path   string
	Kind   string
	// ArtworkFull is artwork.full of the legacy entry (a file name under Artworks/), or "".
	ArtworkFull string
	Duration    float64
	HasDuration bool
}

// LegacyPlaylist is one Playlists/<name>.m3u8 file.
type LegacyPlaylist struct {
	Name    string
	Entries []string
}

// Snapshot is the pre-migration legacy input, read fully into memory.
type Snapshot struct {
	Dir string
	// DiskBase is the data folder that relative audio paths are resolved against (empty: Dir).
	DiskBase     string
	Library      []LegacyTrack
	Settings     map[string]any
	Playlists    []LegacyPlaylist
	Lyrics       map[string]string // base file name, extension included -> text
	ArtworkCount int               // files directly under Artworks/ (thumbnails excluded)

	counts map[string]any // the playcounts root, i.e. the count the old app displays
}

// ResolveLegacyDir returns the folder the legacy inputs must be read from. A folder
// migrated by the new app keeps the pre-migration inputs in migration-backup/<id>/,
// because the rewritten top-level JSON no longer matches the legacy files.
func ResolveLegacyDir(dataDir string) (string, error) {
	backupRoot := filepath.Join(dataDir, migrationBackupDir)
	entries, err := os.ReadDir(backupRoot)
	if errors.Is(err, fs.ErrNotExist) {
		return dataDir, nil
	}
	if err != nil {
		return "", err
	}
	var found []string
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), migrationPrefix) {
			found = append(found, filepath.Join(backupRoot, e.Name()))
		}
	}
	switch len(found) {
	case 0:
		return dataDir, nil
	case 1:
		return found[0], nil
	default:
		return "", fmt.Errorf("%d migration backups in %s; cannot choose the pre-migration inputs", len(found), backupRoot)
	}
}

// Load reads the legacy inputs of dir into memory. It never writes.
func Load(dir string) (*Snapshot, error) {
	s := &Snapshot{Dir: dir, Settings: map[string]any{}, Lyrics: map[string]string{}}
	roots := map[string]any{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		if len(strings.TrimSpace(string(raw))) == 0 {
			continue
		}
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, fmt.Errorf("read legacy %s: %w", e.Name(), err)
		}
		roots[strings.TrimSuffix(e.Name(), ".json")] = v
	}
	for _, t := range arrayOf(roots["library"]) {
		obj, _ := t.(map[string]any)
		s.Library = append(s.Library, parseTrack(obj))
	}
	if obj, ok := roots["settings"].(map[string]any); ok {
		s.Settings = obj
	}
	s.counts = displayedCounts(roots)

	if err := s.readDirFiles("Playlists", func(name string, raw []byte) {
		if filepath.Ext(name) != ".m3u8" {
			return
		}
		s.Playlists = append(s.Playlists, LegacyPlaylist{
			Name:    strings.TrimSuffix(name, ".m3u8"),
			Entries: ParseM3U8(strings.Split(string(raw), "\n")),
		})
	}); err != nil {
		return nil, err
	}
	if err := s.readDirFiles("Lyrics", func(name string, raw []byte) {
		s.Lyrics[name] = string(raw)
	}); err != nil {
		return nil, err
	}
	artworks, err := os.ReadDir(filepath.Join(dir, "Artworks"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, a := range artworks {
		if !a.IsDir() {
			s.ArtworkCount++
		}
	}
	return s, nil
}

// readDirFiles calls fn for every regular file directly inside sub, in name order.
func (s *Snapshot) readDirFiles(sub string, fn func(name string, raw []byte)) error {
	dir := filepath.Join(s.Dir, sub)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		fn(name, raw)
	}
	return nil
}

// LegacyCount returns the legacy play count of a track, looked up by path, then id.
func (s *Snapshot) LegacyCount(t LegacyTrack) (uint64, bool) {
	for _, key := range []string{t.Path, t.ID, filepath.Clean(filepath.Join(s.Dir, t.Path))} {
		if key == "" {
			continue
		}
		if raw, ok := s.counts[key]; ok {
			obj, _ := raw.(map[string]any)
			n, _ := number(obj["count"])
			return uint64(n), true
		}
	}
	return 0, false
}

// DiskPath is where the legacy audio path points on disk. Relative paths are
// relative to the legacy folder, as the migration's normalisePath does.
func (s *Snapshot) DiskPath(t LegacyTrack) string {
	if filepath.IsAbs(t.Path) {
		return filepath.Clean(t.Path)
	}
	base := s.DiskBase
	if base == "" {
		base = s.Dir
	}
	return filepath.Clean(filepath.Join(base, t.Path))
}

// displayedCounts returns the playcounts root, which is what the old app shows.
// The old app rebuilds it on every change as base + counted events
// (recalculateAllSyncPlayCounts, server/app_sync_auto.go:554), so it stays the
// displayed value after playcounts-base-migration; the base root is an
// intermediate value and is not read here.
func displayedCounts(roots map[string]any) map[string]any {
	if counts, ok := roots["playcounts"].(map[string]any); ok {
		return counts
	}
	return map[string]any{}
}

func parseTrack(obj map[string]any) LegacyTrack {
	t := LegacyTrack{
		ID:     textOf(obj["id"]),
		Title:  textOf(obj["title"]),
		Artist: textOf(obj["artist"]),
		Album:  textOf(obj["album"]),
		Path:   strings.TrimSpace(textOf(obj["path"])),
		Kind:   textOf(obj["type"]),
	}
	if art, ok := obj["artwork"].(map[string]any); ok {
		t.ArtworkFull = textOf(art["full"])
	}
	if d, ok := number(obj["duration"]); ok {
		t.Duration, t.HasDuration = d, true
	}
	if t.Kind == "" || t.Kind == "local" {
		t.Kind = "file"
	}
	return t
}

// ParseM3U8 returns the entries of an m3u8 body: trimmed, non-empty, not comments.
func ParseM3U8(lines []string) []string {
	out := []string{}
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		out = append(out, line)
	}
	return out
}

func arrayOf(v any) []any {
	a, _ := v.([]any)
	return a
}

func textOf(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return ""
}

func number(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	}
	return 0, false
}
