package server

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/pkg/playqueue"
)

func remoteQueueSong(id string) map[string]interface{} {
	return map[string]interface{}{"id": id, "title": id, "syncAvailability": "remote", "syncSourceDeviceId": "peer", "syncSourceTrackId": id}
}

func TestQueueSyncRefsOnlyForRemoteSongs(t *testing.T) {
	song := remoteQueueSong("track")
	item := songMapToQueueItem(song)
	if item.SyncSourceDeviceID != "peer" || item.SyncSourceTrackID != "track" {
		t.Fatalf("refs lost: %+v", item)
	}
	payload := queueItemPayload(item)
	if payload["syncSourceDeviceId"] != "peer" || payload["syncSourceTrackId"] != "track" {
		t.Fatal(payload)
	}
	song["syncAvailability"] = "local"
	item = songMapToQueueItem(song)
	if item.SyncSourceDeviceID != "" || item.SyncSourceTrackID != "" {
		t.Fatalf("local retains refs: %+v", item)
	}
	if _, ok := queueItemPayload(item)["syncSourceTrackId"]; ok {
		t.Fatal("local payload retains refs")
	}
}

func TestQueueSyncDownloadReplacesCurrentBeforeLocalPlayback(t *testing.T) {
	newTempSyncStore(t)
	app, events := newQueueTestApp(t)
	path := filepath.Join(t.TempDir(), "local.flac")
	if err := os.WriteFile(path, []byte("audio"), 0600); err != nil {
		t.Fatal(err)
	}
	old := queueSyncDownload
	t.Cleanup(func() { queueSyncDownload = old })
	calls := 0
	queueSyncDownload = func(_ *App, device, track string) (SyncPullResult, error) {
		calls++
		if device != "peer" || track != "remote" {
			t.Fatalf("refs: %s/%s", device, track)
		}
		if len(*events) != 2 || (*events)[1].data.(map[string]interface{})["state"] != "started" {
			t.Fatalf("download events: %#v", *events)
		}
		err := store.Instance.Save("library", []interface{}{map[string]interface{}{"id": "local", "path": path, "title": "remote", "artworkId": "cover", "syncSourceDeviceId": "peer", "syncSourceTrackId": "remote"}})
		return SyncPullResult{ImportedPaths: []string{path}}, err
	}
	app.queueItemStarter = func(item playqueue.Item) error {
		current, ok := app.ensureQueue().CurrentItem()
		if !ok || current != item || item.ID != "local" || item.Path != path || item.ArtworkID != "cover" || item.SyncSourceTrackID != "" {
			t.Fatalf("local item not installed: %+v / %+v", current, item)
		}
		return nil
	}
	if err := app.QueuePlaySongIDs([]string{"missing"}, 0, "", ""); err == nil {
		t.Fatal("missing ID accepted")
	}
	if err := app.QueueSet([]map[string]interface{}{remoteQueueSong("remote")}, 0); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("download calls=%d", calls)
	}
	names := []string{}
	for _, event := range *events {
		names = append(names, event.name)
	}
	if !reflect.DeepEqual(names, []string{"queue-state-changed", "sync-track-download", "queue-state-changed", "sync-track-download", "load-library"}) {
		t.Fatalf("event order: %v", names)
	}
	done := (*events)[3].data.(map[string]interface{})
	if done["songId"] != "remote" || done["title"] != "remote" || done["state"] != "done" || done["localSongId"] != "local" {
		t.Fatal(done)
	}
	app.ensureQueue().SetShuffle(true)
	app.ensureQueue().SetShuffle(false)
	current, _ := app.ensureQueue().CurrentItem()
	if current.ID != "local" {
		t.Fatalf("shuffle restored remote: %+v", current)
	}
}

func TestQueueSyncFailureAdvancesAndAllFailuresStop(t *testing.T) {
	for _, mode := range []playqueue.LoopMode{playqueue.LoopOff, playqueue.LoopAll, playqueue.LoopOne} {
		t.Run(string(mode), func(t *testing.T) {
			newTempSyncStore(t)
			app, events := newQueueTestApp(t)
			old := queueSyncDownload
			t.Cleanup(func() { queueSyncDownload = old })
			calls := 0
			queueSyncDownload = func(*App, string, string) (SyncPullResult, error) {
				calls++
				return SyncPullResult{}, errors.New("offline")
			}
			played := ""
			app.queueItemStarter = func(item playqueue.Item) error { played = item.ID; return nil }
			app.ensureQueue().SetLoopMode(mode)
			if err := app.QueueSet([]map[string]interface{}{remoteQueueSong("bad"), {"id": "local", "path": "/local.flac"}}, 0); err != nil {
				t.Fatal(err)
			}
			if calls != 1 || played != "local" {
				t.Fatalf("calls=%d played=%s", calls, played)
			}
			failed, _ := lastEmit(events, "sync-track-download")
			if failed.(map[string]interface{})["state"] != "failed" || failed.(map[string]interface{})["error"] != "offline" {
				t.Fatal(failed)
			}
			notification, _ := lastEmit(events, "show-notification")
			if notification != "同期元からダウンロードできなかったため、次の曲へ進みます。" {
				t.Fatal(notification)
			}
			advanced, _ := lastEmit(events, "queue-advanced")
			if advanced.(map[string]interface{})["reason"] != "finished" {
				t.Fatal(advanced)
			}
			calls = 0
			if err := app.QueueSet([]map[string]interface{}{remoteQueueSong("bad"), remoteQueueSong("bad2")}, 0); err != nil {
				t.Fatal(err)
			}
			if calls != 2 {
				t.Fatalf("attempts=%d; want exactly one pass", calls)
			}
			if _, ok := app.ensureQueue().CurrentItem(); ok {
				t.Fatal("all-fail queue still current")
			}
		})
	}
}

