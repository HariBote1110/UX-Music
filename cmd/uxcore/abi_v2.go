package main

/*
#include <stdlib.h>
#include <uxcore_v2.h>
typedef const uint8_t uxm_input_byte;
static inline void complete_v2(uxm_completion_fn h, void *ctx, uint64_t handle, int32_t status, const uint8_t *json, uint64_t n) {
 uxm_completion_t v = {UXM_ABI_VERSION, sizeof(uxm_completion_t), handle, status, 0, json, n}; h(&v, ctx);
}
static inline void event_v2(uxm_event_fn h, void *ctx, uint64_t handle, uint32_t action, const uint8_t *json, uint64_t n) {
 uxm_event_t v = {UXM_ABI_VERSION, sizeof(uxm_event_t), handle, action, 0, json, n}; h(&v, ctx);
}
static inline void dialog_v2(uxm_dialog_fn h, void *ctx, uint64_t handle, uint32_t action, const uint8_t *json, uint64_t n) {
 uxm_dialog_t v = {UXM_ABI_VERSION, sizeof(uxm_dialog_t), handle, action, 0, json, n}; h(&v, ctx);
}
*/
import "C"

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/nativebridge"
	"ux-music-sidecar/internal/platformservice"
	"ux-music-sidecar/internal/store"
	"ux-music-sidecar/server"
)

var v2 struct {
	sync.Mutex
	core       *nativebridge.Core
	runtime    *server.APIRuntime
	dispatcher *apicore.Dispatcher
	gui        bool
}
var v2Clock nativebridge.Clock
var v2FFT nativebridge.FFT
var v2HostClock atomic.Pointer[nativebridge.Clock]
var v2HostFFT atomic.Pointer[nativebridge.FFT]

var startNativeGUI = startV2GUI
var closeV2Runtime = func(r *server.APIRuntime) { r.Close() }

func startV2GUI(dialogs platformservice.DialogPresenter) (*server.APIRuntime, int32) {
	// Opt in here, in Go: a C setenv made by the Swift caller is not seen by Go's
	// own environment copy, which is read once when the runtime is built.
	os.Setenv("UXM_HOST_EXECUTOR", "1")
	if code := startGUIWithPlatform(dialogs); code != 0 {
		return nil, code
	}
	state.RLock()
	app, ctx := state.app, state.ctx
	state.RUnlock()
	runtime := server.NativeAPIRuntime(app, ctx, dialogs)
	if runtime == nil {
		uxm_shutdown()
		return nil, nativebridge.Failed
	}
	return runtime, nativebridge.OK
}

func v2Current() *nativebridge.Core { v2.Lock(); defer v2.Unlock(); return v2.core }
func v2Bytes(p *C.uxm_input_byte, n C.uint64_t) ([]byte, bool) {
	if n > nativebridge.MaxRequestBytes || (p == nil && n != 0) {
		return nil, false
	}
	if n == 0 {
		return nil, true
	}
	return C.GoBytes(unsafe.Pointer(p), C.int(n)), true
}
func v2Start(p *C.uxm_input_byte, n C.uint64_t, headless bool) C.int32_t {
	b, ok := v2Bytes(p, n)
	if !ok {
		return C.UXM_INVALID
	}
	if len(b) > 0 {
		var config map[string]json.RawMessage
		if json.Unmarshal(b, &config) != nil || config == nil {
			return C.UXM_INVALID
		}
	}
	v2.Lock()
	defer v2.Unlock()
	if v2.core != nil {
		return C.UXM_INVALID
	}
	dataDir, err := resolveStartDataDir(b, config.GetUserDataPath(), os.Getenv("UXM_USER_DATA_PATH"), os.UserConfigDir)
	if err != nil {
		if errors.Is(err, errInvalidStartConfig) {
			return C.UXM_INVALID
		}
		return C.UXM_FAILED
	}
	var runtime *server.APIRuntime
	// The presenter can be asked for a dialog before the runtime exists
	// (during GUI startup) or after it closes; NativeBridge on a nil
	// runtime would panic, so report no core instead and let Select fail.
	dialogs := &v2Dialogs{core: func() *nativebridge.Core {
		if runtime == nil {
			return nil
		}
		return runtime.NativeBridge()
	}}
	if headless {
		runtime, err = server.NewAPIRuntime(context.Background(), server.APIRuntimeOptions{Headless: true, DataDir: dataDir, FileDialog: dialogs})
		if err != nil {
			return C.UXM_FAILED
		}
	} else {
		// An explicit start-config path must win over the GUI's own resolution in initialise(),
		// which reads UXM_USER_DATA_PATH; the in-memory config path is set too for the instance lock.
		if explicit, _ := startConfigDataPath(b); explicit != "" {
			startDataDir = explicit
			config.SetUserDataPath(explicit)
		}
		var code int32
		runtime, code = startNativeGUI(dialogs)
		if code != nativebridge.OK || runtime == nil {
			return C.UXM_FAILED
		}
	}
	clock, fft := runtime.NativePlaybackBuffers()
	v2HostClock.Store(clock)
	v2HostFFT.Store(fft)
	v2.gui = !headless
	v2.core = runtime.NativeBridge()
	v2.core.SetByteSource(runtime.Media.ByteSource())
	v2.runtime = runtime
	v2.dispatcher = runtime.Dispatcher
	return C.UXM_OK
}

