package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/nativebridge"
	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/server"
)

// The host answers native dialogs with host paths; Go mints every grant.
type nativeCompletion struct {
	handle uint64
	status int32
	body   []byte
}

type nativeOpen struct {
	handle uint64
	body   []byte
}

type nativeDialogEnv struct {
	t         *testing.T
	core      *nativebridge.Core
	platform  *v2Dialogs
	completed chan nativeCompletion
	opened    chan nativeOpen
	closed    chan uint64
	handle    uint64
}

func newNativeDialogEnv(t *testing.T) *nativeDialogEnv {
	t.Helper()
	oldPath := config.GetUserDataPath()
	config.SetUserDataPath(t.TempDir())
	t.Cleanup(func() { store.Instance.Close(); config.SetUserDataPath(oldPath) })
	var r *server.APIRuntime
	platform := &v2Dialogs{core: func() *nativebridge.Core { return r.NativeBridge() }}
	var err error
	r, err = server.NewAPIRuntime(context.Background(), server.APIRuntimeOptions{FileDialog: platform})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	env := &nativeDialogEnv{t: t, core: r.NativeBridge(), platform: platform, completed: make(chan nativeCompletion, 16), opened: make(chan nativeOpen, 16), closed: make(chan uint64, 16)}
	env.core.SetCompletionHandler(func(handle uint64, status int32, b []byte) {
		env.completed <- nativeCompletion{handle, status, append([]byte(nil), b...)}
	})
	env.core.SetDialogHandler(func(handle uint64, action uint32, b []byte) {
		if action == nativebridge.DialogClose {
			env.closed <- handle
			return
		}
		env.opened <- nativeOpen{handle, append([]byte(nil), b...)}
	})
	return env
}

// run opens a selectLocalFiles dialog, answers it with answer, and waits for completion and close.
func (env *nativeDialogEnv) run(requestID, body, answer string) (nativeCompletion, []byte) {
	env.t.Helper()
	env.handle++
	handle := env.handle
	request := []byte(`{"requestId":"` + requestID + `","operationId":"selectLocalFiles","input":{"body":` + body + `}}`)
	if code := env.core.Invoke(request, handle); code != nativebridge.OK {
		env.t.Fatal(code)
	}
	open := env.waitOpen(handle)
	if code := env.core.DialogResult(handle, []byte(answer)); code != nativebridge.OK {
		env.t.Fatalf("dialog result=%d", code)
	}
	done := env.waitCompletion(handle)
	env.waitClosed(handle)
	return done, open.body
}

func (env *nativeDialogEnv) waitOpen(handle uint64) nativeOpen {
	env.t.Helper()
	select {
	case open := <-env.opened:
		if open.handle != handle {
			env.t.Fatalf("dialog handle=%d want %d", open.handle, handle)
		}
		return open
	case <-time.After(5 * time.Second):
		env.t.Fatal("dialog did not open")
	}
	return nativeOpen{}
}

func (env *nativeDialogEnv) waitCompletion(handle uint64) nativeCompletion {
	env.t.Helper()
	select {
	case done := <-env.completed:
		if done.handle != handle {
			env.t.Fatalf("completion handle=%d want %d", done.handle, handle)
		}
		return done
	case <-time.After(5 * time.Second):
		env.t.Fatal("dialog did not complete")
	}
	return nativeCompletion{}
}

func (env *nativeDialogEnv) waitClosed(handle uint64) {
	env.t.Helper()
	select {
	case closed := <-env.closed:
		if closed != handle {
			env.t.Fatalf("closed handle=%d want %d", closed, handle)
		}
	case <-time.After(5 * time.Second):
		env.t.Fatal("dialog did not close")
	}
}

