#ifndef UXM_ABI_H
#define UXM_ABI_H
#include <stdint.h>
#include <stddef.h>
#ifdef __cplusplus
extern "C" {
#endif
#define UXM_ABI_VERSION UINT32_C(1)
/* All output buffers belong to the caller. length is the bytes written or the
   required capacity on UXM_BUFFER_TOO_SMALL; no partial JSON is returned.
   Initialise abiVersion and structSize before each call. No Go pointer crosses
   this boundary. Structs use native alignment and fixed-width scalar fields. */
typedef struct {
    uint32_t abiVersion;
    uint32_t structSize;
    uint8_t *data;
    uint64_t capacity;
    uint64_t length;
} uxm_buffer_t;
typedef struct {
    uint32_t abiVersion;
    uint32_t structSize;
    uint64_t generation;
    uint64_t sequence;
    double positionSeconds;
    double durationSeconds;
    double rate;
    int64_t observedAtUnixNanos;
} uxm_clock_t;
typedef struct {
    uint32_t abiVersion;
    uint32_t structSize;
    uint64_t generation;
    float *values;
    uint64_t capacity;
    uint64_t length;
    double rms;
} uxm_fft_t;
typedef struct {
    uint32_t abiVersion;
    uint32_t structSize;
    uint64_t requestHandle;
    int32_t status;
    uint32_t reserved;
    const uint8_t *json;
    uint64_t length;
} uxm_completion_t;
typedef struct {
    uint32_t abiVersion;
    uint32_t structSize;
    uint64_t subscriptionHandle;
    uint32_t action;
    uint32_t reserved;
    const uint8_t *json;
    uint64_t length;
} uxm_event_t;
typedef struct {
    uint32_t abiVersion;
    uint32_t structSize;
    uint64_t requestHandle;
    uint32_t action;
    uint32_t reserved;
    const uint8_t *json;
    uint64_t length;
} uxm_dialog_t;
typedef void (*uxm_completion_fn)(const uxm_completion_t *completion, void *context);
typedef void (*uxm_event_fn)(const uxm_event_t *event, void *context);
typedef void (*uxm_dialog_fn)(const uxm_dialog_t *dialog, void *context);
enum {
    UXM_OK = 0, UXM_FAILED = 1, UXM_CANCELLED = 2,
    UXM_NOT_STARTED = -1, UXM_SHUTTING_DOWN = -2, UXM_RATE_LIMITED = -3,
    UXM_INVALID = -4, UXM_TIMED_OUT = -5, UXM_BUFFER_TOO_SMALL = -6
};
enum { UXM_DIALOG_OPEN = 1, UXM_DIALOG_CLOSE = 2 };
enum { UXM_EVENT_DATA = 1, UXM_EVENT_CLOSED = 2 };
uint32_t uxm_abi_version(void);
int32_t uxm_start_gui(const uint8_t *configuration, uint64_t length);
int32_t uxm_run_headless(const uint8_t *configuration, uint64_t length);
int32_t uxm_instance_lock_holder(uxm_buffer_t *result);
/* Asynchronous JSON operations only. requestHandle is caller-assigned, unique
   while in flight, and maps to the JSON requestId. Acceptance returns UXM_OK;
   every accepted request completes once, including cancellation. Callbacks run
   on one serial delivery queue; copy callback buffers before returning and move
   UI work to the main actor. No synchronous invocation from that queue. */
int32_t uxm_set_completion_handler(uxm_completion_fn handler, void *context);
int32_t uxm_invoke(const uint8_t *requestJson, uint64_t length, uint64_t requestHandle);
int32_t uxm_cancel(uint64_t requestHandle);
/* subscriptionHandle is the initiating subscription requestHandle. DATA carries
   an EventEnvelope. CLOSED ends that subscription and carries an optional
   FailureResponse; a receiver must recover even when no final event arrived. */
int32_t uxm_set_event_handler(uxm_event_fn handler, void *context);
int32_t uxm_set_dialog_handler(uxm_dialog_fn handler, void *context);
/* Dialog answers carry host paths, never grants. resultJson is one of
   {"status":"selected","paths":["/absolute/path", ...]} or {"status":"cancelled"}.
   Selected paths must be absolute and non-empty; platformservice mints and
   registers every grant. An answer after cancellation or timeout is rejected. */
int32_t uxm_dialog_result(uint64_t requestHandle, const uint8_t *resultJson, uint64_t length);
/* Soft timeout: reject new calls, cancel contexts, close dialogs, drain all
   callbacks, unregister handlers, then return UXM_TIMED_OUT if the deadline was
   exceeded. No callback occurs after return. Never call from a callback. */
int32_t uxm_shutdown(uint32_t timeoutMilliseconds);
/* A coherent seqlock snapshot from one generation; sequence is even. */
int32_t uxm_read_clock(uxm_clock_t *result);
int32_t uxm_read_fft(uxm_fft_t *result);
int32_t uxm_catalogue(uxm_buffer_t *result);
/* Synchronous readMedia for the native byte adapter. requestJson is a
   ReadMediaRequest (path, query.lease, headers.Range). It runs as the local
   bridge principal. On success result holds the whole rendition, or the single
   requested range. On failure it returns non-zero and result holds an ApiError
   JSON. A response above 32 MiB fails with payload_too_large; fetch a range. */
int32_t uxm_read_media(const uint8_t *requestJson, uint64_t length, uxm_buffer_t *result);
/* Only for a buffer explicitly transferred by a future ABI extension; never
   pass a caller-owned buffer or callback storage. Current calls transfer none. */
void uxm_free(void *transferredBuffer);
#ifdef __cplusplus
}
#endif
#endif
