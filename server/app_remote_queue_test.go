package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/pkg/playqueue"
)

func remoteQueueRequest(t *testing.T, handler http.Handler, method, path, body, token string, status int) map[string]interface{} {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != status {
		t.Fatalf("status = %d, want %d: %s", rec.Code, status, rec.Body.String())
	}
	var result map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return result
}

func remoteQueueItems() []playqueue.Item {
	return []playqueue.Item{
		{ID: "a", Type: playqueue.ItemTypeLocal, Path: "/private/a.flac", Title: "A", Artist: "Artist", Album: "Album", ArtworkID: "art-a", SyncSourceDeviceID: "device", SyncSourceTrackID: "track"},
		{ID: "b", Type: playqueue.ItemTypeYouTube, Path: "https://youtu.be/b", Title: "B"},
		{ID: "c", Type: playqueue.ItemTypeLocal, Path: "/private/c.flac", Title: "C"},
	}
}

func TestRemoteQueueSnapshots(t *testing.T) {
	newTempRemoteStore(t)
	token := ensureDeviceAuthToken("queue-phone")
	app, _ := newRemoteCommandTestApp(t)
	app.queue = playqueue.NewWithShuffler(func(items []playqueue.Item) {
		for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
			items[i], items[j] = items[j], items[i]
		}
	})
	app.queue.SetShuffle(true)
	app.queue.SetLoopMode(playqueue.LoopAll)
	handler := NewLANHTTPHandler(app)
	for _, active := range []bool{false, true} {
		if active {
			app.queue.SetQueue(remoteQueueItems(), 1)
		}
		state := app.queue.Snapshot()
		index, count := -1, 0
		if active {
			index, count = state.Index, len(state.Items)
		}
		summary := map[string]interface{}{"available": active, "shuffled": true, "loopMode": "all", "index": float64(index), "count": float64(count)}
		got := remoteQueueRequest(t, handler, http.MethodGet, "/v1/remote/state", "", token, 200)
		if !reflect.DeepEqual(got["queue"], summary) {
			t.Fatalf("queue = %#v, want %#v", got["queue"], summary)
		}
		got = remoteQueueRequest(t, handler, http.MethodGet, "/v1/remote/queue", "", token, 200)
		items, ok := got["items"].([]interface{})
		if !ok || len(items) != count {
			t.Fatalf("items = %#v, want array of length %d", got["items"], count)
		}
		delete(summary, "count")
		for key, want := range summary {
			if got[key] != want {
				t.Fatalf("%s = %#v, want %#v", key, got[key], want)
			}
		}
		for i, raw := range items {
			item := state.Items[i]
			want := map[string]interface{}{"id": item.ID, "type": string(item.Type), "title": item.Title, "artist": item.Artist, "album": item.Album, "artworkId": item.ArtworkID}
			if !reflect.DeepEqual(raw, want) {
				t.Fatalf("item %d = %#v, want %#v", i, raw, want)
			}
		}
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch, http.MethodHead} {
		remoteQueueRequest(t, handler, method, "/v1/remote/queue", "", token, 405)
	}
	remoteQueueRequest(t, handler, http.MethodGet, "/v1/remote/queue", "", "", 401)
}

func TestRemoteQueueUnavailable(t *testing.T) {
	newTempRemoteStore(t)
	token := ensureDeviceAuthToken("queue-phone")
	app, emitted := newRemoteCommandTestApp(t)
	app.queue = playqueue.New()
	handler := NewLANHTTPHandler(app)
	for _, body := range []string{`{"action":"set-shuffle","value":1}`, `{"action":"set-loop","mode":"all"}`, `{"action":"queue-jump","value":0}`} {
		got := remoteQueueRequest(t, handler, http.MethodPost, "/v1/remote/command", body, token, 409)
		err := got["error"].(map[string]interface{})
		if err["code"] != "queue_unavailable" || err["message"] != "queue control requires the native app" {
			t.Fatalf("error = %#v", err)
		}
	}
	if len(*emitted) != 0 || app.queue.Shuffled() || app.queue.LoopMode() != playqueue.LoopOff {
		t.Fatalf("inactive queue changed: %+v, %#v", app.queue.Snapshot(), *emitted)
	}
}

