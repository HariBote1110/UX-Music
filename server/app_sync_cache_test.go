package server

import (
	"path/filepath"
	"testing"

	"ux-music-sidecar/internal/config"
)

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
