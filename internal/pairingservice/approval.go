package pairingservice

import (
	"context"
	"sort"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func (s *Service) sessionProjection(snap repository.Snapshot, c application.Caller, record session) (api.PairingSession, error) {
	invitation, ok, err := read[api.PairingInvitation](snap, storage.PairingInvites, record.InvitationID)
	if err != nil {
		return api.PairingSession{}, err
	}
	if !ok {
		return api.PairingSession{}, apicore.NotFound()
	}
	v := record.DTO
	// A rejected session stays rejected even if a different session redeems the invitation.
	if v.State != "cancelled" {
		switch state := s.project(invitation).State; state {
		case "redeemed", "cancelled", "expired":
			v.State = api.PairingSessionState(state)
		}
	}
	if c.Principal.Kind == apicore.Local {
		v.InvitationId = &record.InvitationID
		v.Candidate = &record.Candidate
	}
	return v, nil
}

func (s *Service) ListPairingSessions(ctx context.Context, c application.Caller, r api.ListPairingSessionsRequest) (api.PairingSessionPage, error) {
	if err := local(c, "local"); err != nil {
		return api.PairingSessionPage{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cursorKey == nil {
		key, err := s.random(32)
		if err != nil {
			return api.PairingSessionPage{}, err
		}
		s.cursorKey = key
	}
	snap, err := s.options.Repository.Snapshot(ctx)
	if err != nil {
		return api.PairingSessionPage{}, failure(err)
	}
	defer snap.Close()
	items := []api.PairingSession{}
	for _, record := range s.sessions {
		v, err := s.sessionProjection(snap, c, record)
		if err != nil {
			return api.PairingSessionPage{}, err
		}
		if v.State == "awaitingCode" {
			items = append(items, v)
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].SessionId < items[j].SessionId })
	// The pending set may change solely through expiry; bind its digest as well.
	revision := digest([]any{"pairingSessions", snap.Revision(), items})
	// The public Revision format is unsigned decimal. Use the snapshot revision in
	// the DTO and bind the pending-set digest in the cursor's query instead.
	q := api.ListPairingInvitationsQuery{Filter: &revision}
	if r.Query != nil {
		q.Cursor = r.Query.Cursor
		q.Limit = r.Query.Limit
		q.SnapshotRevision = r.Query.SnapshotRevision
	}
	start, end, err := s.bounds(c, q, snap.Revision(), len(items))
	if err != nil {
		return api.PairingSessionPage{}, err
	}
	out := api.PairingSessionPage{Items: items[start:end], Revision: snap.Revision(), EventWatermark: "0", SnapshotCursor: s.cursor(c, q, snap.Revision(), start)}
	if end < len(items) {
		next := s.cursor(c, q, snap.Revision(), end)
		out.NextCursor = &next
	}
	return out, nil
}

func (s *Service) ApprovePairingSession(ctx context.Context, c application.Caller, r api.ApprovePairingSessionRequest) (api.PairingSession, error) {
	return s.decideSession(ctx, c, "approvePairingSession", r.Path.Id, true)
}
func (s *Service) RejectPairingSession(ctx context.Context, c application.Caller, r api.RejectPairingSessionRequest) (api.PairingSession, error) {
	return s.decideSession(ctx, c, "rejectPairingSession", r.Path.Id, false)
}
func (s *Service) decideSession(ctx context.Context, c application.Caller, op, id string, approve bool) (api.PairingSession, error) {
	if err := local(c, "local"); err != nil {
		return api.PairingSession{}, err
	}
	return mutate(ctx, s, c, op, id, func(snap repository.Snapshot, _ string, tx *transaction) (api.PairingSession, error) {
		record, ok := s.sessions[id]
		if !ok {
			return api.PairingSession{}, apicore.NotFound()
		}
		v, err := s.sessionProjection(snap, c, record)
		if err != nil {
			return v, err
		}
		desired := api.PairingSessionState("cancelled")
		if approve {
			desired = "approved"
		}
		if v.State == desired {
			return v, nil
		}
		if v.State != "awaitingCode" {
			return v, apicore.PreconditionFailed()
		}
		record.DTO.State = desired
		tx.after = func() { s.sessions[id] = record }
		v.State = desired
		return v, nil
	})
}
