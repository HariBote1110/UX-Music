package server

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	yt "github.com/kkdai/youtube/v2"
	"ux-music-sidecar/internal/playlist"
	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/internal/youtube"
)

const importTestURL = "https://www.youtube.com/playlist?list=PL1234567890123"

func fakePlaylistFetch(t *testing.T, f func(string) (*yt.Playlist, error)) {
	t.Helper()
	old := fetchYouTubePlaylist
	fetchYouTubePlaylist = f
	t.Cleanup(func() { fetchYouTubePlaylist = old })
}

func TestYouTubePlaylistURLs(t *testing.T) {
	newTempUserDataStore(t)
	calls := 0
	fakePlaylistFetch(t, func(id string) (*yt.Playlist, error) {
		calls++
		if id != "PL1234567890123" {
			t.Fatalf("id = %q", id)
		}
		return &yt.Playlist{}, nil
	})
	for _, url := range []string{importTestURL, " https://youtube.com/watch?v=abcdefghijk&list=PL1234567890123 ", "https://youtu.be/abcdefghijk?list=PL1234567890123", "https://music.youtube.com/playlist?list=PL1234567890123"} {
		result, err := (&App{}).ImportYouTubePlaylist(map[string]interface{}{"url": url})
		if err != nil || result.PlaylistName != "YouTubeプレイリスト" {
			t.Fatalf("result=%+v err=%v", result, err)
		}
		b, _ := json.Marshal(result)
		if !strings.Contains(string(b), `"skipped":[]`) {
			t.Fatalf("JSON = %s", b)
		}
	}
	for _, payload := range []map[string]interface{}{nil, {}, {"url": 1}, {"url": " "}, {"url": "https://example.com/playlist?list=PL1234567890123"}, {"url": "https://youtube.com.evil.test/playlist?list=PL1234567890123"}, {"url": "https://youtube.com/watch?v=abcdefghijk"}, {"url": "https://youtube.com/playlist?list="}, {"url": "ftp://youtube.com/playlist?list=PL1234567890123"}, {"url": "https://youtube.com/playlist?list=bad%20id"}} {
		_, err := (&App{}).ImportYouTubePlaylist(payload)
		if err == nil || err.Error() != "無効なYouTubeプレイリストのURLです。" {
			t.Fatalf("payload=%v err=%v", payload, err)
		}
	}
	if calls != 4 {
		t.Fatalf("calls=%d", calls)
	}
}

func TestYouTubePlaylistImport(t *testing.T) {
	newTempUserDataStore(t)
	url1 := "https://www.youtube.com/watch?v=abcdefghijk"
	url2 := "https://www.youtube.com/watch?v=lmnopqrstuv"
	if err := store.Instance.Save("library", []interface{}{map[string]interface{}{"id": "stable", "path": url1, "title": "Old", "rating": 5}}); err != nil {
		t.Fatal(err)
	}
	if err := playlist.CreatePlaylist("Mix_Name"); err != nil {
		t.Fatal(err)
	}
	if _, err := playlist.AddSongsToPlaylist("Mix_Name", []playlist.SongToAdd{{Path: url1}}); err != nil {
		t.Fatal(err)
	}
	fakePlaylistFetch(t, func(string) (*yt.Playlist, error) {
		return &yt.Playlist{Title: " Mix/Name ", Videos: []*yt.PlaylistEntry{
			{ID: "abcdefghijk", Title: "First", Author: "Artist", Duration: 123 * time.Second, Thumbnails: yt.Thumbnails{{URL: "small"}, {URL: "large"}}},
			{ID: "lmnopqrstuv", Title: "Second", Author: "Other", Duration: 45 * time.Second, Thumbnails: yt.Thumbnails{{URL: "second-art"}}},
			{ID: "private0000", Title: "[Private video]"},
			{ID: "deleted0000", Title: "[Deleted video]"},
			{Title: "Missing ID"},
			{ID: "lmnopqrstuv", Title: "Second", Author: "Other", Duration: 45 * time.Second, Thumbnails: yt.Thumbnails{{URL: "second-art"}}},
		}}, nil
	})
	old := fetchYouTubeVideoInfo
	fetchYouTubeVideoInfo = func(string) (*youtube.YouTubeVideoInfo, error) {
		t.Error("unexpected per-video fetch")
		return nil, errors.New("unexpected")
	}
	t.Cleanup(func() { fetchYouTubeVideoInfo = old })
	var names []string
	var progress []map[string]interface{}
	var scans [][]interface{}
	var playlistPayload interface{}
	a := &App{ctx: context.Background(), playCountsEmitter: func(_ context.Context, name string, data interface{}) {
		names = append(names, name)
		switch name {
		case "youtube-playlist-import-progress":
			progress = append(progress, data.(map[string]interface{}))
		case "scan-complete":
			scans = append(scans, data.([]interface{}))
		case "playlists-updated":
			playlistPayload = data
		case "show-notification":
			if data != "YouTubeプレイリスト「Mix_Name」から3曲を追加しました。" {
				t.Errorf("notification=%v", data)
			}
		}
	}}
	result, err := a.ImportYouTubePlaylist(map[string]interface{}{"url": importTestURL})
	if err != nil {
		t.Fatal(err)
	}
	if result.PlaylistName != "Mix_Name" || result.Total != 6 || result.Added != 1 || result.Updated != 2 || len(result.Skipped) != 3 {
		t.Fatalf("result=%+v", result)
	}
	reasons := []string{"非公開の動画です。", "削除された動画です。", "動画IDが無効または空です。"}
	for i, skip := range result.Skipped {
		if skip.Title == "" || skip.Reason != reasons[i] {
			t.Errorf("skip=%+v", skip)
		}
	}
	if len(progress) != 6 {
		t.Fatalf("progress=%v", progress)
	}
	titles := []string{"First", "Second", "[Private video]", "[Deleted video]", "Missing ID", "Second"}
	for i, p := range progress {
		if p["current"] != i+1 || p["total"] != 6 || p["title"] != titles[i] {
			t.Errorf("progress=%v", p)
		}
	}
	if len(scans) != 1 || len(scans[0]) != 3 {
		t.Fatalf("scans=%v", scans)
	}
	if scans[0][0].(map[string]interface{})["path"] != url1 || scans[0][1].(map[string]interface{})["path"] != url2 {
		t.Fatalf("scan songs=%v", scans[0])
	}
	playlists, ok := playlistPayload.([]interface{})
	if !ok || len(playlists) != 1 || playlists[0].(map[string]interface{})["name"] != "Mix_Name" {
		t.Fatalf("playlists payload=%v", playlistPayload)
	}
	if !reflect.DeepEqual(names[6:], []string{"scan-complete", "playlists-updated", "show-notification"}) {
		t.Fatalf("events=%v", names)
	}
	songs, err := store.Instance.LoadSlice("library")
	if err != nil {
		t.Fatal(err)
	}
	if len(songs) != 2 {
		t.Fatalf("songs=%v", songs)
	}
	first := songs[0].(map[string]interface{})
	for key, want := range map[string]interface{}{"id": "stable", "path": url1, "sourceURL": url1, "title": "First", "artist": "Artist", "album": "Artist", "duration": float64(123), "artwork": "large", "type": "youtube", "hasVideo": true, "hubUrl": "", "rating": float64(5)} {
		if first[key] != want {
			t.Errorf("%s=%v want=%v", key, first[key], want)
		}
	}
	paths, err := playlist.GetPlaylistSongs("Mix_Name")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(paths, []string{url1, url2}) {
		t.Fatalf("paths=%v", paths)
	}
}

