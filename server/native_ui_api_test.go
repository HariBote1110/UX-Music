package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"ux-music-sidecar/internal/nativebridge"
	"ux-music-sidecar/internal/playlist"
	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/pkg/playqueue"
)

func TestNativeUILibraryLocalSongsPreserveLANShape(t *testing.T) {
	newTempUserDataStore(t)
	songs := []map[string]interface{}{
		{"id": "one", "path": "/music/one.flac", "title": "One", "album": "Album", "artist": "Artist", "artwork": map[string]interface{}{"full": "custom_one.jpg"}, "customOrder": 3},
		{"id": "remote", "title": "Remote", "type": "youtube"},
	}
	if err := store.Instance.Save("library", songs); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	remoteSongsHandler(rec, httptest.NewRequest(http.MethodGet, "/v1/remote/songs", nil))
	got, err := (&App{}).GetLibrarySongs()
	if err != nil {
		t.Fatal(err)
	}
	for _, song := range got {
		if song["syncAvailability"] != "local" {
			t.Fatalf("missing local availability: %#v", song)
		}
		delete(song, "syncAvailability")
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(append(encoded, '\n'), rec.Body.Bytes()) {
		t.Fatalf("binding %s != LAN %s", encoded, rec.Body.Bytes())
	}
	if _, ok := got[0]["artwork"]; ok {
		t.Fatal("artwork blob leaked")
	}
}

func TestNativeUIPlaylistSummariesMatchLAN(t *testing.T) {
	newTempUserDataStore(t)
	if err := store.Instance.Save("library", []map[string]interface{}{{"id": "one", "path": "/music/one.flac"}}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(playlist.GetPlaylistsDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(playlist.GetPlaylistsDir(), "List.m3u8"), []byte("#EXTM3U\n#EXTINF:0,One\n/music/one.flac\n#EXTINF:0,Missing\n/music/missing.flac\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	remotePlaylistsHandler(rec, httptest.NewRequest(http.MethodGet, "/v1/remote/playlists", nil))
	got, err := (&App{}).GetPlaylistSummaries()
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(append(encoded, '\n'), rec.Body.Bytes()) {
		t.Fatalf("binding %s != LAN %s", encoded, rec.Body.Bytes())
	}
	if len(got) != 1 || !reflect.DeepEqual(got[0]["songIds"], []string{"one"}) {
		t.Fatalf("playlist songs = %#v", got)
	}
}

func TestNativeUIArtworkFilePath(t *testing.T) {
	dir := newTempUserDataStore(t)
	artworkDir := filepath.Join(dir, "Artworks")
	if err := os.MkdirAll(artworkDir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(artworkDir, "custom_one.png")
	if err := os.WriteFile(path, []byte("image"), 0o644); err != nil {
		t.Fatal(err)
	}
	app := &App{}
	for _, tc := range []struct{ id, want string }{{"custom_one", path}, {"missing", ""}, {"../x", ""}, {".hidden", ""}, {"a/b", ""}} {
		got, err := app.GetArtworkFilePath(tc.id)
		if err != nil || got != tc.want {
			t.Fatalf("%q: %q, %v, want %q", tc.id, got, err, tc.want)
		}
	}
	if err := os.Mkdir(filepath.Join(artworkDir, "folder.jpg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, _ := app.GetArtworkFilePath("folder"); got != "" {
		t.Fatalf("directory returned: %q", got)
	}
	outside := filepath.Join(dir, "outside.png")
	if err := os.WriteFile(outside, []byte("image"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(artworkDir, "escape.png")); err != nil {
		t.Fatal(err)
	}
	if got, _ := app.GetArtworkFilePath("escape"); got != "" {
		t.Fatalf("symlink escaped: %q", got)
	}
}

func TestNativeUIQueuePlaySongIDs(t *testing.T) {
	newTempUserDataStore(t)
	if err := store.Instance.Save("library", []map[string]interface{}{{"id": "a", "path": "/music/a.mp3"}, {"id": "b", "path": "/music/b.mp3"}, {"id": "c", "path": "/music/c.mp3"}}); err != nil {
		t.Fatal(err)
	}
	app, _ := newQueueTestApp(t)
	app.queueItemStarter = func(playqueue.Item) error { return nil }
	if err := app.QueuePlaySongIDs([]string{"missing", "c", "a", "b"}, 2, "album", "Album"); err != nil {
		t.Fatal(err)
	}
	state := app.ensureQueue().Snapshot()
	ids := []string{}
	for _, item := range state.Items {
		ids = append(ids, item.ID)
	}
	if !reflect.DeepEqual(ids, []string{"c", "a", "b"}) || state.Index != 1 {
		t.Fatalf("state %+v", state)
	}
	if err := app.QueuePlaySongIDs([]string{"missing", "a"}, 0, "", ""); err != nil {
		t.Fatal(err)
	}
	if app.ensureQueue().Snapshot().Index != 0 {
		t.Fatal("unknown start did not fall back to zero")
	}
	if err := app.QueuePlaySongIDs([]string{"missing"}, 0, "", ""); err == nil || err.Error() != "no playable songs" {
		t.Fatalf("empty error = %v", err)
	}
	if err := app.SetCollectionShufflePreference("album", "Album", "on"); err != nil {
		t.Fatal(err)
	}
	if err := app.QueuePlaySongIDs([]string{"a", "b"}, 0, "album", "Album"); err != nil {
		t.Fatal(err)
	}
	if !app.ensureQueue().Snapshot().Shuffled {
		t.Fatal("collection preference ignored")
	}
}

func TestNativeUICatalogue(t *testing.T) {
	fixture := filepath.Join("..", "UX-Music-Mac", "Tests", "Fixtures", "core-catalogue.json")
	got := nativebridge.NewDispatcher((*App)(nil), LifecycleMethods...).Catalogue()
	if os.Getenv("UX_WRITE_CATALOGUE") == "1" {
		if err := os.MkdirAll(filepath.Dir(fixture), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(fixture, append(got, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bytes.TrimSpace(got), bytes.TrimSpace(want)) {
		t.Fatal("catalogue fixture is stale")
	}
}

func TestNativeUIFixtures(t *testing.T) {
	if os.Getenv("UX_WRITE_CATALOGUE") != "1" {
		return
	}
	newTempUserDataStore(t)
	if err := store.Instance.Save("library", []map[string]interface{}{
		{"id": "local", "path": "/music/local.flac", "title": "Local", "artist": "Artist", "album": "Album", "albumartist": "Artist", "duration": 12.5, "trackNumber": 1, "artwork": map[string]interface{}{"full": "custom_local.jpg"}, "customOrder": 2},
		{"id": "remote", "title": "Remote", "artist": "Artist", "album": "Album", "type": "youtube", "sourceURL": "https://example.invalid/video"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(playlist.GetPlaylistsDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(playlist.GetPlaylistsDir(), "Sample.m3u8"), []byte("#EXTM3U\n#EXTINF:0,Local\n/music/local.flac\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app := &App{}
	values := map[string]interface{}{}
	var err error
	values["library-songs"], err = app.GetLibrarySongs()
	if err != nil {
		t.Fatal(err)
	}
	values["library-collections"], err = app.GetLibraryCollections()
	if err != nil {
		t.Fatal(err)
	}
	values["playlist-summaries"], err = app.GetPlaylistSummaries()
	if err != nil {
		t.Fatal(err)
	}
	values["queue-state"] = app.QueueGetState()
	values["song-lyrics"], err = app.GetSongLyrics("local")
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range values {
		raw, err := json.MarshalIndent(value, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join("..", "UX-Music-Mac", "Tests", "Fixtures", name+".json")
		if err := os.WriteFile(path, append(raw, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNativeUILibraryIncludesSyncRemoteSongs(t *testing.T) {
	newTempSyncStore(t)
	local := map[string]interface{}{"id": "local", "path": "/local.flac", "title": "Local"}
	if err := store.Instance.Save("library", []interface{}{local}); err != nil {
		t.Fatal(err)
	}
	track := map[string]interface{}{"trackId": "track", "title": "Remote", "path": "/peer.flac", "artwork": map[string]interface{}{"full": "cover.jpg"}, "syncPlayCount": map[string]interface{}{"count": 7}}
	if err := store.Instance.Save(syncRemoteCatalogStoreName, map[string]interface{}{
		"a": map[string]interface{}{"displayName": "Peer", "tracks": []interface{}{local, track}},
		"b": map[string]interface{}{"tracks": []interface{}{track}},
	}); err != nil {
		t.Fatal(err)
	}
	app := &App{}
	songs, err := app.GetLibrarySongs()
	if err != nil {
		t.Fatal(err)
	}
	if len(songs) != 2 {
		t.Fatalf("songs = %#v; want local and one remote", songs)
	}
	remote := songs[1]
	for key, want := range map[string]interface{}{"id": "sync:a:track", "syncAvailability": "remote", "syncSourceDeviceId": "a", "syncSourceTrackId": "track", "syncSourcePeerName": "Peer", "hasLocalAudio": false, "artworkId": ""} {
		if remote[key] != want {
			t.Errorf("%s = %v; want %v", key, remote[key], want)
		}
	}
	if remote["syncPlayCount"].(map[string]interface{})["count"] != float64(7) {
		t.Fatal(remote)
	}
	for _, key := range []string{"path", "artwork"} {
		if _, ok := remote[key]; ok {
			t.Fatalf("leaked %s", key)
		}
	}
	lan, err := remoteLibrarySongs()
	if err != nil || len(lan) != 1 {
		t.Fatalf("LAN = %#v, %v", lan, err)
	}
	if _, ok := lan[0]["syncAvailability"]; ok {
		t.Fatal("LAN changed")
	}
	app.queueItemStarter = func(item playqueue.Item) error {
		if item.ID != "local" {
			t.Fatalf("played %#v", item)
		}
		return nil
	}
	if err := app.QueuePlaySongIDs([]string{"local"}, 0, "", ""); err != nil {
		t.Fatal(err)
	}
}

func TestNativeUILibrarySyncExcludesHiddenLocalDuplicates(t *testing.T) {
	newTempSyncStore(t)
	locals := []interface{}{
		map[string]interface{}{"id": "first", "path": "/first.flac", "title": "Same", "duration": 180},
		map[string]interface{}{"id": "hidden", "path": "/hidden.flac", "title": "Same", "duration": 200},
	}
	if err := store.Instance.Save("library", locals); err != nil {
		t.Fatal(err)
	}
	if err := store.Instance.Save(syncRemoteCatalogStoreName, map[string]interface{}{"peer": map[string]interface{}{"tracks": []interface{}{map[string]interface{}{"id": "remote", "title": "Same", "duration": 200}}}}); err != nil {
		t.Fatal(err)
	}
	songs, err := (&App{}).GetLibrarySongs()
	if err != nil || len(songs) != 1 || songs[0]["id"] != "first" {
		t.Fatalf("songs=%#v error=%v", songs, err)
	}
}