func TestQueueSyncPrefetchUsesUpcomingShuffleOrderAndCoalesces(t *testing.T) {
	newTempSyncStore(t)
	app, _ := newQueueTestApp(t)
	app.queue = playqueue.NewWithShuffler(func(items []playqueue.Item) {
		for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
			items[i], items[j] = items[j], items[i]
		}
	})
	app.queueItemStarter = func(playqueue.Item) error { return nil }
	old := queueSyncPrefetch
	entered := make(chan []SyncTrackRef, 2)
	release := make(chan struct{})
	queueSyncPrefetch = func(_ *App, refs []SyncTrackRef) (SyncPullResult, error) {
		entered <- refs
		<-release
		return SyncPullResult{}, nil
	}
	defer func() { close(release); waitQueuePrefetchIdle(t); queueSyncPrefetch = old }()
	songs := []map[string]interface{}{{"id": "local", "path": "/local.flac"}}
	for i := 1; i <= 5; i++ {
		songs = append(songs, remoteQueueSong(fmt.Sprint(i)))
	}
	if err := app.QueueSetWithShuffle(songs, 0, true); err != nil {
		t.Fatal(err)
	}
	select {
	case refs := <-entered:
		want := []SyncTrackRef{{"peer", "5"}, {"peer", "4"}, {"peer", "3"}}
		if !reflect.DeepEqual(refs, want) {
			t.Fatalf("prefetch=%+v want=%+v", refs, want)
		}
	case <-time.After(time.Second):
		t.Fatal("prefetch did not start")
	}
	if err := app.playCurrentQueueItem(); err != nil {
		t.Fatal(err)
	}
	select {
	case refs := <-entered:
		t.Fatalf("duplicate concurrent prefetch: %+v", refs)
	case <-time.After(20 * time.Millisecond):
	}
	current, _ := app.ensureQueue().CurrentItem()
	if current.ID != "local" {
		t.Fatal(current)
	}
	for _, item := range app.ensureQueue().Snapshot().Items[1:] {
		if item.SyncSourceTrackID == "" {
			t.Fatal("prefetch changed queued item")
		}
	}
}

