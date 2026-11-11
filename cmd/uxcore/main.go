package main

/*
#include <stdlib.h>
#include <stdint.h>
typedef void (*uxm_event_handler_t)(const char *, const char *);
typedef void (*uxm_dialog_handler_t)(uint64_t, const char *, const char *);
typedef void (*uxm_async_handler_t)(uint64_t, const char *);
typedef struct { double position; double duration; int32_t playing; int32_t paused; int32_t live; uint64_t generation; } uxm_audio_snapshot_t;
static inline void send_event(uxm_event_handler_t h, const char *name, const char *data) { h(name, data); }
static inline void send_dialog(uxm_dialog_handler_t h, uint64_t id, const char *kind, const char *opts) { h(id, kind, opts); }
static inline void send_async(uxm_async_handler_t h, uint64_t id, const char *response) { h(id, response); }
*/
import "C"

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"unsafe"
	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/diagnostics"
	"ux-music-sidecar/internal/instancelock"
	"ux-music-sidecar/internal/nativebridge"
	"ux-music-sidecar/internal/platformservice"
	"ux-music-sidecar/server"
)

var state struct {
	sync.RWMutex
	app                    *server.App
	dispatcher             *nativebridge.Dispatcher
	broker                 *nativebridge.DialogBroker
	ctx                    context.Context
	cancel                 context.CancelFunc
	starting               bool
	headless               bool
	releaseLock            func()
	lockHolder             *instancelock.Holder
	bootedOutResidentAgent bool
}
var handlers struct {
	sync.RWMutex
	event  C.uxm_event_handler_t
	dialog C.uxm_dialog_handler_t
	async  C.uxm_async_handler_t
}
var lifecycleMu sync.Mutex
var audioApp atomic.Pointer[server.App]
var diagnosticsOnce sync.Once

// startDataDir is the data directory an explicit start config asked for. It is written under v2.Lock
// before the GUI start and read by initialise, so it wins over UXM_USER_DATA_PATH.
var startDataDir string

func main()             {}
func reportPanic(v any) { fmt.Fprintln(os.Stderr, "uxcore panic:", v) }
func initialise() {
	diagnosticsOnce.Do(func() {
		diagnostics.StartPprofIfEnabled(os.Getenv("UXMUSIC_PPROF"))
		path := startDataDir
		if path == "" {
			path = os.Getenv("UXM_USER_DATA_PATH")
		}
		if path == "" {
			dir, _ := os.UserConfigDir()
			path = filepath.Join(dir, "ux-music")
		}
		config.SetUserDataPath(path)
		if _, err := diagnostics.EnableCrashOutput(filepath.Join(path, "logs")); err != nil {
			fmt.Fprintln(os.Stderr, "uxcore crash output:", err)
		}
	})
}
func current() (*server.App, *nativebridge.Dispatcher) {
	state.RLock()
	defer state.RUnlock()
	return state.app, state.dispatcher
}
func goString(p *C.char) string {
	if p == nil {
		return ""
	}
	return C.GoString(p)
}
func emit(name string, data interface{}) {
	handlers.RLock()
	h := handlers.event
	handlers.RUnlock()
	if h == nil {
		return
	}
	payload, err := json.Marshal(data)
	if err != nil {
		fmt.Fprintln(os.Stderr, "uxcore event:", err)
		return
	}
	n := C.CString(name)
	d := C.CString(string(payload))
	defer C.free(unsafe.Pointer(n))
	defer C.free(unsafe.Pointer(d))
	C.send_event(h, n, d)
}
func sendDialog(broker *nativebridge.DialogBroker, id uint64, kind string, opts []byte) {
	handlers.RLock()
	h := handlers.dialog
	handlers.RUnlock()
	if h == nil {
		broker.Resolve(id, []byte(`{"error":"dialog handler unavailable"}`))
		return
	}
	k := C.CString(kind)
	o := C.CString(string(opts))
	defer C.free(unsafe.Pointer(k))
	defer C.free(unsafe.Pointer(o))
	C.send_dialog(h, C.uint64_t(id), k, o)
}
func dialogAvailable() bool {
	handlers.RLock()
	defer handlers.RUnlock()
	return handlers.dialog != nil
}
func sendAsync(id uint64, response []byte) {
	handlers.RLock()
	h := handlers.async
	handlers.RUnlock()
	if h == nil {
		return
	}
	r := C.CString(string(response))
	defer C.free(unsafe.Pointer(r))
	C.send_async(h, C.uint64_t(id), r)
}

