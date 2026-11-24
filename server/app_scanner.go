package server

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/pathutil"
	"ux-music-sidecar/internal/scanner"
	"ux-music-sidecar/internal/store"

	"github.com/google/uuid"
)

// ScanLibrary calls the existing ScanLibrary logic
func (a *App) ScanLibrary(paths []string) scanner.ScanResult {
	fmt.Printf("[Wails] Scanning library: %v\n", paths)
	artworksDir := filepath.Join(config.GetUserDataPath(), "Artworks")
	libraryPath, err := a.getOrPromptLibraryPath()
	if err != nil {
		fmt.Printf("[Wails] Failed to prepare library path: %v\n", err)
		scanResult := scanner.ScanResult{Songs: []scanner.Song{}, Count: 0, Time: 0}
		a.emit("scan-complete", scanResult.Songs)
		return scanResult
	}
	if libraryPath == "" {
		fmt.Println("[Wails] Library path selection cancelled")
		scanResult := scanner.ScanResult{Songs: []scanner.Song{}, Count: 0, Time: 0}
		a.emit("scan-complete", scanResult.Songs)
		return scanResult
	}

	scanResult := scanner.ScanLibrary(paths, artworksDir)
	importedSongs := importSongsToLibrary(scanResult.Songs, libraryPath)
	scanResult.Songs = importedSongs
	scanResult.Count = len(importedSongs)

	// Merge newly scanned songs into persisted library (dedupe by path).
	// A failed load must not be treated as an empty library: the Save below
	// would then persist only this scan's songs and wipe the rest. The scan
	// result is still reported; it is merged on the next healthy scan.
	existingSongs, loadErr := store.Instance.LoadSlice("library")
	if loadErr != nil {
		fmt.Printf("[Wails] Failed to load library for scan merge: %v\n", loadErr)
	}
	existingPathIndex := map[string]int{}
	for i, item := range existingSongs {
		if m, ok := item.(map[string]interface{}); ok {
			if p, ok := m["path"].(string); ok && p != "" {
				existingPathIndex[p] = i
			}
		}
	}

	newSongs := make([]scanner.Song, 0, len(scanResult.Songs))
	for _, song := range scanResult.Songs {
		if song.Path == "" {
			continue
		}
		if idx, exists := existingPathIndex[song.Path]; exists {
			if existingMap, ok := existingSongs[idx].(map[string]interface{}); ok {
				mergeScannedSong(existingMap, song)
			}
			continue
		}
		existingPathIndex[song.Path] = len(existingSongs)
		existingSongs = append(existingSongs, song)
		newSongs = append(newSongs, song)
	}

	if loadErr == nil {
		_ = store.Instance.Save("library", existingSongs)
	}
	a.emit("scan-complete", newSongs)
	a.queueLoudnessAnalysis(extractSongPaths(newSongs))

	scanResult.Songs = newSongs
	scanResult.Count = len(newSongs)
	return scanResult
}

func loadSettingsMap() map[string]interface{} {
	settings, _ := store.Instance.LoadMap("settings")
	return settings
}

func (a *App) getOrPromptLibraryPath() (string, error) {
	settings := loadSettingsMap()
	libraryPath, _ := settings["libraryPath"].(string)
	libraryPath = strings.TrimSpace(libraryPath)
	if libraryPath != "" {
		return libraryPath, nil
	}

	selectedPath, err := a.dialogs.OpenDirectoryDialog(a.ctx, DialogOptions{
		Title: "ライブラリとして使用するフォルダを選択してください",
	})
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(selectedPath) == "" {
		return "", nil
	}

	settings["libraryPath"] = selectedPath
	if err := store.Instance.Save("settings", settings); err != nil {
		return "", err
	}
	a.emit("settings-loaded", settings)
	return selectedPath, nil
}

