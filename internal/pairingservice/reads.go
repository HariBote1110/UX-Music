package pairingservice

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"sort"
	"strings"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func (s *Service) project(v api.PairingInvitation) api.PairingInvitation {
	v.Secret = nil
	v.Code = nil
	if v.State == "awaitingCandidate" && !s.options.Clock().Before(v.ExpiresAt) {
		v.State = "expired"
	}
	return v
}
func (s *Service) GetPairingInvitation(ctx context.Context, c application.Caller, r api.GetPairingInvitationRequest) (api.PairingInvitation, error) {
	if e := local(c, "local"); e != nil {
		return api.PairingInvitation{}, e
	}
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return api.PairingInvitation{}, failure(e)
	}
	defer snap.Close()
	v, ok, e := read[api.PairingInvitation](snap, storage.PairingInvites, r.Path.Id)
	if e != nil {
		return v, e
	}
	if !ok {
		return v, apicore.NotFound()
	}
	return s.project(v), nil
}
func (s *Service) GetPairingSession(ctx context.Context, _ application.Caller, r api.GetPairingSessionRequest) (api.PairingSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return api.PairingSession{}, failure(e)
	}
	defer snap.Close()
	record, ok := s.sessions[r.Path.Id]
	if !ok {
		return api.PairingSession{}, apicore.NotFound()
	}
	invitation, ok, e := read[api.PairingInvitation](snap, storage.PairingInvites, record.InvitationID)
	if e != nil {
		return api.PairingSession{}, e
	}
	if !ok {
		return api.PairingSession{}, apicore.NotFound()
	}
	v := record.DTO
	switch state := s.project(invitation).State; state {
	case "redeemed", "cancelled", "expired":
		v.State = api.PairingSessionState(state)
	}
	return v, nil
}
func (s *Service) CancelPairingInvitation(ctx context.Context, c application.Caller, r api.CancelPairingInvitationRequest) (api.PairingInvitation, error) {
	if e := local(c, "local"); e != nil {
		return api.PairingInvitation{}, e
	}
	if r.Body.ExpectedRevision == "" {
		return api.PairingInvitation{}, apicore.InvalidRequest()
	}
	return mutate(ctx, s, c, "cancelPairingInvitation", r, func(snap repository.Snapshot, revision string, tx *transaction) (api.PairingInvitation, error) {
		v, ok, e := read[api.PairingInvitation](snap, storage.PairingInvites, r.Path.Id)
		if e != nil {
			return v, e
		}
		if !ok {
			return v, apicore.NotFound()
		}
		if v.Revision != r.Body.ExpectedRevision {
			return v, conflict(v.Revision)
		}
		if v.State == "redeemed" {
			return v, apicore.PreconditionFailed()
		}
		if v.State == "cancelled" {
			return s.project(v), nil
		}
		secret, ok, e := read[api.PairingSecretRecord](snap, storage.PairingSecrets, r.Path.Id)
		if e != nil {
			return v, e
		}
		if !ok {
			return v, apicore.InternalError()
		}
		v = s.project(v)
		v.State = "cancelled"
		v.Revision = revision
		secret.AttemptsRemaining = 0
		put(&tx.CommitRequest, storage.PairingInvites, v.InvitationId, v)
		put(&tx.CommitRequest, storage.PairingSecrets, v.InvitationId, secret)
		return v, nil
	})
}

type pageCursor struct {
	Query, Revision, Subject string
	Offset                   int
	Issued                   int64
}

func queryHash(q api.ListPairingInvitationsQuery) string {
	q.Cursor = nil
	q.Limit = nil
	q.SnapshotRevision = nil
	return digest(q)
}
func (s *Service) cursor(c application.Caller, q api.ListPairingInvitationsQuery, revision string, offset int) string {
	v := pageCursor{Query: queryHash(q), Revision: revision, Subject: digest(c.Principal), Offset: offset, Issued: s.options.Clock().Unix()}
	b := raw(v)
	m := hmac.New(sha256.New, s.cursorKey)
	m.Write(b)
	return base64.RawURLEncoding.EncodeToString(b) + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}