func (env *nativeDialogEnv) selection(done nativeCompletion) api.FileSelection {
	env.t.Helper()
	var completion struct {
		Result struct {
			Result api.FileSelection `json:"result"`
		} `json:"result"`
	}
	if done.status != nativebridge.OK {
		env.t.Fatalf("completion=%d %s", done.status, done.body)
	}
	if err := json.Unmarshal(done.body, &completion); err != nil {
		env.t.Fatal(err)
	}
	return completion.Result.Result
}

func TestV2DialogRoundTrip(t *testing.T) {
	env := newNativeDialogEnv(t)
	dir := t.TempDir()
	first, second := filepath.Join(dir, "track.flac"), filepath.Join(dir, "cover.jpg")
	body := `{"kind":"files","purpose":"import"}`
	done, open := env.run("roundtrip-files", body, `{"status":"selected","paths":["`+first+`","`+second+`"]}`)
	var q api.SelectLocalFilesRequest
	if err := json.Unmarshal(open, &q); err != nil || q.Body.Kind != "files" || q.Body.Purpose != "import" {
		t.Fatalf("dialog request=%s error=%v", open, err)
	}
	selection := env.selection(done)
	if selection.Status != "selected" || len(selection.Grants) != 2 {
		t.Fatalf("selection=%+v", selection)
	}
	if selection.Grants[0].GrantId == selection.Grants[1].GrantId || selection.Grants[0].Kind != "file" || selection.Grants[0].DisplayName != "track.flac" {
		t.Fatalf("grants=%+v", selection.Grants)
	}
}

func TestV2DialogFolderGrantIsDirectory(t *testing.T) {
	env := newNativeDialogEnv(t)
	dir := t.TempDir()
	done, _ := env.run("roundtrip-folder", `{"kind":"folder","purpose":"libraryRoot"}`, `{"status":"selected","paths":["`+dir+`"]}`)
	selection := env.selection(done)
	if selection.Status != "selected" || len(selection.Grants) != 1 {
		t.Fatalf("selection=%+v", selection)
	}
	if selection.Grants[0].Kind != "directory" {
		t.Fatalf("grant=%+v", selection.Grants[0])
	}
}

func TestV2DialogCancelledCreatesNoGrant(t *testing.T) {
	env := newNativeDialogEnv(t)
	done, _ := env.run("cancel-native", `{"kind":"file","purpose":"import"}`, `{"status":"cancelled"}`)
	selection := env.selection(done)
	if selection.Status != "cancelled" || len(selection.Grants) != 0 {
		t.Fatalf("selection=%+v", selection)
	}
}