func (a *App) SetLibraryPath() (string, error) {
	selectedPath, err := a.dialogs.OpenDirectoryDialog(a.ctx, DialogOptions{
		Title: "ライブラリフォルダを選択してください",
	})
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(selectedPath) == "" {
		return "", nil
	}

	settings := loadSettingsMap()
	settings["libraryPath"] = selectedPath
	if err := store.Instance.Save("settings", settings); err != nil {
		return "", err
	}

	a.emit("settings-loaded", settings)
	a.emit("show-notification", "ライブラリフォルダを設定しました。")
	return selectedPath, nil
}

func importSongsToLibrary(songs []scanner.Song, libraryPath string) []scanner.Song {
	imported := make([]scanner.Song, 0, len(songs))
	seenDestinations := make(map[string]struct{}, len(songs))

	for _, song := range songs {
		if song.Path == "" {
			continue
		}

		// Managed files retain their location even after external tag edits.
		// External originals still use the tag-derived destination; changing their
		// tags can create another import because no provenance is recorded.
		if metadataPathWithin(song.Path, libraryPath) {
			key := metadataCanonicalPath(song.Path)
			if _, exists := seenDestinations[key]; !exists {
				seenDestinations[key] = struct{}{}
				imported = append(imported, song)
			}
			continue
		}

		artistDir := sanitiseFileName(song.AlbumArtist)
		if artistDir == "_" {
			artistDir = sanitiseFileName(song.Artist)
		}
		if artistDir == "_" {
			artistDir = "Unknown Artist"
		}

		albumDir := sanitiseFileName(song.Album)
		if albumDir == "_" {
			albumDir = "Unknown Album"
		}

		fileName := sanitiseFileName(filepath.Base(song.Path))
		destDir := filepath.Join(libraryPath, artistDir, albumDir)
		destPath := filepath.Join(destDir, fileName)

		if _, exists := seenDestinations[destPath]; exists {
			continue
		}
		seenDestinations[destPath] = struct{}{}

		if !samePath(song.Path, destPath) {
			if err := os.MkdirAll(destDir, 0755); err != nil {
				fmt.Printf("[Import] Failed to create directory %s: %v\n", destDir, err)
				continue
			}
			if _, err := os.Stat(destPath); os.IsNotExist(err) {
				if err := copyFile(song.Path, destPath); err != nil {
					fmt.Printf("[Import] Failed to copy %s -> %s: %v\n", song.Path, destPath, err)
					continue
				}
			}
		}

		song.Path = destPath
		song.ID = uuid.NewString()
		if info, statErr := os.Stat(destPath); statErr == nil {
			song.FileSize = info.Size()
		}
		imported = append(imported, song)
	}

	sortSongsForLibrary(imported)
	return imported
}

func sortSongsForLibrary(songs []scanner.Song) {
	sort.SliceStable(songs, func(i, j int) bool {
		left := songs[i]
		right := songs[j]

		if cmp := compareSortText(firstNonEmpty(left.AlbumArtist, left.Artist, "Unknown Artist"), firstNonEmpty(right.AlbumArtist, right.Artist, "Unknown Artist")); cmp != 0 {
			return cmp < 0
		}
		if cmp := compareSortText(firstNonEmpty(left.Album, "Unknown Album"), firstNonEmpty(right.Album, "Unknown Album")); cmp != 0 {
			return cmp < 0
		}
		if cmp := compareSortOrdinal(left.DiscNumber, right.DiscNumber); cmp != 0 {
			return cmp < 0
		}
		if cmp := compareSortOrdinal(left.TrackNumber, right.TrackNumber); cmp != 0 {
			return cmp < 0
		}
		if cmp := compareSortText(firstNonEmpty(left.Title, filepath.Base(left.Path)), firstNonEmpty(right.Title, filepath.Base(right.Path))); cmp != 0 {
			return cmp < 0
		}
		return compareSortText(left.Path, right.Path) < 0
	})
}

