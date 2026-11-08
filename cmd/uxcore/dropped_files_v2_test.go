package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/nativebridge"
)

// A dropped file or folder reaches Go through the bridge and yields grants without any dialog.
func TestV2GrantDroppedFilesReachesOperation(t *testing.T) {
	env := newNativeDialogEnv(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "track.flac")
	if err := os.WriteFile(file, []byte("audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	env.handle++
	handle := env.handle
	request := []byte(`{"requestId":"dropped-bridge","operationId":"grantDroppedFiles","input":{"body":{"paths":["` + file + `","` + dir + `"]}}}`)
	if code := env.core.Invoke(request, handle); code != nativebridge.OK {
		t.Fatal(code)
	}
	done := env.waitCompletion(handle)
	select {
	case open := <-env.opened:
		t.Fatalf("dropped files must not open a dialog: %s", open.body)
	default:
	}
	if done.status != nativebridge.OK {
		t.Fatalf("completion=%d %s", done.status, done.body)
	}
	var completion struct {
		Result struct {
			Result api.FileSelection `json:"result"`
		} `json:"result"`
	}
	if err := json.Unmarshal(done.body, &completion); err != nil {
		t.Fatal(err)
	}
	selection := completion.Result.Result
	if selection.Status != "selected" || len(selection.Grants) != 2 {
		t.Fatalf("selection=%+v", selection)
	}
	if selection.Grants[0].Kind != "file" || selection.Grants[1].Kind != "directory" {
		t.Fatalf("grants=%+v", selection.Grants)
	}
}
