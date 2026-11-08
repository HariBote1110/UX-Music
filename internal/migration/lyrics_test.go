package migration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/storage"
)

// lyricsLegacy writes a legacy folder holding one library entry per track and
// the given files under Lyrics/.
func lyricsLegacy(t *testing.T, songs []map[string]any, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	writeJSON(t, dir, "library.json", songs)
	if err := os.MkdirAll(filepath.Join(dir, "Lyrics"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, "Lyrics", name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// lyricsTrack is a local file track whose audio file does not need to exist.
func lyricsTrack(id, path, title string) map[string]any {
	return map[string]any{"id": id, "path": path, "title": title, "artist": "Artist", "album": "Album"}
}

// lyricsDocs returns the stored lyrics documents keyed by track ID.
func lyricsDocs(t *testing.T, r *Result) map[string]map[string]any {
	t.Helper()
	docs := map[string]map[string]any{}
	for _, e := range r.Entities {
		if e.Collection == storage.Lyrics {
			docs[e.ID] = object(t, e.Value)
		}
	}
	return docs
}

// lyricsIssues returns the migration issues raised for Lyrics/ files.
func lyricsIssues(r *Result) []apitypes.MigrationIssue {
	var out []apitypes.MigrationIssue
	for _, issue := range r.Issues {
		if issue.Field == "lyrics" {
			out = append(out, issue)
		}
	}
	return out
}

func planLyrics(t *testing.T, dir string) *Result {
	t.Helper()
	r, err := Plan(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestLyricsPathStemMatchesLRCAndJapaneseTranslation(t *testing.T) {
	dir := lyricsLegacy(t,
		[]map[string]any{lyricsTrack("t-stem", "/Music/Hello.mp3", "Unrelated Title")},
		map[string]string{
			"Hello.lrc":    "[00:01.00]Hi\n",
			"Hello.ja.lrc": "[00:01.00]こんにちは\n",
		})
	doc, ok := lyricsDocs(t, planLyrics(t, dir))["t-stem"]
	if !ok {
		t.Fatal("no lyrics document for path-stem match")
	}
	if doc["format"] != "lrc" || doc["text"] != "[00:01.00]Hi\n" || doc["translation"] != "[00:01.00]こんにちは\n" {
		t.Fatalf("unexpected lyrics document: %v", doc)
	}
	if doc["available"] != true {
		t.Fatalf("migrated lyrics must be available: %v", doc)
	}
}

func TestLyricsTitleMatchTreatsUnderscoreAsSpace(t *testing.T) {
	dir := lyricsLegacy(t,
		[]map[string]any{lyricsTrack("t-title", "/Music/unrelated.mp3", "Under_Score")},
		map[string]string{"Under Score.lrc": "[00:02.00]Title match\n"})
	doc, ok := lyricsDocs(t, planLyrics(t, dir))["t-title"]
	if !ok {
		t.Fatal("no lyrics document for title match")
	}
	if doc["format"] != "lrc" || doc["text"] != "[00:02.00]Title match\n" {
		t.Fatalf("unexpected lyrics document: %v", doc)
	}
}

func TestLyricsLRCIsPreferredOverTXT(t *testing.T) {
	dir := lyricsLegacy(t,
		[]map[string]any{lyricsTrack("t-pref", "/Music/Pref.mp3", "")},
		map[string]string{"Pref.lrc": "[00:03.00]LRC\n", "Pref.txt": "TXT\n"})
	doc, ok := lyricsDocs(t, planLyrics(t, dir))["t-pref"]
	if !ok {
		t.Fatal("no lyrics document")
	}
	if doc["format"] != "lrc" || doc["text"] != "[00:03.00]LRC\n" {
		t.Fatalf("expected the .lrc file to win: %v", doc)
	}
}

func TestLyricsTXTGivesPlainFormat(t *testing.T) {
	dir := lyricsLegacy(t,
		[]map[string]any{lyricsTrack("t-plain", "/Music/Plain.mp3", "")},
		map[string]string{"Plain.txt": "just words\n"})
	docs := lyricsDocs(t, planLyrics(t, dir))
	doc, ok := docs["t-plain"]
	if !ok {
		t.Fatal("no lyrics document for .txt")
	}
	if doc["format"] != "plain" || doc["text"] != "just words\n" {
		t.Fatalf("unexpected plain document: %v", doc)
	}
	if _, has := doc["translation"]; has {
		t.Fatalf("no translation file exists, but got %v", doc["translation"])
	}
}

func TestLyricsUnmatchedFileRaisesIssueAndNoDocument(t *testing.T) {
	dir := lyricsLegacy(t,
		[]map[string]any{lyricsTrack("t-none", "/Music/Other.mp3", "Nothing")},
		map[string]string{"Orphan.lrc": "[00:01.00]orphan\n"})
	r := planLyrics(t, dir)
	if docs := lyricsDocs(t, r); len(docs) != 0 {
		t.Fatalf("expected no lyrics documents, got %v", docs)
	}
	issues := lyricsIssues(r)
	if len(issues) != 1 {
		t.Fatalf("expected one lyrics issue, got %d: %+v", len(issues), r.Issues)
	}
	if issues[0].LegacyValue == nil || !strings.Contains(*issues[0].LegacyValue, "Orphan.lrc") {
		t.Fatalf("issue does not name the unmatched file: %+v", issues[0])
	}
}

func TestLyricsCuesAndTranslationFormatFromExtension(t *testing.T) {
	t.Run("timed lrc gets cues and a lrc translation", func(t *testing.T) {
		dir := lyricsLegacy(t,
			[]map[string]any{lyricsTrack("t-cue", "/Music/Cue.mp3", "")},
			map[string]string{"Cue.lrc": "[00:01.25]Hello\n[00:03.00]World\n", "Cue.ja.lrc": "[00:01.25]こんにちは\n"})
		doc, ok := lyricsDocs(t, planLyrics(t, dir))["t-cue"]
		if !ok {
			t.Fatal("no lyrics document")
		}
		cues, _ := doc["cues"].([]any)
		if len(cues) != 2 {
			t.Fatalf("cues=%v", doc["cues"])
		}
		first, _ := cues[0].(map[string]any)
		if first["text"] != "Hello" || first["startSeconds"] != 1.25 {
			t.Fatalf("first cue=%v", first)
		}
		if doc["translationFormat"] != "lrc" {
			t.Fatalf("translationFormat=%v", doc["translationFormat"])
		}
	})
	t.Run("ja.txt translation is plain", func(t *testing.T) {
		dir := lyricsLegacy(t,
			[]map[string]any{lyricsTrack("t-plain-tr", "/Music/PlainTr.mp3", "")},
			map[string]string{"PlainTr.txt": "words\n", "PlainTr.ja.txt": "訳語\n"})
		doc, ok := lyricsDocs(t, planLyrics(t, dir))["t-plain-tr"]
		if !ok {
			t.Fatal("no lyrics document")
		}
		if doc["translationFormat"] != "plain" {
			t.Fatalf("translationFormat=%v", doc["translationFormat"])
		}
	})
}
