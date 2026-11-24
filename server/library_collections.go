package server

import (
	"math"
	"sort"
	"strconv"
	"strings"
)

type LibraryAlbum struct {
	Key       string   `json:"key"`
	Title     string   `json:"title"`
	Artist    string   `json:"artist"`
	ArtworkID string   `json:"artworkId"`
	SongIDs   []string `json:"songIds"`
}

type LibraryArtist struct {
	Name      string   `json:"name"`
	ArtworkID string   `json:"artworkId"`
	SongIDs   []string `json:"songIds"`
	AlbumKeys []string `json:"albumKeys"`
}

type LibraryCollections struct {
	Albums  []LibraryAlbum  `json:"albums"`
	Artists []LibraryArtist `json:"artists"`
}

func (a *App) GetLibraryCollections() (LibraryCollections, error) {
	library, err := a.GetUnifiedLibrary()
	if err != nil {
		return LibraryCollections{}, err
	}
	rawSongs, _ := library["songs"].([]interface{})
	songs := make([]map[string]interface{}, 0, len(rawSongs))
	for _, raw := range rawSongs {
		if song, ok := raw.(map[string]interface{}); ok {
			songs = append(songs, song)
		}
	}
	return buildLibraryCollections(songs), nil
}

func buildLibraryCollections(songs []map[string]interface{}) LibraryCollections {
	result := LibraryCollections{Albums: []LibraryAlbum{}, Artists: []LibraryArtist{}}
	localSongs := make([]map[string]interface{}, 0, len(songs))
	byID := make(map[string]map[string]interface{}, len(songs))
	albumIndices := map[string]int{}
	artistIndices := map[string]int{}
	albumArtists := map[string]map[string]bool{}
	artists := map[string]map[string]bool{}
	albumArtwork := map[string]interface{}{}
	for _, input := range songs {
		song := make(map[string]interface{}, len(input)+1)
		for key, value := range input {
			song[key] = value
		}
		if !jsTruthy(song["id"]) && jsTruthy(song["path"]) {
			song["id"] = song["path"]
		}
		if jsTruthy(song["sourceURL"]) {
			continue
		}
		// byID resolves LOCAL album/artist song ids below. Populating it
		// before the sourceURL skip let a remote song with the same id
		// overwrite the local entry (which also lacks albumKey).
		if jsTruthy(song["id"]) {
			byID[jsString(song["id"])] = song
		}
		localSongs = append(localSongs, song)
		title := normaliseCollectionTag(song["album"], "Unknown Album")
		if _, exists := albumIndices[title]; !exists {
			albumIndices[title] = len(result.Albums)
			result.Albums = append(result.Albums, LibraryAlbum{Key: title, Title: title, SongIDs: []string{}})
			albumArtists[title] = map[string]bool{}
			artists[title] = map[string]bool{}
		}
		if artist := normaliseCollectionTag(song["albumartist"], ""); artist != "" {
			albumArtists[title][artist] = true
		}
		artists[title][normaliseCollectionTag(song["artist"], "Unknown Artist")] = true
		if title != "Unknown Album" && !jsTruthy(albumArtwork[title]) && jsTruthy(song["artwork"]) {
			albumArtwork[title] = song["artwork"]
		}
	}
	for i := range result.Albums {
		album := &result.Albums[i]
		tagged := albumArtists[album.Key]
		switch len(tagged) {
		case 1:
			for name := range tagged {
				album.Artist = name
			}
		case 0:
			if len(artists[album.Key]) == 1 {
				for name := range artists[album.Key] {
					album.Artist = name
				}
			} else {
				album.Artist = "Various Artists"
			}
		default:
			album.Artist = "Various Artists"
		}
		album.ArtworkID = artworkIDFromStoredArtwork(albumArtwork[album.Key])
	}
	for _, song := range localSongs {
		title := normaliseCollectionTag(song["album"], "Unknown Album")
		id := jsString(song["id"])
		result.Albums[albumIndices[title]].SongIDs = append(result.Albums[albumIndices[title]].SongIDs, id)
		song["albumKey"] = title
		name := jsString(firstTruthy(song["albumartist"], song["artist"], "Unknown Artist"))
		index, exists := artistIndices[name]
		if !exists {
			index = len(result.Artists)
			artistIndices[name] = index
			result.Artists = append(result.Artists, LibraryArtist{Name: name, SongIDs: []string{}, AlbumKeys: []string{}})
		}
		result.Artists[index].SongIDs = append(result.Artists[index].SongIDs, id)
	}
	for i := range result.Albums {
		album := &result.Albums[i]
		resolved := make([]map[string]interface{}, 0, len(album.SongIDs))
		for _, id := range album.SongIDs {
			if song := byID[id]; song != nil {
				resolved = append(resolved, song)
			}
		}
		hasCustom := false
		for _, song := range resolved {
			if jsNumber(song["customOrder"]) > 0 {
				hasCustom = true
				break
			}
		}
		sort.SliceStable(resolved, func(i, j int) bool {
			if hasCustom {
				return jsNumber(nullishDefault(resolved[i]["customOrder"], float64(9999))) < jsNumber(nullishDefault(resolved[j]["customOrder"], float64(9999)))
			}
			leftDisc := jsNumber(firstTruthy(resolved[i]["discNumber"], float64(0)))
			rightDisc := jsNumber(firstTruthy(resolved[j]["discNumber"], float64(0)))
			if leftDisc != rightDisc {
				return leftDisc < rightDisc
			}
			return jsNumber(firstTruthy(resolved[i]["trackNumber"], float64(0))) < jsNumber(firstTruthy(resolved[j]["trackNumber"], float64(0)))
		})
		album.SongIDs = []string{}
		for _, song := range resolved {
			album.SongIDs = append(album.SongIDs, jsString(song["id"]))
		}
	}
	for i := range result.Artists {
		artist := &result.Artists[i]
		seen := map[string]bool{}
		for j, id := range artist.SongIDs {
			song := byID[id]
			if song == nil {
				continue
			}
			key, _ := song["albumKey"].(string)
			if j == 0 {
				artist.ArtworkID = result.Albums[albumIndices[key]].ArtworkID
			}
			if _, exists := albumIndices[key]; exists && !seen[key] {
				artist.AlbumKeys = append(artist.AlbumKeys, key)
				seen[key] = true
			}
		}
	}
	return result
}

func normaliseCollectionTag(value interface{}, fallback string) string {
	s, ok := value.(string)
	if !ok {
		return fallback
	}
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return fallback
	}
	return trimmed
}

func jsTruthy(value interface{}) bool {
	switch v := value.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != ""
	case float64:
		return v != 0 && !math.IsNaN(v)
	case int:
		return v != 0
	default:
		return true
	}
}

func firstTruthy(values ...interface{}) interface{} {
	for _, value := range values {
		if jsTruthy(value) {
			return value
		}
	}
	return nil
}

func nullishDefault(value, fallback interface{}) interface{} {
	if value == nil {
		return fallback
	}
	return value
}

func jsString(value interface{}) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		if v {
			return "true"
		}
		return "false"
	default:
		return ""
	}
}

func jsNumber(value interface{}) float64 {
	switch v := value.(type) {
	case nil:
		return 0
	case float64:
		return v
	case int:
		return float64(v)
	case bool:
		if v {
			return 1
		}
		return 0
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			return 0
		}
		n, err := strconv.ParseFloat(trimmed, 64)
		if err == nil {
			return n
		}
	}
	return math.NaN()
}
