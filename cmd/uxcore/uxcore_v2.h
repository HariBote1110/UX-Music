#ifndef UXCORE_V2_H
#define UXCORE_V2_H
/* Phase 4 retains the legacy signatures at their original symbol names. */
#define uxm_start_gui uxm_v2_start_gui
#define uxm_run_headless uxm_v2_run_headless
#define uxm_instance_lock_holder uxm_v2_instance_lock_holder
#define uxm_set_event_handler uxm_v2_set_event_handler
#define uxm_set_dialog_handler uxm_v2_set_dialog_handler
#define uxm_dialog_result uxm_v2_dialog_result
#define uxm_shutdown uxm_v2_shutdown
#define uxm_catalogue uxm_v2_catalogue
#define uxm_free uxm_v2_free
#include "uxm_abi.h"
#undef uxm_start_gui
#undef uxm_run_headless
#undef uxm_instance_lock_holder
#undef uxm_set_event_handler
#undef uxm_set_dialog_handler
#undef uxm_dialog_result
#undef uxm_shutdown
#undef uxm_catalogue
#undef uxm_free
#endif
