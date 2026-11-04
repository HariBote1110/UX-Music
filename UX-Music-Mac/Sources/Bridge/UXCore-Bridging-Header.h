// The legacy ABI (uxm_call and friends) still serves every feature that has not moved to the contract.
#include "../../../cmd/uxcore/uxcore.h"
// The contract ABI (uxm_invoke, completions, subscriptions, clock). Its names that collide with the legacy ones
// are exported as uxm_v2_*; see cmd/uxcore/uxcore_v2.h.
#include "../../../cmd/uxcore/uxcore_v2.h"
