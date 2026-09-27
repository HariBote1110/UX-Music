package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"ux-music-sidecar/internal/lyrics"
	"ux-music-sidecar/internal/store"
)

func TestLyricsCandidatesForSong(t *testing.T) {
	tests := []struct {
		name  string
		path  string
		title string
		want  []string
	}{
		{"different stem and title", "/music/Track.flac", "Song", []string{"Track", "Song"}},
		{"same stem and title", "/music/Song.flac", "Song", []string{"Song"}},
		{"backslashes", `C:\Music\Track.flac`, "Song", []string{"Track", "Song"}},
		{"dot file", "/music/.hidden", "Song", []string{".hidden", "Song"}},
		{"no extension", "/music/Track", "Song", []string{"Track", "Song"}},
		{"empty path", "", " Song ", []string{"Song"}},
		{"YouTube URL", "https://www.youtube.com/watch?v=abc123", "Video Song", []string{"watch?v=abc123", "Video Song"}},
		{"whitespace title", "/music/Track.flac", "   ", []string{"Track"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := lyricsCandidatesForSong(map[string]interface{}{"path": tt.path, "title": tt.title})
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("candidates: got %q, want %q", got, tt.want)
			}
		})
	}
}

func writeSongLyricsTestFile(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(lyrics.GetLyricsDir(), name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFindSongLyricsPrecedence(t *testing.T) {
	newTempUserDataStore(t)
	writeSongLyricsTestFile(t, "Track.lrc", "[00:01.00]Stem\n")
	writeSongLyricsTestFile(t, "Song.lrc", "[00:01.00]Title\n")
	got, candidate, ok := findSongLyrics(map[string]interface{}{"path": "/music/Track.flac", "title": "Song"})
	if !ok || candidate != "Track" || got["content"] != "[00:01.00]Stem\n" || got["type"] != "lrc" {
		t.Fatalf("got %v, %q, %v", got, candidate, ok)
	}
}

func TestFindSongLyricsTxtFallback(t *testing.T) {
	newTempUserDataStore(t)
	writeSongLyricsTestFile(t, "Song.txt", "Plain lyrics\n")
	got, candidate, ok := findSongLyrics(map[string]interface{}{"path": "/music/Track.flac", "title": "Song"})
	if !ok || candidate != "Song" || got["type"] != "txt" || got["content"] != "Plain lyrics\n" {
		t.Fatalf("got %v, %q, %v", got, candidate, ok)
	}
}

func TestFindSongLyricsSkipsEmptyContent(t *testing.T) {
	newTempUserDataStore(t)
	writeSongLyricsTestFile(t, "Track.lrc", "  \n")
	writeSongLyricsTestFile(t, "Song.lrc", "[00:01.00]Title\n")
	got, candidate, ok := findSongLyrics(map[string]interface{}{"path": "/music/Track.flac", "title": "Song"})
	if !ok || candidate != "Song" || got["content"] != "[00:01.00]Title\n" {
		t.Fatalf("got %v, %q, %v", got, candidate, ok)
	}
}

func TestRemoteLyricsHandlerPrefersStem(t *testing.T) {
	newTempUserDataStore(t)
	if err := store.Instance.Save("library", []map[string]interface{}{{"id": "song1", "path": "/music/Track.flac", "title": "Song"}}); err != nil {
		t.Fatal(err)
	}
	writeSongLyricsTestFile(t, "Track.lrc", "[00:01.00]Stem\n")
	writeSongLyricsTestFile(t, "Song.lrc", "[00:01.00]Title\n")
	rec := httptest.NewRecorder()
	remoteLyricsHandler(rec, httptest.NewRequest(http.MethodGet, "/v1/remote/lyrics?id=song1", nil))
	var got map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got["found"] != true || got["type"] != "lrc" || got["content"] != "[00:01.00]Stem\n" {
		t.Fatalf("response: %v", got)
	}
}

func TestGetSongLyrics(t *testing.T) {
	newTempUserDataStore(t)
	if err := store.Instance.Save("library", []map[string]interface{}{
		{"id": "found", "path": "/music/Track.flac", "title": "Song"},
		{"id": "missing", "path": "/music/Missing.flac", "title": "Missing"},
	}); err != nil {
		t.Fatal(err)
	}
	writeSongLyricsTestFile(t, "Track.lrc", "[00:01.00]Stem\n")
	writeSongLyricsTestFile(t, "Track.ja.lrc", "[00:01.00]訳\n")
	app := &App{}
	got, err := app.GetSongLyrics("found")
	if err != nil || !got.Found || got.Type != "lrc" || got.Content != "[00:01.00]Stem\n" || got.TranslationContent != "[00:01.00]訳\n" || got.TranslationFormat != "lrc" || got.LyricsFileBase != "Track" {
		t.Fatalf("found: %+v, %v", got, err)
	}
	for _, id := range []string{"missing", "unknown"} {
		got, err := app.GetSongLyrics(id)
		if err != nil || got.Found {
			t.Fatalf("%s: %+v, %v", id, got, err)
		}
	}
}
