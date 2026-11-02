package apicore

import "ux-music-sidecar/api/generated/registry"

type PrincipalKind string

const (
	Anonymous PrincipalKind = "anonymous"
	Device    PrincipalKind = "device"
	Local     PrincipalKind = "local"
)

type ScopeSet map[string]struct{}

func (s ScopeSet) Has(scope string) bool { _, ok := s[scope]; return ok }

type Principal struct {
	Kind                 PrincipalKind
	DeviceID             string
	Scopes               ScopeSet
	CredentialGeneration string
}

func LocalPrincipal() Principal {
	scopes := ScopeSet{"local": {}, "devices.manage": {}}
	c, err := loadContract()
	if err == nil {
		for _, scope := range c.features {
			scopes[scope] = struct{}{}
		}
	}
	return Principal{Kind: Local, Scopes: scopes}
}

func DevicePrincipal(id string, grantedScopes ScopeSet) Principal {
	scopes := ScopeSet{}
	for scope := range grantedScopes {
		if scope != "local" && scope != "devices.manage" {
			scopes[scope] = struct{}{}
		}
	}
	return Principal{Kind: Device, DeviceID: id, Scopes: scopes}
}

func DefaultDeviceGrant() ScopeSet {
	scopes := ScopeSet{}
	for _, scope := range registry.DefaultDeviceScopes {
		if scope != "local" && scope != "devices.manage" {
			scopes[scope] = struct{}{}
		}
	}
	return scopes
}

func authorise(p Principal, op operation) *APIError {
	authenticated := p.Kind == Device || p.Kind == Local
	featureCount, granted := 0, 0
	for _, scope := range op.Scopes {
		switch scope {
		case "public":
		case "authenticated":
			if !authenticated {
				return Unauthenticated()
			}
		case "local", "devices.manage":
			if !authenticated {
				return Unauthenticated()
			}
			if p.Kind != Local {
				return PermissionDenied()
			}
		default:
			featureCount++
			if p.Scopes.Has(scope) {
				granted++
			}
		}
	}
	if featureCount > 0 && (granted == 0 || (!op.anyScope && granted != featureCount)) {
		if !authenticated {
			return Unauthenticated()
		}
		return PermissionDenied()
	}
	// Anonymous principals cannot acquire feature access through a forged scope set.
	if featureCount > 0 && !authenticated {
		return Unauthenticated()
	}
	return nil
}
