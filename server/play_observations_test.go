package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/pkg/audio"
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

// setLegacyPlaySnapshot makes the legacy player report snap when a play closes.
func setLegacyPlaySnapshot(t *testing.T, snap audio.PlaybackSnapshot) {
	t.Helper()
	previous := legacyPlaySnapshot
	legacyPlaySnapshot = func(*App) audio.PlaybackSnapshot { return snap }
	t.Cleanup(func() { legacyPlaySnapshot = previous })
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

// contractPlayEntries reads every contract history entry, in acceptance order.
func contractPlayEntries(t *testing.T, r *APIRuntime) []api.PlayHistoryEntry {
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
	out := make([]api.PlayHistoryEntry, 0, len(entries))
	for _, e := range entries {
		var entry api.PlayHistoryEntry
		if err := json.Unmarshal(e.Value, &entry); err != nil {
			t.Fatal(err)
		}
		out = append(out, entry)
	}
	return out
}

func TestLegacyPlayStartRecordsNothingUntilItEnds(t *testing.T) {
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t)})
	paths := seedHostTracks(t, r)
	events := &playCountEvents{}
	a := &App{ctx: context.Background(), apiRuntime: r, playCountsEmitter: events.emitter()}
	setLegacyPlaySnapshot(t, audio.PlaybackSnapshot{Position: 0, Duration: 180})

	a.beginLegacyPlay(paths[0])

	if n := len(contractPlayEntries(t, r)); n != 0 {
		t.Fatalf("history entries after start = %d, want 0", n)
	}
	if got := contractStatistics(t, r, "a").PlayCount; got != "" && got != "0" {
		t.Fatalf("playCount after start = %q, want 0", got)
	}
	assertNoLegacyPlayWrites(t)
	if len(events.payloads) != 0 {
		t.Fatalf("play-counts-updated emitted at start")
	}
}

func TestLegacyPlayNaturalEndRecordsOneEndedObservation(t *testing.T) {
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t)})
	paths := seedHostTracks(t, r)
	events := &playCountEvents{}
	a := &App{ctx: context.Background(), apiRuntime: r, playCountsEmitter: events.emitter()}

	a.beginLegacyPlay(paths[0])
	setLegacyPlaySnapshot(t, audio.PlaybackSnapshot{Position: 42.5, Duration: 180})
	a.closeLegacyPlay("ended")
	a.closeLegacyPlay("ended")

	if got := contractStatistics(t, r, "a").PlayCount; got != "1" {
		t.Fatalf("playCount = %q, want 1", got)
	}
	entries := contractPlayEntries(t, r)
	if len(entries) != 1 {
		t.Fatalf("history entries = %d, want 1", len(entries))
	}
	o := entries[0].Observation
	if o.FinishReason != api.PlayObservationFinishReasonEnded {
		t.Fatalf("finishReason = %q, want ended", o.FinishReason)
	}
	if o.ElapsedMilliseconds != 180000 {
		t.Fatalf("elapsedMilliseconds = %d, want 180000", o.ElapsedMilliseconds)
	}
	if o.TrackId != "a" || o.OriginDeviceId != r.hostDeviceID {
		t.Fatalf("observation = %+v, want track a from host device", o)
	}
	assertNoLegacyPlayWrites(t)
	if len(events.payloads) != 1 {
		t.Fatalf("play-counts-updated emitted %d times, want 1", len(events.payloads))
	}
}

