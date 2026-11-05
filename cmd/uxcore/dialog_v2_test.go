package main

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/nativebridge"
	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/server"
)

func TestV2DialogRoundTrip(t *testing.T) {
	oldPath := config.GetUserDataPath()
	config.SetUserDataPath(t.TempDir())
	t.Cleanup(func() { store.Instance.Close(); config.SetUserDataPath(oldPath) })
	var r *server.APIRuntime
	platform := &v2Dialogs{core: func() *nativebridge.Core { return r.NativeBridge() }}
	var err error
	r, err = server.NewAPIRuntime(context.Background(), server.APIRuntimeOptions{Ports: application.Deps{Platform: platform}})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	core := r.NativeBridge()
	for i := range 2 {
		answer := api.FileSelection{Status: "cancelled", Grants: []api.FileGrant{}}
		if i == 0 {
			answer.Status = "selected"
			answer.Grants = []api.FileGrant{{GrantId: "grant_native", Kind: "file", DisplayName: "track.flac", ExpiresAt: time.Now().Add(time.Hour)}}
		}
		raw, err := json.Marshal(answer)
		if err != nil {
			t.Fatal(err)
		}
		finished := make(chan []byte, 1)
		closed := make(chan struct{}, 1)
		core.SetCompletionHandler(func(_ uint64, status int32, b []byte) {
			if status != nativebridge.OK {
				t.Errorf("completion=%d %s", status, b)
			}
			finished <- append([]byte(nil), b...)
		})
		core.SetDialogHandler(func(handle uint64, action uint32, b []byte) {
			if action == nativebridge.DialogClose {
				closed <- struct{}{}
				return
			}
			var q api.SelectLocalFilesRequest
			if err := json.Unmarshal(b, &q); err != nil || q.Body.Kind != "files" || q.Body.Purpose != "import" {
				t.Errorf("dialog request=%s error=%v", b, err)
			}
			if code := core.DialogResult(handle, raw); code != nativebridge.OK {
				t.Errorf("dialog result=%d", code)
			}
		})
		request := []byte(`{"requestId":"roundtrip-` + string(rune('a'+i)) + `","operationId":"selectLocalFiles","input":{"body":{"kind":"files","purpose":"import"}}}`)
		if code := core.Invoke(request, uint64(i+1)); code != nativebridge.OK {
			t.Fatal(code)
		}
		select {
		case b := <-finished:
			var completion struct {
				Result struct {
					Result api.FileSelection `json:"result"`
				} `json:"result"`
			}
			if err := json.Unmarshal(b, &completion); err != nil {
				t.Fatal(err)
			}
			got, err := json.Marshal(completion.Result.Result)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, raw) {
				t.Fatalf("completion=%s answer=%s", b, raw)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("dialog did not complete")
		}
		select {
		case <-closed:
		case <-time.After(5 * time.Second):
			t.Fatal("dialog did not close")
		}
	}
}
