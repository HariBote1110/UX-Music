package playback

import (
	"context"
	"strings"

	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
)

// hostDeviceOutputPrefix starts the outputId of a physical host output device.
const hostDeviceOutputPrefix = "hostDevice/"

// hostDeviceNamesOf splits a device fingerprint into distinct device names,
// keeping the first occurrence of each name.
func hostDeviceNamesOf(fingerprint string) []string {
	var names []string
	seen := map[string]bool{}
	for _, name := range strings.Split(fingerprint, "\x00") {
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
	}
	return names
}

// hostDeviceListed reports whether the last committed observation lists a device with this name.
func (c *Core) hostDeviceListed(name string) bool {
	c.hostDevicesMu.RLock()
	defer c.hostDevicesMu.RUnlock()
	for _, n := range c.hostDeviceNames {
		if n == name {
			return true
		}
	}
	return false
}

func (c *Core) hostDeviceNamesSnapshot() []string {
	c.hostDevicesMu.RLock()
	defer c.hostDevicesMu.RUnlock()
	return append([]string(nil), c.hostDeviceNames...)
}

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
	// Publish the new device list before the commit delivers outputs.changed,
	// so a listener reacting to the new revision never reads the stale list.
	// The list is rolled back if the commit fails.
	c.hostDevicesMu.Lock()
	previousNames := c.hostDeviceNames
	c.hostDeviceNames = hostDeviceNamesOf(state.DeviceFingerprint)
	c.hostDevicesMu.Unlock()
	_, err := mutate(ctx, c, caller, "observeHostOutputs", "", "", "", false, func(t *transaction) (bool, error) {
		t.topics["outputs"] = true
		return true, nil
	})
	if err != nil {
		c.hostDevicesMu.Lock()
		c.hostDeviceNames = previousNames
		c.hostDevicesMu.Unlock()
		return err
	}
	c.hostOutputs = state
	c.hostOutputsSeen = true
	return nil
}