func TestYouTubePlaylistFailureAndConcurrentImport(t *testing.T) {
	newTempUserDataStore(t)
	a := &App{}
	fakePlaylistFetch(t, func(string) (*yt.Playlist, error) { return nil, errors.New("offline") })
	_, err := a.ImportYouTubePlaylist(map[string]interface{}{"url": importTestURL})
	if err == nil || err.Error() != "プレイリスト情報の取得に失敗しました。非公開または削除された動画が含まれている可能性があります。" {
		t.Fatalf("err=%v", err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	fetchYouTubePlaylist = func(string) (*yt.Playlist, error) {
		close(started)
		<-release
		return &yt.Playlist{Title: "Concurrent"}, nil
	}
	done := make(chan error, 1)
	go func() { _, err := a.ImportYouTubePlaylist(map[string]interface{}{"url": importTestURL}); done <- err }()
	<-started
	_, err = a.ImportYouTubePlaylist(map[string]interface{}{"url": importTestURL})
	close(release)
	firstErr := <-done
	if err == nil || err.Error() != "YouTubeプレイリストの取り込みが進行中です。" {
		t.Errorf("err=%v", err)
	}
	if firstErr != nil {
		t.Fatal(firstErr)
	}
}

func TestYouTubePlaylistMissingMetadata(t *testing.T) {
	newTempUserDataStore(t)
	fakePlaylistFetch(t, func(string) (*yt.Playlist, error) {
		return &yt.Playlist{Videos: []*yt.PlaylistEntry{{ID: "abcdefghijk", Title: "Entry title"}, {ID: "lmnopqrstuv"}}}, nil
	})
	old := fetchYouTubeVideoInfo
	fetchYouTubeVideoInfo = func(url string) (*youtube.YouTubeVideoInfo, error) {
		if strings.Contains(url, "lmnopqrstuv") {
			return nil, errors.New("unavailable")
		}
		return &youtube.YouTubeVideoInfo{Title: "Fetched title", Author: "Fetched artist", Duration: 10, Thumbnail: "art", HubURL: "https://example.test"}, nil
	}
	t.Cleanup(func() { fetchYouTubeVideoInfo = old })
	result, err := (&App{}).ImportYouTubePlaylist(map[string]interface{}{"url": importTestURL})
	if err != nil || result.Added != 1 || len(result.Skipped) != 1 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	songs, _ := store.Instance.LoadSlice("library")
	song := songs[0].(map[string]interface{})
	if song["title"] != "Entry title" || song["artist"] != "Fetched artist" || song["hubUrl"] != "https://example.test" {
		t.Fatalf("song=%v", song)
	}
}
