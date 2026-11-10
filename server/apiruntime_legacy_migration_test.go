package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/internal/store"
)

var legacyFixtureIDs = []string{"legacy-a", "legacy-b", "legacy-c"}

// legacyWAV returns a valid 16-bit mono WAV of 0.05 s of silence.
func legacyWAV() []byte {
	data := make([]byte, 8820)
	var b bytes.Buffer
	le := binary.LittleEndian
	b.WriteString("RIFF")
	_ = binary.Write(&b, le, uint32(36+len(data)))
	b.WriteString("WAVEfmt ")
	_ = binary.Write(&b, le, uint32(16))
	_ = binary.Write(&b, le, uint16(1))
	_ = binary.Write(&b, le, uint16(1))
	_ = binary.Write(&b, le, uint32(44100))
	_ = binary.Write(&b, le, uint32(88200))
	_ = binary.Write(&b, le, uint16(2))
	_ = binary.Write(&b, le, uint16(16))
	b.WriteString("data")
	_ = binary.Write(&b, le, uint32(len(data)))
	b.Write(data)
	return b.Bytes()
}

// legacyFixture writes a legacy data folder (library.json, settings.json,
// Playlists/*.m3u8) whose songs point at real audio files in a separate folder.
// It returns the data folder and the audio bytes keyed by legacy song letter.
func legacyFixture(t *testing.T) (string, map[string][]byte) {
	t.Helper()
	dataDir := t.TempDir()
	audioDir := t.TempDir()
	audio := map[string][]byte{}
	songs := []map[string]any{}
	paths := map[string]string{}
	for i, letter := range []string{"a", "b", "c"} {
		path := filepath.Join(audioDir, letter+".wav")
		audio[letter] = legacyWAV()
		if err := os.WriteFile(path, audio[letter], 0600); err != nil {
			t.Fatal(err)
		}
		paths[letter] = path
		// The legacy renderer writes local files as "local"; a song without a type is a file too.
		song := map[string]any{
			"id": legacyFixtureIDs[i], "path": path, "title": "Song " + letter, "artist": "Artist", "album": "Album",
			"fileType": ".wav", "duration": 0.05, "hasLocalAudio": true,
		}
		if letter != "c" {
			song["type"] = "local"
		}
		songs = append(songs, song)
	}
	writeLegacyJSON(t, dataDir, "library.json", songs)
	writeLegacyJSON(t, dataDir, "settings.json", map[string]any{"libraryPath": audioDir, "volume": 1})
	if err := os.MkdirAll(filepath.Join(dataDir, "Playlists"), 0700); err != nil {
		t.Fatal(err)
	}
	m3u8 := fmt.Sprintf("#EXTM3U\n#EXTINF:0,Artist - Song c\n%s\n#EXTINF:0,Artist - Song a\n%s\n", paths["c"], paths["a"])
	if err := os.WriteFile(filepath.Join(dataDir, "Playlists", "Mix.m3u8"), []byte(m3u8), 0600); err != nil {
		t.Fatal(err)
	}
	return dataDir, audio
}

func writeLegacyJSON(t *testing.T, dir, name string, value any) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, name), raw, 0600); err != nil {
		t.Fatal(err)
	}
}

