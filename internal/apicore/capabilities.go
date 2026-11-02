package apicore

import (
	"slices"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
)

type CapabilityProvider interface {
	OperationAvailability(opID string) (available bool, reason string)
	Limits() apitypes.Limits
}

func capabilityError(reason, required string) *APIError {
	e := CapabilityUnavailable()
	e.RequiredCapability = required
	details := apitypes.CapabilityErrorDetails{Kind: "capability", Reason: reason}
	if required != "" {
		details.RequiredCapability = &required
	}
	e.Details = details
	return e
}

func (d *Dispatcher) availability(op operation, h Handler, provider CapabilityProvider) *APIError {
	if d.options.Headless && op.GUIOnly {
		required := "platform.gui"
		if len(op.Capabilities) > 0 {
			required = op.Capabilities[0]
		}
		return capabilityError("headless", required)
	}
	if provider != nil {
		if available, reason := provider.OperationAvailability(op.ID); !available {
			return capabilityError(reason, "")
		}
	}
	if h == nil {
		return capabilityError("notImplemented", "")
	}
	return nil
}

// BuildCapabilities filters operations using the same transport and scope rules as Invoke.
// Providers must be safe for concurrent use, as they are also consulted by Invoke.
func BuildCapabilities(d *Dispatcher, provider CapabilityProvider, revision string, caller Request) apitypes.Capabilities {
	if provider == nil {
		provider = d.options.Capabilities
	}
	result := apitypes.Capabilities{Revision: revision, Operations: []apitypes.OperationAvailability{}}
	if provider != nil {
		result.Limits = provider.Limits()
	}
	for _, entry := range registry.Operations {
		op := d.operations[entry.ID]
		if !slices.Contains(op.Transports, caller.Transport) || authorise(caller.Principal, op) != nil {
			continue
		}
		d.mu.Lock()
		h := d.handlers[op.ID]
		d.mu.Unlock()
		err := d.availability(op, h, provider)
		item := apitypes.OperationAvailability{OperationId: apitypes.OperationId(op.ID), Available: err == nil}
		if err != nil {
			dto := err.ErrorDTO()
			item.UnavailableReason = &dto
		}
		result.Operations = append(result.Operations, item)
	}
	return result
}
