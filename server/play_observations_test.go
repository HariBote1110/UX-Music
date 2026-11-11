package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/pkg/playqueue"
)

// playCountEvents records every play-counts-updated payload an App emits.
type playCountEvents struct{ payloads []interface{} }

func (e *playCountEvents) emitter() func(context.Context, string, interface{}) {
	return func(_ context.Context, name string, data interface{}) {
		if name == "play-counts-updated" {
			e.payloads = append(e.payloads, data)
		}
	}
}

// assertNoLegacyPlayWrites fails when a play wrote the legacy sync log or playcounts store.
func assertNoLegacyPlayWrites(t *testing.T) {
	t.Helper()
	events, _ := store.Instance.Load(syncPlayEventsStoreName)
	if events != nil {
		t.Fatalf("sync-play-events was written: %v", events)
	}
	counts, _ := store.Instance.LoadMap("playcounts")
	if len(counts) > 0 {
		t.Fatalf("playcounts was written: %v", counts)
	}
}

// contractStatistics reads one track's contract statistics row.
func contractStatistics(t *testing.T, r *APIRuntime, id string) api.TrackStatistics {
	t.Helper()
	snap, err := r.repo.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	stat, _, err := application.ReadTrackStatistics(snap, id)
	if err != nil {
		t.Fatal(err)
	}
	return stat
}

// contractHistoryLength counts the contract history stream entries.
func contractHistoryLength(t *testing.T, r *APIRuntime) int {
	t.Helper()
	snap, err := r.repo.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	entries, _ := snap.ScanStream(storage.HistoryStream, "", 1000)
	if err := snap.Err(); err != nil {
		t.Fatal(err)
	}
	return len(entries)
}

func TestQueuePlayRecordsOneContractPlayWithoutHostEngine(t *testing.T) {
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t)})
	if r.host != nil {
		t.Fatal("host engine must not be attached")
	}
	paths := seedHostTracks(t, r)
	events := &playCountEvents{}
	a := &App{ctx: context.Background(), apiRuntime: r, playCountsEmitter: events.emitter()}

	a.incrementPlayCountForQueueItem(playqueue.Item{ID: "a", Path: paths[0]})

	if got := contractStatistics(t, r, "a").PlayCount; got != "1" {
		t.Fatalf("playCount = %q, want 1", got)
	}
	if got := contractHistoryLength(t, r); got != 1 {
		t.Fatalf("history entries = %d, want 1", got)
	}
	assertNoLegacyPlayWrites(t)
	if len(events.payloads) != 1 {
		t.Fatalf("play-counts-updated emitted %d times, want 1", len(events.payloads))
	}
}

func TestQueuePlayAddsNoObservationWhenHostEngineAttached(t *testing.T) {
	p := &testHostPlayer{}
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t), HostPlayer: p, hostTicks: make(chan time.Time)})
	if r.host == nil {
		t.Fatal("host engine was not attached")
	}
	paths := seedHostTracks(t, r)
	a := &App{ctx: context.Background(), apiRuntime: r}

	a.incrementPlayCountForQueueItem(playqueue.Item{ID: "a", Path: paths[0]})

	if got := contractStatistics(t, r, "a").PlayCount; got == "1" {
		t.Fatalf("queue path counted a play that only the host engine may report")
	}
	if got := contractHistoryLength(t, r); got != 0 {
		t.Fatalf("history entries = %d, want 0", got)
	}
	assertNoLegacyPlayWrites(t)
}

func TestPlayCountReadersServeLegacyShapeFromContract(t *testing.T) {
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t)})
	paths := seedHostTracks(t, r)
	events := &playCountEvents{}
	a := &App{ctx: context.Background(), apiRuntime: r, playCountsEmitter: events.emitter()}
	a.IncrementPlayCount(map[string]interface{}{"path": paths[0], "title": "A"})
	a.IncrementPlayCount(map[string]interface{}{"path": paths[0], "title": "A"})
	a.IncrementPlayCount(map[string]interface{}{"path": paths[1], "title": "B"})

	a.LoadPlayCounts()
	counts, ok := events.payloads[len(events.payloads)-1].(map[string]interface{})
	if !ok {
		t.Fatalf("LoadPlayCounts payload = %T, want map", events.payloads[len(events.payloads)-1])
	}
	if _, ok := counts[paths[2]]; ok {
		t.Fatalf("track without plays must have no entry")
	}
	entry, ok := counts[paths[0]].(map[string]interface{})
	if !ok {
		t.Fatalf("entry for %s = %T, want map", paths[0], counts[paths[0]])
	}
	if entry["count"] != float64(2) || entry["totalDuration"] != float64(0) {
		t.Fatalf("entry = %v, want count 2 and totalDuration 0", entry)
	}
	history, ok := entry["history"].([]interface{})
	if !ok || len(history) != 2 {
		t.Fatalf("history = %#v, want 2 RFC3339 strings", entry["history"])
	}
	for _, h := range history {
		if s, ok := h.(string); !ok {
			t.Fatalf("history item %#v is not a string", h)
		} else if _, err := time.Parse(time.RFC3339, s); err != nil {
			t.Fatalf("history item %q is not RFC3339: %v", s, err)
		}
	}

	songs := []interface{}{
		map[string]interface{}{"id": "a", "path": paths[0], "title": "A", "artist": "X", "album": "L"},
		map[string]interface{}{"id": "b", "path": paths[1], "title": "B", "artist": "Y", "album": "M"},
		map[string]interface{}{"id": "c", "path": paths[2], "title": "C", "artist": "Z", "album": "N"},
	}
	if err := store.Instance.Save("library", songs); err != nil {
		t.Fatal(err)
	}
	result, err := a.GetSituationPlaylists()
	if err != nil {
		t.Fatal(err)
	}
	most, ok := result.(map[string]interface{})["most_played"].(map[string]interface{})
	if !ok {
		t.Fatalf("most_played bucket missing: %v", result)
	}
	mostSongs := most["songs"].([]interface{})
	if first := mostSongs[0].(map[string]interface{})["id"]; first != "a" {
		t.Fatalf("most_played starts with %v, want a", first)
	}

	ls := &LANServer{app: a}
	rec := httptest.NewRecorder()
	ls.remoteSituationPlaylistsHandler(rec, httptest.NewRequest(http.MethodGet, "/v1/remote/situation-playlists", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var lan []struct {
		Name    string   `json:"name"`
		SongIDs []string `json:"songIds"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &lan); err != nil {
		t.Fatal(err)
	}
	for _, bucket := range lan {
		if bucket.Name == "よく聴く曲" {
			if len(bucket.SongIDs) < 2 || bucket.SongIDs[0] != "a" || bucket.SongIDs[1] != "b" {
				t.Fatalf("LAN most played songIds = %v, want [a b ...]", bucket.SongIDs)
			}
			return
		}
	}
	t.Fatalf("LAN situation playlists lack the most played bucket: %s", rec.Body.String())
}
