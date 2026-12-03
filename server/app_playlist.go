package server

import (
	"fmt"
	"strings"
	"time"
	"ux-music-sidecar/internal/playlist"
	"ux-music-sidecar/internal/store"

	"github.com/google/uuid"
)

// LoadLibrary loads the library and emits an event
func (a *App) LoadLibrary() {
	fmt.Println("[Wails] LoadLibrary current")
	data, err := a.GetUnifiedLibrary()
	if err != nil {
		data = map[string]interface{}{
			"songs":  []interface{}{},
			"albums": make(map[string]interface{}),
		}
	}
	a.emit("load-library", data)
}

func (a *App) GetUnifiedLibrary() (map[string]interface{}, error) {
	songs, err := store.Instance.LoadSlice("library")
	if err != nil {
		return nil, err
	}

	migrated := false
	unified := make([]interface{}, 0, len(songs))
	for _, item := range songs {
		songMap, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		id, _ := songMap["id"].(string)
		path, _ := songMap["path"].(string)
		if strings.TrimSpace(id) == "" && strings.TrimSpace(path) != "" {
			songMap["id"] = uuid.NewString()
			migrated = true
		}
		localSong := cloneSyncMap(songMap)
		localSong["syncAvailability"] = "local"
		unified = append(unified, localSong)
	}
	if migrated {
		_ = store.Instance.Save("library", songs)
	}

	return map[string]interface{}{
		"songs":  unified,
		"albums": make(map[string]interface{}),
	}, nil
}

// RequestInitialLibrary is a helper for initial load
func (a *App) RequestInitialLibrary() {
	a.LoadLibrary()
}

// LoadPlayCounts loads play counts and emits an event
func (a *App) LoadPlayCounts() {
	fmt.Println("[Wails] LoadPlayCounts called")
	a.emit("play-counts-updated", a.playCountsForLegacyReaders())
}

// IncrementPlayCount opens the legacy play of song. It is recorded as one
// contract observation when the play closes (see closeLegacyPlay).
func (a *App) IncrementPlayCount(song map[string]interface{}) {
	fmt.Printf("[Wails] IncrementPlayCount called for: %v\n", song["title"])
	path, ok := song["path"].(string)
	if !ok {
		return
	}
	a.beginLegacyPlay(path)
}

// SongFinished handles the end of a song, updating analysis score
func (a *App) SongFinished(song map[string]interface{}) {
	fmt.Printf("[Wails] SongFinished called for: %v\n", song["title"])
	id, ok := song["id"].(string)
	if !ok {
		return
	}

	analysedData, _ := store.Instance.LoadMap("analysed-queue")
	if len(analysedData) == 0 {
		return
	}
	if songData, exists := analysedData[id]; exists {
		sMap, ok := songData.(map[string]interface{})
		if !ok {
			return
		}
		score, ok := sMap["score"].(float64)
		if ok && score > 0 {
			sMap["score"] = score - 1
			analysedData[id] = sMap
			store.Instance.Save("analysed-queue", analysedData)
		}
	}
}

func (a *App) SongSkipped(data map[string]interface{}) {
	song := data["song"].(map[string]interface{})
	currentTime := data["currentTime"].(float64)

	id, ok := song["id"].(string)
	duration, okDur := song["duration"].(float64)
	if !ok || !okDur || duration == 0 {
		return
	}

	playbackPercentage := (currentTime / duration) * 100
	var scoreIncrement float64 = 0

	if currentTime <= 5 {
		scoreIncrement = 5
	} else if playbackPercentage <= 10 {
		scoreIncrement = 3
	} else if playbackPercentage <= 50 {
		scoreIncrement = 1
	}

	if scoreIncrement > 0 {
		dislikeMap, loadErr := store.Instance.LoadMap("analysed-queue")
		if loadErr != nil {
			// On a load error the map is nil; writing into it would panic,
			// and saving a fresh map would erase the other entries.
			return
		}

		var currentData map[string]interface{}
		if d, exists := dislikeMap[id]; exists {
			var ok bool
			currentData, ok = d.(map[string]interface{})
			if !ok {
				currentData = map[string]interface{}{"score": 0.0}
			}
		} else {
			currentData = map[string]interface{}{"score": 0.0}
		}

		score, _ := currentData["score"].(float64)
		currentData["score"] = score + scoreIncrement
		currentData["lastSkipped"] = time.Now().Format(time.RFC3339)

		dislikeMap[id] = currentData
		store.Instance.Save("analysed-queue", dislikeMap)
	}
}

// RequestPlaylistsWithArtwork loads playlists and emits an event
func (a *App) RequestPlaylistsWithArtwork() {
	playlistNames, err := playlist.GetAllPlaylists()
	if err != nil {
		a.emit("playlists-updated", []interface{}{})
		return
	}

	librarySongs, _ := store.Instance.LoadSlice("library")

	pathToSong := make(map[string]map[string]interface{})
	for _, s := range librarySongs {
		song, ok := s.(map[string]interface{})
		if !ok {
			continue
		}
		if path, ok := song["path"].(string); ok && path != "" {
			pathToSong[path] = song
		}
	}

	var playlists []interface{}
	for _, name := range playlistNames {
		songPaths, _ := playlist.GetPlaylistSongs(name)

		songs := make([]interface{}, 0, len(songPaths))
		for _, path := range songPaths {
			if song, exists := pathToSong[path]; exists {
				songs = append(songs, song)
			}
		}

		playlists = append(playlists, map[string]interface{}{
			"name":     name,
			"artworks": collageArtworks(songs),
		})
	}

	a.emit("playlists-updated", playlists)
}