// errInvalidStartConfig reports a start config that the caller must reject (UXM_INVALID).
var errInvalidStartConfig = errors.New("invalid start config")

// startConfigDataPath returns the absolute userDataPath from a start config, or "" when the
// config is empty or does not set it. A non-absolute or non-string value is errInvalidStartConfig.
func startConfigDataPath(configJSON []byte) (string, error) {
	if len(configJSON) == 0 {
		return "", nil
	}
	var config map[string]json.RawMessage
	if json.Unmarshal(configJSON, &config) != nil || config == nil {
		return "", errInvalidStartConfig
	}
	raw, ok := config["userDataPath"]
	if !ok {
		return "", nil
	}
	var explicit string
	if json.Unmarshal(raw, &explicit) != nil {
		return "", errInvalidStartConfig
	}
	if explicit == "" {
		return "", nil
	}
	if !filepath.IsAbs(explicit) {
		return "", errInvalidStartConfig
	}
	return filepath.Clean(explicit), nil
}

// resolveStartDataDir picks the data directory for a start. An explicit start-config path wins over
// the persisted in-memory path, UXM_USER_DATA_PATH and <user config dir>/ux-music; without one the
// order is unchanged.
func resolveStartDataDir(configJSON []byte, persisted, env string, userConfigDir func() (string, error)) (string, error) {
	explicit, err := startConfigDataPath(configJSON)
	if err != nil {
		return "", err
	}
	if explicit != "" {
		return explicit, nil
	}
	if persisted != "" {
		return persisted, nil
	}
	if env != "" {
		return env, nil
	}
	base, err := userConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "ux-music"), nil
}

// Every //export entry point in this file recovers from panics, in the same
// style as main.go: a Go panic must never cross the ABI and take the host
// process down. A panicking int32 export reports UXM_FAILED instead.

//export uxm_abi_version
func uxm_abi_version() (result C.uint32_t) {
	result = C.UXM_ABI_VERSION
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
		}
	}()
	return result
}

//export uxm_v2_start_gui
func uxm_v2_start_gui(p *C.uxm_input_byte, n C.uint64_t) (result C.int32_t) {
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
			result = C.UXM_FAILED
		}
	}()
	return v2Start(p, n, false)
}

//export uxm_v2_run_headless
func uxm_v2_run_headless(p *C.uxm_input_byte, n C.uint64_t) (result C.int32_t) {
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
			result = C.UXM_FAILED
		}
	}()
	return v2Start(p, n, true)
}

//export uxm_set_completion_handler
func uxm_set_completion_handler(h C.uxm_completion_fn, ctx unsafe.Pointer) (result C.int32_t) {
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
			result = C.UXM_FAILED
		}
	}()
	c := v2Current()
	if c == nil {
		return C.UXM_NOT_STARTED
	}
	var cb func(uint64, int32, []byte)
	if h != nil {
		cb = func(handle uint64, status int32, b []byte) {
			p := C.CBytes(b)
			defer C.free(p)
			C.complete_v2(h, ctx, C.uint64_t(handle), C.int32_t(status), (*C.uint8_t)(p), C.uint64_t(len(b)))
		}
	}
	return C.int32_t(c.SetCompletionHandler(cb))
}

//export uxm_v2_set_event_handler
func uxm_v2_set_event_handler(h C.uxm_event_fn, ctx unsafe.Pointer) (result C.int32_t) {
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
			result = C.UXM_FAILED
		}
	}()
	c := v2Current()
	if c == nil {
		return C.UXM_NOT_STARTED
	}
	var cb func(uint64, uint32, []byte)
	if h != nil {
		cb = func(handle uint64, action uint32, b []byte) {
			p := C.CBytes(b)
			defer C.free(p)
			C.event_v2(h, ctx, C.uint64_t(handle), C.uint32_t(action), (*C.uint8_t)(p), C.uint64_t(len(b)))
		}
	}
	return C.int32_t(c.SetEventHandler(cb))
}

