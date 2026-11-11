package server

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/internal/uxsync"
)

func resetImmediatePlaybackSyncStateForTest() {
	immediatePlaybackSyncState.Lock()
	defer immediatePlaybackSyncState.Unlock()
	immediatePlaybackSyncState.running = false
	immediatePlaybackSyncState.pending = false
}

func TestSyncSongMatchKeyNormalisesMetadataAndDuration(t *testing.T) {
	left := syncSongMatchKey(map[string]interface{}{
		"title":    "  Ｓｏｎｇ   Title ",
		"artist":   "ＡＲＴＩＳＴ",
		"album":    " Album ",
		"duration": 179.6,
	})
	right := syncSongMatchKey(map[string]interface{}{
		"title":    "song title",
		"artist":   "artist",
		"album":    "album",
		"duration": 180.4,
	})

	if left == "" || left != right {
		t.Fatalf("expected equivalent metadata to produce the same key, left=%q right=%q", left, right)
	}
}

// syncSongMatchKey はデバイス間で曲を突き合わせるための識別子なので、
// アルゴリズム（正規化 → "artist|album|title|duration" → SHA-1 hex）を
// 変えると既存端末とマッチしなくなる。ゴールデン値をリテラルで固定し、
// 意図しないフォーマット変更を検出する。値を書き換える＝互換性を壊す判断。
func TestSyncSongMatchKeyGoldenValue(t *testing.T) {
	got := syncSongMatchKey(map[string]interface{}{
		"title":    "Song Title",
		"artist":   "Artist",
		"album":    "Album",
		"duration": 180.0,
	})
	const want = "f38f971e3051520c718c3119a19ebdd535eae04a" // sha1("artist|album|song title|180")
	if got != want {
		t.Fatalf("syncSongMatchKey format changed: got %q want %q", got, want)
	}
}

func TestSyncSongMatchKeyDistinguishesDifferentSongs(t *testing.T) {
	first := syncSongMatchKey(map[string]interface{}{
		"title":    "Song A",
		"artist":   "Artist",
		"album":    "Album",
		"duration": 180.0,
	})
	second := syncSongMatchKey(map[string]interface{}{
		"title":    "Song B",
		"artist":   "Artist",
		"album":    "Album",
		"duration": 180.0,
	})

	if first == "" || second == "" || first == second {
		t.Fatalf("expected different songs to produce different keys, first=%q second=%q", first, second)
	}
}

func TestSyncSongMatchKeyIgnoresTransferredFormat(t *testing.T) {
	flac := syncSongMatchKey(map[string]interface{}{
		"title":    "Portable",
		"artist":   "Artist",
		"album":    "Album",
		"duration": 240.0,
		"fileType": ".flac",
	})
	mp3 := syncSongMatchKey(map[string]interface{}{
		"title":                "portable",
		"artist":               "artist",
		"album":                "album",
		"duration":             240.0,
		"fileType":             ".mp3",
		"syncTransferEncoding": "mp3_320",
		"audioBitrateKbps":     320,
	})

	if flac == "" || flac != mp3 {
		t.Fatalf("expected format-independent match keys, flac=%q mp3=%q", flac, mp3)
	}
}

func TestSyncLibraryEventsAppliesIncomingPlayCountsIdempotently(t *testing.T) {
	newTempSyncStore(t)
	songPath := filepath.Join(t.TempDir(), "host.flac")
	if err := store.Instance.Save("library", []map[string]interface{}{
		{"id": "host-track-1", "path": songPath, "title": "Host Song"},
	}); err != nil {
		t.Fatalf("seed library: %v", err)
	}
	payload := []byte(`{
		"deviceId": "dev_portable",
		"playEvents": [
			{
				"eventId": "evt_portable_1",
				"trackId": "host-track-1",
				"deviceId": "dev_portable",
				"deviceSequence": 1,
				"playedAt": "2026-06-09T06:20:00Z",
				"countedAt": "2026-06-09T06:23:00Z",
				"durationPlayedMs": 180000,
				"completed": true
			}
		]
	}`)

	postSyncLibraryEvents(t, payload)
	postSyncLibraryEvents(t, payload)

	counts, err := store.Instance.LoadMap("playcounts")
	if err != nil {
		t.Fatalf("load playcounts: %v", err)
	}
	entry, _ := counts[songPath].(map[string]interface{})
	if entry == nil || entry["count"] != float64(1) {
		t.Fatalf("expected incoming event to increment playcount once, got %#v", counts)
	}
}

func TestSyncLibraryEventsAppliesIncomingPlayCountsByMetadataWithoutPulledTrack(t *testing.T) {
	newTempSyncStore(t)
	songPath := filepath.Join(t.TempDir(), "local.flac")
	song := map[string]interface{}{
		"id":       "local-track",
		"path":     songPath,
		"title":    "Same Song",
		"artist":   "Same Artist",
		"album":    "Same Album",
		"duration": 181.0,
	}
	if err := store.Instance.Save("library", []map[string]interface{}{song}); err != nil {
		t.Fatalf("seed library: %v", err)
	}

	postSyncLibraryEvents(t, syncEventsPayload(t, "dev_other", []uxsync.PlayEvent{{
		EventID:          "evt_other_1",
		TrackID:          "remote-random-id",
		DeviceID:         "dev_other",
		DeviceSequence:   1,
		MatchKey:         syncSongMatchKey(song),
		PlayedAt:         time.Date(2026, 6, 9, 6, 20, 0, 0, time.UTC),
		CountedAt:        time.Date(2026, 6, 9, 6, 23, 0, 0, time.UTC),
		DurationPlayedMs: 181000,
		Completed:        true,
	}}))

	counts, err := store.Instance.LoadMap("playcounts")
	if err != nil {
		t.Fatalf("load playcounts: %v", err)
	}
	entry, _ := counts[songPath].(map[string]interface{})
	if entry == nil || entry["count"] != float64(1) {
		t.Fatalf("expected metadata matched event to apply to local path, got %#v", counts)
	}
	if _, ok := counts["remote-random-id"]; ok {
		t.Fatalf("expected no remote track ghost entry, got %#v", counts)
	}
}

