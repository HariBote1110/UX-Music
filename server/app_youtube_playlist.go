package server

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	yt "github.com/kkdai/youtube/v2"
	"ux-music-sidecar/internal/playlist"
	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/internal/youtube"
)

type YouTubePlaylistImportResult struct {
	PlaylistName string                      `json:"playlistName"`
	Total        int                         `json:"total"`
	Added        int                         `json:"added"`
	Updated      int                         `json:"updated"`
	Skipped      []YouTubePlaylistImportSkip `json:"skipped"`
}

type YouTubePlaylistImportSkip struct {
	Title  string `json:"title"`
	Reason string `json:"reason"`
}

var fetchYouTubePlaylist = func(id string) (*yt.Playlist, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	client := yt.Client{}
	return client.GetPlaylistContext(ctx, id)
}

// Keep running imports keyed by App without retaining completed App instances.
var youtubePlaylistImports sync.Map
var youtubePlaylistIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{13,42}$`)

func parseYouTubePlaylistURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.User == nil {
		switch strings.ToLower(u.Host) {
		case "youtube.com", "www.youtube.com", "music.youtube.com", "m.youtube.com", "youtu.be":
			id := u.Query().Get("list")
			if youtubePlaylistIDPattern.MatchString(id) {
				return id, nil
			}
		}
	}
	return "", fmt.Errorf("無効なYouTubeプレイリストのURLです。")
}

func playlistEntryInfo(entry *yt.PlaylistEntry) (*youtube.YouTubeVideoInfo, string) {
	if entry == nil {
		return nil, "動画IDがありません。"
	}
	switch strings.ToLower(strings.TrimSpace(entry.Title)) {
	case "[private video]", "private video", "非公開動画":
		return nil, "非公開の動画です。"
	case "[deleted video]", "deleted video", "削除された動画":
		return nil, "削除された動画です。"
	}
	if !embedVideoIDPattern.MatchString(entry.ID) {
		return nil, "動画IDが無効または空です。"
	}
	info := &youtube.YouTubeVideoInfo{ID: entry.ID, Title: entry.Title, Author: entry.Author, Duration: int(entry.Duration.Seconds())}
	if len(entry.Thumbnails) > 0 {
		info.Thumbnail = entry.Thumbnails[len(entry.Thumbnails)-1].URL
	}
	if strings.TrimSpace(info.Title) == "" || strings.TrimSpace(info.Author) == "" || info.Duration <= 0 || info.Thumbnail == "" {
		fetched, err := fetchYouTubeVideoInfo("https://www.youtube.com/watch?v=" + entry.ID)
		if err != nil || fetched == nil {
			return nil, "動画情報を取得できませんでした。"
		}
		if strings.TrimSpace(info.Title) == "" {
			info.Title = fetched.Title
		}
		if strings.TrimSpace(info.Author) == "" {
			info.Author = fetched.Author
		}
		if info.Duration <= 0 {
			info.Duration = fetched.Duration
		}
		if info.Thumbnail == "" {
			info.Thumbnail = fetched.Thumbnail
		}
		info.HubURL = fetched.HubURL
	}
	if strings.TrimSpace(info.Title) == "" {
		return nil, "動画のタイトルがありません。"
	}
	return info, ""
}

// ImportYouTubePlaylist registers playlist metadata for official embed playback.
func (a *App) ImportYouTubePlaylist(payload map[string]interface{}) (YouTubePlaylistImportResult, error) {
	result := YouTubePlaylistImportResult{Skipped: make([]YouTubePlaylistImportSkip, 0)}
	if _, running := youtubePlaylistImports.LoadOrStore(a, struct{}{}); running {
		return result, fmt.Errorf("YouTubeプレイリストの取り込みが進行中です。")
	}
	defer youtubePlaylistImports.Delete(a)
	id, err := parseYouTubePlaylistURL(extractStringFromMap(payload, "url"))
	if err != nil {
		return result, err
	}
	source, err := fetchYouTubePlaylist(id)
	if err != nil || source == nil {
		return result, fmt.Errorf("プレイリスト情報の取得に失敗しました。非公開または削除された動画が含まれている可能性があります。")
	}
	title := strings.TrimSpace(source.Title)
	if title == "" {
		title = "YouTubeプレイリスト"
	}
	result.PlaylistName = youtube.SanitiseForFilename(title)
	result.Total = len(source.Videos)
	// Serialize the load-modify-save span against other library writers
	// (see libraryStoreMu in app_youtube.go).
	libraryStoreMu.Lock()
	defer libraryStoreMu.Unlock()
	library, err := store.Instance.LoadSlice("library")
	if err != nil {
		return result, err
	}
	// Copy cached maps before merging so a failed save cannot mutate the store cache.
	library = append([]interface{}{}, library...)
	paths := make(map[string]int, len(library))
	for i, item := range library {
		if song, ok := item.(map[string]interface{}); ok {
			path, _ := song["path"].(string)
			if _, exists := paths[path]; !exists {
				paths[path] = i
			}
		}
	}
	saved := make([]interface{}, 0, len(source.Videos))
	songsToAdd := make([]playlist.SongToAdd, 0, len(source.Videos))
	playlistPaths := make(map[string]bool)
	for i, entry := range source.Videos {
		entryTitle := ""
		if entry != nil {
			entryTitle = entry.Title
		}
		a.emit("youtube-playlist-import-progress", map[string]interface{}{"current": i + 1, "total": result.Total, "title": entryTitle})
		info, reason := playlistEntryInfo(entry)
		if reason != "" {
			result.Skipped = append(result.Skipped, YouTubePlaylistImportSkip{Title: entryTitle, Reason: reason})
			continue
		}
		path := "https://www.youtube.com/watch?v=" + info.ID
		song := buildStreamingSong(info, path)
		song["album"] = firstNonEmpty(info.Author, "YouTube")
		if idx, exists := paths[path]; exists {
			existing := library[idx].(map[string]interface{})
			merged := cloneSyncMap(existing)
			for key, value := range song {
				merged[key] = value
			}
			if existingID, ok := existing["id"].(string); ok && strings.TrimSpace(existingID) != "" {
				merged["id"] = existingID
			}
			song = merged
			library[idx] = song
			result.Updated++
		} else {
			paths[path] = len(library)
			library = append(library, song)
			result.Added++
		}
		saved = append(saved, song)
		if !playlistPaths[path] {
			playlistPaths[path] = true
			songsToAdd = append(songsToAdd, playlist.SongToAdd{Path: path, Duration: song["duration"].(float64), Artist: song["artist"].(string), Title: song["title"].(string)})
		}
	}
	names, err := playlist.GetAllPlaylists()
	if err != nil {
		return result, err
	}
	exists := false
	for _, name := range names {
		if name == result.PlaylistName {
			exists = true
			break
		}
	}
	if !exists {
		if err := playlist.CreatePlaylist(result.PlaylistName); err != nil {
			return result, err
		}
	}
	if err := store.Instance.Save("library", library); err != nil {
		return result, err
	}
	if _, err := playlist.AddSongsToPlaylist(result.PlaylistName, songsToAdd); err != nil {
		return result, err
	}
	a.emit("scan-complete", saved)
	a.RequestPlaylistsWithArtwork()
	a.emit("show-notification", fmt.Sprintf("YouTubeプレイリスト「%s」から%d曲を追加しました。", result.PlaylistName, result.Added+result.Updated))
	return result, nil
}
