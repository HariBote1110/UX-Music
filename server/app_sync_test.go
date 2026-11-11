package server

import (
	"path/filepath"
	"testing"

	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/store"
)

// newTempUserDataStore は一時ディレクトリを userDataPath に差し込み、空の
// store.Instance を用意したうえで、テスト終了時に直前のグローバル値へ戻す。
//
// config.Instance / store.Instance はプロセスグローバルであり、t.TempDir() の
// ディレクトリはテスト終了時に削除される。復元しないと後続テストが削除済みの
// パスを指した config をそのまま引き継ぎ、実行順に依存した失敗になる。
func newTempUserDataStore(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	prevPath := config.GetUserDataPath()
	prevStore := store.Instance
	config.SetUserDataPath(dir)
	instance := &store.Store{}
	store.Instance = instance
	t.Cleanup(func() {
		if err := instance.Close(); err != nil {
			t.Error(err)
		}
		config.SetUserDataPath(prevPath)
		store.Instance = prevStore
	})
	return dir
}

func ensureTempUserDataStore(t *testing.T) {
	t.Helper()
	if !filepath.IsAbs(config.GetUserDataPath()) {
		newTempUserDataStore(t)
	}
}

// newTempSyncStore は sync 系テスト向けの別名。実体は newTempUserDataStore。
func newTempSyncStore(t *testing.T) string {
	t.Helper()
	return newTempUserDataStore(t)
}