func (s *Service) bounds(c application.Caller, q api.ListPairingInvitationsQuery, revision string, n int) (int, int, error) {
	limit := 100
	if q.Limit != nil {
		limit = *q.Limit
	}
	if limit < 1 || limit > 200 {
		return 0, 0, apicore.InvalidRequest()
	}
	if q.SnapshotRevision != nil && *q.SnapshotRevision != revision {
		return 0, 0, apicore.PreconditionFailed()
	}
	start := 0
	if q.Cursor != nil {
		if len(*q.Cursor) > 8192 {
			return 0, 0, apicore.InvalidRequest()
		}
		parts := strings.Split(*q.Cursor, ".")
		if len(parts) != 2 {
			return 0, 0, apicore.InvalidRequest()
		}
		b, e := base64.RawURLEncoding.DecodeString(parts[0])
		sig, e2 := base64.RawURLEncoding.DecodeString(parts[1])
		m := hmac.New(sha256.New, s.cursorKey)
		m.Write(b)
		var v pageCursor
		if e != nil || e2 != nil || !hmac.Equal(sig, m.Sum(nil)) || json.Unmarshal(b, &v) != nil || v.Query != queryHash(q) {
			return 0, 0, apicore.InvalidRequest()
		}
		if v.Revision != revision || v.Subject != digest(c.Principal) || s.options.Clock().Sub(time.Unix(v.Issued, 0)) >= 15*time.Minute {
			return 0, 0, apicore.CursorExpired()
		}
		start = v.Offset
		if start < 0 || start > n {
			return 0, 0, apicore.InvalidRequest()
		}
	}
	end := start + limit
	if end > n {
		end = n
	}
	return start, end, nil
}
func (s *Service) ListPairingInvitations(ctx context.Context, c application.Caller, r api.ListPairingInvitationsRequest) (api.PairingInvitationPage, error) {
	if e := local(c, "local"); e != nil {
		return api.PairingInvitationPage{}, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cursorKey == nil {
		key, e := s.random(32)
		if e != nil {
			return api.PairingInvitationPage{}, e
		}
		s.cursorKey = key
	}
	q := api.ListPairingInvitationsQuery{}
	if r.Query != nil {
		q = *r.Query
	}
	order := "invitationId"
	if q.Sort != nil && *q.Sort != "" {
		order = *q.Sort
	}
	switch order {
	case "invitationId", "-invitationId", "expiresAt", "-expiresAt":
	default:
		return api.PairingInvitationPage{}, apicore.InvalidRequest()
	}
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return api.PairingInvitationPage{}, failure(e)
	}
	defer snap.Close()
	records, e := all[api.PairingInvitation](snap, storage.PairingInvites)
	if e != nil {
		return api.PairingInvitationPage{}, e
	}
	items := []api.PairingInvitation{}
	for _, record := range records {
		v := s.project(record)
		if q.Filter != nil && *q.Filter != "" && !strings.Contains(v.InvitationId, *q.Filter) && string(v.State) != *q.Filter {
			continue
		}
		items = append(items, v)
	}
	sort.Slice(items, func(i, j int) bool {
		less := items[i].InvitationId < items[j].InvitationId
		if strings.Contains(order, "expiresAt") && !items[i].ExpiresAt.Equal(items[j].ExpiresAt) {
			less = items[i].ExpiresAt.Before(items[j].ExpiresAt)
		}
		if strings.HasPrefix(order, "-") {
			return !less
		}
		return less
	})
	start, end, e := s.bounds(c, q, snap.Revision(), len(items))
	if e != nil {
		return api.PairingInvitationPage{}, e
	}
	out := api.PairingInvitationPage{Items: items[start:end], Revision: snap.Revision(), EventWatermark: "0", SnapshotCursor: s.cursor(c, q, snap.Revision(), 0)}
	if end < len(items) {
		cursor := s.cursor(c, q, snap.Revision(), end)
		out.NextCursor = &cursor
	}
	return out, nil
}
