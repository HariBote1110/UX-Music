package migration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ux-music-sidecar/internal/repository"
)

// applyLyricsLegacy runs a full Apply of a legacy folder with Lyrics/ files and
// returns the result together with the backup directory it wrote.
func applyLyricsLegacy(t *testing.T, dir string) (*Result, string) {
	t.Helper()
	repo, err := repository.Open(t.TempDir(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { repo.Close() })
	backupDir := t.TempDir()
	r, err := (Migrator{}).Apply(ctx, repo, dir, backupDir)
	if err != nil {
		t.Fatal(err)
	}
	return r, backupDir
}

func TestLyricsUpperCaseExtensionsImportLikeLowerCase(t *testing.T) {
	cases := []struct {
		name   string
		files  map[string]string
		format string
		trans  string
	}{
		{"upper lrc with upper ja.lrc", map[string]string{"Upper.LRC": "[00:01.00]Up\n", "Upper.JA.LRC": "[00:01.00]上\n"}, "lrc", "lrc"},
		{"mixed-case txt with mixed-case ja.txt", map[string]string{"Upper.Txt": "words\n", "Upper.Ja.Txt": "訳語\n"}, "plain", "plain"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := lyricsLegacy(t, []map[string]any{lyricsTrack("t-upper", "/Music/Upper.mp3", "")}, tc.files)
			r := planLyrics(t, dir)
			doc, ok := lyricsDocs(t, r)["t-upper"]
			if !ok {
				t.Fatal("no lyrics document for upper-case extension")
			}
			if doc["format"] != tc.format || doc["translationFormat"] != tc.trans {
				t.Fatalf("format=%v translationFormat=%v", doc["format"], doc["translationFormat"])
			}
			if doc["translation"] == nil {
				t.Fatalf("translation not attached: %v", doc)
			}
			if issues := lyricsIssues(r); len(issues) != 0 {
				t.Fatalf("imported lyrics raised issues: %+v", issues)
			}
		})
	}
}

func TestLyricsUnsupportedFileIsBackedUpWithIssue(t *testing.T) {
	const name = "Nothing.sync.json"
	const body = "{\"lines\":[]}\n"
	dir := lyricsLegacy(t, []map[string]any{lyricsTrack("t-x", "/Music/Other.mp3", "")}, map[string]string{name: body})
	r, backupDir := applyLyricsLegacy(t, dir)

	backed, err := os.ReadFile(filepath.Join(backupDir, r.Migration.MigrationId, "Lyrics", name))
	if err != nil {
		t.Fatalf("unsupported lyrics file not in backup: %v", err)
	}
	if string(backed) != body {
		t.Fatalf("backup content differs: %q", backed)
	}
	issues := lyricsIssues(r)
	if len(issues) != 1 {
		t.Fatalf("want one lyrics issue, got %+v", r.Issues)
	}
	if issues[0].LegacyValue == nil || !strings.Contains(*issues[0].LegacyValue, name) {
		t.Fatalf("issue does not name the file: %+v", issues[0])
	}
	if !strings.Contains(issues[0].Resolution, "sync.json") {
		t.Fatalf("issue does not name the kind: %q", issues[0].Resolution)
	}
}

// Every file in Lyrics/ is either imported (the main file and its translation) or
// backed up with an issue. Nothing is dropped silently.
func TestLyricsSourceFilesAreImportedOrBackedUpWithIssue(t *testing.T) {
	files := map[string]string{
		"One.LRC":           "[00:01.00]one\n",
		"Two.txt":           "two\n",
		"Two.JA.TXT":        "二\n",
		"Nothing.sync.json": "{}\n",
		"Orphan.lrc":        "[00:01.00]orphan\n",
	}
	dir := lyricsLegacy(t, []map[string]any{
		lyricsTrack("t-one", "/Music/One.mp3", ""),
		lyricsTrack("t-two", "/Music/Two.mp3", ""),
	}, files)
	r, backupDir := applyLyricsLegacy(t, dir)

	backedUp, err := os.ReadDir(filepath.Join(backupDir, r.Migration.MigrationId, "Lyrics"))
	if err != nil {
		t.Fatal(err)
	}
	if len(backedUp) != len(files) {
		t.Fatalf("backup holds %d Lyrics files, source has %d", len(backedUp), len(files))
	}

	imported := 0
	for _, doc := range lyricsDocs(t, r) {
		imported++
		if doc["translation"] != nil {
			imported++
		}
	}
	issues := lyricsIssues(r)
	for _, issue := range issues {
		if issue.LegacyValue == nil {
			t.Fatalf("lyrics issue without file name: %+v", issue)
		}
	}
	if imported+len(issues) != len(files) {
		t.Fatalf("imported=%d issues=%d, source files=%d", imported, len(issues), len(files))
	}
}
