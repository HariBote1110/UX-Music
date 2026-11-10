package pairingservice

import (
	"context"
	"crypto/subtle"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/devicekey"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func (s *Service) Verify(ctx context.Context, token string) (apicore.Principal, error) {
	s.verifierMu.Lock()
	defer s.verifierMu.Unlock()
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return apicore.Principal{}, failure(e)
	}
	defer snap.Close()
	if s.indexRevision != snap.Revision() {
		records, e := all[api.CredentialRecord](snap, storage.Credentials)
		if e != nil {
			return apicore.Principal{}, e
		}
		index := make(map[string]api.CredentialRecord, len(records))
		for _, record := range records {
			if _, exists := index[record.TokenHash]; exists {
				return apicore.Principal{}, apicore.InternalError()
			}
			index[record.TokenHash] = record
		}
		s.credentialIndex = index
		s.indexRevision = snap.Revision()
	}
	hash := hashBytes([]byte(token))
	found, exists := s.credentialIndex[hash]
	if subtle.ConstantTimeCompare([]byte(hash), []byte(found.TokenHash)) != 1 || token == "" || !exists || found.RevokedAt != nil || found.NeedsPairing {
		return apicore.Principal{}, apicore.Unauthenticated()
	}
	if !s.options.Clock().Before(found.ExpiresAt) {
		return apicore.Principal{}, apicore.CredentialExpired()
	}
	p := apicore.DevicePrincipal(found.DeviceId, scopes(found.Scopes))
	p.CredentialGeneration = found.CredentialGeneration
	return p, nil
}
func (s *Service) RotateCredential(ctx context.Context, c application.Caller, r api.RotateCredentialRequest) (api.DeviceCredential, error) {
	if c.Principal.Kind != apicore.Device || c.Principal.DeviceID == "" {
		return api.DeviceCredential{}, apicore.PermissionDenied()
	}
	if !validToken(r.Body.ReplacementToken) || r.Body.ExpectedGeneration == "" {
		return api.DeviceCredential{}, apicore.InvalidRequest()
	}
	return mutate(ctx, s, c, "rotateCredential", r, func(snap repository.Snapshot, revision string, tx *transaction) (api.DeviceCredential, error) {
		record, ok, e := read[api.CredentialRecord](snap, storage.Credentials, c.Principal.DeviceID)
		if e != nil {
			return api.DeviceCredential{}, e
		}
		if !ok || record.RevokedAt != nil || record.NeedsPairing {
			return api.DeviceCredential{}, apicore.Unauthenticated()
		}
		if record.CredentialGeneration != r.Body.ExpectedGeneration {
			return api.DeviceCredential{}, conflict(record.CredentialGeneration)
		}
		if c.Principal.CredentialGeneration != record.CredentialGeneration {
			return api.DeviceCredential{}, apicore.Unauthenticated()
		}
		if !s.options.Clock().Before(record.ExpiresAt) {
			return api.DeviceCredential{}, apicore.CredentialExpired()
		}
		records, e := all[api.CredentialRecord](snap, storage.Credentials)
		if e != nil {
			return api.DeviceCredential{}, e
		}
		hash := hashBytes([]byte(r.Body.ReplacementToken))
		for _, other := range records {
			if subtle.ConstantTimeCompare([]byte(hash), []byte(other.TokenHash)) == 1 {
				return api.DeviceCredential{}, apicore.InvalidRequest()
			}
		}
		record.CredentialGeneration, e = next(record.CredentialGeneration)
		if e != nil {
			return api.DeviceCredential{}, e
		}
		record.TokenHash = hash
		record.CreatedAt = s.options.Clock().UTC()
		record.ExpiresAt = record.CreatedAt.Add(365 * 24 * time.Hour)
		record.SecretRef = "none"
		put(&tx.CommitRequest, storage.Credentials, record.DeviceId, record)
		device, ok, e := read[api.Device](snap, storage.Devices, record.DeviceId)
		if e != nil {
			return api.DeviceCredential{}, e
		}
		if ok {
			device.CredentialExpiresAt = record.ExpiresAt
			device.Revision = revision
			put(&tx.CommitRequest, storage.Devices, device.DeviceId, device)
		}
		return credentialDTO(record), nil
	})
}
func (s *Service) RevokeDevice(ctx context.Context, c application.Caller, r api.RevokeDeviceRequest) (api.MutationReceipt, error) {
	if e := local(c, "devices.manage"); e != nil {
		return api.MutationReceipt{}, e
	}
	if r.Path.Id == "" || r.Path.Id != r.Body.Id {
		return api.MutationReceipt{}, apicore.InvalidRequest()
	}
	return mutate(ctx, s, c, "revokeDevice", r, func(snap repository.Snapshot, revision string, tx *transaction) (api.MutationReceipt, error) {
		key, found, e := devicekey.Resolve(r.Path.Id, func(candidate string) (bool, error) {
			_, hasCredential, e := read[api.CredentialRecord](snap, storage.Credentials, candidate)
			if e != nil || hasCredential {
				return hasCredential, e
			}
			_, hasDevice, e := read[api.Device](snap, storage.Devices, candidate)
			return hasDevice, e
		})
		if e != nil {
			return api.MutationReceipt{}, e
		}
		if !found {
			return api.MutationReceipt{}, apicore.NotFound()
		}
		record, hasCredential, e := read[api.CredentialRecord](snap, storage.Credentials, key)
		if e != nil {
			return api.MutationReceipt{}, e
		}
		device, hasDevice, e := read[api.Device](snap, storage.Devices, key)
		if e != nil {
			return api.MutationReceipt{}, e
		}
		if !hasCredential && !hasDevice {
			return api.MutationReceipt{}, apicore.NotFound()
		}
		now := s.options.Clock().UTC()
		changed := false
		if hasCredential && record.RevokedAt == nil {
			record.RevokedAt = &now
			put(&tx.CommitRequest, storage.Credentials, key, record)
			changed = true
		}
		if hasDevice && device.RevokedAt == nil {
			device.RevokedAt = &now
			device.Revision = revision
			put(&tx.CommitRequest, storage.Devices, key, device)
			changed = true
		}
		if changed && s.options.Revoker != nil {
			tx.after = func() { s.options.Revoker.RevokeDevice(key) }
		}
		return api.MutationReceipt{RequestId: c.RequestID, AcceptedRevision: revision, CommitId: "pairing_" + revision}, nil
	})
}
