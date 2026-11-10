package migration

import (
	"testing"

	"ux-music-sidecar/internal/storage"
)

// remoteCatalogueFixture replaces the local library and remote catalogue of the
// standard legacy fixture and plans the migration.
func remoteCatalogueFixture(t *testing.T, local []map[string]any, catalogue map[string]any) *Result {
	t.Helper()
	dir := fixture(t)
	writeJSON(t, dir, "library.json", local)
	writeJSON(t, dir, "sync-remote-catalog.json", catalogue)
	r, err := Plan(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRemoteCatalogueMatchingLocalSongFoldsIntoLocalTrack(t *testing.T) {
	local := []map[string]any{{"id": "track-local", "title": "Song", "artist": "Artist", "album": "Album", "duration": 228.0, "type": "file", "fileType": "mp3"}}
	catalogue := map[string]any{"dev_a": map[string]any{"displayName": "Peer A", "tracks": []any{
		// Full-width artist, extra spaces, upper case and a fractional duration
		// that rounds to the same second as the local track.
		map[string]any{"id": "remote-1", "title": " ＳＯＮＧ ", "artist": "ＡＲＴＩＳＴ", "album": "ALBUM  ", "duration": 228.4, "type": "file", "fileType": "mp3", "syncPlayCount": map[string]any{"count": 7, "history": []string{}}},
	}}}
	r := remoteCatalogueFixture(t, local, catalogue)
	tracks := entitiesIn(r, storage.Tracks)
	if len(tracks) != 1 || tracks[0].ID != "track-local" {
		t.Fatalf("tracks=%+v, want only track-local", tracks)
	}
	origins := entitiesIn(r, storage.LegacyOriginCountBases)
	if len(origins) != 1 {
		t.Fatalf("origin count bases=%d, want 1", len(origins))
	}
	if got := object(t, origins[0].Value)["count"]; got != "7" {
		t.Fatalf("folded origin count=%v, want 7", got)
	}
	if prefix := "dev_a:track-local:"; len(origins[0].ID) < len(prefix) || origins[0].ID[:len(prefix)] != prefix {
		t.Fatalf("origin count base keyed by %s, want prefix %s", origins[0].ID, prefix)
	}
}

func TestRemoteCatalogueSameKeyAcrossDevicesMakesOneTrack(t *testing.T) {
	catalogue := map[string]any{
		"dev_a": map[string]any{"displayName": "Peer A", "tracks": []any{
			map[string]any{"id": "remote-a", "title": "Song", "artist": "Artist", "album": "Album", "duration": 200.0, "type": "file", "fileType": "mp3", "syncPlayCount": map[string]any{"count": 3, "history": []string{}}},
		}},
		"dev_b": map[string]any{"displayName": "Peer B", "tracks": []any{
			map[string]any{"id": "remote-b", "title": "SONG", "artist": "artist", "album": "album", "duration": 199.8, "type": "file", "fileType": "mp3", "syncPlayCount": map[string]any{"count": 5, "history": []string{}}},
		}},
	}
	r := remoteCatalogueFixture(t, []map[string]any{}, catalogue)
	tracks := entitiesIn(r, storage.Tracks)
	if len(tracks) != 1 || tracks[0].ID != "remote-a" {
		t.Fatalf("tracks=%+v, want only remote-a", tracks)
	}
	origins := entitiesIn(r, storage.LegacyOriginCountBases)
	if len(origins) != 2 {
		t.Fatalf("origin count bases=%d, want one per device", len(origins))
	}
	counts := map[string]any{}
	for _, o := range origins {
		counts[o.ID[:len("dev_a:remote-a:")]] = object(t, o.Value)["count"]
	}
	if counts["dev_a:remote-a:"] != "3" || counts["dev_b:remote-a:"] != "5" {
		t.Fatalf("origin counts=%v", counts)
	}
}

func TestRemoteCatalogueWithoutLocalMatchStaysRemoteTrack(t *testing.T) {
	local := []map[string]any{{"id": "track-local", "title": "Song", "artist": "Artist", "album": "Album", "duration": 228.0, "type": "file", "fileType": "mp3"}}
	catalogue := map[string]any{"dev_a": map[string]any{"displayName": "Peer A", "tracks": []any{
		map[string]any{"id": "remote-c", "title": "Other", "artist": "Artist", "album": "Album", "duration": 228.0, "type": "file", "fileType": "mp3"},
	}}}
	r := remoteCatalogueFixture(t, local, catalogue)
	tracks := entitiesIn(r, storage.Tracks)
	if len(tracks) != 2 {
		t.Fatalf("tracks=%d, want local and remote", len(tracks))
	}
	found := false
	for _, tr := range tracks {
		found = found || tr.ID == "remote-c"
	}
	if !found {
		t.Fatal("unmatched remote track was not created")
	}
}

// remoteZeroDurationEntry is a catalogue entry whose duration is unknown (0).
func remoteZeroDurationEntry(id, title string) map[string]any {
	return map[string]any{"id": id, "title": title, "artist": "Artist", "album": "Album", "duration": 0.0, "type": "file", "fileType": "mp3", "syncPlayCount": map[string]any{"count": 4, "history": []string{}}}
}

func TestRemoteCatalogueZeroDurationMergesIntoSingleLocalCandidate(t *testing.T) {
	local := []map[string]any{{"id": "track-local", "title": "Song", "artist": "Artist", "album": "Album", "duration": 228.0, "type": "file", "fileType": "mp3"}}
	catalogue := map[string]any{"dev_a": map[string]any{"displayName": "Peer A", "tracks": []any{
		remoteZeroDurationEntry("remote-z", "Song"),
	}}}
	r := remoteCatalogueFixture(t, local, catalogue)
	tracks := entitiesIn(r, storage.Tracks)
	if len(tracks) != len(local) || tracks[0].ID != "track-local" {
		t.Fatalf("tracks=%+v, want only track-local", tracks)
	}
	origins := entitiesIn(r, storage.LegacyOriginCountBases)
	if len(origins) != 1 {
		t.Fatalf("origin count bases=%d, want 1", len(origins))
	}
	if got := object(t, origins[0].Value)["count"]; got != "4" {
		t.Fatalf("folded origin count=%v, want 4", got)
	}
}

func TestRemoteCatalogueZeroDurationWithSeveralLocalCandidatesStaysReplicaAndRecordsIssue(t *testing.T) {
	local := []map[string]any{
		{"id": "track-local-1", "title": "Song", "artist": "Artist", "album": "Album", "duration": 228.0, "type": "file", "fileType": "mp3"},
		{"id": "track-local-2", "title": "Song", "artist": "Artist", "album": "Album", "duration": 240.0, "type": "file", "fileType": "mp3"},
	}
	catalogue := map[string]any{"dev_a": map[string]any{"displayName": "Peer A", "tracks": []any{
		remoteZeroDurationEntry("remote-z", "Song"),
	}}}
	r := remoteCatalogueFixture(t, local, catalogue)
	tracks := entitiesIn(r, storage.Tracks)
	if len(tracks) != len(local)+1 {
		t.Fatalf("tracks=%d, want two local tracks and the remote replica", len(tracks))
	}
	found := false
	for _, tr := range tracks {
		found = found || tr.ID == "remote-z"
	}
	if !found {
		t.Fatal("ambiguous zero-duration remote track was merged or dropped")
	}
	issued := false
	for _, i := range r.Issues {
		issued = issued || (i.Field == "sync-remote-catalog" && i.Kind == "ambiguous")
	}
	if !issued {
		t.Fatalf("no ambiguous sync-remote-catalog issue recorded: %+v", r.Issues)
	}
}

func TestRemoteCatalogueZeroDurationWithoutCandidateStaysRemoteTrack(t *testing.T) {
	local := []map[string]any{{"id": "track-local", "title": "Song", "artist": "Artist", "album": "Album", "duration": 228.0, "type": "file", "fileType": "mp3"}}
	catalogue := map[string]any{"dev_a": map[string]any{"displayName": "Peer A", "tracks": []any{
		remoteZeroDurationEntry("remote-z", "Unrelated"),
	}}}
	r := remoteCatalogueFixture(t, local, catalogue)
	tracks := entitiesIn(r, storage.Tracks)
	if len(tracks) != 2 {
		t.Fatalf("tracks=%d, want local and remote", len(tracks))
	}
	found := false
	for _, tr := range tracks {
		found = found || tr.ID == "remote-z"
	}
	if !found {
		t.Fatal("unmatched zero-duration remote track was not created")
	}
}

func TestRemoteCatalogueDifferentNonZeroDurationIsNotMerged(t *testing.T) {
	local := []map[string]any{{"id": "track-local", "title": "Song", "artist": "Artist", "album": "Album", "duration": 228.0, "type": "file", "fileType": "mp3"}}
	catalogue := map[string]any{"dev_a": map[string]any{"displayName": "Peer A", "tracks": []any{
		map[string]any{"id": "remote-d", "title": "Song", "artist": "Artist", "album": "Album", "duration": 300.0, "type": "file", "fileType": "mp3"},
	}}}
	r := remoteCatalogueFixture(t, local, catalogue)
	if tracks := entitiesIn(r, storage.Tracks); len(tracks) != 2 {
		t.Fatalf("tracks=%d, want local and remote kept apart", len(tracks))
	}
}
