package server

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
)

// invokeRuntimeError performs an operation expected to fail and returns its API error.
func invokeRuntimeError(t *testing.T, r *APIRuntime, id, key string, input any) *apicore.APIError {
	t.Helper()
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	_, e := r.Dispatcher.Invoke(context.Background(), apicore.Request{OperationID: id, RequestID: key, Transport: registry.Bridge, Principal: apicore.LocalPrincipal(), Input: raw})
	if e == nil {
		t.Fatalf("%s succeeded; want an error", id)
	}
	return e
}

// queueTrackIDs returns the track IDs of the session's queue in play-list order.
func queueTrackIDs(t *testing.T, r *APIRuntime, sessionID string) []string {
	t.Helper()
	raw, err := json.Marshal(playbackCall(t, r, "getQueue", map[string]any{"path": map[string]any{"id": sessionID}}))
	if err != nil {
		t.Fatal(err)
	}
	var page struct {
		Items []struct {
			TrackId string `json:"trackId"`
		} `json:"items"`
	}
	if err = json.Unmarshal(raw, &page); err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, item := range page.Items {
		ids = append(ids, item.TrackId)
	}
	return ids
}

func playlistRevision(t *testing.T, r *APIRuntime, id string) string {
	t.Helper()
	p := invokeRuntime(t, r, "getPlaylist", "playlist-get-"+id, apitypes.GetPlaylistRequest{Path: apitypes.GetPlaylistPath{Id: id}}).Body.(apicore.ResponseEnvelope).Result.(apitypes.Playlist)
	return string(p.Revision)
}

func replaceQueueFromPlaylist(t *testing.T, r *APIRuntime, sessionID, sessionRevision, playlistID, playlistRev string) {
	t.Helper()
	playbackCall(t, r, "replaceQueue", map[string]any{"path": map[string]any{"id": sessionID}, "body": map[string]any{
		"expectedRevision": sessionRevision,
		"source":           map[string]any{"kind": "playlist", "id": playlistID, "revision": playlistRev},
	}})
}

func migratedPlaylistID(t *testing.T, r *APIRuntime) string {
	t.Helper()
	page := invokeRuntime(t, r, "listPlaylists", "legacy-queue-playlists", apitypes.ListPlaylistsRequest{}).Body.(apicore.ResponseEnvelope).Result.(apitypes.PlaylistPage)
	if len(page.Items) != 1 {
		t.Fatalf("playlists = %d; want 1", len(page.Items))
	}
	return page.Items[0].Id
}

func TestLegacyMigratedPlaylistIsQueueSource(t *testing.T) {
	dir, _ := legacyFixture(t)
	r := startLegacyRuntime(t, dir)
	playlistID := migratedPlaylistID(t, r)
	session := playbackCall(t, r, "createPlaybackSession", map[string]any{"body": map[string]any{"targetDeviceId": r.hostDeviceID}}).(apitypes.PlaybackSession)
	replaceQueueFromPlaylist(t, r, session.SessionId, session.Revision, playlistID, playlistRevision(t, r, playlistID))
	want := []string{"legacy-c", "legacy-a"}
	if got := queueTrackIDs(t, r, session.SessionId); !reflect.DeepEqual(got, want) {
		t.Fatalf("queue = %v; want %v", got, want)
	}
}

func TestLegacyMigratedPlaylistIsQueueSourceAfterRestart(t *testing.T) {
	dir, _ := legacyFixture(t)
	first := startLegacyRuntime(t, dir)
	first.Close()
	second := startLegacyRuntime(t, dir)
	playlistID := migratedPlaylistID(t, second)
	session := playbackCall(t, second, "createPlaybackSession", map[string]any{"body": map[string]any{"targetDeviceId": second.hostDeviceID}}).(apitypes.PlaybackSession)
	replaceQueueFromPlaylist(t, second, session.SessionId, session.Revision, playlistID, playlistRevision(t, second, playlistID))
	want := []string{"legacy-c", "legacy-a"}
	if got := queueTrackIDs(t, second, session.SessionId); !reflect.DeepEqual(got, want) {
		t.Fatalf("queue after restart = %v; want %v", got, want)
	}
}

func TestContractCreatedPlaylistIsQueueSource(t *testing.T) {
	dir, _ := legacyFixture(t)
	r := startLegacyRuntime(t, dir)
	created := invokeRuntime(t, r, "createPlaylist", "contract-create", map[string]any{"body": map[string]any{"title": "Made"}}).Body.(apicore.ResponseEnvelope).Result.(apitypes.Playlist)
	added := invokeRuntime(t, r, "addPlaylistEntries", "contract-add", map[string]any{
		"path": map[string]any{"id": created.Id},
		"body": map[string]any{"expectedRevision": string(created.Revision), "source": map[string]any{"kind": "inlineTrackIds", "trackIds": []string{"legacy-b", "legacy-a"}}},
	}).Body.(apicore.ResponseEnvelope).Result.(apitypes.Playlist)
	session := playbackCall(t, r, "createPlaybackSession", map[string]any{"body": map[string]any{"targetDeviceId": r.hostDeviceID}}).(apitypes.PlaybackSession)
	replaceQueueFromPlaylist(t, r, session.SessionId, session.Revision, added.Id, string(added.Revision))
	want := []string{"legacy-b", "legacy-a"}
	if got := queueTrackIDs(t, r, session.SessionId); !reflect.DeepEqual(got, want) {
		t.Fatalf("queue from contract playlist = %v; want %v", got, want)
	}
}

func TestPlaylistQueueSourceRejectsStaleRevision(t *testing.T) {
	dir, _ := legacyFixture(t)
	r := startLegacyRuntime(t, dir)
	playlistID := migratedPlaylistID(t, r)
	session := playbackCall(t, r, "createPlaybackSession", map[string]any{"body": map[string]any{"targetDeviceId": r.hostDeviceID}}).(apitypes.PlaybackSession)
	e := invokeRuntimeError(t, r, "replaceQueue", "stale-playlist", map[string]any{
		"path": map[string]any{"id": session.SessionId},
		"body": map[string]any{"expectedRevision": session.Revision, "source": map[string]any{"kind": "playlist", "id": playlistID, "revision": "999"}},
	})
	if e.Code != "precondition_failed" {
		t.Fatalf("stale revision error = %+v; want precondition_failed", e)
	}
	if got := queueTrackIDs(t, r, session.SessionId); len(got) != 0 {
		t.Fatalf("queue changed after rejected request: %v", got)
	}
}
