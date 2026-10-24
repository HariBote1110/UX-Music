package main

/*
#include <mach/mach.h>
static unsigned long long current_rss(void) {
 struct mach_task_basic_info info;
 mach_msg_type_number_t count = MACH_TASK_BASIC_INFO_COUNT;
 if (task_info(mach_task_self(), MACH_TASK_BASIC_INFO, (task_info_t)&info, &count) != KERN_SUCCESS) return 0;
 return info.resident_size;
}
*/
import "C"
import (
	"encoding/json"
	"os"
	"runtime"
	"runtime/debug"
	"time"
)

func emit(v any) {
	if err := json.NewEncoder(os.Stdout).Encode(v); err != nil {
		panic(err)
	}
}
func must(err error) {
	if err != nil {
		panic(err)
	}
}
func snap(stage string) {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	emit(map[string]any{"stage": stage, "rss_bytes": uint64(C.current_rss()), "heap_alloc_bytes": m.HeapAlloc, "heap_sys_bytes": m.HeapSys, "sys_bytes": m.Sys})
}

//export Probe
func Probe(path *C.char) C.int {
	if err := readProbe(C.GoString(path)); err != nil {
		return 1
	}
	return 0
}
func main() {
	if len(os.Args) < 2 {
		return
	}
	if os.Args[1] == "cost" {
		snap("before")
		start := time.Now()
		must(writeProbe(os.Args[2]))
		emit(map[string]any{"first_ms": float64(time.Since(start).Microseconds()) / 1000})
		snap("first")
		must(writeProbe(os.Args[2]))
		var times []float64
		for i := 0; i < 100; i++ {
			start = time.Now()
			must(writeProbe(os.Args[2]))
			times = append(times, float64(time.Since(start).Microseconds())/1000)
		}
		emit(map[string]any{"subsequent_ms": times})
		snap("writes100")
		time.Sleep(10 * time.Second)
		snap("idle10s")
		debug.FreeOSMemory()
		snap("forced_gc")
		return
	}
	experiment(os.Args[1:])
}