// GetPlaylistDetails returns the songs in a playlist
func (a *App) GetPlaylistDetails(name string) (interface{}, error) {
	paths, err := playlist.GetPlaylistSongs(name)
	if err != nil {
		return nil, err
	}

	librarySongs, _ := store.Instance.LoadSlice("library")

	playlistSongs := make([]interface{}, 0)
	for _, p := range paths {
		for _, s := range librarySongs {
			song, ok := s.(map[string]interface{})
			if !ok {
				continue
			}
			if song["path"] == p {
				playlistSongs = append(playlistSongs, s)
				break
			}
		}
	}

	return map[string]interface{}{
		"name":  name,
		"songs": playlistSongs,
	}, nil
}

// GetSituationPlaylists returns generated playlists for "For You"
func (a *App) GetSituationPlaylists() (interface{}, error) {
	result := make(map[string]interface{})
	songs, _ := store.Instance.LoadSlice("library")
	if len(songs) == 0 {
		return result, nil
	}

	counts := a.playCountsForLegacyReaders()
	for _, bucket := range generateSituationPlaylists(songs, counts, time.Now()) {
		result[bucket.key] = map[string]interface{}{
			"name":        bucket.name,
			"description": bucket.description,
			"songs":       bucket.songs,
			"artworks":    bucket.artworks,
		}
	}

	return result, nil
}

// CreatePlaylist moves the playlist creation logic to Go
func (a *App) CreatePlaylist(name string) error {
	err := playlist.CreatePlaylist(name)
	if err == nil {
		a.RequestPlaylistsWithArtwork()
	}
	return err
}

// GetAllPlaylists returns all playlist names
func (a *App) GetAllPlaylists() ([]string, error) {
	return playlist.GetAllPlaylists()
}

// DeletePlaylist deletes a playlist
func (a *App) DeletePlaylist(name string) error {
	err := playlist.DeletePlaylist(name)
	if err == nil {
		if err := a.deletePlaylistShufflePreference(name); err != nil {
			return err
		}
		a.RequestPlaylistsWithArtwork()
	}
	return err
}

// RenamePlaylist renames a playlist
func (a *App) RenamePlaylist(data map[string]interface{}) error {
	oldName, ok := data["oldName"].(string)
	if !ok {
		return fmt.Errorf("RenamePlaylist: oldName must be a string")
	}
	newName, ok := data["newName"].(string)
	if !ok {
		return fmt.Errorf("RenamePlaylist: newName must be a string")
	}
	err := playlist.RenamePlaylist(oldName, newName)
	if err == nil {
		if err := a.renamePlaylistShufflePreference(oldName, newName); err != nil {
			return err
		}
		a.RequestPlaylistsWithArtwork()
	}
	return err
}

// AddSongsToPlaylist adds songs to a playlist
func (a *App) AddSongsToPlaylist(data map[string]interface{}) (int, error) {
	name := data["playlistName"].(string)
	songsData := data["songs"].([]interface{})
	var songs []playlist.SongToAdd
	for _, s := range songsData {
		sm := s.(map[string]interface{})
		songs = append(songs, playlist.SongToAdd{
			Path:     sm["path"].(string),
			Duration: sm["duration"].(float64),
			Artist:   sm["artist"].(string),
			Title:    sm["title"].(string),
		})
	}
	count, err := playlist.AddSongsToPlaylist(name, songs)
	if err == nil {
		a.RequestPlaylistsWithArtwork()
	}
	return count, err
}

// AddAlbumToPlaylist adds all songs in an album to a playlist
func (a *App) AddAlbumToPlaylist(data map[string]interface{}) (map[string]interface{}, error) {
	playlistName, ok := data["playlistName"].(string)
	if !ok {
		return nil, fmt.Errorf("playlistName is required")
	}
	songPaths, ok := data["songPaths"].([]interface{})
	if !ok {
		return nil, fmt.Errorf("songPaths is required")
	}

	librarySongs, _ := store.Instance.LoadSlice("library")

	var songsToAdd []playlist.SongToAdd
	for _, p := range songPaths {
		pathStr, ok := p.(string)
		if !ok {
			continue
		}
		for _, s := range librarySongs {
			song, ok := s.(map[string]interface{})
			if !ok {
				continue
			}
			if song["path"] == pathStr {
				path, _ := song["path"].(string)
				duration, _ := song["duration"].(float64)
				artist, _ := song["artist"].(string)
				title, _ := song["title"].(string)
				songsToAdd = append(songsToAdd, playlist.SongToAdd{
					Path:     path,
					Duration: duration,
					Artist:   artist,
					Title:    title,
				})
				break
			}
		}
	}

	count, err := playlist.AddSongsToPlaylist(playlistName, songsToAdd)
	if err == nil {
		a.RequestPlaylistsWithArtwork()
	}
	return map[string]interface{}{"success": err == nil, "addedCount": count}, err
}

// UpdatePlaylistSongOrder updates the order of songs in a playlist
func (a *App) UpdatePlaylistSongOrder(data map[string]interface{}) error {
	name := data["playlistName"].(string)
	pathsData := data["paths"].([]interface{})
	var paths []string
	for _, p := range pathsData {
		paths = append(paths, p.(string))
	}
	err := playlist.UpdatePlaylistOrder(name, paths)
	if err == nil {
		a.RequestPlaylistsWithArtwork()
	}
	return err
}
