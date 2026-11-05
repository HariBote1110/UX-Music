package playback

import (
	"context"

	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
)

// HostOutputState is the host audio observation that the outputs read model
// depends on: the physical device list, the system default output name, and
// whether the host output is available. Clients see only the abstract
// hostAudio output, so these values are never exposed directly.
type HostOutputState struct {
	DeviceFingerprint string
	DefaultName       string
	Available         bool
}

// ObserveHostOutputs records a host audio observation from the host executor.
// A state equal to the last observed one commits nothing and publishes nothing.
// A different state (or the first observation) commits once through the
// transaction path, which publishes exactly one outputs.changed carrying the
// new repository revision.
func (c *Core) ObserveHostOutputs(ctx context.Context, state HostOutputState) error {
	c.hostOutputsMu.Lock()
	defer c.hostOutputsMu.Unlock()
	if c.hostOutputsSeen && c.hostOutputs == state {
		return nil
	}
	caller := application.Caller{Principal: apicore.LocalPrincipal(), RequestID: c.id("hostOutputs")}
	_, err := mutate(ctx, c, caller, "observeHostOutputs", "", "", "", false, func(t *transaction) (bool, error) {
		t.topics["outputs"] = true
		return true, nil
	})
	if err != nil {
		return err
	}
	c.hostOutputs = state
	c.hostOutputsSeen = true
	return nil
}
