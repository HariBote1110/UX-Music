package server

import (
	"errors"
	"os"
	"path/filepath"

	"ux-music-sidecar/internal/store"
)

func (a *App) GetLibrarySongs() ([]map[string]interface{}, error) {
	songs, err := remoteLibrarySongs()
	if err != nil {
		return nil, err
	}
	library, err := store.Instance.LoadSlice("library")
	if err != nil {
		return nil, err
	}
	localMatchKeys := syncSongMatchKeys(library)
	for _, song := range songs {
		song["syncAvailability"] = "local"
	}
	for _, raw := range syncRemoteLibrarySongs(localMatchKeys, true) {
		song := raw.(map[string]interface{})
		if syncTrackString(song, "id") == "" {
			song["id"] = "sync:" + syncTrackString(song, "syncSourceDeviceId") + ":" + syncTrackString(song, "syncSourceTrackId")
		}
		song["hasLocalAudio"] = false
		song["artworkId"] = ""
		songs = append(songs, song)
	}
	return songs, nil
}

func (a *App) GetPlaylistSummaries() ([]map[string]interface{}, error) {
	return remotePlaylistSummaries()
}

func (a *App) GetArtworkFilePath(artworkID string) (string, error) {
	if !isServableArtworkStem(artworkID) {
		return "", nil
	}
	dir, err := filepath.Abs(a.GetArtworksDir())
	if err != nil {
		return "", err
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	path := findArtworkByID(artworkID, dir)
	if path == "" {
		return "", nil
	}
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", nil
	}
	resolved, err := filepath.EvalSymlinks(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	relative, err := filepath.Rel(realDir, resolved)
	if err != nil {
		return "", err
	}
	if relative == ".." || filepath.IsAbs(relative) || len(relative) >= 3 && relative[:3] == ".."+string(filepath.Separator) {
		return "", nil
	}
	return path, nil
}

func (a *App) QueuePlaySongIDs(songIDs []string, startIndex int, kind string, key string) error {
	library, err := store.Instance.LoadSlice("library")
	if err != nil {
		return err
	}
	byID := make(map[string]map[string]interface{}, len(library))
	for _, raw := range library {
		song, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		id, ok := song["id"].(string)
		if ok {
			byID[id] = song
		}
	}
	// Preserve ID lookup for local entries hidden by the display-only deduplication.
	songs, err := a.GetLibrarySongs()
	if err != nil {
		return err
	}
	for _, song := range songs {
		id, _ := song["id"].(string)
		if _, exists := byID[id]; !exists {
			byID[id] = song
		}
	}
	resolved := make([]map[string]interface{}, 0, len(songIDs))
	adjusted := 0
	startFound := false
	for index, id := range songIDs {
		song, ok := byID[id]
		if !ok {
			continue
		}
		if index == startIndex {
			adjusted = len(resolved)
			startFound = true
		}
		resolved = append(resolved, song)
	}
	if len(resolved) == 0 {
		return errors.New("no playable songs")
	}
	if !startFound {
		adjusted = 0
	}
	return a.QueueStartCollection(resolved, adjusted, kind, key)
}
