package server

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"ux-music-sidecar/internal/nativebridge"
	"ux-music-sidecar/pkg/audio"
)

func TestNativeWiringAndTray(t *testing.T) {
	previousEmit, previousUnload, previousReload, previousShow, previousQuit := eventsEmitFunc, windowUnloadWebViewFunc, windowReloadWebViewFunc, trayShowWindowFunc, trayQuitFunc
	t.Cleanup(func() {
		eventsEmitFunc = previousEmit
		windowUnloadWebViewFunc = previousUnload
		windowReloadWebViewFunc = previousReload
		trayShowWindowFunc = previousShow
		trayQuitFunc = previousQuit
	})
	a := &App{ctx: context.Background()}
	var names []string
	wireNativeRuntime(a, func(name string, data interface{}) { names = append(names, name) }, headlessDialogProvider{})
	a.emit("test-event", nil)
	a.trayShowWindow()
	a.trayQuit()
	if !reflect.DeepEqual(names, []string{"test-event", "native-tray-show", "native-tray-quit"}) {
		t.Fatal(names)
	}
	if _, ok := a.dialogs.(headlessDialogProvider); !ok {
		t.Fatalf("dialogs: %T", a.dialogs)
	}
}
func TestNativeAudioNilPlayer(t *testing.T) {
	for _, a := range []*App{nil, {}} {
		snapshot, ok := NativeAudioSnapshot(a)
		if snapshot != (audio.PlaybackSnapshot{}) || ok {
			t.Fatalf("snapshot: %+v %v", snapshot, ok)
		}
		if NativeAudioCopyFFT(a, make([]uint8, 8)) != 0 {
			t.Fatal("FFT")
		}
	}
}
func TestLifecycleCatalogue(t *testing.T) {
	typ := reflect.TypeOf((*App)(nil))
	excluded := map[string]bool{}
	for _, name := range LifecycleMethods {
		if _, ok := typ.MethodByName(name); !ok {
			t.Fatalf("missing %s", name)
		}
		excluded[name] = true
	}
	d := nativebridge.NewDispatcher((*App)(nil), LifecycleMethods...)
	var env struct{ Result []struct{ Name string } }
	if err := json.Unmarshal(d.Catalogue(), &env); err != nil {
		t.Fatal(err)
	}
	expected := 0
	for i := 0; i < typ.NumMethod(); i++ {
		if !excluded[typ.Method(i).Name] {
			expected++
		}
	}
	if len(env.Result) != expected {
		t.Fatalf("%d want %d", len(env.Result), expected)
	}
	found := map[string]bool{}
	for _, entry := range env.Result {
		found[entry.Name] = true
	}
	if !found["Ping"] || !found["AudioPlay"] {
		t.Fatal("missing public API")
	}
	for name := range excluded {
		if found[name] {
			t.Fatalf("exposed %s", name)
		}
	}
}
