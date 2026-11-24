package lyrics

import (
	"os"
	"path/filepath"
	"testing"

	"ux-music-sidecar/internal/config"
)

func TestFindLyrics_includesTranslationWhenJaLrcPresent(t *testing.T) {
	tmp := t.TempDir()
	prev := config.GetUserDataPath()
	config.SetUserDataPath(tmp)
	t.Cleanup(func() { config.SetUserDataPath(prev) })
	if err := os.MkdirAll(filepath.Join(tmp, "Lyrics"), 0o755); err != nil {
		t.Fatal(err)
	}
	base := "Test Song"
	safe := SanitizeFileName(base)
	if err := os.WriteFile(
		filepath.Join(tmp, "Lyrics", safe+".lrc"),
		[]byte("[00:01.00]Hello\n"),
		0o644,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(tmp, "Lyrics", safe+".ja.lrc"),
		[]byte("[00:01.00]こんにちは\n"),
		0o644,
	); err != nil {
		t.Fatal(err)
	}
	got, err := FindLyrics(base)
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	if got == nil {
		t.Fatal("expected result")
	}
	if got["type"] != "lrc" {
		t.Fatalf("type: got %q", got["type"])
	}
	if got["translationFormat"] != "lrc" {
		t.Fatalf("translationFormat: got %q", got["translationFormat"])
	}
	if got["translationContent"] != "[00:01.00]こんにちは\n" {
		t.Fatalf("translationContent: got %q", got["translationContent"])
	}
	if got["lyricsFileBase"] != safe {
		t.Fatalf("lyricsFileBase: got %q want %q", got["lyricsFileBase"], safe)
	}
}

func TestFindLyrics_jaTxtWhenNoJaLrc(t *testing.T) {
	tmp := t.TempDir()
	prev := config.GetUserDataPath()
	config.SetUserDataPath(tmp)
	t.Cleanup(func() { config.SetUserDataPath(prev) })
	if err := os.MkdirAll(filepath.Join(tmp, "Lyrics"), 0o755); err != nil {
		t.Fatal(err)
	}
	base := "Alpha"
	safe := SanitizeFileName(base)
	if err := os.WriteFile(
		filepath.Join(tmp, "Lyrics", safe+".lrc"),
		[]byte("[00:00.00]A\n"),
		0o644,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(tmp, "Lyrics", safe+".ja.txt"),
		[]byte("あ\n"),
		0o644,
	); err != nil {
		t.Fatal(err)
	}
	got, err := FindLyrics(base)
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	if got["translationFormat"] != "txt" {
		t.Fatalf("translationFormat: got %q", got["translationFormat"])
	}
	if got["lyricsFileBase"] != safe {
		t.Fatalf("lyricsFileBase: got %q want %q", got["lyricsFileBase"], safe)
	}
}

func TestFindLyrics_jaLrcTakesPrecedenceOverJaTxt(t *testing.T) {
	tmp := t.TempDir()
	prev := config.GetUserDataPath()
	config.SetUserDataPath(tmp)
	t.Cleanup(func() { config.SetUserDataPath(prev) })
	if err := os.MkdirAll(filepath.Join(tmp, "Lyrics"), 0o755); err != nil {
		t.Fatal(err)
	}
	base := "Beta"
	safe := SanitizeFileName(base)
	if err := os.WriteFile(
		filepath.Join(tmp, "Lyrics", safe+".lrc"),
		[]byte("[00:00.00]A\n"),
		0o644,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(tmp, "Lyrics", safe+".ja.lrc"),
		[]byte("[00:00.00]あ\n"),
		0o644,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(tmp, "Lyrics", safe+".ja.txt"),
		[]byte("い\n"),
		0o644,
	); err != nil {
		t.Fatal(err)
	}
	got, err := FindLyrics(base)
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	if got["translationFormat"] != "lrc" {
		t.Fatalf("expected ja.lrc to win, got %q", got["translationFormat"])
	}
}

