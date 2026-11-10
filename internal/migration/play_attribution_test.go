package migration

import (
	"encoding/json"
	"testing"

	"ux-music-sidecar/internal/storage"
)

// The old app attributes a counted play by its match key first and by track id
// only when the match key is unknown (server/app_sync_auto.go:509-528 and
// syncPlayCountsByResolvedPath). The displayed count is base + those events, so the
// migrated statistics must follow the same attribution.
func TestCountedEventFollowsOldAppMatchKey(t *testing.T) {
	dir := t.TempDir()
	songA := map[string]any{"id": "track-a", "path": "music/a.flac", "title": "Alpha", "artist": "X", "album": "Y", "duration": json.Number("200"), "type": "file"}
	songB := map[string]any{"id": "track-b", "path": "music/b.flac", "title": "Beta", "artist": "X", "album": "Y", "duration": json.Number("200"), "type": "file"}
	writeJSON(t, dir, "library.json", []any{songA, songB})
	writeJSON(t, dir, "playcounts.json", map[string]any{"music/b.flac": map[string]any{"count": 1, "history": []string{}}})
	writeJSON(t, dir, "sync-play-events.json", []any{map[string]any{
		"eventId": "e1", "trackId": "track-a", "matchKey": legacyMatchKey(songB), "deviceId": "dev1", "deviceSequence": 1,
		"playedAt": "2024-01-02T03:04:05Z", "countedAt": "2024-01-02T03:04:05Z", "durationPlayedMs": 40000, "completed": true,
	}})

	r, err := Plan(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]string{}
	for _, e := range entitiesIn(r, storage.TrackStatistics) {
		counts[e.ID] = object(t, e.Value)["playCount"].(string)
	}
	if counts["track-a"] != "0" || counts["track-b"] != "1" {
		t.Fatalf("playCount track-a=%q track-b=%q; want 0 and 1 (old app shows the play on the matched track)", counts["track-a"], counts["track-b"])
	}
	for _, e := range entitiesIn(r, "observations") {
		if got := object(t, e.Value)["trackId"]; got != "track-b" {
			t.Fatalf("observation trackId=%v; want track-b, the track the counted play is attributed to", got)
		}
	}
}