//export uxm_v2_set_dialog_handler
func uxm_v2_set_dialog_handler(h C.uxm_dialog_fn, ctx unsafe.Pointer) (result C.int32_t) {
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
			result = C.UXM_FAILED
		}
	}()
	c := v2Current()
	if c == nil {
		return C.UXM_NOT_STARTED
	}
	var cb func(uint64, uint32, []byte)
	if h != nil {
		cb = func(handle uint64, action uint32, b []byte) {
			p := C.CBytes(b)
			defer C.free(p)
			C.dialog_v2(h, ctx, C.uint64_t(handle), C.uint32_t(action), (*C.uint8_t)(p), C.uint64_t(len(b)))
		}
	}
	return C.int32_t(c.SetDialogHandler(cb))
}

//export uxm_invoke
func uxm_invoke(p *C.uxm_input_byte, n C.uint64_t, handle C.uint64_t) (result C.int32_t) {
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
			result = C.UXM_FAILED
		}
	}()
	b, ok := v2Bytes(p, n)
	if !ok {
		return C.UXM_INVALID
	}
	c := v2Current()
	if c == nil {
		return C.UXM_NOT_STARTED
	}
	return C.int32_t(c.Invoke(b, uint64(handle)))
}

//export uxm_cancel
func uxm_cancel(handle C.uint64_t) (result C.int32_t) {
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
			result = C.UXM_FAILED
		}
	}()
	c := v2Current()
	if c == nil {
		return C.UXM_OK
	}
	return C.int32_t(c.Cancel(uint64(handle)))
}

//export uxm_v2_dialog_result
func uxm_v2_dialog_result(handle C.uint64_t, p *C.uxm_input_byte, n C.uint64_t) (result C.int32_t) {
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
			result = C.UXM_FAILED
		}
	}()
	b, ok := v2Bytes(p, n)
	if !ok {
		return C.UXM_INVALID
	}
	c := v2Current()
	if c == nil {
		return C.UXM_NOT_STARTED
	}
	return C.int32_t(c.DialogResult(uint64(handle), b))
}

//export uxm_v2_shutdown
func uxm_v2_shutdown(ms C.uint32_t) (result C.int32_t) {
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
			result = C.UXM_FAILED
		}
	}()
	// Lifecycle calls have a single owner. Keep the current core visible during drain.
	v2.Lock()
	c := v2.core
	runtime := v2.runtime
	v2.Unlock()
	if c == nil {
		return C.UXM_OK
	}
	rc := c.Shutdown(time.Duration(ms) * time.Millisecond)
	v2.Lock()
	if v2.core == c {
		// The clock/FFT buffers belong to the runtime that is about to close;
		// drop them before runtime.Close() so uxm_read_clock/uxm_read_fft fall back
		// to the zero values instead of reading into a closing runtime.
		v2HostClock.Store(nil)
		v2HostFFT.Store(nil)
		closeV2Runtime(runtime)
		if err := store.Instance.Close(); err != nil && rc == nativebridge.OK {
			rc = nativebridge.Failed
		}
		v2.core = nil
		v2.runtime = nil
		v2.dispatcher = nil
		if v2.gui {
			uxm_shutdown()
			v2.gui = false
		}
	}
	v2.Unlock()
	return C.int32_t(rc)
}
func v2Buffer(out *C.uxm_buffer_t, b []byte) C.int32_t {
	if out == nil || out.abiVersion != C.UXM_ABI_VERSION || out.structSize != C.sizeof_uxm_buffer_t {
		return C.UXM_INVALID
	}
	out.length = C.uint64_t(len(b))
	if out.capacity < C.uint64_t(len(b)) {
		return C.UXM_BUFFER_TOO_SMALL
	}
	if len(b) > 0 {
		if out.data == nil {
			return C.UXM_INVALID
		}
		copy(unsafe.Slice((*byte)(unsafe.Pointer(out.data)), len(b)), b)
	}
	return C.UXM_OK
}

//export uxm_v2_instance_lock_holder
func uxm_v2_instance_lock_holder(out *C.uxm_buffer_t) (result C.int32_t) {
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
			result = C.UXM_FAILED
		}
	}()
	b := instanceLockHolderJSON()
	if b == nil {
		b = []byte("null")
	}
	return v2Buffer(out, b)
}

//export uxm_v2_catalogue
func uxm_v2_catalogue(out *C.uxm_buffer_t) (result C.int32_t) {
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
			result = C.UXM_FAILED
		}
	}()
	if v2Current() == nil {
		return C.UXM_NOT_STARTED
	}
	b, _ := json.Marshal(registry.Operations)
	return v2Buffer(out, b)
}

