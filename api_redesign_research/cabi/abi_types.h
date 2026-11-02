#ifndef UXM_SPIKE_TYPES_H
#define UXM_SPIKE_TYPES_H
#include <stdint.h>
#include <stddef.h>
typedef const char uxm_request_char;
typedef void (*uxm_completion_fn)(uint64_t handle, int32_t status, const char *json, size_t len, void *ctx);
typedef struct {
 uint32_t abi_version;
 uint32_t state;
 uint64_t generation;
 uint64_t sequence;
 double position_seconds;
 double duration_seconds;
 double rate;
 int64_t observed_at_unix_nanos;
} uxm_clock_t;
enum {
 UXM_OK=0, UXM_FAILED=1, UXM_CANCELLED=2,
 UXM_NOT_STARTED=-1, UXM_SHUTTING_DOWN=-2, UXM_RATE_LIMITED=-3,
 UXM_INVALID=-4, UXM_TIMED_OUT=-5
};
#endif
