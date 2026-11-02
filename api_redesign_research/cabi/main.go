package main

/*
#include <stdlib.h>
#include "abi_types.h"
static inline void complete(uxm_completion_fn cb, uint64_t h, int32_t s, const char *b, size_t n, void *ctx) {cb(h,s,b,n,ctx);}
*/
import "C"

import (
	"time"
	"unsafe"
)

var bridge = newPool(8, 64)
var playback seqClock

func main() {}

//export uxm_abi_version
func uxm_abi_version() C.uint32_t { return 1 }

//export uxm_start
func uxm_start() C.int32_t { return C.int32_t(bridge.start()) }

//export uxm_invoke
func uxm_invoke(request *C.uxm_request_char, n C.size_t, h C.uint64_t, cb C.uxm_completion_fn, ctx unsafe.Pointer) C.int32_t {
	// A one MiB admission limit also bounds each accepted request's memory.
	if request == nil || cb == nil || n == 0 || n > 1<<20 {
		return C.int32_t(invalid)
	}
	data := C.GoBytes(unsafe.Pointer(request), C.int(n))
	return C.int32_t(bridge.invoke(data, uint64(h), func(handle uint64, status int32, b []byte) {
		buffer := C.CBytes(b)
		defer C.free(buffer)
		C.complete(cb, C.uint64_t(handle), C.int32_t(status), (*C.char)(buffer), C.size_t(len(b)), ctx)
	}))
}

//export uxm_cancel
func uxm_cancel(h C.uint64_t) C.int32_t { return C.int32_t(bridge.cancel(uint64(h))) }

//export uxm_shutdown
func uxm_shutdown(ms C.int32_t) C.int32_t {
	if ms < 0 {
		return C.int32_t(invalid)
	}
	return C.int32_t(bridge.shutdown(time.Duration(ms) * time.Millisecond))
}

//export uxm_read_clock
func uxm_read_clock(out *C.uxm_clock_t) C.int32_t {
	if out == nil {
		return C.int32_t(invalid)
	}
	v := playback.read()
	*out = C.uxm_clock_t{abi_version: 1, state: C.uint32_t(v.State), generation: C.uint64_t(v.Generation), sequence: C.uint64_t(v.Sequence), position_seconds: C.double(v.Position), duration_seconds: C.double(v.Duration), rate: C.double(v.Rate), observed_at_unix_nanos: C.int64_t(v.Observed)}
	return 0
}
func cLayout() map[string]uint64 {
	var c C.uxm_clock_t
	return map[string]uint64{
		"size": uint64(unsafe.Sizeof(c)), "alignment": uint64(unsafe.Alignof(c)),
		"abi_version": uint64(unsafe.Offsetof(c.abi_version)), "state": uint64(unsafe.Offsetof(c.state)),
		"generation": uint64(unsafe.Offsetof(c.generation)), "sequence": uint64(unsafe.Offsetof(c.sequence)),
		"position_seconds": uint64(unsafe.Offsetof(c.position_seconds)), "duration_seconds": uint64(unsafe.Offsetof(c.duration_seconds)),
		"rate": uint64(unsafe.Offsetof(c.rate)), "observed_at_unix_nanos": uint64(unsafe.Offsetof(c.observed_at_unix_nanos)),
	}
}