func TestLegacyPlayInterruptionUsesPositionAndTheContractRule(t *testing.T) {
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t)})
	paths := seedHostTracks(t, r)
	a := &App{ctx: context.Background(), apiRuntime: r}

	a.beginLegacyPlay(paths[0])
	setLegacyPlaySnapshot(t, audio.PlaybackSnapshot{Position: 0.1, Duration: 200})
	a.closeLegacyPlay("userSkip")

	entries := contractPlayEntries(t, r)
	if len(entries) != 1 {
		t.Fatalf("history entries = %d, want 1", len(entries))
	}
	legacy := entries[0]
	if legacy.Observation.FinishReason != api.PlayObservationFinishReasonUserSkip {
		t.Fatalf("finishReason = %q, want userSkip", legacy.Observation.FinishReason)
	}
	if legacy.Observation.ElapsedMilliseconds != 100 {
		t.Fatalf("elapsedMilliseconds = %d, want 100", legacy.Observation.ElapsedMilliseconds)
	}

	// The same report sent by an engine must get the same contract decision.
	sequence, err := r.nextObservationSequence(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	engine := api.PlayObservation{ObservationId: "obs_engine_skip", OriginDeviceId: r.hostDeviceID, DeviceSequence: sequence, TrackId: "b", OccurredAt: time.Now(), ElapsedMilliseconds: 100, FinishReason: api.PlayObservationFinishReasonUserSkip}
	caller := application.Caller{Principal: apicore.LocalPrincipal(), RequestID: "engine_skip"}
	ack, err := r.Playback.AppendPlayObservations(context.Background(), caller, api.AppendPlayObservationsRequest{Body: api.PlayObservationBatch{Observations: []api.PlayObservation{engine}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(ack.Receipts) != 1 || ack.Receipts[0].Status != "applied" {
		t.Fatalf("engine skip receipts = %+v, want one applied", ack.Receipts)
	}
	entries = contractPlayEntries(t, r)
	if len(entries) != 2 {
		t.Fatalf("history entries = %d, want 2", len(entries))
	}
	if legacy.CountContribution != entries[1].CountContribution {
		t.Fatalf("legacy contribution %q != engine contribution %q for the same report", legacy.CountContribution, entries[1].CountContribution)
	}
}

func TestLegacyPlayExplicitStopRecordsStopped(t *testing.T) {
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t)})
	paths := seedHostTracks(t, r)
	a := &App{ctx: context.Background(), apiRuntime: r}

	a.beginLegacyPlay(paths[0])
	setLegacyPlaySnapshot(t, audio.PlaybackSnapshot{Position: 5, Duration: 200})
	if err := a.AudioStop(); err != nil {
		t.Fatal(err)
	}

	entries := contractPlayEntries(t, r)
	if len(entries) != 1 {
		t.Fatalf("history entries = %d, want 1", len(entries))
	}
	if entries[0].Observation.FinishReason != api.PlayObservationFinishReasonStopped || entries[0].Observation.ElapsedMilliseconds != 5000 {
		t.Fatalf("observation = %+v, want stopped at 5000 ms", entries[0].Observation)
	}
}

func TestLegacyPlayWithHostEngineAttachedRecordsNothing(t *testing.T) {
	p := &testHostPlayer{}
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t), HostPlayer: p, hostTicks: make(chan time.Time)})
	if r.host == nil {
		t.Fatal("host engine was not attached")
	}
	paths := seedHostTracks(t, r)
	a := &App{ctx: context.Background(), apiRuntime: r}
	setLegacyPlaySnapshot(t, audio.PlaybackSnapshot{Position: 42, Duration: 180})

	a.beginLegacyPlay(paths[0])
	a.closeLegacyPlay("ended")

	if n := len(contractPlayEntries(t, r)); n != 0 {
		t.Fatalf("history entries = %d, want 0 while the host engine reports", n)
	}
	assertNoLegacyPlayWrites(t)
}

func TestPlayCountReadersServeLegacyShapeFromContract(t *testing.T) {
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t)})
	paths := seedHostTracks(t, r)
	events := &playCountEvents{}
	a := &App{ctx: context.Background(), apiRuntime: r, playCountsEmitter: events.emitter()}
	for _, path := range []string{paths[0], paths[0], paths[1]} {
		setLegacyPlaySnapshot(t, audio.PlaybackSnapshot{Position: 42, Duration: 180})
		a.beginLegacyPlay(path)
		a.closeLegacyPlay("ended")
	}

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
