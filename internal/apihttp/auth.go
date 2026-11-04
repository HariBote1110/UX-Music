package apihttp

import (
	"context"
	"net/http"
	"strings"
	"time"

	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
)

type CredentialVerifier interface {
	Verify(context.Context, string) (apicore.Principal, error)
}

// LeaseGrant binds authentication to resource verification and active expiry.
// Done must close when the lease is revoked; a nil channel disables that signal.
type LeaseGrant struct {
	Principal apicore.Principal
	ExpiresAt time.Time
	Done      <-chan struct{}
}
type LeaseVerifier interface {
	VerifyLease(context.Context, string, *apicore.Request) (LeaseGrant, error)
}

func (h *Router) principal(ctx context.Context, r *http.Request, req *apicore.Request, op route) (LeaseGrant, *apicore.APIError) {
	if op.lease && r.URL.Query().Has("lease") {
		if h.options.Leases == nil {
			return LeaseGrant{}, apicore.Unauthenticated()
		}
		grant, e := h.options.Leases.VerifyLease(ctx, r.URL.Query().Get("lease"), req)
		if e != nil {
			return LeaseGrant{}, apiError(e)
		}
		if grant.Principal.Kind == apicore.Local {
			generation := grant.Principal.CredentialGeneration
			grant.Principal = apicore.DevicePrincipal(grant.Principal.DeviceID, apicore.ScopeSet{"media.read": {}})
			grant.Principal.CredentialGeneration = generation
		}
		if grant.Principal.Kind != apicore.Device {
			return LeaseGrant{}, apicore.Unauthenticated()
		}
		grant.Principal = cleanDevice(grant.Principal)
		return grant, nil
	}
	if h.transport == registry.Bridge {
		return LeaseGrant{Principal: apicore.LocalPrincipal()}, nil
	}
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") && h.options.Verifier != nil {
		p, e := h.options.Verifier.Verify(ctx, parts[1])
		if e != nil {
			a := apiError(e)
			if a.Code == "credential_expired" {
				return LeaseGrant{}, a
			}
		} else if p.Kind == apicore.Device {
			return LeaseGrant{Principal: cleanDevice(p)}, nil
		}
	}
	return LeaseGrant{Principal: apicore.Principal{Kind: apicore.Anonymous}}, nil
}
func cleanDevice(p apicore.Principal) apicore.Principal {
	result := apicore.DevicePrincipal(p.DeviceID, p.Scopes)
	result.CredentialGeneration = p.CredentialGeneration
	return result
}
