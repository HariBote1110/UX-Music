package main

import (
	"testing"
	"ux-music-sidecar/internal/instancelock"
)

func TestInstanceConflictMessage(t *testing.T) {
	for _, tc := range []struct{ app, mode, want string }{
		{"native", "gui", "UX Music Native が起動中です。終了してから開いてください。"},
		{"native", "headless", "UX Music Native のヘッドレスモードが起動中です。終了してから開いてください。"},
		{"wails", "gui", "UX-Music が起動中です。終了してから開いてください。"},
		{"wails", "serve", "UX-Music のサーバーモードが起動中です。終了してから開いてください。"},
		{"unknown", "gui", "同じデータフォルダーを使用するアプリが起動中です。終了してから開いてください。"},
	} {
		if got := instanceConflictMessage(&instancelock.Holder{App: tc.app, Mode: tc.mode}); got != tc.want {
			t.Fatalf("%s/%s: %s", tc.app, tc.mode, got)
		}
	}
	if got := instanceConflictMessage(nil); got != "同じデータフォルダーを使用するアプリが起動中です。終了してから開いてください。" {
		t.Fatal(got)
	}
}
