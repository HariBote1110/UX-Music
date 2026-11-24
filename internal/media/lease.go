package media

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/url"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/apihttp"
	"ux-music-sidecar/internal/storage"
)

type lease struct {
	value     api.MediaLease
	principal apicore.Principal
	secret    string
	done      chan struct{}
	stopped   bool
	revoked   bool
	timer     *time.Timer
	order     uint64
}

// stopLocked is called only while leasesMu is held.
func (l *lease) stopLocked() {
	if !l.stopped {
		close(l.done)
		l.stopped = true
	}
	if l.timer != nil {
		l.timer.Stop()
	}
}
func (s *Service) sweepLocked() {
	now := s.options.Clock()
	for id, l := range s.leases {
		if !now.Before(l.value.ExpiresAt) {
			l.stopLocked()
		}
		if !now.Before(l.value.ExpiresAt.Add(s.options.LeaseTTL)) {
			delete(s.secrets, l.secret)
			delete(s.leases, id)
		}
	}
}
func (s *Service) checkRenewal(id string, p apicore.Principal, asset, etag string) error {
	s.leasesMu.Lock()
	defer s.leasesMu.Unlock()
	s.sweepLocked()
	return s.checkRenewalLocked(id, p, asset, etag)
}
func (s *Service) checkRenewalLocked(id string, p apicore.Principal, asset, etag string) error {
	l, ok := s.leases[id]
	if !ok {
		return apicore.NotFound()
	}
	if l.revoked || p.DeviceID != l.value.SubjectDeviceId || p.CredentialGeneration != l.value.CredentialGeneration {
		return apicore.PermissionDenied()
	}
	if asset != "" && (asset != l.value.AssetId || etag != l.value.Etag) {
		return apicore.InvalidRequest()
	}
	return nil
}
func (s *Service) issue(p apicore.Principal, a api.Asset, renewID *api.LeaseId) (api.MediaLease, error) {
	return s.issueProfile(p, a, "original", renewID)
}
func (s *Service) issueProfile(p apicore.Principal, a api.Asset, profile string, renewID *api.LeaseId) (api.MediaLease, error) {
	s.leasesMu.Lock()
	defer s.leasesMu.Unlock()
	s.sweepLocked()
	if renewID != nil {
		if s.leases[*renewID] != nil && s.leases[*renewID].value.RenditionId != profile {
			return api.MediaLease{}, apicore.InvalidRequest()
		}
		if e := s.checkRenewalLocked(*renewID, p, a.AssetId, `"`+a.Sha256+`"`); e != nil {
			return api.MediaLease{}, e
		}
	}
	// The injected entropy source is serialised too, so deterministic readers are safe.
	var entropy [48]byte
	if _, e := io.ReadFull(s.options.SecretSource, entropy[:]); e != nil {
		return api.MediaLease{}, e
	}
	id := "lse_" + base64.RawURLEncoding.EncodeToString(entropy[:16])
	secret := base64.RawURLEncoding.EncodeToString(entropy[16:])
	if s.leases[id] != nil || s.secrets[secret] != nil {
		return api.MediaLease{}, apicore.InternalError()
	}
	count := 0
	var oldest *lease
	for _, l := range s.leases {
		if l.value.SubjectDeviceId == p.DeviceID {
			count++
			if oldest == nil || l.order < oldest.order {
				oldest = l
			}
		}
	}
	if count >= 64 {
		oldest.stopLocked()
		delete(s.leases, oldest.value.LeaseId)
		delete(s.secrets, oldest.secret)
	}
	v := api.MediaLease{LeaseId: id, AssetId: a.AssetId, RenditionId: profile, SubjectDeviceId: p.DeviceID, CredentialGeneration: p.CredentialGeneration, ExpiresAt: s.options.Clock().Add(s.options.LeaseTTL), TtlSeconds: api.MediaLeaseTtlSeconds(s.options.LeaseTTL / time.Second), Renewable: true, Etag: `"` + a.Sha256 + `"`, Url: "/v1/assets/" + url.PathEscape(a.AssetId) + "/renditions/" + url.PathEscape(profile) + "?lease=" + secret}
	// Retain an immutable principal; callers may reuse or mutate their scope map.
	scopes := apicore.ScopeSet{}
	for k := range p.Scopes {
		scopes[k] = struct{}{}
	}
	p.Scopes = scopes
	s.serial++
	l := &lease{value: v, principal: p, secret: secret, done: make(chan struct{}), order: s.serial}
	s.leases[id] = l
	s.secrets[secret] = l
	l.timer = time.AfterFunc(s.options.LeaseTTL, func() { s.leasesMu.Lock(); defer s.leasesMu.Unlock(); l.stopLocked() })
	return v, nil
}
func (s *Service) VerifyLease(ctx context.Context, secret string, req *apicore.Request) (apihttp.LeaseGrant, error) {
	in, e := decodePath(req)
	if e != nil {
		return apihttp.LeaseGrant{}, e
	}
	p := req.Principal
	if p.Kind == apicore.Local {
		p, e = s.subject(ctx, p)
		if e != nil {
			return apihttp.LeaseGrant{}, e
		}
	}
	s.leasesMu.Lock()
	defer s.leasesMu.Unlock()
	s.sweepLocked()
	l := s.secrets[secret]
	if l == nil {
		return apihttp.LeaseGrant{}, apicore.Unauthenticated()
	}
	if l.revoked {
		return apihttp.LeaseGrant{}, apicore.Unauthenticated()
	}
	if !s.options.Clock().Before(l.value.ExpiresAt) {
		return apihttp.LeaseGrant{}, apicore.CredentialExpired()
	}
	if in.Path.Id != l.value.AssetId || in.Path.RenditionId != l.value.RenditionId {
		return apihttp.LeaseGrant{}, apicore.PermissionDenied()
	}
	if p.Kind == apicore.Device || p.Kind == apicore.Local {
		if p.DeviceID != l.value.SubjectDeviceId || (p.CredentialGeneration != "" && p.CredentialGeneration != l.value.CredentialGeneration) {
			return apihttp.LeaseGrant{}, apicore.PermissionDenied()
		}
	}
	principal := l.principal
	principal.Scopes = apicore.ScopeSet{}
	for k := range l.principal.Scopes {
		principal.Scopes[k] = struct{}{}
	}
	return apihttp.LeaseGrant{Principal: principal, ExpiresAt: l.value.ExpiresAt, Done: l.done}, nil
}

