package server

import (
	"strings"

	"ux-music-sidecar/internal/lyrics"
)

func lyricsCandidatesForSong(song map[string]interface{}) []string {
	path, _ := song["path"].(string)
	title, _ := song["title"].(string)
	path = strings.TrimSpace(path)
	candidates := make([]string, 0, 2)
	if path != "" {
		fileName := path[strings.LastIndexAny(path, `/\`)+1:]
		if dot := strings.LastIndex(fileName, "."); dot > 0 {
			fileName = fileName[:dot]
		}
		if stem := strings.TrimSpace(fileName); stem != "" {
			candidates = append(candidates, stem)
		}
	}
	if title = strings.TrimSpace(title); title != "" {
		if len(candidates) == 0 || candidates[0] != title {
			candidates = append(candidates, title)
		}
	}
	return candidates
}

// findSongLyrics combines the desktop type check with the LAN content check.
func findSongLyrics(song map[string]interface{}) (result map[string]string, candidate string, ok bool) {
	for _, name := range lyricsCandidatesForSong(song) {
		found, err := lyrics.FindLyrics(name)
		if err != nil || found == nil {
			continue
		}
		if (found["type"] == "lrc" || found["type"] == "txt") && strings.TrimSpace(found["content"]) != "" {
			return found, name, true
		}
	}
	return nil, "", false
}

type SongLyrics struct {
	Found              bool   `json:"found"`
	Type               string `json:"type,omitempty"`
	Content            string `json:"content,omitempty"`
	TranslationContent string `json:"translationContent,omitempty"`
	TranslationFormat  string `json:"translationFormat,omitempty"`
	LyricsFileBase     string `json:"lyricsFileBase,omitempty"`
}

// GetSongLyrics resolves a song in the local library store by id.
func (a *App) GetSongLyrics(songID string) (SongLyrics, error) {
	song, ok := remoteLibrarySongByID(songID)
	if !ok {
		return SongLyrics{}, nil
	}
	result, candidate, ok := findSongLyrics(song)
	if !ok {
		return SongLyrics{}, nil
	}
	return SongLyrics{
		Found:              true,
		Type:               result["type"],
		Content:            result["content"],
		TranslationContent: result["translationContent"],
		TranslationFormat:  result["translationFormat"],
		LyricsFileBase:     candidate,
	}, nil
}
