package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/store"
)

func syncCacheTestServer(t *testing.T, assetRequests map[string]int) *httptest.Server {
	t.Helper()
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/identity":
			writeJSON(w, syncIdentityResponse{DeviceID: "dev_host", DisplayName: "Mac mini", ProtocolVersion: syncProtocolVersion, Roles: []string{"LibraryHost"}})
		case "/v1/sync/library/snapshot":
			if r.Header.Get("Authorization") != "Bearer tok_host" {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}
			writeJSON(w, syncLibrarySnapshotResponse{
				DeviceID:    "dev_host",
				DisplayName: "Mac mini",
				Tracks: []map[string]interface{}{
					syncCacheRemoteTrack("remote-recent", "Recent"),
					syncCacheRemoteTrack("remote-older", "Older"),
				},
			})
		case "/v1/sync/assets/remote-recent/file", "/v1/sync/assets/remote-older/file":
			if r.Header.Get("Authorization") != "Bearer tok_host" {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}
			assetRequests[r.URL.Path]++
			trackID := strings.TrimPrefix(strings.TrimSuffix(r.URL.Path, "/file"), "/v1/sync/assets/")
			w.Header().Set("Content-Disposition", `attachment; filename="`+trackID+`.flac"`)
			_, _ = w.Write([]byte("remote-audio"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(remote.Close)
	return remote
}

func seedSyncCacheSettings(t *testing.T, policy, baseURL string) {
	t.Helper()
	settings := map[string]interface{}{
		syncDeviceIDSettingsKey:       "dev_portable",
		deviceAuthTokensSettingsKey:   map[string]interface{}{"dev_host": "tok_host"},
		syncKnownPeersSettingsKey:     []syncKnownPeerRecord{{DeviceID: "dev_host", DisplayName: "Mac mini", BaseURL: baseURL, Roles: []string{"LibraryHost"}}},
		syncMinFreeSpaceGBSettingsKey: 5.0,
	}
	if policy != "" {
		settings[syncCachePolicySettingsKey] = policy
	}
	if err := store.Instance.Save("settings", settings); err != nil {
		t.Fatalf("seed settings: %v", err)
	}
}

func seedSyncCacheCatalog(t *testing.T, baseURL string) {
	t.Helper()
	if err := store.Instance.Save(syncRemoteCatalogStoreName, map[string]interface{}{
		"dev_host": map[string]interface{}{
			"displayName": "Mac mini",
			"baseUrl":     baseURL,
			"tracks": []interface{}{
				syncCacheRemoteTrack("remote-recent", "Recent"),
				syncCacheRemoteTrack("remote-older", "Older"),
			},
		},
	}); err != nil {
		t.Fatalf("seed remote catalog: %v", err)
	}
}

func syncCacheRemoteTrack(id, title string) map[string]interface{} {
	return map[string]interface{}{
		"id":       id,
		"title":    title,
		"artist":   "Artist",
		"album":    "Album",
		"duration": 180.0,
		"fileType": "flac",
	}
}

func syncCacheExpectedPath(id, title string) string {
	return syncManagedTrackDestination(syncIdentityResponse{DeviceID: "dev_host", DisplayName: "Mac mini"}, syncCacheRemoteTrack(id, title), id+".flac")
}

func syncCacheSeedImportedFile(t *testing.T, id, title string) string {
	t.Helper()
	path := syncCacheExpectedPath(id, title)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create cache dir: %v", err)
	}
	if err := os.WriteFile(path, []byte("cached"), 0o644); err != nil {
		t.Fatalf("seed cached file: %v", err)
	}
	library, _ := store.Instance.LoadSlice("library")
	library = append(library, map[string]interface{}{
		"id":                 "local-" + id,
		"path":               path,
		"title":              title,
		"artist":             "Artist",
		"album":              "Album",
		"syncSourceDeviceId": "dev_host",
		"syncSourceTrackId":  id,
	})
	if err := store.Instance.Save("library", library); err != nil {
		t.Fatalf("seed library: %v", err)
	}
	return path
}

// 取り込み済みトラックの配置は SyncLibrary/<表示名>/<アーティスト>/<アルバム>/<ファイル名>。
// このレイアウトはキャッシュの再スキャンや LRU 削除、既存ユーザーのディスク上の
// 資産と結びついているため、レイアウト関数ではなくリテラルで固定する。
// （他のテストは可読性のため syncCacheExpectedPath ヘルパーを使い続ける。）
func TestSyncManagedTrackDestinationUsesLiteralSyncLibraryLayout(t *testing.T) {
	newTempSyncStore(t)
	got := syncManagedTrackDestination(
		syncIdentityResponse{DeviceID: "dev_host", DisplayName: "Mac mini"},
		syncCacheRemoteTrack("remote-recent", "Recent"),
		"remote-recent.flac",
	)
	rel, err := filepath.Rel(config.GetUserDataPath(), got)
	if err != nil {
		t.Fatalf("relativise managed path: %v", err)
	}
	want := filepath.Join("SyncLibrary", "Mac mini", "Artist", "Album", "remote-recent.flac")
	if rel != want {
		t.Fatalf("managed library layout changed: got %q want %q", rel, want)
	}
}
