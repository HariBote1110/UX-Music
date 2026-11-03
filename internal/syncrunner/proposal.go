package syncrunner

import (
	"context"
	"encoding/json"
	"fmt"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func contains(v []string, id string) bool {
	for _, x := range v {
		if x == id {
			return true
		}
	}
	return false
}
func payload(p api.SyncEntityPayload) (string, json.RawMessage, error) {
	var v struct {
		Kind  string          `json:"kind"`
		Value json.RawMessage `json:"value"`
	}
	if json.Unmarshal(raw(p), &v) != nil {
		return "", nil, apicore.InvalidRequest()
	}
	switch v.Kind {
	case "track", "album", "playlist":
		return v.Kind, v.Value, nil
	}
	return "", nil, apicore.InvalidRequest()
}

var collections = map[string]string{"track": storage.Tracks, "album": storage.Albums, "playlist": storage.Playlists}

func (s *Service) proposalAccess(snap repository.Snapshot, c application.Caller, r api.ProposeSyncMutationRequest) error {
	if s.options.HostDeviceID == nil || r.Body.OwnerDeviceId != s.options.HostDeviceID() {
		return apicore.InvalidRequest()
	}
	if c.Principal.Kind != apicore.Device {
		return apicore.PermissionDenied()
	}
	p, _, e := s.peer(snap, c.Principal.DeviceID)
	if e != nil {
		if a, ok := e.(*apicore.APIError); ok && a.Code == "not_found" {
			return apicore.PermissionDenied()
		}
		return e
	}
	if p.Authorisation == nil || !contains(p.Authorisation.AllowedOriginIds, c.Principal.DeviceID) {
		return apicore.PermissionDenied()
	}
	return nil
}
func (s *Service) ProposeSyncMutation(ctx context.Context, c application.Caller, r api.ProposeSyncMutationRequest) (api.Job, error) {
	if e := s.validate("SyncMutationProposal", r.Body); e != nil {
		return api.Job{}, e
	}
	kind, value, e := payload(r.Body.Mutation)
	if e != nil {
		return api.Job{}, e
	}
	var identity struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(value, &identity) != nil || identity.ID != r.Body.EntityId {
		return api.Job{}, apicore.InvalidRequest()
	}
	var owned api.ProposeSyncMutationRequest
	if json.Unmarshal(raw(r), &owned) != nil {
		return api.Job{}, apicore.InvalidRequest()
	}
	r = owned
	if c.Principal.Kind != apicore.Device {
		return api.Job{}, apicore.PermissionDenied()
	}
	return s.accept(ctx, c, "proposeSyncMutation", r, nil, func(snap repository.Snapshot, _ *repository.CommitRequest) error { return s.proposalAccess(snap, c, r) }, func(id string) jobs.Runner {
		return runnerFunc(func(ctx context.Context, _ jobs.JobHandle) error { return s.applyProposal(ctx, c, r, id, kind, value) })
	})
}
func (s *Service) applyProposal(ctx context.Context, c application.Caller, r api.ProposeSyncMutationRequest, id, kind string, value json.RawMessage) error {
	return s.jobCommit(ctx, id, "proposal", func(snap repository.Snapshot, revision string, q *repository.CommitRequest, j *api.Job, d *api.JobDefinition) error {
		if e := s.proposalAccess(snap, c, r); e != nil {
			return e
		}
		col := collections[kind]
		old, exists := snap.Get(col, r.Body.EntityId)
		var current, replacement map[string]json.RawMessage
		if exists && json.Unmarshal(old, &current) != nil {
			return apicore.InternalError()
		}
		if json.Unmarshal(value, &replacement) != nil {
			return apicore.InvalidRequest()
		}
		var ownerRevision string
		_ = json.Unmarshal(current["revision"], &ownerRevision)
		// A replica with a foreign owner must never be rewritten through this owner.
		provenanceID := r.Body.EntityId
		if kind != "track" {
			provenanceID = kind + "/" + r.Body.EntityId
		}
		p, has, e := read[api.ReplicaProvenance](snap, storage.ReplicaProvenance, provenanceID)
		if e != nil {
			return e
		}
		foreign := false
		if has && p.OriginalValue != nil {
			var env struct {
				Change api.SyncChange `json:"change"`
			}
			if json.Unmarshal(raw(p.OriginalValue), &env) != nil {
				return apicore.InternalError()
			}
			foreign = env.Change.OwnerDeviceId != "" && env.Change.OwnerDeviceId != s.options.HostDeviceID()
			if !foreign && env.Change.OwnerRevision != "" {
				ownerRevision = env.Change.OwnerRevision
			}
		}
		item := api.JobItem{ItemId: r.Body.EntityId, Status: "succeeded"}
		if !exists || foreign || ownerRevision != r.Body.ExpectedOwnerRevision {
			err := apicore.RevisionConflict().ErrorDTO()
			j.Status = "failed"
			j.Error = &err
			item.Status = "failed"
			item.Error = &err
		} else {
			replacement["revision"] = raw(revision)
			if kind == "track" {
				for _, key := range []string{"source", "availability", "statistics", "loudness", "availableActions"} {
					if v, ok := current[key]; ok {
						replacement[key] = v
					} else {
						delete(replacement, key)
					}
				}
			}
			if kind == "playlist" {
				for _, key := range []string{"entryCount", "entriesPageRef"} {
					replacement[key] = current[key]
				}
			}
			put(q, col, r.Body.EntityId, replacement)
			j.Status = "succeeded"
		}
		value := api.SyncProposalItemResult{Kind: "syncProposalItemResult", EntityId: r.Body.EntityId}
		if item.Status == "succeeded" {
			value.AppliedOwnerRevision = &revision
		}
		var itemResult api.JobItemResult
		_ = itemResult.FromSyncProposalItemResult(value)
		item.Result = &itemResult
		if e := appendItem(q, j, d, revision, item, nil); e != nil {
			return e
		}
		result := resultFor(*j, false, "")
		j.Result = &result
		return nil
	})
}

// CancelAppliedProposal records a late cancellation after the atomic apply
// barrier. P3-16 calls it when jobs.Cancel reports a terminal proposal.
func (s *Service) CancelAppliedProposal(ctx context.Context, c application.Caller, id string) (api.Job, error) {
	return mutate(ctx, s, c, "cancelAppliedProposal", id, func(snap repository.Snapshot, revision string, q *repository.CommitRequest) (api.Job, error) {
		j, d, e := loadJob(snap, id)
		if e != nil {
			return j, e
		}
		if j.OperationId != "proposeSyncMutation" {
			return api.Job{}, apicore.NotFound()
		}
		if c.Principal.Kind != apicore.Local {
			if c.Principal.Kind != apicore.Device || c.Principal.DeviceID != j.OwnerDeviceId {
				return api.Job{}, apicore.NotFound()
			}
			for _, scope := range d.Scopes {
				if !c.Principal.Scopes.Has(scope) {
					return api.Job{}, apicore.NotFound()
				}
			}
		}
		if j.Status != "succeeded" {
			return api.Job{}, apicore.PreconditionFailed()
		}
		j.Revision, e = next(j.Revision)
		if e != nil {
			return api.Job{}, e
		}
		j.CancelOutcome = ptr(api.JobCancelOutcome("tooLate"))
		if j.ItemsPageRef != nil {
			j.ItemsPageRef.SnapshotRevision = j.Revision
		}
		if j.Result != nil {
			result := resultFor(j, false, "")
			j.Result = &result
		}
		for index := 0; index < d.ItemPages; index++ {
			pageID := fmt.Sprintf("%s/%020d", id, index)
			page, ok, e := read[api.JobItemPage](snap, storage.JobItems, pageID)
			if e != nil {
				return api.Job{}, e
			}
			if !ok {
				return api.Job{}, apicore.InternalError()
			}
			for i := range page.Items {
				if page.Items[i].Result == nil {
					return api.Job{}, apicore.InternalError()
				}
				value, e := page.Items[i].Result.AsSyncProposalItemResult()
				if e != nil {
					return api.Job{}, apicore.InternalError()
				}
				value.CancelOutcome = ptr(api.SyncProposalItemResultCancelOutcome("tooLate"))
				var result api.JobItemResult
				_ = result.FromSyncProposalItemResult(value)
				page.Items[i].Result = &result
			}
			page.Revision, page.EventWatermark = j.Revision, revision
			put(q, storage.JobItems, pageID, page)
		}
		put(q, storage.JobDefinitions, id, d)
		q.Jobs = append(q.Jobs, repository.JobRecord{ID: id, Value: raw(j)})
		return j, nil
	})
}
