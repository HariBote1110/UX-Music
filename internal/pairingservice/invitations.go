package pairingservice

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func validCandidate(c api.DeviceCandidate) bool {
	if c.DeviceId == "" || c.Roles == nil {
		return false
	}
	for _, r := range c.Roles {
		if r != "host" && r != "receiver" && r != "syncPeer" {
			return false
		}
	}
	return true
}
func validToken(token string) bool {
	if len(token) < 43 {
		return false
	}
	for _, c := range []byte(token) {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	b, e := base64.RawURLEncoding.Strict().DecodeString(token)
	return e == nil && len(b) >= 32
}
func (s *Service) code() (string, error) {
	digits := make([]byte, 0, 6)
	for len(digits) < 6 {
		b, e := s.random(1)
		if e != nil {
			return "", e
		}
		if b[0] < 250 {
			digits = append(digits, '0'+b[0]%10)
		}
	}
	return string(digits), nil
}
func (s *Service) CreatePairingInvitation(ctx context.Context, c application.Caller, r api.CreatePairingInvitationRequest) (api.PairingInvitation, error) {
	if e := local(c, "local"); e != nil {
		return api.PairingInvitation{}, e
	}
	if r.Body.Mode != "qr" && r.Body.Mode != "code" || r.Body.Candidate != nil && !validCandidate(*r.Body.Candidate) {
		return api.PairingInvitation{}, apicore.InvalidRequest()
	}
	granted, e := grant(r.Body.GrantedScopes)
	if e != nil {
		return api.PairingInvitation{}, e
	}
	v, e := mutate(ctx, s, c, "createPairingInvitation", r, func(snap repository.Snapshot, revision string, tx *transaction) (api.PairingInvitation, error) {
		_, pin, e := s.prepareTLS(snap, &tx.CommitRequest)
		if e != nil {
			return api.PairingInvitation{}, e
		}
		phrase, e := VerificationPhrase(pin)
		if e != nil {
			return api.PairingInvitation{}, e
		}
		id, e := s.random(24)
		if e != nil {
			return api.PairingInvitation{}, e
		}
		v := api.PairingInvitation{InvitationId: "invite_" + base64.RawURLEncoding.EncodeToString(id), Revision: revision, Mode: api.PairingInvitationMode(r.Body.Mode), State: "awaitingCandidate", Candidate: r.Body.Candidate, GrantedScopes: granted, IssuerDeviceId: s.options.HostDeviceID(), MaxAttempts: 5, SpkiFingerprint: pin, VerificationPhrase: phrase, TtlSeconds: 120}
		var secret string
		if r.Body.Mode == "code" {
			secret, e = s.code()
		} else {
			var b []byte
			b, e = s.random(32)
			secret = base64.RawURLEncoding.EncodeToString(b)
			v.TtlSeconds = 300
		}
		if e != nil {
			return api.PairingInvitation{}, e
		}
		v.ExpiresAt = s.options.Clock().UTC().Add(time.Duration(v.TtlSeconds) * time.Second)
		put(&tx.CommitRequest, storage.PairingInvites, v.InvitationId, v)
		put(&tx.CommitRequest, storage.PairingSecrets, v.InvitationId, api.PairingSecretRecord{InvitationId: v.InvitationId, SecretHash: hashBytes([]byte(secret)), AttemptsRemaining: 5, ExpiresAt: v.ExpiresAt})
		if r.Body.Mode == "code" {
			v.Code = &secret
		} else {
			v.Secret = &secret
		}
		return v, nil
	})
	if e != nil {
		return v, e
	}
	// Not stored: the QR payload carries the live LAN endpoint, which changes when the listener moves.
	if uri := s.pairingURI(ctx, v); uri != "" {
		v.PairingUri = &uri
	}
	return v, nil
}

// VerificationPhrase derives the confirmation phrase that both screens show for a pairing. The pin is the
// base64url (unpadded) SHA-256 of the SPKI. Its first six bytes, read as a big-endian integer, are reduced
// modulo 10^12 and written as twelve decimal digits in groups of four, e.g. "0123 4567 8901".
func VerificationPhrase(pin string) (string, error) {
	b, e := base64.RawURLEncoding.Strict().DecodeString(pin)
	if e != nil {
		return "", e
	}
	if len(b) != 32 {
		return "", errors.New("verification pin must decode to 32 bytes")
	}
	var n uint64
	for _, c := range b[:6] {
		n = n<<8 | uint64(c)
	}
	digits := strconv.FormatUint(n%1_000_000_000_000, 10)
	digits = strings.Repeat("0", 12-len(digits)) + digits
	return digits[0:4] + " " + digits[4:8] + " " + digits[8:12], nil
}

// pairingURI is the one place the uxmusic://pair v2 QR payload is built. It returns "" unless the invitation
// is a QR invitation with a secret and the LAN listener is running with an address, so pairingUri is omitted.
func (s *Service) pairingURI(ctx context.Context, v api.PairingInvitation) string {
	if s.options.Network == nil || v.Mode != "qr" || v.Secret == nil {
		return ""
	}
	status, err := s.options.Network.Status(ctx)
	if err != nil || status.Port <= 0 || len(status.Addresses) == 0 {
		return ""
	}
	return buildPairingURI(status.Addresses, status.Port, v.InvitationId, *v.Secret, v.SpkiFingerprint)
}

// buildPairingURI formats uxmusic://pair?v=2&hosts=&port=&invitation=&secret=&spki= with every value
// query-escaped and the parameter order fixed, so the same invitation always yields the same bytes.
func buildPairingURI(hosts []string, port int, invitationID, secret, spki string) string {
	var b strings.Builder
	b.WriteString("uxmusic://pair?v=2")
	b.WriteString("&hosts=" + url.QueryEscape(strings.Join(hosts, ",")))
	b.WriteString("&port=" + url.QueryEscape(strconv.Itoa(port)))
	b.WriteString("&invitation=" + url.QueryEscape(invitationID))
	b.WriteString("&secret=" + url.QueryEscape(secret))
	b.WriteString("&spki=" + url.QueryEscape(spki))
	return b.String()
}
func (s *Service) active(snap repository.Snapshot, id, mode string) (api.PairingInvitation, api.PairingSecretRecord, error) {
	v, ok, e := read[api.PairingInvitation](snap, storage.PairingInvites, id)
	if e != nil {
		return v, api.PairingSecretRecord{}, e
	}
	secret, found, e := read[api.PairingSecretRecord](snap, storage.PairingSecrets, id)
	if e != nil {
		return v, secret, e
	}
	now := s.options.Clock()
	if !ok || !found || string(v.Mode) != mode || v.State != "awaitingCandidate" || !now.Before(v.ExpiresAt) || !now.Before(secret.ExpiresAt) || secret.ConsumedAt != nil || secret.AttemptsRemaining <= 0 {
		return v, secret, apicore.NotFound()
	}
	return v, secret, nil
}
// codeInvitation resolves the code-mode invitation a start binds to. An explicit id is checked as before. An omitted or empty
// id selects the single active code invitation: none is not_found and several are resource_busy.
func (s *Service) codeInvitation(snap repository.Snapshot, id *api.InvitationId) (api.PairingInvitation, api.PairingSecretRecord, error) {
	if id != nil && *id != "" {
		return s.active(snap, string(*id), "code")
	}
	invitations, e := all[api.PairingInvitation](snap, storage.PairingInvites)
	if e != nil {
		return api.PairingInvitation{}, api.PairingSecretRecord{}, e
	}
	var matches []string
	for _, v := range invitations {
		if _, _, e := s.active(snap, v.InvitationId, "code"); e == nil {
			matches = append(matches, v.InvitationId)
		}
	}
	switch len(matches) {
	case 0:
		return api.PairingInvitation{}, api.PairingSecretRecord{}, apicore.NotFound()
	case 1:
		return s.active(snap, matches[0], "code")
	default:
		return api.PairingInvitation{}, api.PairingSecretRecord{}, apicore.ResourceBusy()
	}
}
func (s *Service) StartPairingSession(ctx context.Context, c application.Caller, r api.StartPairingSessionRequest) (api.PairingSession, error) {
	return mutate(ctx, s, c, "startPairingSession", r, func(snap repository.Snapshot, _ string, tx *transaction) (api.PairingSession, error) {
		if !validCandidate(r.Body.Candidate) || strings.TrimSpace(r.Body.Nonce) == "" {
			return api.PairingSession{}, apicore.InvalidRequest()
		}
		v, _, e := s.codeInvitation(snap, r.Body.InvitationId)
		if e != nil {
			return api.PairingSession{}, e
		}
		if v.Candidate != nil && digest(v.Candidate) != digest(r.Body.Candidate) {
			return api.PairingSession{}, apicore.NotFound()
		}
		for _, existing := range s.sessions {
			if existing.InvitationID == v.InvitationId && s.options.Clock().Before(existing.DTO.ExpiresAt) && existing.DTO.State != "cancelled" {
				if digest(existing.Candidate) == digest(r.Body.Candidate) && existing.Nonce == r.Body.Nonce {
					return existing.DTO, nil
				}
				return api.PairingSession{}, apicore.ResourceBusy()
			}
		}
		b, e := s.random(24)
		if e != nil {
			return api.PairingSession{}, e
		}
		dto := api.PairingSession{SessionId: "pair_" + base64.RawURLEncoding.EncodeToString(b), ExpiresAt: v.ExpiresAt, State: "awaitingCode"}
		record := session{DTO: dto, InvitationID: v.InvitationId, Candidate: r.Body.Candidate, Nonce: r.Body.Nonce}
		tx.after = func() {
			now := s.options.Clock()
			for id, old := range s.sessions {
				if !now.Before(old.DTO.ExpiresAt.Add(15 * time.Minute)) {
					delete(s.sessions, id)
				}
			}
			s.sessions[dto.SessionId] = record
		}
		return dto, nil
	})
}
func (s *Service) ConfirmPairingSession(ctx context.Context, c application.Caller, r api.ConfirmPairingSessionRequest) (api.DeviceCredential, error) {
	return mutate(ctx, s, c, "confirmPairingSession", r, func(snap repository.Snapshot, revision string, tx *transaction) (api.DeviceCredential, error) {
		if !validToken(r.Body.ReplacementToken) {
			return api.DeviceCredential{}, apicore.InvalidRequest()
		}
		record, ok := s.sessions[r.Body.SessionId]
		if !ok {
			return api.DeviceCredential{}, apicore.NotFound()
		}
		if r.Path.Id != r.Body.SessionId {
			return api.DeviceCredential{}, apicore.InvalidRequest()
		}
		v, err := s.sessionProjection(snap, c, record)
		if err != nil {
			return api.DeviceCredential{}, err
		}
		if v.State == "awaitingCode" {
			return api.DeviceCredential{}, apicore.ResourceBusy()
		}
		if v.State != "approved" {
			return api.DeviceCredential{}, apicore.NotFound()
		}
		return s.consume(snap, revision, tx, record.InvitationID, "code", r.Body.Code, record.Candidate, r.Body.ReplacementToken)
	})
}
func (s *Service) RedeemPairingInvitation(ctx context.Context, c application.Caller, r api.RedeemPairingInvitationRequest) (api.DeviceCredential, error) {
	return mutate(ctx, s, c, "redeemPairingInvitation", r, func(snap repository.Snapshot, revision string, tx *transaction) (api.DeviceCredential, error) {
		if !validToken(r.Body.ReplacementToken) || !validCandidate(r.Body.Candidate) || strings.TrimSpace(r.Body.Nonce) == "" {
			return api.DeviceCredential{}, apicore.InvalidRequest()
		}
		return s.consume(snap, revision, tx, r.Body.InvitationId, "qr", r.Body.Secret, r.Body.Candidate, r.Body.ReplacementToken)
	})
}
func (s *Service) consume(snap repository.Snapshot, revision string, tx *transaction, id, mode, provided string, candidate api.DeviceCandidate, token string) (api.DeviceCredential, error) {
	v, secret, e := s.active(snap, id, mode)
	if e != nil {
		return api.DeviceCredential{}, e
	}
	if subtle.ConstantTimeCompare([]byte(secret.SecretHash), []byte(hashBytes([]byte(provided)))) != 1 {
		secret.AttemptsRemaining--
		put(&tx.CommitRequest, storage.PairingSecrets, id, secret)
		if secret.AttemptsRemaining == 0 {
			v.State = "expired"
			v.Revision = revision
			put(&tx.CommitRequest, storage.PairingInvites, id, v)
		}
		tx.resultError = apicore.NotFound()
		return api.DeviceCredential{}, nil
	}
	if v.Candidate != nil && digest(v.Candidate) != digest(candidate) {
		return api.DeviceCredential{}, apicore.NotFound()
	}
	if candidate.DeviceId == s.options.HostDeviceID() {
		return api.DeviceCredential{}, apicore.PermissionDenied()
	}
	old, exists, e := read[api.CredentialRecord](snap, storage.Credentials, candidate.DeviceId)
	if e != nil {
		return api.DeviceCredential{}, e
	}
	generation := "1"
	if exists {
		generation, e = next(old.CredentialGeneration)
		if e != nil {
			return api.DeviceCredential{}, e
		}
	}
	// Prevent one bearer from authenticating as two devices.
	credentials, e := all[api.CredentialRecord](snap, storage.Credentials)
	if e != nil {
		return api.DeviceCredential{}, e
	}
	hash := hashBytes([]byte(token))
	for _, credential := range credentials {
		if credential.DeviceId != candidate.DeviceId && subtle.ConstantTimeCompare([]byte(credential.TokenHash), []byte(hash)) == 1 {
			return api.DeviceCredential{}, apicore.InvalidRequest()
		}
	}
	now := s.options.Clock().UTC()
	expires := now.Add(365 * 24 * time.Hour)
	record := api.CredentialRecord{DeviceId: candidate.DeviceId, TokenHash: hash, Scopes: v.GrantedScopes, CreatedAt: now, ExpiresAt: expires, CredentialGeneration: generation, SecretRef: "none", NeedsPairing: false}
	device, _, e := read[api.Device](snap, storage.Devices, candidate.DeviceId)
	if e != nil {
		return api.DeviceCredential{}, e
	}
	device.DeviceId = candidate.DeviceId
	device.DisplayName = candidate.DisplayName
	device.Roles = []api.DeviceRoles{}
	for _, role := range candidate.Roles {
		device.Roles = append(device.Roles, api.DeviceRoles(role))
	}
	device.Scopes = v.GrantedScopes
	device.CredentialExpiresAt = expires
	device.RevokedAt = nil
	device.Revision = revision
	if device.ReportRelayDeviceIds == nil {
		device.ReportRelayDeviceIds = []api.DeviceId{}
	}
	secret.ConsumedAt = &now
	v.State = "redeemed"
	v.Revision = revision
	v.Candidate = &candidate
	v.Code = nil
	v.Secret = nil
	put(&tx.CommitRequest, storage.PairingInvites, id, v)
	put(&tx.CommitRequest, storage.PairingSecrets, id, secret)
	put(&tx.CommitRequest, storage.Devices, device.DeviceId, device)
	put(&tx.CommitRequest, storage.Credentials, record.DeviceId, record)
	return credentialDTO(record), nil
}
func credentialDTO(c api.CredentialRecord) api.DeviceCredential {
	return api.DeviceCredential{DeviceId: c.DeviceId, CreatedAt: c.CreatedAt, ExpiresAt: c.ExpiresAt, CredentialGeneration: c.CredentialGeneration, Scopes: c.Scopes}
}