func TestV2DialogRejectsBadPaths(t *testing.T) {
	env := newNativeDialogEnv(t)
	dir := t.TempDir()
	abs := filepath.Join(dir, "track.flac")
	cases := []struct {
		name, body, answer string
	}{
		{"relative", `{"kind":"file","purpose":"import"}`, `{"status":"selected","paths":["relative/track.flac"]}`},
		{"empty", `{"kind":"file","purpose":"import"}`, `{"status":"selected","paths":[""]}`},
		{"nul", `{"kind":"file","purpose":"import"}`, "{\"status\":\"selected\",\"paths\":[\"" + abs + "\\u0000\"]}"},
		{"two for file", `{"kind":"file","purpose":"import"}`, `{"status":"selected","paths":["` + abs + `","` + dir + `"]}`},
		{"two for folder", `{"kind":"folder","purpose":"libraryRoot"}`, `{"status":"selected","paths":["` + dir + `","` + abs + `"]}`},
		{"empty selected", `{"kind":"file","purpose":"import"}`, `{"status":"selected","paths":[]}`},
		{"unknown status", `{"kind":"file","purpose":"import"}`, `{"status":"maybe"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			done, _ := env.run("bad-"+tc.name, tc.body, tc.answer)
			if done.status == nativebridge.OK {
				t.Fatalf("completion accepted bad answer: %s", done.body)
			}
			var failure struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			if err := json.Unmarshal(done.body, &failure); err != nil || failure.Error.Code != "invalid_request" {
				t.Fatalf("completion=%s error=%v", done.body, err)
			}
		})
	}
}

func TestV2DialogAnswerAfterCancellationCreatesNoGrant(t *testing.T) {
	env := newNativeDialogEnv(t)
	dir := t.TempDir()
	env.handle++
	handle := env.handle
	request := []byte(`{"requestId":"late-native","operationId":"selectLocalFiles","input":{"body":{"kind":"file","purpose":"import"}}}`)
	if code := env.core.Invoke(request, handle); code != nativebridge.OK {
		t.Fatal(code)
	}
	env.waitOpen(handle)
	if code := env.core.Cancel(handle); code != nativebridge.OK {
		t.Fatalf("cancel=%d", code)
	}
	done := env.waitCompletion(handle)
	env.waitClosed(handle)
	if done.status == nativebridge.OK || !strings.Contains(string(done.body), `"code":"cancelled"`) {
		t.Fatalf("completion=%d %s", done.status, done.body)
	}
	late := []byte(`{"status":"selected","paths":["` + filepath.Join(dir, "late.flac") + `"]}`)
	if code := env.core.DialogResult(handle, late); code == nativebridge.OK {
		t.Fatal("late answer was accepted")
	}
}

func decodeNativeResult[T any](t *testing.T, done nativeCompletion) T {
	t.Helper()
	var completion struct {
		Result struct {
			Result T `json:"result"`
		} `json:"result"`
	}
	if done.status != nativebridge.OK {
		t.Fatalf("completion=%d %s", done.status, done.body)
	}
	if err := json.Unmarshal(done.body, &completion); err != nil {
		t.Fatal(err)
	}
	return completion.Result.Result
}

func (env *nativeDialogEnv) invoke(requestID, operation, input string) nativeCompletion {
	env.t.Helper()
	env.handle++
	handle := env.handle
	request := []byte(`{"requestId":"` + requestID + `","operationId":"` + operation + `","input":` + input + `}`)
	if code := env.core.Invoke(request, handle); code != nativebridge.OK {
		env.t.Fatal(code)
	}
	return env.waitCompletion(handle)
}

// A grant minted by a native folder answer must resolve in a runtime operation, not only in the ABI's own table.
func TestV2DialogFolderGrantResolvesInLibraryRoots(t *testing.T) {
	env := newNativeDialogEnv(t)
	dir := t.TempDir()
	done, _ := env.run("root-folder", `{"kind":"folder","purpose":"libraryRoot"}`, `{"status":"selected","paths":["`+dir+`"]}`)
	selection := decodeNativeResult[api.FileSelection](t, done)
	if selection.Status != "selected" || len(selection.Grants) != 1 {
		t.Fatalf("selection=%+v", selection)
	}
	roots := decodeNativeResult[api.LibraryRoots](t, env.invoke("roots-get", "getLibraryRoots", `{}`))
	done = env.invoke("roots-set", "setLibraryRoots", `{"body":{"expectedRevision":"`+roots.Revision+`","grantIds":["`+selection.Grants[0].GrantId+`"]}}`)
	updated := decodeNativeResult[api.LibraryRoots](t, done)
	if len(updated.Roots) != 1 || !updated.Roots[0].Available {
		t.Fatalf("roots=%+v", updated.Roots)
	}
}

// Select must fail, not panic, when no runtime core is available: the
// presenter can be asked for a dialog before startup or after shutdown.
func TestV2DialogsSelectWithoutCore(t *testing.T) {
	presenters := map[string]*v2Dialogs{
		"no core func": {},
		"nil core":     {core: func() *nativebridge.Core { return nil }},
	}
	for name, p := range presenters {
		t.Run(name, func(t *testing.T) {
			paths, err := p.Select(context.Background(), api.FileSelectionRequest{})
			if err == nil {
				t.Fatalf("Select without a core returned paths %v and no error", paths)
			}
			if paths != nil {
				t.Fatalf("Select without a core returned paths %v", paths)
			}
		})
	}
}
