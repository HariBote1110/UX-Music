#ifndef UXM_SPIKE_H
#define UXM_SPIKE_H
#include "abi_types.h"
#ifdef __cplusplus
extern "C" {
#endif
uint32_t uxm_abi_version(void);
int32_t uxm_start(void);
int32_t uxm_invoke(const char *request_json, size_t len, uint64_t handle, uxm_completion_fn cb, void *ctx);
int32_t uxm_cancel(uint64_t handle);
/* Soft timeout: always drains callbacks before returning, even on UXM_TIMED_OUT.
   Never call shutdown synchronously from a completion callback. */
int32_t uxm_shutdown(int32_t timeout_ms);
int32_t uxm_read_clock(uxm_clock_t *out);
#ifdef __cplusplus
}
#endif
#endif