//export uxm_instance_lock_holder
func uxm_instance_lock_holder() *C.char {
	data := instanceLockHolderJSON()
	if data == nil {
		return nil
	}
	return C.CString(string(data))
}

func instanceLockHolderJSON() []byte {
	state.RLock()
	defer state.RUnlock()
	if state.lockHolder == nil {
		return nil
	}
	data, _ := json.Marshal(state.lockHolder)
	return data
}

var acquireGUIInstanceLock = server.AcquireGUIInstanceLock

// acquireInstanceLock is called with lifecycleMu held, after initialise.
func acquireInstanceLock(mode string) int32 {
	var release func()
	var err error
	var bootedOut bool
	if mode == "gui" {
		release, bootedOut, err = acquireGUIInstanceLock(config.GetUserDataPath(), "native")
	} else {
		release, err = instancelock.Acquire(config.GetUserDataPath(), instancelock.Holder{App: "native", Mode: mode})
	}
	state.Lock()
	defer state.Unlock()
	state.lockHolder = nil
	state.bootedOutResidentAgent = bootedOut
	if err != nil {
		fmt.Fprintln(os.Stderr, "uxcore instance lock:", err)
		var conflict *instancelock.ConflictError
		if errors.As(err, &conflict) {
			state.lockHolder = conflict.Holder
			return 2
		}
		return 1
	}
	state.releaseLock = release
	return 0
}

func releaseInstanceLock() {
	state.Lock()
	release := state.releaseLock
	state.releaseLock = nil
	state.Unlock()
	if release != nil {
		release()
	}
}

//export uxm_start_gui
func uxm_start_gui() C.int32_t { return C.int32_t(startGUI()) }

func startGUI() int32 { return startGUIWithPlatform(nil) }

func startGUIWithPlatform(dialogs platformservice.DialogPresenter) (result int32) {
	result = 1
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
		}
	}()
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()
	state.Lock()
	if state.app != nil || state.starting || state.headless {
		state.Unlock()
		fmt.Fprintln(os.Stderr, "uxcore already started")
		return
	}
	state.starting = true
	state.Unlock()
	defer func() { state.Lock(); state.starting = false; state.Unlock() }()
	initialise()
	if code := acquireInstanceLock("gui"); code != 0 {
		return code
	}
	defer func() {
		if result != 0 {
			releaseInstanceLock()
		}
	}()
	server.SetServerMode(server.ModeGUI)
	state.RLock()
	bootedOut := state.bootedOutResidentAgent
	state.RUnlock()
	a := server.NewAppWithResidentHandoff(bootedOut)
	ctx, cancel := context.WithCancel(context.Background())
	var broker *nativebridge.DialogBroker
	broker = nativebridge.NewDialogBroker(func(id uint64, kind string, opts []byte) { sendDialog(broker, id, kind, opts) }, dialogAvailable)
	d := nativebridge.NewDispatcher(a, server.LifecycleMethods...)
	state.Lock()
	state.broker = broker
	state.Unlock()
	defer func() {
		if result != 0 {
			state.Lock()
			audioApp.Store(nil)
			state.app = nil
			state.dispatcher = nil
			state.broker = nil
			state.ctx = nil
			state.cancel = nil
			state.Unlock()
			a.Shutdown(ctx)
			cancel()
		}
	}()
	runtime := server.NativeAPIRuntime(a, ctx, dialogs)
	// Bind the dialog core before IPC or LAN can reach the presenter.
	if host, ok := dialogs.(*v2Dialogs); ok && runtime != nil {
		host.core = runtime.NativeBridge
	}
	server.StartNative(a, ctx, emit, server.NewNativeDialogProvider(broker))
	state.Lock()
	state.app = a
	state.dispatcher = d
	state.ctx = ctx
	state.cancel = cancel
	audioApp.Store(a)
	state.Unlock()
	result = 0
	return
}

//export uxm_run_headless
func uxm_run_headless() C.int32_t { return C.int32_t(runHeadless()) }

func runHeadless() (result int32) {
	result = 1
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
		}
	}()
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()
	state.Lock()
	if state.app != nil || state.starting || state.headless {
		state.Unlock()
		fmt.Fprintln(os.Stderr, "uxcore already started")
		return
	}
	state.headless = true
	state.Unlock()
	defer func() { state.Lock(); state.headless = false; state.Unlock() }()
	initialise()
	if code := acquireInstanceLock("headless"); code != 0 {
		return code
	}
	defer releaseInstanceLock()
	if err := server.RunHeadlessServe(); err != nil {
		fmt.Fprintln(os.Stderr, "uxcore headless:", err)
		return
	}
	return 0
}