func TestSaveLrcFile_acceptsJaTxtAndJaLrc(t *testing.T) {
	tmp := t.TempDir()
	prev := config.GetUserDataPath()
	config.SetUserDataPath(tmp)
	t.Cleanup(func() { config.SetUserDataPath(prev) })
	lyricsDir := filepath.Join(tmp, "Lyrics")
	if err := os.MkdirAll(lyricsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := SaveLrcFile("Side.ja.txt", "あ\nい\n"); err != nil {
		t.Fatalf("ja.txt: %v", err)
	}
	if err := SaveLrcFile("Side.ja.lrc", "[00:00.00]あ\n"); err != nil {
		t.Fatalf("ja.lrc: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(lyricsDir, "Side.ja.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "あ\nい\n" {
		t.Fatalf("ja.txt: got %q", b)
	}
}

func TestSaveLrcFile_rejectsArbitraryTxt(t *testing.T) {
	if err := SaveLrcFile("nope.txt", "x"); err == nil {
		t.Fatal("expected error for .txt")
	}
}

func TestFindLyrics_findsUnderscoreNamedFile(t *testing.T) {
	tmp := t.TempDir()
	prev := config.GetUserDataPath()
	config.SetUserDataPath(tmp)
	t.Cleanup(func() { config.SetUserDataPath(prev) })
	if err := os.MkdirAll(filepath.Join(tmp, "Lyrics"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := SaveLrcFile("My_Song.lrc", "[00:01.00]alpha\n"); err != nil {
		t.Fatal(err)
	}
	got, err := FindLyrics("My_Song")
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	if got == nil || got["type"] != "lrc" || got["content"] != "[00:01.00]alpha\n" {
		t.Fatalf("got %v", got)
	}
}

func TestCopyLyricsFiles_sameFilePreservesContent(t *testing.T) {
	tmp := t.TempDir()
	prev := config.GetUserDataPath()
	config.SetUserDataPath(tmp)
	t.Cleanup(func() { config.SetUserDataPath(prev) })
	lyricsDir := filepath.Join(tmp, "Lyrics")
	if err := os.MkdirAll(lyricsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(lyricsDir, "Song.lrc")
	if err := os.WriteFile(path, []byte("[00:01.00]alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	count, err := CopyLyricsFiles([]string{path})
	if err != nil || count != 1 {
		t.Fatalf("count=%d err=%v", count, err)
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != "[00:01.00]alpha\n" {
		t.Fatalf("content=%q err=%v", b, err)
	}
}

func TestCopyLyricsFiles_sanitizesDestinationName(t *testing.T) {
	tmp := t.TempDir()
	prev := config.GetUserDataPath()
	config.SetUserDataPath(tmp)
	t.Cleanup(func() { config.SetUserDataPath(prev) })
	if err := os.MkdirAll(filepath.Join(tmp, "Lyrics"), 0o755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(tmp, "A:B.lrc")
	if err := os.WriteFile(src, []byte("[00:01.00]alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	count, err := CopyLyricsFiles([]string{src})
	if err != nil || count != 1 {
		t.Fatalf("count=%d err=%v", count, err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "Lyrics", "A_B.lrc")); err != nil {
		t.Fatalf("sanitised destination missing: %v", err)
	}
	got, err := FindLyrics("A:B")
	if err != nil || got == nil || got["content"] != "[00:01.00]alpha\n" {
		t.Fatalf("got %v err=%v", got, err)
	}
}

func TestCopyLyricsFiles_failedCopyKeepsExistingDestination(t *testing.T) {
	tmp := t.TempDir()
	prev := config.GetUserDataPath()
	config.SetUserDataPath(tmp)
	t.Cleanup(func() { config.SetUserDataPath(prev) })
	lyricsDir := filepath.Join(tmp, "Lyrics")
	if err := os.MkdirAll(lyricsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(lyricsDir, "Song.lrc")
	if err := os.WriteFile(dest, []byte("[00:01.00]keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A directory as the source opens fine but fails mid-copy.
	srcDir := filepath.Join(tmp, "elsewhere", "Song.lrc")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	count, err := CopyLyricsFiles([]string{srcDir})
	if err != nil || count != 0 {
		t.Fatalf("count=%d err=%v", count, err)
	}
	b, err := os.ReadFile(dest)
	if err != nil || string(b) != "[00:01.00]keep\n" {
		t.Fatalf("destination damaged: %q err=%v", b, err)
	}
}