//export uxm_read_media
func uxm_read_media(p *C.uxm_input_byte, n C.uint64_t, out *C.uxm_buffer_t) (result C.int32_t) {
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
			result = C.UXM_FAILED
		}
	}()
	c := v2Current()
	if c == nil {
		return C.UXM_NOT_STARTED
	}
	b, ok := v2Bytes(p, n)
	body, status := readMediaBody(c, b, ok)
	if rc := v2Buffer(out, body); rc != C.UXM_OK {
		return rc
	}
	return C.int32_t(status)
}

// readMediaBody is the Go half of uxm_read_media. On success it returns the bytes
// with OK. Otherwise it returns the ApiError JSON with Failed.
func readMediaBody(c *nativebridge.Core, request []byte, valid bool) ([]byte, int32) {
	if !valid {
		raw, _ := json.Marshal(apicore.InvalidRequest().ErrorDTO())
		return raw, nativebridge.Failed
	}
	body, aerr := c.ReadMedia(context.Background(), request)
	if aerr != nil {
		raw, _ := json.Marshal(aerr.ErrorDTO())
		return raw, nativebridge.Failed
	}
	return body, nativebridge.OK
}

//export uxm_read_clock
func uxm_read_clock(out *C.uxm_clock_t) (result C.int32_t) {
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
			result = C.UXM_FAILED
		}
	}()
	if out == nil || out.abiVersion != C.UXM_ABI_VERSION || out.structSize != C.sizeof_uxm_clock_t {
		return C.UXM_INVALID
	}
	clock := v2HostClock.Load()
	if clock == nil {
		clock = &v2Clock
	}
	v := clock.Read()
	out.generation = C.uint64_t(v.Generation)
	out.sequence = C.uint64_t(v.Sequence)
	out.positionSeconds = C.double(v.Position)
	out.durationSeconds = C.double(v.Duration)
	out.rate = C.double(v.Rate)
	out.observedAtUnixNanos = C.int64_t(v.Observed)
	return C.UXM_OK
}

//export uxm_read_fft
func uxm_read_fft(out *C.uxm_fft_t) (result C.int32_t) {
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
			result = C.UXM_FAILED
		}
	}()
	if out == nil || out.abiVersion != C.UXM_ABI_VERSION || out.structSize != C.sizeof_uxm_fft_t || out.capacity > nativebridge.MaxRequestBytes || (out.capacity > 0 && out.values == nil) {
		return C.UXM_INVALID
	}
	values := unsafe.Slice((*float32)(unsafe.Pointer(out.values)), int(out.capacity))
	fft := v2HostFFT.Load()
	if fft == nil {
		fft = &v2FFT
	}
	g, n, r, rc := fft.Read(values)
	out.generation = C.uint64_t(g)
	out.length = C.uint64_t(n)
	out.rms = C.double(r)
	return C.int32_t(rc)
}

//export uxm_v2_free
func uxm_v2_free(p unsafe.Pointer) {
	defer func() {
		if v := recover(); v != nil {
			reportPanic(v)
		}
	}()
	/* Current ABI calls transfer no buffers. */
}

// v2Dialogs is the host dialog bridge. It is the platformservice presenter:
// the host answers with host paths only, as {"status":"selected","paths":[...]}
// or {"status":"cancelled"}. platformservice validates the paths and mints and
// registers every grant in the runtime's single platform service.
type v2Dialogs struct {
	core func() *nativebridge.Core
}

// Select forwards the request to the host dialog and returns the host's paths.
func (p *v2Dialogs) Select(ctx context.Context, q apitypes.FileSelectionRequest) ([]string, error) {
	raw, err := json.Marshal(apitypes.SelectLocalFilesRequest{Body: q})
	if err != nil {
		return nil, err
	}
	if p.core == nil {
		return nil, apicore.CapabilityUnavailable()
	}
	core := p.core()
	if core == nil {
		// The runtime is not up (or has already closed): there is no host
		// dialog to forward to. Fail the selection instead of panicking on
		// a nil core; platformservice turns the error into a failed result.
		return nil, apicore.CapabilityUnavailable()
	}
	result, err := core.RequestDialog(ctx, platformservice.DialogRequestID(ctx), raw)
	if err != nil {
		return nil, err
	}
	var answer struct {
		Status string   `json:"status"`
		Paths  []string `json:"paths"`
	}
	if err := json.Unmarshal(result, &answer); err != nil {
		return nil, apicore.InvalidRequest()
	}
	switch answer.Status {
	case "cancelled":
		return nil, nil
	case "selected":
		if len(answer.Paths) == 0 {
			return nil, apicore.InvalidRequest()
		}
		return answer.Paths, nil
	default:
		return nil, apicore.InvalidRequest()
	}
}