// RevokeSubject interrupts every active transfer for a device immediately.
func (s *Service) RevokeSubject(deviceID string) { s.revoke(deviceID, "") }

// RevokeGeneration interrupts leases issued under the replaced credential.
func (s *Service) RevokeGeneration(deviceID, generation string) { s.revoke(deviceID, generation) }
func (s *Service) revoke(deviceID, generation string) {
	s.leasesMu.Lock()
	defer s.leasesMu.Unlock()
	s.sweepLocked()
	for _, l := range s.leases {
		if l.value.SubjectDeviceId == deviceID && (generation == "" || l.value.CredentialGeneration == generation) {
			l.revoked = true
			l.stopLocked()
		}
	}
}

// ActiveLease reports live leases for cache eviction under the shared guard.
// The rendition lookup runs outside leasesMu: it performs storage and
// transcoder I/O that must not block verify, issue, renew or revoke. A lookup
// that fails cannot rule the lease out, so it counts as active — eviction is
// retried later, while evicting a live derivative is not recoverable.
func (s *Service) ActiveLease(assetID string) bool {
	s.leasesMu.Lock()
	s.sweepLocked()
	now := s.options.Clock()
	type candidate struct{ assetID, renditionID string }
	var candidates []candidate
	for _, l := range s.leases {
		if l.revoked || !now.Before(l.value.ExpiresAt) {
			continue
		}
		if l.value.AssetId == assetID {
			s.leasesMu.Unlock()
			return true
		}
		if l.value.RenditionId != "original" && s.options.Transcoder != nil {
			candidates = append(candidates, candidate{l.value.AssetId, l.value.RenditionId})
		}
	}
	transcoder := s.options.Transcoder
	s.leasesMu.Unlock()
	for _, c := range candidates {
		var source api.Asset
		if e := s.get(context.Background(), storage.Assets, c.assetID, &source); e != nil {
			if isNotFound(e) {
				continue
			}
			return true
		}
		a, e := transcoder.Cached(context.Background(), source, c.renditionID)
		if e != nil {
			if isNotFound(e) {
				continue
			}
			return true
		}
		if a.AssetId == assetID {
			return true
		}
	}
	return false
}

// isNotFound reports whether e is the contract's not_found error, as opposed
// to a storage failure that leaves the question open.
func isNotFound(e error) bool {
	var apiErr *apicore.APIError
	return errors.As(e, &apiErr) && apiErr.Code == "not_found"
}