// startLegacyRuntime opens a runtime on dir the way the app does at start-up.
func startLegacyRuntime(t *testing.T, dir string) *APIRuntime {
	t.Helper()
	t.Setenv("UXM_USER_DATA_PATH", dir)
	if err := store.Instance.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := NewAPIRuntime(context.Background(), APIRuntimeOptions{DataDir: dir})
	if err != nil {
		t.Fatalf("start runtime: %v", err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func migrationMarkerCount(t *testing.T, r *APIRuntime) int {
	t.Helper()
	snap, err := r.repo.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	page, _ := snap.List(storage.Migrations, repository.ListOptions{})
	if err = snap.Err(); err != nil {
		t.Fatal(err)
	}
	return len(page)
}

func TestLegacyMigrationServesMigratedTracks(t *testing.T) {
	dir, _ := legacyFixture(t)
	r := startLegacyRuntime(t, dir)
	tracks := invokeRuntime(t, r, "listTracks", "legacy-list", apitypes.ListTracksRequest{}).Body.(apicore.ResponseEnvelope).Result.(apitypes.TrackPage)
	seen := map[string]bool{}
	for _, track := range tracks.Items {
		seen[track.Id] = true
	}
	for _, id := range legacyFixtureIDs {
		if !seen[id] {
			t.Fatalf("listTracks lacks legacy id %s; got %d tracks", id, len(tracks.Items))
		}
		invokeRuntime(t, r, "getTrack", "legacy-get-"+id, apitypes.GetTrackRequest{Path: apitypes.GetTrackPath{Id: id}})
	}
}

func TestLegacyMigrationQueueAndMediaResolve(t *testing.T) {
	dir, audio := legacyFixture(t)
	r := startLegacyRuntime(t, dir)
	session := playbackCall(t, r, "createPlaybackSession", map[string]any{"body": map[string]any{"targetDeviceId": r.hostDeviceID}}).(apitypes.PlaybackSession)
	playbackCall(t, r, "replaceQueue", map[string]any{"path": map[string]any{"id": session.SessionId}, "body": map[string]any{"expectedRevision": session.Revision, "source": map[string]any{"kind": "inlineTrackIds", "trackIds": legacyFixtureIDs}}})
	var resolution apitypes.MediaResolution
	raw := playbackCall(t, r, "resolveMedia", map[string]any{"body": map[string]any{"resource": map[string]any{"kind": "track", "trackId": "legacy-a"}, "acceptedProfiles": []string{"original"}, "purpose": "download"}})
	raw2, _ := json.Marshal(raw)
	if err := json.Unmarshal(raw2, &resolution); err != nil {
		t.Fatal(err)
	}
	ready, err := resolution.AsMediaReady()
	if err != nil || ready.Kind != "ready" {
		t.Fatalf("media %+v %v", ready, err)
	}
	srv := httptest.NewServer(r.LANHandler())
	defer srv.Close()
	response, err := http.Get(srv.URL + ready.Lease.Url)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 200 || !bytes.Equal(body, audio["a"]) {
		t.Fatalf("media status %d, bytes match=%t", response.StatusCode, bytes.Equal(body, audio["a"]))
	}
}

func TestLegacyMigrationKeepsPlaylistOrder(t *testing.T) {
	dir, _ := legacyFixture(t)
	r := startLegacyRuntime(t, dir)
	page := invokeRuntime(t, r, "listPlaylists", "legacy-playlists", apitypes.ListPlaylistsRequest{}).Body.(apicore.ResponseEnvelope).Result.(apitypes.PlaylistPage)
	if len(page.Items) != 1 {
		t.Fatalf("playlists = %d; want 1", len(page.Items))
	}
	if page.Items[0].Title != "Mix" || page.Items[0].EntryCount != 2 {
		t.Fatalf("playlist = %+v", page.Items[0])
	}
	entries := invokeRuntime(t, r, "listPlaylistEntries", "legacy-entries", apitypes.ListPlaylistEntriesRequest{Path: apitypes.ListPlaylistEntriesPath{Id: page.Items[0].Id}}).Body.(apicore.ResponseEnvelope).Result.(apitypes.PlaylistEntryPage)
	if len(entries.Items) != 2 || entries.Items[0].TrackId != "legacy-c" || entries.Items[1].TrackId != "legacy-a" {
		t.Fatalf("playlist entries = %+v; want legacy-c then legacy-a", entries.Items)
	}
}

func TestLegacyMigrationRestartIsNoOp(t *testing.T) {
	dir, _ := legacyFixture(t)
	first := startLegacyRuntime(t, dir)
	if got := migrationMarkerCount(t, first); got != 1 {
		t.Fatalf("markers after first start = %d; want 1", got)
	}
	firstRevision := repositoryRevision(t, first)
	first.Close()
	// The legacy store rewrites its JSON mirror on every save; simulate that
	// with a changed library.json that the migration must not read again.
	writeLegacyJSON(t, dir, "library.json", []map[string]any{{"id": "legacy-a", "path": filepath.Join(dir, "gone.wav"), "title": "Rewritten", "type": "file"}})
	second := startLegacyRuntime(t, dir)
	if got := migrationMarkerCount(t, second); got != 1 {
		t.Fatalf("markers after restart = %d; want 1", got)
	}
	if got := repositoryRevision(t, second); got != firstRevision {
		t.Fatalf("restart changed repository revision %s -> %s", firstRevision, got)
	}
	tracks := invokeRuntime(t, second, "listTracks", "restart-list", apitypes.ListTracksRequest{}).Body.(apicore.ResponseEnvelope).Result.(apitypes.TrackPage)
	for _, track := range tracks.Items {
		if track.Id == "legacy-a" && track.Title != "Song a" {
			t.Fatalf("restart overwrote migrated title: %q", track.Title)
		}
	}
}

func TestLegacyMigrationScanDoesNotDuplicate(t *testing.T) {
	dir, _ := legacyFixture(t)
	r := startLegacyRuntime(t, dir)
	job := invokeRuntime(t, r, "scanLibrary", "legacy-scan", apitypes.ScanLibraryRequest{Body: apitypes.ScanRequest{}}).Body.(apicore.ResponseEnvelope).Result.(apitypes.Job)
	deadline := time.Now().Add(30 * time.Second)
	for {
		current := invokeRuntime(t, r, "getJob", "legacy-scan-get", apitypes.GetJobRequest{Path: apitypes.GetJobPath{Id: job.JobId}}).Body.(apicore.ResponseEnvelope).Result.(apitypes.Job)
		if current.Status != apitypes.JobStatusQueued && current.Status != apitypes.JobStatusRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("scan did not finish")
		}
		time.Sleep(20 * time.Millisecond)
	}
	tracks := invokeRuntime(t, r, "listTracks", "scan-list", apitypes.ListTracksRequest{}).Body.(apicore.ResponseEnvelope).Result.(apitypes.TrackPage)
	if len(tracks.Items) != len(legacyFixtureIDs) {
		ids := []string{}
		for _, track := range tracks.Items {
			ids = append(ids, track.Id)
		}
		t.Fatalf("tracks after scan = %v; want only the migrated ids", ids)
	}
}

func TestLegacyMigrationFreshFolderStartsEmpty(t *testing.T) {
	dir := t.TempDir()
	r := startLegacyRuntime(t, dir)
	if got := migrationMarkerCount(t, r); got != 0 {
		t.Fatalf("fresh folder has %d migration markers", got)
	}
}

func repositoryRevision(t *testing.T, r *APIRuntime) string {
	t.Helper()
	snap, err := r.repo.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	return snap.Revision()
}

func TestLegacyMigrationImportsLyricsForGetLyrics(t *testing.T) {
	dir, _ := legacyFixture(t)
	lyricsDir := filepath.Join(dir, "Lyrics")
	if err := os.MkdirAll(lyricsDir, 0700); err != nil {
		t.Fatal(err)
	}
	// legacy-a matches by audio path stem (a.wav); legacy-b matches by title ("Song b").
	files := map[string]string{
		"a.lrc":         "[00:01.00]Line A\n",
		"a.ja.lrc":      "[00:01.00]行A\n",
		"Song b.txt":    "Plain B\n",
		"Unmatched.txt": "nobody\n",
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(lyricsDir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	r := startLegacyRuntime(t, dir)

	doc := invokeRuntime(t, r, "getLyrics", "legacy-lyrics-a", map[string]any{"path": map[string]any{"id": "legacy-a"}}).Body.(apicore.ResponseEnvelope).Result.(apitypes.LyricsDocument)
	if doc.Text == nil || *doc.Text != "[00:01.00]Line A\n" {
		t.Fatalf("legacy-a text not served: %+v", doc)
	}
	if doc.Translation == nil || *doc.Translation != "[00:01.00]行A\n" {
		t.Fatalf("legacy-a translation not served: %+v", doc)
	}

	docB := invokeRuntime(t, r, "getLyrics", "legacy-lyrics-b", map[string]any{"path": map[string]any{"id": "legacy-b"}}).Body.(apicore.ResponseEnvelope).Result.(apitypes.LyricsDocument)
	if docB.Text == nil || *docB.Text != "Plain B\n" || docB.Format == nil || *docB.Format != apitypes.LyricsDocumentFormatPlain {
		t.Fatalf("legacy-b plain lyrics not served: %+v", docB)
	}
}

func TestLegacyMigrationLyricsCuesMatchPutLyrics(t *testing.T) {
	dir, _ := legacyFixture(t)
	lyricsDir := filepath.Join(dir, "Lyrics")
	if err := os.MkdirAll(lyricsDir, 0700); err != nil {
		t.Fatal(err)
	}
	text := "[00:01.00]Line A\n[00:03.50]Line two\n"
	if err := os.WriteFile(filepath.Join(lyricsDir, "a.lrc"), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	r := startLegacyRuntime(t, dir)
	migrated := invokeRuntime(t, r, "getLyrics", "cues-get", map[string]any{"path": map[string]any{"id": "legacy-a"}}).Body.(apicore.ResponseEnvelope).Result.(apitypes.LyricsDocument)
	saved := invokeRuntime(t, r, "putLyrics", "cues-put", map[string]any{"path": map[string]any{"id": "legacy-c"}, "body": map[string]any{"expectedRevision": "0", "format": "lrc", "text": map[string]any{"kind": "set", "value": text}}}).Body.(apicore.ResponseEnvelope).Result.(apitypes.LyricsDocument)
	if len(saved.Cues) != 2 {
		t.Fatalf("putLyrics cues=%+v", saved.Cues)
	}
	if !reflect.DeepEqual(migrated.Cues, saved.Cues) {
		t.Fatalf("migrated cues %+v differ from putLyrics cues %+v", migrated.Cues, saved.Cues)
	}
}

// A migrated library root keeps its grant id usable for setLibraryRoots, also after a restart.
func TestLegacyMigrationLibraryRootGrantsAcceptedAfterRestart(t *testing.T) {
	dir, _ := legacyFixture(t)
	first := startLegacyRuntime(t, dir)
	roots := invokeRuntime(t, first, "getLibraryRoots", "legacy-roots-get", apitypes.GetLibraryRootsRequest{}).Body.(apicore.ResponseEnvelope).Result.(apitypes.LibraryRoots)
	if len(roots.Roots) != 1 {
		t.Fatalf("migrated roots = %d; want 1", len(roots.Roots))
	}
	grants := []apitypes.GrantId{roots.Roots[0].GrantId}
	first.Close()

	second := startLegacyRuntime(t, dir)
	restarted := invokeRuntime(t, second, "getLibraryRoots", "legacy-roots-get-2", apitypes.GetLibraryRootsRequest{}).Body.(apicore.ResponseEnvelope).Result.(apitypes.LibraryRoots)
	if restarted.Roots[0].GrantId != grants[0] {
		t.Fatalf("grant id changed across restart: %s -> %s", grants[0], restarted.Roots[0].GrantId)
	}
	set := apitypes.SetLibraryRootsRequest{Body: apitypes.LibraryRootsSet{ExpectedRevision: restarted.Revision, GrantIds: grants}}
	result := invokeRuntime(t, second, "setLibraryRoots", "legacy-roots-set", set).Body.(apicore.ResponseEnvelope).Result.(apitypes.LibraryRoots)
	if len(result.Roots) != 1 || result.Roots[0].GrantId != grants[0] {
		t.Fatalf("setLibraryRoots roots = %+v", result.Roots)
	}
}

func TestLegacyMigrationScanAcceptsRootIDAfterIdenticalSetLibraryRoots(t *testing.T) {
	dir, _ := legacyFixture(t)
	r := startLegacyRuntime(t, dir)
	roots := invokeRuntime(t, r, "getLibraryRoots", "legacy-id-get", apitypes.GetLibraryRootsRequest{}).Body.(apicore.ResponseEnvelope).Result.(apitypes.LibraryRoots)
	if len(roots.Roots) != 1 {
		t.Fatalf("migrated roots = %d; want 1", len(roots.Roots))
	}
	original := roots.Roots[0].RootId
	set := apitypes.SetLibraryRootsRequest{Body: apitypes.LibraryRootsSet{ExpectedRevision: roots.Revision, GrantIds: []apitypes.GrantId{roots.Roots[0].GrantId}}}
	after := invokeRuntime(t, r, "setLibraryRoots", "legacy-id-set", set).Body.(apicore.ResponseEnvelope).Result.(apitypes.LibraryRoots)
	if len(after.Roots) != 1 || after.Roots[0].RootId != original {
		t.Fatalf("root id after identical setLibraryRoots = %+v; want %s", after.Roots, original)
	}
	ids := []apitypes.RootId{original}
	job := invokeRuntime(t, r, "scanLibrary", "legacy-id-scan", apitypes.ScanLibraryRequest{Body: apitypes.ScanRequest{RootIds: &ids}}).Body.(apicore.ResponseEnvelope).Result.(apitypes.Job)
	if job.JobId == "" {
		t.Fatal("scanLibrary with the original root id created no job")
	}
}
