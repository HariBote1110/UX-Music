#ifndef UXCORE_H
#define UXCORE_H
#include <stdint.h>
typedef void (*uxm_event_handler_t)(const char *name, const char *data_json);
typedef void (*uxm_dialog_handler_t)(uint64_t dialog_id, const char *kind, const char *opts_json);
typedef void (*uxm_async_handler_t)(uint64_t request_id, const char *response_json);
typedef struct { double position; double duration; int32_t playing; int32_t paused; int32_t live; uint64_t generation; } uxm_audio_snapshot_t;
// Start results: 0 = success, 1 = other failure, 2 = instance lock conflict.
int32_t uxm_start_gui(void);
int32_t uxm_run_headless(void);
// Returns holder JSON, or NULL if unavailable. Free with uxm_free.
char *uxm_instance_lock_holder(void);
void uxm_shutdown(void);
char *uxm_call(const char *method, const char *args_json);
void uxm_call_async(uint64_t request_id, const char *method, const char *args_json);
void uxm_set_async_handler(uxm_async_handler_t handler);
void uxm_set_event_handler(uxm_event_handler_t handler);
void uxm_set_dialog_handler(uxm_dialog_handler_t handler);
void uxm_dialog_result(uint64_t dialog_id, const char *result_json);
int32_t uxm_audio_snapshot(uxm_audio_snapshot_t *out);
int32_t uxm_audio_fft(uint8_t *out, int32_t capacity);
char *uxm_catalogue(void);
void uxm_free(char *p);
#endif
