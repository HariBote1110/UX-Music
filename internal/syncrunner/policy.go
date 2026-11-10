package syncrunner

import (
	"context"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func defaultPolicy() api.SyncPolicy {
	return api.SyncPolicy{Direction: "both", Encoding: api.DiscEncoding{Format: "flac"}, PeerIds: []string{}, Revision: "0"}
}
func mode(p api.SyncPolicy) api.SyncPolicyRecordMode {
	if p.CatalogueOnly {
		return "catalogOnly"
	}
	switch p.Direction {
	case "push":
		return "push"
	case "pull":
		return "pull"
	default:
		return "auto"
	}
}
func (s *Service) policy(snap repository.Snapshot) (api.SyncPolicyRecord, error) {
	r, ok, e := read[api.SyncPolicyRecord](snap, storage.SyncPolicy, storage.SingletonID)
	if e != nil {
		return r, e
	}
	if !ok {
		p := defaultPolicy()
		return api.SyncPolicyRecord{Policy: &p, Mode: mode(p), Encoding: p.Encoding, Limits: api.Limits{MaxPageSize: 200, MaxBatchItems: 200, MaxJsonBytes: 1048576, MaxInlineTrackIds: 5000, MaxQueueEntries: 5000, MaxOfflineBytes: "0"}}, nil
	}
	if r.Policy == nil {
		p := defaultPolicy()
		p.Encoding = r.Encoding
		switch r.Mode {
		case "catalogOnly":
			p.CatalogueOnly = true
		case "push":
			p.Direction = "push"
		case "pull":
			p.Direction = "pull"
		}
		r.Policy = &p
	}
	if r.Mode != mode(*r.Policy) || digest(r.Encoding) != digest(r.Policy.Encoding) {
		return r, apicore.PreconditionFailed()
	}
	return r, nil
}
func (s *Service) GetSyncPolicy(ctx context.Context, c application.Caller, _ api.GetSyncPolicyRequest) (api.SyncPolicy, error) {
	if e := localOnly(c); e != nil {
		return api.SyncPolicy{}, e
	}
	if s.options.Repository == nil {
		return api.SyncPolicy{}, apicore.DependencyUnavailable()
	}
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return api.SyncPolicy{}, failure(e)
	}
	defer snap.Close()
	r, e := s.policy(snap)
	if e != nil {
		return api.SyncPolicy{}, e
	}
	return *r.Policy, nil
}
func (s *Service) SetSyncPolicy(ctx context.Context, c application.Caller, r api.SetSyncPolicyRequest) (api.SyncPolicy, error) {
	if e := localOnly(c); e != nil {
		return api.SyncPolicy{}, e
	}
	if e := s.validate("SyncPolicySet", r.Body); e != nil {
		return api.SyncPolicy{}, e
	}
	return mutate(ctx, s, c, "setSyncPolicy", r, func(snap repository.Snapshot, revision string, q *repository.CommitRequest) (api.SyncPolicy, error) {
		rec, e := s.policy(snap)
		if e != nil {
			return api.SyncPolicy{}, e
		}
		if rec.Policy.Revision != r.Body.ExpectedRevision {
			return api.SyncPolicy{}, apicore.RevisionConflict()
		}
		for _, id := range r.Body.PeerIds {
			if _, _, e = s.peer(snap, id); e != nil {
				return api.SyncPolicy{}, e
			}
		}
		p := api.SyncPolicy{Enabled: r.Body.Enabled, PeerIds: r.Body.PeerIds, Direction: api.SyncPolicyDirection(r.Body.Direction), CatalogueOnly: r.Body.CatalogueOnly, Encoding: r.Body.Encoding, Revision: revision}
		rec.Policy = &p
		rec.Mode = mode(p)
		rec.Encoding = p.Encoding
		put(q, storage.SyncPolicy, storage.SingletonID, rec)
		return p, nil
	})
}
func (s *Service) SetSyncPeerAuthorisation(ctx context.Context, c application.Caller, r api.SetSyncPeerAuthorisationRequest) (api.PeerAuthorisation, error) {
	if c.Principal.Kind != apicore.Local && (c.Principal.Kind != apicore.Device || !c.Principal.Scopes.Has("devices.manage")) {
		return api.PeerAuthorisation{}, apicore.PermissionDenied()
	}
	if e := s.validate("SetSyncPeerAuthorisationRequest", r); e != nil {
		return api.PeerAuthorisation{}, e
	}
	return mutate(ctx, s, c, "setSyncPeerAuthorisation", r, func(snap repository.Snapshot, revision string, q *repository.CommitRequest) (api.PeerAuthorisation, error) {
		id, found, e := peerKey(snap, r.Path.Id)
		if e != nil {
			return api.PeerAuthorisation{}, e
		}
		if !found {
			return api.PeerAuthorisation{}, apicore.NotFound()
		}
		rec, ok, e := read[api.PeerAuthorisationRecord](snap, storage.PeerAuthorisations, id)
		if e != nil {
			return api.PeerAuthorisation{}, e
		}
		if !ok {
			return api.PeerAuthorisation{}, apicore.NotFound()
		}
		if rec.DeviceId != id || rec.Authorisation != nil && (rec.Authorisation.PeerDeviceId != rec.DeviceId || rec.Authorisation.MayRelay != rec.RelayAllowed) {
			return api.PeerAuthorisation{}, apicore.PreconditionFailed()
		}
		old := "0"
		if rec.Authorisation != nil {
			old = rec.Authorisation.Revision
		}
		if old != r.Body.ExpectedRevision {
			return api.PeerAuthorisation{}, apicore.RevisionConflict()
		}
		auth := api.PeerAuthorisation{PeerDeviceId: id, AllowedOwnerIds: r.Body.AllowedOwnerIds, AllowedOriginIds: r.Body.AllowedOriginIds, MayRelay: r.Body.MayRelay, Revision: revision}
		rec.Authorisation = &auth
		rec.RelayAllowed = auth.MayRelay
		rec.UpdatedAt = s.options.Clock()
		put(q, storage.PeerAuthorisations, id, rec)
		auth.PeerDeviceId = listedPeerID(id)
		return auth, nil
	})
}