//export uxm_shutdown
func uxm_shutdown() {
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
		}
	}()
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()
	defer releaseInstanceLock()
	state.Lock()
	a, ctx, cancel := state.app, state.ctx, state.cancel
	audioApp.Store(nil)
	state.app = nil
	state.dispatcher = nil
	state.broker = nil
	state.ctx = nil
	state.cancel = nil
	state.Unlock()
	if a != nil {
		a.Shutdown(ctx)
	}
	if cancel != nil {
		cancel()
	}
}

//export uxm_call
func uxm_call(method *C.char, argsJSON *C.char) (result *C.char) {
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
			result = C.CString(string(nativebridge.Failure(nativebridge.CodePanic, fmt.Sprint(v))))
		}
	}()
	_, d := current()
	if d == nil {
		return C.CString(string(nativebridge.Failure(nativebridge.CodeNotStarted, "core has not started")))
	}
	return C.CString(string(d.Call(goString(method), []byte(goString(argsJSON)))))
}

//export uxm_call_async
func uxm_call_async(id C.uint64_t, method *C.char, argsJSON *C.char) {
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
		}
	}()
	m, args := goString(method), goString(argsJSON)
	go func() {
		response := []byte(nil)
		defer func() {
			if v := recover(); v != nil {
				reportPanic(v)
				response = nativebridge.Failure(nativebridge.CodePanic, fmt.Sprint(v))
			}
			func() {
				defer func() {
					if v := recover(); v != nil {
						reportPanic(v)
					}
				}()
				sendAsync(uint64(id), response)
			}()
		}()
		_, d := current()
		if d == nil {
			response = nativebridge.Failure(nativebridge.CodeNotStarted, "core has not started")
			return
		}
		response = d.Call(m, []byte(args))
	}()
}

//export uxm_set_async_handler
func uxm_set_async_handler(h C.uxm_async_handler_t) {
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
		}
	}()
	handlers.Lock()
	handlers.async = h
	handlers.Unlock()
}

//export uxm_set_event_handler
func uxm_set_event_handler(h C.uxm_event_handler_t) {
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
		}
	}()
	handlers.Lock()
	handlers.event = h
	handlers.Unlock()
}

//export uxm_set_dialog_handler
func uxm_set_dialog_handler(h C.uxm_dialog_handler_t) {
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
		}
	}()
	handlers.Lock()
	handlers.dialog = h
	handlers.Unlock()
}

//export uxm_dialog_result
func uxm_dialog_result(id C.uint64_t, response *C.char) {
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
		}
	}()
	state.RLock()
	broker := state.broker
	state.RUnlock()
	if broker != nil {
		broker.Resolve(uint64(id), []byte(goString(response)))
	}
}

//export uxm_audio_snapshot
func uxm_audio_snapshot(out *C.uxm_audio_snapshot_t) (result C.int32_t) {
	result = 1
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
			if out != nil {
				*out = C.uxm_audio_snapshot_t{}
			}
		}
	}()
	if out == nil {
		return
	}
	*out = C.uxm_audio_snapshot_t{}
	a := audioApp.Load()
	snapshot, ok := server.NativeAudioSnapshot(a)
	if !ok {
		return
	}
	out.position = C.double(snapshot.Position)
	out.duration = C.double(snapshot.Duration)
	if snapshot.Playing {
		out.playing = 1
	}
	if snapshot.Paused {
		out.paused = 1
	}
	if snapshot.Live {
		out.live = 1
	}
	out.generation = C.uint64_t(snapshot.Generation)
	return 0
}

//export uxm_audio_fft
func uxm_audio_fft(out *C.uint8_t, capacity C.int32_t) (result C.int32_t) {
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
			result = 0
		}
	}()
	if out == nil || capacity <= 0 {
		return 0
	}
	a := audioApp.Load()
	return C.int32_t(server.NativeAudioCopyFFT(a, unsafe.Slice((*byte)(unsafe.Pointer(out)), int(capacity))))
}

//export uxm_catalogue
func uxm_catalogue() (result *C.char) {
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
			result = C.CString(string(nativebridge.Failure(nativebridge.CodePanic, fmt.Sprint(v))))
		}
	}()
	_, d := current()
	if d == nil {
		return C.CString(string(nativebridge.Failure(nativebridge.CodeNotStarted, "core has not started")))
	}
	return C.CString(string(d.Catalogue()))
}

//export uxm_free
func uxm_free(p *C.char) {
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
		}
	}()
	C.free(unsafe.Pointer(p))
}
