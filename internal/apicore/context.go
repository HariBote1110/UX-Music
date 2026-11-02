package apicore

import (
	"context"
	"encoding/json"
	"time"

	"ux-music-sidecar/api/generated/registry"
)

type flight struct{ cancel context.CancelFunc }

// Cancel only cancels the request context. Accepted jobs have separate lifetimes.
func (d *Dispatcher) Cancel(requestID string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	f, ok := d.inFlight[requestID]
	if !ok {
		return false
	}
	f.cancel()
	return true
}

func (d *Dispatcher) callDuration(op operation, value any) time.Duration {
	switch op.CallClass {
	case registry.Subscription, registry.Transfer:
		return 0
	case registry.UserInteraction:
		duration := 5 * time.Minute
		if input, ok := value.(map[string]any); ok {
			if body, ok := input["body"].(map[string]any); ok {
				if number, ok := body["timeoutMilliseconds"].(json.Number); ok {
					if milliseconds, err := number.Float64(); err == nil {
						if milliseconds > float64((15*time.Minute)/time.Millisecond) {
							return 15 * time.Minute
						}
						duration = time.Duration(milliseconds * float64(time.Millisecond))
					}
				}
			}
		}
		return duration
	default:
		return op.deadline
	}
}
