package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/internal/store"
)

// seedContractPlayCount commits a contract statistics row with count plays and no history.
func seedContractPlayCount(t *testing.T, r *APIRuntime, trackID, count string) {
	t.Helper()
	b, _ := json.Marshal(api.TrackStatistics{PlayCount: count})
	if _, err := r.repo.Commit(context.Background(), repository.CommitRequest{Entities: []repository.EntityChange{{Collection: storage.TrackStatistics, ID: trackID, Value: b}}}); err != nil {
		t.Fatal(err)
	}
}

// TestRemoteSituationPlaylistsHandler_ReturnsFixedOrderWithSongIDs は、
// /v1/remote/situation-playlists がライブラリの id を songIds として、
// 固定順序（最近追加した曲→よく聴く曲→ランダムピック→…）で返すことを検証する。
// ライブラリが3曲でも random_pick のゲートが2曲以上に緩和されたため含まれ、
// count>0 かつ再生履歴が無い b は rediscover にも該当する
// （pickRediscover は lastPlayed 不明を「古いかもしれない」として拾う設計）。
func TestRemoteSituationPlaylistsHandler_ReturnsFixedOrderWithSongIDs(t *testing.T) {
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t)})
	paths := seedHostTracks(t, r)
	seedContractPlayCount(t, r, "b", "5")

	if err := store.Instance.Save("library", []map[string]interface{}{
		{"id": "song-a", "path": paths[0]},
		{"id": "song-b", "path": paths[1]},
		{"id": "song-c", "path": paths[2]},
	}); err != nil {
		t.Fatalf("save library: %v", err)
	}

	ls := &LANServer{app: &App{apiRuntime: r}}
	req := httptest.NewRequest(http.MethodGet, "/v1/remote/situation-playlists", nil)
	rec := httptest.NewRecorder()
	ls.remoteSituationPlaylistsHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var got []map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	wantNames := []string{"最近追加した曲", "よく聴く曲", "ランダムピック", "聴き返したい曲"}
	if len(got) != len(wantNames) {
		t.Fatalf("len = %d, want %d; body = %s", len(got), len(wantNames), rec.Body.String())
	}
	for i, name := range wantNames {
		if got[i]["name"] != name {
			t.Fatalf("entry[%d].name = %v, want %q", i, got[i]["name"], name)
		}
	}
	mostPlayedIDs, ok := got[1]["songIds"].([]interface{})
	if !ok || len(mostPlayedIDs) != 1 || mostPlayedIDs[0] != "song-b" {
		t.Fatalf("entry[1].songIds = %v", got[1]["songIds"])
	}
}

// TestRemoteSituationPlaylistsHandler_EmptyLibraryReturnsEmptyArray は、
// ライブラリが空でもエラーではなく `[]` を返すことを検証する。
func TestRemoteSituationPlaylistsHandler_EmptyLibraryReturnsEmptyArray(t *testing.T) {
	newTempUserDataStore(t)

	req := httptest.NewRequest(http.MethodGet, "/v1/remote/situation-playlists", nil)
	rec := httptest.NewRecorder()
	(&LANServer{}).remoteSituationPlaylistsHandler(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	var got []interface{}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("len = %d, want 0; body = %s", len(got), body)
	}
}

// TestRemoteSituationPlaylistsHandler_RejectsNonGET は、POST 等が 405 を
// 返すことを兄弟ハンドラ（remotePlaylistsHandler 等）と揃えて検証する。
func TestRemoteSituationPlaylistsHandler_RejectsNonGET(t *testing.T) {
	newTempUserDataStore(t)

	req := httptest.NewRequest(http.MethodPost, "/v1/remote/situation-playlists", nil)
	rec := httptest.NewRecorder()
	(&LANServer{}).remoteSituationPlaylistsHandler(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}