func compareSortText(left, right string) int {
	leftKey := strings.ToLower(strings.TrimSpace(left))
	rightKey := strings.ToLower(strings.TrimSpace(right))
	switch {
	case leftKey < rightKey:
		return -1
	case leftKey > rightKey:
		return 1
	default:
		return 0
	}
}

func compareSortOrdinal(left, right int) int {
	leftKey := sortOrdinalValue(left)
	rightKey := sortOrdinalValue(right)
	switch {
	case leftKey < rightKey:
		return -1
	case leftKey > rightKey:
		return 1
	default:
		return 0
	}
}

func sortOrdinalValue(value int) int {
	if value <= 0 {
		return 1 << 30
	}
	return value
}

func sanitiseFileName(name string) string {
	if strings.TrimSpace(name) == "" {
		return "_"
	}
	replacer := strings.NewReplacer(
		"\\", "_",
		"/", "_",
		":", "_",
		"*", "_",
		"?", "_",
		"\"", "_",
		"<", "_",
		">", "_",
		"|", "_",
	)
	sanitised := replacer.Replace(name)
	sanitised = strings.TrimRight(sanitised, ". ")
	if sanitised == "" {
		return "_"
	}
	return sanitised
}

func samePath(aPath, bPath string) bool {
	return pathutil.SamePath(aPath, bPath)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}

	_, err = io.Copy(out, in)
	closeErr := out.Close()
	if err != nil {
		// A partial destination would be mistaken for a complete file by
		// later imports (which skip existing destinations).
		os.Remove(dst)
		return err
	}
	if closeErr != nil {
		os.Remove(dst)
		return closeErr
	}
	return nil
}

func mergeScannedSong(existing map[string]interface{}, scanned scanner.Song) {
	updateString := func(key, value string, prefer bool) {
		if value == "" {
			return
		}
		current, _ := existing[key].(string)
		if prefer || current == "" || current == "Unknown Artist" || current == "Unknown Album" {
			existing[key] = value
		}
	}
	updateInt := func(key string, value int) {
		if value <= 0 {
			return
		}
		current, _ := existing[key].(float64)
		if current <= 0 {
			existing[key] = value
		}
	}
	updateFloat := func(key string, value float64) {
		if value <= 0 {
			return
		}
		current, _ := existing[key].(float64)
		if current <= 0 {
			existing[key] = value
		}
	}

	baseName := filepath.Base(scanned.Path)
	currentTitle, _ := existing["title"].(string)
	preferTitle := currentTitle == "" || currentTitle == baseName

	updateString("id", firstNonEmpty(scanned.ID, scanned.Path), false)
	updateString("title", scanned.Title, preferTitle)
	updateString("artist", scanned.Artist, false)
	updateString("album", scanned.Album, false)
	updateString("albumartist", scanned.AlbumArtist, false)
	updateString("genre", scanned.Genre, false)
	updateString("composer", scanned.Composer, false)
	updateString("fileType", scanned.FileType, false)

	updateInt("year", scanned.Year)
	updateInt("trackTotal", scanned.TrackTotal)
	updateInt("discTotal", scanned.DiscTotal)
	updateInt("trackNumber", scanned.TrackNumber)
	updateInt("discNumber", scanned.DiscNumber)
	updateInt("sampleRate", scanned.SampleRate)
	updateInt("bitDepth", scanned.BitDepth)
	updateFloat("duration", scanned.Duration)

	if scanned.FileSize > 0 {
		current, _ := existing["fileSize"].(float64)
		if current <= 0 {
			existing["fileSize"] = scanned.FileSize
		}
	}

	if scanned.Artwork != nil {
		if _, exists := existing["artwork"]; !exists || existing["artwork"] == nil {
			existing["artwork"] = scanned.Artwork
		}
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func extractSongPaths(songs []scanner.Song) []string {
	paths := make([]string, 0, len(songs))
	for _, song := range songs {
		if strings.TrimSpace(song.Path) != "" {
			paths = append(paths, song.Path)
		}
	}
	return paths
}
