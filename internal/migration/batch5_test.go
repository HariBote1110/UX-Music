package migration

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// entitiesByID indexes a plan's entity changes of one collection by ID.
func entitiesByID(t *testing.T, r *Result, collection string) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	for _, e := range r.Entities {
		if e.Collection == collection {
			out[e.ID] = object(t, e.Value)
		}
	}
	return out
}

func TestSharedPathPlaycountRootIsQuarantinedNotAppliedPerTrack(t *testing.T) {
	dir := t.TempDir()
	writeJSON(t, dir, "library.json", []map[string]any{
		{"id": "t-a", "path": "music/song.flac", "title": "A", "type": "file"},
		{"id": "t-b", "path": "music/song.flac", "title": "B", "type": "file"},
	})
	writeJSON(t, dir, "playcounts.json", map[string]any{"music/song.flac": map[string]any{"count": 7}})
	r, err := Plan(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	stats := entitiesByID(t, r, storage.TrackStatistics)
	for _, id := range []string{"t-a", "t-b"} {
		if stats[id]["playCount"] != "0" {
			t.Fatalf("track %s inherited the ambiguous path root: %v", id, stats[id])
		}
	}
	if len(entitiesByID(t, r, storage.UnresolvedHistory)) == 0 {
		t.Fatal("ambiguous playcount root was not quarantined")
	}
}

func TestUniquePathPlaycountRootStillApplies(t *testing.T) {
	dir := t.TempDir()
	writeJSON(t, dir, "library.json", []map[string]any{
		{"id": "t-a", "path": "music/song.flac", "title": "A", "type": "file"},
	})
	writeJSON(t, dir, "playcounts.json", map[string]any{"music/song.flac": map[string]any{"count": 7}})
	r, err := Plan(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := entitiesByID(t, r, storage.TrackStatistics)["t-a"]["playCount"]; got != "7" {
		t.Fatalf("unique path root not applied: %v", got)
	}
}

func TestStoredAlbumIDRequiresAgreementAndNoCollision(t *testing.T) {
	dir := t.TempDir()
	writeJSON(t, dir, "library.json", []map[string]any{
		{"id": "t-1", "album": "Clash", "albumId": "legacy-a", "type": "file"},
		{"id": "t-2", "album": "Clash", "albumId": "legacy-b", "type": "file"},
		{"id": "t-3", "album": "First", "albumId": "shared", "type": "file"},
		{"id": "t-4", "album": "Second", "albumId": "shared", "type": "file"},
		{"id": "t-5", "album": "Agreed", "albumId": "kept", "type": "file"},
		{"id": "t-6", "album": "Agreed", "albumId": "kept", "type": "file"},
	})
	r, err := Plan(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	albums := entitiesByID(t, r, storage.Albums)
	if len(albums) != 4 {
		t.Fatalf("albums merged or lost: %v", albums)
	}
	if _, ok := albums["legacy-a"]; ok {
		t.Fatal("disagreeing stored album ID was adopted")
	}
	if _, ok := albums["legacy-b"]; ok {
		t.Fatal("disagreeing stored album ID was adopted")
	}
	if _, ok := albums["kept"]; !ok {
		t.Fatal("unanimous stored album ID was not preserved")
	}
	shared := 0
	for id := range albums {
		if id == "shared" {
			shared++
		}
	}
	if shared != 1 {
		t.Fatalf("colliding stored album ID adopted %d times", shared)
	}
	tracks := entitiesByID(t, r, storage.Tracks)
	if tracks["t-1"]["albumId"] == "legacy-a" || tracks["t-1"]["albumId"] != tracks["t-2"]["albumId"] {
		t.Fatalf("clash album members split across IDs: %v vs %v", tracks["t-1"]["albumId"], tracks["t-2"]["albumId"])
	}
	if tracks["t-3"]["albumId"] == tracks["t-4"]["albumId"] {
		t.Fatal("two albums share one album ID")
	}
}

func TestArtworkFormatAcceptsAnimatedWebP(t *testing.T) {
	chunk := func(kind string, payload []byte) []byte {
		out := []byte(kind)
		out = append(out, byte(len(payload)), byte(len(payload)>>8), byte(len(payload)>>16), byte(len(payload)>>24))
		out = append(out, payload...)
		if len(payload)%2 == 1 {
			out = append(out, 0)
		}
		return out
	}
	build := func(chunks ...[]byte) []byte {
		body := []byte("WEBP")
		for _, c := range chunks {
			body = append(body, c...)
		}
		out := []byte("RIFF")
		out = append(out, byte(len(body)), byte(len(body)>>8), byte(len(body)>>16), byte(len(body)>>24))
		return append(out, body...)
	}
	animated := build(
		chunk("VP8X", make([]byte, 10)),
		chunk("ANIM", make([]byte, 6)),
		chunk("ANMF", make([]byte, 16)),
	)
	if format, err := artworkFormat(animated); err != nil || format != "webp" {
		t.Fatalf("animated WebP rejected: format=%q err=%v", format, err)
	}
	frameless := build(chunk("VP8X", make([]byte, 10)))
	if _, err := artworkFormat(frameless); err == nil {
		t.Fatal("WebP without any image frame accepted")
	}
}

func TestSelectionStatisticForUnmigratedTrackIsQuarantined(t *testing.T) {
	dir := fixture(t)
	writeJSON(t, dir, "analysed-queue.json", map[string]any{
		"track-local": map[string]any{"score": 1.5},
		"ghost":       map[string]any{"score": 2.5},
	})
	r, err := Plan(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	stats := entitiesByID(t, r, storage.SelectionStatistics)
	if _, ok := stats["ghost"]; ok {
		t.Fatal("statistic stored for a track that was not migrated")
	}
	if _, ok := stats["track-local"]; !ok {
		t.Fatal("statistic for a migrated track lost")
	}
	found := false
	for _, issue := range r.Issues {
		if issue.Field == "F38" {
			found = true
		}
	}
	if !found {
		t.Fatal("quarantined statistic raised no issue")
	}
}

type mutatingSecrets struct {
	memorySecrets
	dir string
}

func (s *mutatingSecrets) Put(ctx context.Context, b []byte) (repository.SecretRef, error) {
	if err := os.WriteFile(filepath.Join(s.dir, "settings.json"), []byte(`{"volume":0.5}`), 0600); err != nil {
		return "", err
	}
	return s.memorySecrets.Put(ctx, b)
}

func TestApplyRejectsInputsChangedWhileApplying(t *testing.T) {
	dir := fixture(t)
	repo, err := repository.Open(t.TempDir(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	secrets := &mutatingSecrets{dir: dir}
	_, err = (Migrator{Secrets: secrets}).Apply(ctx, repo, dir, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "changed while applying") {
		t.Fatalf("expected stale-plan rejection, got %v", err)
	}
	if len(secrets.values) != 0 {
		t.Fatal("secrets leaked after aborted apply")
	}
	snap, err := repo.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	markers, _ := snap.List(storage.Migrations, repository.ListOptions{})
	if len(markers) != 0 {
		t.Fatal("aborted apply committed a migration marker")
	}
}

func TestBlankLyricsFileIsAccountedForItsTrack(t *testing.T) {
	dir := lyricsLegacy(t, []map[string]any{lyricsTrack("t-blank", "/Music/Blank.mp3", "")}, map[string]string{
		"Blank.lrc": "  \n",
		"Blank.txt": "real words\n",
	})
	r := planLyrics(t, dir)
	if _, ok := lyricsDocs(t, r)["t-blank"]; ok {
		t.Fatal("blank main file produced a lyrics document")
	}
	issues := lyricsIssues(r)
	found := false
	for _, issue := range issues {
		if issue.LegacyValue != nil && strings.Contains(*issue.LegacyValue, "Lyrics/Blank.lrc") && strings.Contains(issue.Resolution, "blank") {
			found = true
		}
		if issue.LegacyValue != nil && strings.Contains(*issue.LegacyValue, "Blank.lrc") && strings.Contains(issue.Resolution, "matches no migrated track") {
			t.Fatalf("matched blank file reported as unmatched: %+v", issue)
		}
	}
	if !found {
		t.Fatalf("blank lyrics file not accounted: %+v", issues)
	}
}