func TestSyncLibraryEventsSkipsUnmatchedPlayCountsWithoutGhostEntry(t *testing.T) {
	newTempSyncStore(t)

	postSyncLibraryEvents(t, syncEventsPayload(t, "dev_other", []uxsync.PlayEvent{{
		EventID:          "evt_other_ghost",
		TrackID:          "remote-missing-id",
		DeviceID:         "dev_other",
		DeviceSequence:   1,
		MatchKey:         syncSongMatchKey(map[string]interface{}{"title": "Missing", "artist": "Nobody", "duration": 90.0}),
		PlayedAt:         time.Date(2026, 6, 9, 7, 0, 0, 0, time.UTC),
		CountedAt:        time.Date(2026, 6, 9, 7, 2, 0, 0, time.UTC),
		DurationPlayedMs: 90000,
		Completed:        true,
	}}))

	events := readStoredSyncPlayEvents(t)
	if len(events) != 1 {
		t.Fatalf("expected unmatched event to remain in log, got %#v", events)
	}
	counts, err := store.Instance.LoadMap("playcounts")
	if err != nil {
		t.Fatalf("load playcounts: %v", err)
	}
	if len(counts) != 0 {
		t.Fatalf("expected unmatched event not to create playcount entries, got %#v", counts)
	}
}

func TestSyncLibraryEventsFallsBackToTrackIDForLegacyEventsWithoutMatchKey(t *testing.T) {
	newTempSyncStore(t)
	songPath := filepath.Join(t.TempDir(), "legacy-event.flac")
	if err := store.Instance.Save("library", []map[string]interface{}{
		{"id": "host-track-legacy", "path": songPath, "title": "Legacy Event"},
	}); err != nil {
		t.Fatalf("seed library: %v", err)
	}

	postSyncLibraryEvents(t, syncEventsPayload(t, "dev_old", []uxsync.PlayEvent{{
		EventID:          "evt_old_1",
		TrackID:          "host-track-legacy",
		DeviceID:         "dev_old",
		DeviceSequence:   1,
		PlayedAt:         time.Date(2026, 6, 9, 8, 0, 0, 0, time.UTC),
		CountedAt:        time.Date(2026, 6, 9, 8, 3, 0, 0, time.UTC),
		DurationPlayedMs: 180000,
		Completed:        true,
	}}))

	if count := loadPlayCountForPath(t, songPath); count != 1 {
		t.Fatalf("expected legacy event to apply by track id fallback, got %v", count)
	}
}

func syncEventsPayload(t *testing.T, deviceID string, events []uxsync.PlayEvent) []byte {
	t.Helper()
	bytes, err := json.Marshal(syncLibraryEventsRequest{DeviceID: deviceID, PlayEvents: events})
	if err != nil {
		t.Fatalf("marshal sync events payload: %v", err)
	}
	return bytes
}

func countedEvent(eventID, deviceID, trackID, matchKey string, sequence int64) uxsync.PlayEvent {
	playedAt := time.Date(2026, 6, 9, 9, int(sequence), 0, 0, time.UTC)
	return uxsync.PlayEvent{
		EventID:          eventID,
		TrackID:          trackID,
		DeviceID:         deviceID,
		DeviceSequence:   sequence,
		MatchKey:         matchKey,
		PlayedAt:         playedAt,
		CountedAt:        playedAt.Add(3 * time.Minute),
		DurationPlayedMs: 180000,
		Completed:        true,
	}
}

// setSyncTestStore は呼び出し側が用意した dir を userDataPath に差し込む。
// newTempUserDataStore と同様、プロセスグローバルを書き換えるので終了時に
// 直前の値へ戻す。戻さないと後続テストが削除済みパスを引き継ぐ。
func setSyncTestStore(t *testing.T, dir string) {
	t.Helper()
	prevPath := config.GetUserDataPath()
	prevStore := store.Instance
	config.Instance.SetUserDataPath(dir)
	store.Instance = &store.Store{}
	t.Cleanup(func() {
		config.SetUserDataPath(prevPath)
		store.Instance = prevStore
	})
}

func seedSyncDeviceAndLibrary(t *testing.T, deviceID string, song map[string]interface{}) {
	t.Helper()
	if err := store.Instance.Save("settings", map[string]interface{}{syncDeviceIDSettingsKey: deviceID}); err != nil {
		t.Fatalf("seed settings: %v", err)
	}
	if err := store.Instance.Save("library", []map[string]interface{}{song}); err != nil {
		t.Fatalf("seed library: %v", err)
	}
}

func loadPlayCountForPath(t *testing.T, path string) float64 {
	t.Helper()
	counts, err := store.Instance.LoadMap("playcounts")
	if err != nil {
		t.Fatalf("load playcounts: %v", err)
	}
	entry, _ := counts[path].(map[string]interface{})
	if entry == nil {
		t.Fatalf("missing playcount for %s in %#v", path, counts)
	}
	count, _ := entry["count"].(float64)
	return count
}