func TestRemoteQueueModes(t *testing.T) {
	newTempRemoteStore(t)
	withEmbedSessionActive(t)
	token := ensureDeviceAuthToken("queue-phone")
	app, emitted := newRemoteCommandTestApp(t)
	app.ensureQueue().SetQueue(remoteQueueItems(), 0)
	app.QueueSetLoopMode("off")
	handler := NewLANHTTPHandler(app)
	for _, tc := range []struct {
		body     string
		shuffled bool
		mode     string
		saved    string
	}{
		{`{"action":"set-shuffle","value":1}`, true, "off", "normal"},
		{`{"action":"set-loop","mode":"all"}`, true, "all", "loop-all"},
		{`{"action":"set-loop","mode":"one"}`, true, "one", "loop-one"},
		{`{"action":"set-loop","mode":"off"}`, true, "off", "normal"},
		{`{"action":"set-shuffle","value":0}`, false, "off", "normal"},
	} {
		*emitted = nil
		got := remoteQueueRequest(t, handler, http.MethodPost, "/v1/remote/command", tc.body, token, 200)
		if got["ok"] != true || app.queue.Shuffled() != tc.shuffled || string(app.queue.LoopMode()) != tc.mode {
			t.Fatalf("result = %#v, queue = %+v", got, app.queue.Snapshot())
		}
		if !hasEmit(emitted, "queue-state-changed") || hasEmit(emitted, "remote-embed-command") {
			t.Fatalf("events = %#v", *emitted)
		}
		settings, err := store.Instance.LoadMap("settings")
		if err != nil {
			t.Fatal(err)
		}
		if settings["isShuffled"] != tc.shuffled {
			t.Fatalf("settings = %#v", settings)
		}
		if settings["playbackMode"] != tc.saved {
			t.Fatalf("settings = %#v", settings)
		}
	}
	for _, mode := range []string{"", "invalid", "ALL"} {
		before := app.queue.Snapshot()
		got := remoteQueueRequest(t, handler, http.MethodPost, "/v1/remote/command", `{"action":"set-loop","mode":"`+mode+`"}`, token, 400)
		if got["error"].(map[string]interface{})["message"] != "invalid mode" || !reflect.DeepEqual(before, app.queue.Snapshot()) {
			t.Fatalf("invalid mode changed queue: %#v", got)
		}
	}
}

func TestRemoteQueueJump(t *testing.T) {
	newTempRemoteStore(t)
	withEmbedSessionActive(t)
	token := ensureDeviceAuthToken("queue-phone")
	app, emitted := newRemoteCommandTestApp(t)
	var started []string
	app.queueItemStarter = func(item playqueue.Item) error { started = append(started, item.ID); return nil }
	items := remoteQueueItems()
	for i := range items {
		items[i].SyncSourceDeviceID = ""
		items[i].SyncSourceTrackID = ""
	}
	app.ensureQueue().SetQueue(items, 0)
	app.queue.SetShuffle(true)
	snapshot := app.queue.Snapshot()
	handler := NewLANHTTPHandler(app)
	for _, value := range []string{"-1", "3", "0.5", "1e30"} {
		got := remoteQueueRequest(t, handler, http.MethodPost, "/v1/remote/command", `{"action":"queue-jump","value":`+value+`}`, token, 400)
		if got["error"].(map[string]interface{})["message"] != "invalid index" {
			t.Fatalf("response = %#v", got)
		}
	}
	got := remoteQueueRequest(t, handler, http.MethodPost, "/v1/remote/command", `{"action":"queue-jump","value":1,"songId":"stale"}`, token, 409)
	if got["error"].(map[string]interface{})["code"] != "queue_changed" {
		t.Fatalf("response = %#v", got)
	}
	if !reflect.DeepEqual(snapshot, app.queue.Snapshot()) || len(started) != 0 {
		t.Fatal("rejected jump changed queue or started playback")
	}
	*emitted = nil
	got = remoteQueueRequest(t, handler, http.MethodPost, "/v1/remote/command", `{"action":"queue-jump","value":1,"songId":"`+snapshot.Items[1].ID+`"}`, token, 200)
	if got["ok"] != true || app.queue.Snapshot().Index != 1 || !reflect.DeepEqual(started, []string{snapshot.Items[1].ID}) {
		t.Fatalf("result = %#v, queue = %+v, started = %v", got, app.queue.Snapshot(), started)
	}
	if !hasEmit(emitted, "queue-state-changed") || hasEmit(emitted, "remote-embed-command") {
		t.Fatalf("events = %#v", *emitted)
	}
	got = remoteQueueRequest(t, handler, http.MethodPost, "/v1/remote/command", `{"action":"queue-jump","value":0}`, token, 200)
	if got["ok"] != true || app.queue.Snapshot().Index != 0 {
		t.Fatalf("optional songId jump = %#v", got)
	}
	app.queueItemStarter = func(playqueue.Item) error { return errors.New("start failed") }
	got = remoteQueueRequest(t, handler, http.MethodPost, "/v1/remote/command", `{"action":"queue-jump","value":2}`, token, 200)
	if got["ok"] != false || got["error"] != "start failed" {
		t.Fatalf("start failure = %#v", got)
	}
}