func waitQueuePrefetchIdle(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		queueSyncPrefetchState.Lock()
		idle := len(queueSyncPrefetchState.inflight) == 0
		queueSyncPrefetchState.Unlock()
		if idle {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("prefetch did not finish")
}

func TestQueueSyncCachedTrackStartsByNativeSongIDOffline(t *testing.T) {
	newTempSyncStore(t)
	path := filepath.Join(t.TempDir(), "cached.flac")
	if err := os.WriteFile(path, []byte("audio"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := store.Instance.Save("library", []interface{}{map[string]interface{}{"id": "local", "title": "Cached", "path": path, "syncSourceDeviceId": "peer", "syncSourceTrackId": "track"}}); err != nil {
		t.Fatal(err)
	}
	// Different catalogue metadata keeps this stale remote entry visible until played.
	if err := store.Instance.Save(syncRemoteCatalogStoreName, map[string]interface{}{"peer": map[string]interface{}{"tracks": []interface{}{map[string]interface{}{"trackId": "track", "title": "Remote"}}}}); err != nil {
		t.Fatal(err)
	}
	app, events := newQueueTestApp(t)
	played := ""
	app.queueItemStarter = func(item playqueue.Item) error { played = item.ID; return nil }
	if err := app.QueuePlaySongIDs([]string{"sync:peer:track"}, 0, "", ""); err != nil {
		t.Fatal(err)
	}
	if played != "local" {
		t.Fatalf("played %q", played)
	}
	if !hasEmit(events, "load-library") {
		t.Fatal("cached resolution did not refresh library")
	}
}

func TestQueueSyncResolvePrefersImportedPathOverMetadataMatch(t *testing.T) {
	newTempSyncStore(t)
	paths := []string{filepath.Join(t.TempDir(), "other.flac"), filepath.Join(t.TempDir(), "imported.flac")}
	for _, path := range paths {
		if err := os.WriteFile(path, []byte("audio"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	songs := []interface{}{map[string]interface{}{"id": "other", "title": "Same", "path": paths[0]}, map[string]interface{}{"id": "imported", "title": "Same", "path": paths[1]}}
	if err := store.Instance.Save("library", songs); err != nil {
		t.Fatal(err)
	}
	if err := store.Instance.Save(syncRemoteCatalogStoreName, map[string]interface{}{"peer": map[string]interface{}{"tracks": []interface{}{map[string]interface{}{"id": "remote", "title": "Same"}}}}); err != nil {
		t.Fatal(err)
	}
	remote := songMapToQueueItem(remoteQueueSong("remote"))
	local, err := resolveQueueSyncLocalSong(remote, SyncPullResult{ImportedPaths: []string{paths[1]}})
	if err != nil || local.ID != "imported" {
		t.Fatalf("resolved=%+v error=%v", local, err)
	}
	local, err = resolveQueueSyncLocalSong(remote, SyncPullResult{})
	if err != nil || local.ID != "other" {
		t.Fatalf("metadata fallback=%+v error=%v", local, err)
	}
}

func TestQueueSyncDownloadDoesNotReplaceNewSelection(t *testing.T) {
	newTempSyncStore(t)
	path := filepath.Join(t.TempDir(), "downloaded.flac")
	if err := os.WriteFile(path, []byte("audio"), 0600); err != nil {
		t.Fatal(err)
	}
	app, events := newQueueTestApp(t)
	old := queueSyncDownload
	t.Cleanup(func() { queueSyncDownload = old })
	queueSyncDownload = func(*App, string, string) (SyncPullResult, error) {
		app.ensureQueue().JumpTo(1)
		err := store.Instance.Save("library", []interface{}{map[string]interface{}{"id": "downloaded", "path": path, "title": "Downloaded"}})
		return SyncPullResult{ImportedPaths: []string{path}}, err
	}
	app.queueItemStarter = func(playqueue.Item) error { t.Fatal("stale download started playback"); return nil }
	if err := app.QueueSet([]map[string]interface{}{remoteQueueSong("remote"), {"id": "new-selection", "path": "/new.flac"}}, 0); err != nil {
		t.Fatal(err)
	}
	current, _ := app.ensureQueue().CurrentItem()
	if current.ID != "new-selection" {
		t.Fatal(current)
	}
	if !hasEmit(events, "load-library") {
		t.Fatal("successful stale download did not refresh library")
	}
}

func TestQueueSyncPlaybackWaitsForInFlightPrefetch(t *testing.T) {
	newTempSyncStore(t)
	path := filepath.Join(t.TempDir(), "cached.flac")
	if err := os.WriteFile(path, []byte("audio"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := store.Instance.Save("library", []interface{}{map[string]interface{}{"id": "local", "path": path, "syncSourceDeviceId": "peer", "syncSourceTrackId": "track"}}); err != nil {
		t.Fatal(err)
	}
	app := &App{}
	app.ensureQueue().SetQueue([]playqueue.Item{{ID: "current"}, songMapToQueueItem(remoteQueueSong("track"))}, 0)
	old := queueSyncPrefetch
	entered, release := make(chan struct{}), make(chan struct{})
	queueSyncPrefetch = func(*App, []SyncTrackRef) (SyncPullResult, error) {
		close(entered)
		<-release
		return SyncPullResult{}, nil
	}
	released := false
	defer func() {
		if !released {
			close(release)
		}
		waitQueuePrefetchIdle(t)
		queueSyncPrefetch = old
	}()
	app.prefetchQueueSyncTracks()
	<-entered
	finished := make(chan error, 1)
	go func() { _, err := queueSyncDownload(app, "peer", "track"); finished <- err }()
	select {
	case err := <-finished:
		t.Fatalf("download did not wait for active prefetch: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	released = true
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("download did not resume")
	}
}

func TestQueueSyncPrefetchWindowCountsDuplicateRemoteItems(t *testing.T) {
	newTempSyncStore(t)
	app := &App{}
	app.ensureQueue().SetQueue(songMapsToQueueItems([]map[string]interface{}{{"id": "local"}, remoteQueueSong("a"), remoteQueueSong("a"), remoteQueueSong("b"), remoteQueueSong("c")}), 0)
	old := queueSyncPrefetch
	refsCh := make(chan []SyncTrackRef, 1)
	queueSyncPrefetch = func(_ *App, refs []SyncTrackRef) (SyncPullResult, error) {
		refsCh <- refs
		return SyncPullResult{}, nil
	}
	defer func() { waitQueuePrefetchIdle(t); queueSyncPrefetch = old }()
	app.prefetchQueueSyncTracks()
	select {
	case refs := <-refsCh:
		if !reflect.DeepEqual(refs, []SyncTrackRef{{"peer", "a"}, {"peer", "b"}}) {
			t.Fatalf("window refs=%+v", refs)
		}
	case <-time.After(time.Second):
		t.Fatal("prefetch did not start")
	}
}
