package syncrunner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type runnerFunc func(context.Context, jobs.JobHandle) error

func (f runnerFunc) Run(ctx context.Context, h jobs.JobHandle) error { return f(ctx, h) }

type jobInput struct {
	ReceiptKey string            `json:"receiptKey"`
	Request    json.RawMessage   `json:"request"`
	PeerIDs    []string          `json:"peerIds,omitempty"`
	Archive    []TransferArchive `json:"archive,omitempty"`
}

// TransferArchive retains the complete private rejection archive.
type TransferArchive struct {
	PeerID           string                     `json:"peerId"`
	Direction        string                     `json:"direction"`
	Applied          int                        `json:"applied"`
	Duplicates       int                        `json:"duplicates"`
	Deferred         int                        `json:"deferred"`
	Rejected         []api.SyncImportItemResult `json:"rejected"`
	PauseReason      api.SyncPauseReason        `json:"pauseReason,omitempty"`
	RejectedEntities map[string]string          `json:"rejectedEntities,omitempty"`
}

func acceptedJob(snap repository.Snapshot, key string) (api.Job, error) {
	var out api.Job
	e := walk(snap, storage.JobDefinitions, func(row repository.Entity) error {
		var d api.JobDefinition
		if json.Unmarshal(row.Value, &d) != nil {
			return apicore.InternalError()
		}
		var input jobInput
		if json.Unmarshal(raw(d.Input), &input) != nil || input.ReceiptKey != key {
			return nil
		}
		record, ok := snap.Job(d.JobId)
		if !ok || json.Unmarshal(record.Value, &out) != nil {
			return apicore.InternalError()
		}
		out = api.Job{JobId: out.JobId, OwnerDeviceId: out.OwnerDeviceId, OperationId: out.OperationId, Status: "queued", Revision: "1", Progress: api.JobProgress{Stage: "queued"}, ResultKind: out.ResultKind, ResumeCapability: "none"}
		return nil
	})
	if e == nil && out.JobId == "" {
		e = apicore.InternalError()
	}
	return out, e
}
func activePeers(snap repository.Snapshot) (map[string]bool, error) {
	active := map[string]bool{}
	e := walk(snap, storage.JobDefinitions, func(row repository.Entity) error {
		var d api.JobDefinition
		if json.Unmarshal(row.Value, &d) != nil {
			return apicore.InternalError()
		}
		if d.OperationId != "runSync" {
			return nil
		}
		record, ok := snap.Job(d.JobId)
		var j api.Job
		if !ok || json.Unmarshal(record.Value, &j) != nil {
			return apicore.InternalError()
		}
		if j.Status != "queued" && j.Status != "running" && j.Status != "waitingForOwner" {
			return nil
		}
		var input jobInput
		if json.Unmarshal(raw(d.Input), &input) != nil {
			return apicore.InternalError()
		}
		for _, id := range input.PeerIDs {
			active[id] = true
		}
		return nil
	})
	return active, e
}
func (s *Service) accept(ctx context.Context, c application.Caller, op string, r any, peers []string, check func(repository.Snapshot, *repository.CommitRequest) error, runner func(string) jobs.Runner) (api.Job, error) {
	var zero api.Job
	if c.RequestID == "" {
		return zero, apicore.InvalidRequest()
	}
	if s.options.Repository == nil || s.options.Jobs == nil || s.options.HostDeviceID == nil || s.options.HostDeviceID() == "" {
		return zero, apicore.DependencyUnavailable()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := receiptKey(c)
	hash := digest([]any{op, r})
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := s.options.Repository.Snapshot(ctx)
		if e != nil {
			return zero, failure(e)
		}
		stored, exists := snap.Receipt(key)
		if exists {
			var saved receipt
			e = json.Unmarshal(stored.Response, &saved)
			if e != nil {
				snap.Close()
				return zero, apicore.InternalError()
			}
			if saved.Hash != hash {
				snap.Close()
				return zero, apicore.PreconditionFailed()
			}
			j, e := acceptedJob(snap, key)
			snap.Close()
			if e == nil {
				// The accept commit is durable before Start runs, so a Start failure
				// or a crash in between strands the job in queued and this replay is
				// the only path that ever sees it again. Start refuses jobs that are
				// not queued, so retrying it here cannot double-run a live job.
				_ = s.options.Jobs.Start(j.JobId, runner(j.JobId))
			}
			return j, e
		}
		q := repository.CommitRequest{ExpectedRevision: snap.Revision()}
		e = check(snap, &q)
		if e == nil {
			e = failure(snap.Err())
		}
		snap.Close()
		if e != nil {
			return zero, e
		}
		owner := c.Principal
		if owner.Kind == apicore.Local {
			owner.DeviceID = s.options.HostDeviceID()
		}
		j, e := s.options.Jobs.AcceptInCommit(ctx, jobs.AcceptRequest{OperationID: op, Owner: owner, Input: raw(jobInput{ReceiptKey: key, Request: raw(r), PeerIDs: peers}), ResultKind: "syncRunResult"}, jobs.CommitExtras{ExpectedRevision: &q.ExpectedRevision, Entities: q.Entities, ChangeLog: q.ChangeLog, Receipt: &repository.Receipt{Key: key, Response: raw(receipt{Hash: hash})}})
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		if e != nil {
			return zero, failure(e)
		}
		e = s.options.Jobs.Start(j.JobId, runner(j.JobId))
		return j, failure(e)
	}
	return zero, apicore.ResourceBusy()
}
func loadJob(snap repository.Snapshot, id string) (api.Job, api.JobDefinition, error) {
	var j api.Job
	record, ok := snap.Job(id)
	if !ok {
		return j, api.JobDefinition{}, apicore.NotFound()
	}
	if json.Unmarshal(record.Value, &j) != nil {
		return j, api.JobDefinition{}, apicore.InternalError()
	}
	d, ok, e := read[api.JobDefinition](snap, storage.JobDefinitions, id)
	if e == nil && !ok {
		e = apicore.InternalError()
	}
	return j, d, e
}

// jobCommit serialises application changes against durable cancellation, including
// when another jobs.Service instance wins the repository revision first.
func (s *Service) jobCommit(ctx context.Context, id, batch string, build func(repository.Snapshot, string, *repository.CommitRequest, *api.Job, *api.JobDefinition) error) error {
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := s.options.Repository.Snapshot(ctx)
		if e != nil {
			return failure(e)
		}
		key := "syncrunner:batch:" + id + ":" + batch
		if _, ok := snap.Receipt(key); ok {
			// The commit already landed; a replay must still deliver the
			// invalidation notification the original success path would have sent.
			j, _, loadErr := loadJob(snap, id)
			snap.Close()
			if loadErr == nil {
				s.notifyCommitted(j)
			}
			return nil
		}
		j, d, e := loadJob(snap, id)
		if e == nil && j.Status != "running" {
			e = apicore.Cancelled()
		}
		revision, e2 := next(snap.Revision())
		if e == nil {
			e = e2
		}
		q := repository.CommitRequest{ExpectedRevision: snap.Revision()}
		if e == nil {
			j.Revision, e = next(j.Revision)
		}
		if e == nil {
			e = build(snap, revision, &q, &j, &d)
		}
		if e == nil {
			e = failure(snap.Err())
		}
		snap.Close()
		if e != nil {
			return e
		}
		if j.ItemsPageRef != nil {
			j.ItemsPageRef.SnapshotRevision = j.Revision
		}
		put(&q, storage.JobDefinitions, id, d)
		q.Jobs = []repository.JobRecord{{ID: id, Value: raw(j)}}
		q.Receipts = append(q.Receipts, repository.Receipt{Key: key, Response: raw(j)})
		_, e = s.options.Repository.Commit(ctx, q)
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		if e == nil {
			s.notifyCommitted(j)
		}
		return failure(e)
	}
	return apicore.ResourceBusy()
}
func appendItem(q *repository.CommitRequest, j *api.Job, d *api.JobDefinition, revision string, item api.JobItem, archive *TransferArchive) error {
	pageID := fmt.Sprintf("%s/%020d", j.JobId, d.ItemPages)
	put(q, storage.JobItems, pageID, api.JobItemPage{Items: []api.JobItem{item}, Revision: j.Revision, EventWatermark: revision, SnapshotCursor: pageID})
	d.ItemPages++
	j.ItemsPageRef = &api.PageRef{Resource: "/jobs/" + j.JobId + "/items", Cursor: j.JobId, SnapshotRevision: j.Revision}
	if archive != nil {
		var input jobInput
		if json.Unmarshal(raw(d.Input), &input) != nil {
			return apicore.InternalError()
		}
		input.Archive = append(input.Archive, *archive)
		d.Input = input
	}
	return nil
}
func resultFor(j api.Job, resumable bool, reason api.SyncPauseReason) api.JobResult {
	ref := api.PageRef{Resource: "/jobs/" + j.JobId + "/items", Cursor: j.JobId, SnapshotRevision: j.Revision}
	var out api.JobResult
	r := api.SyncRunResult{Kind: "syncRunResult", Resumable: resumable, TransfersRef: ref}
	if reason != "" {
		r.PauseReason = &reason
	}
	_ = out.FromSyncRunResult(r)
	return out
}
func (s *Service) TransferArchive(ctx context.Context, p apicore.Principal, id string) ([]TransferArchive, error) {
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return nil, failure(e)
	}
	defer snap.Close()
	j, d, e := loadJob(snap, id)
	if e != nil {
		return nil, e
	}
	if p.Kind != apicore.Local && (p.Kind != apicore.Device || p.DeviceID != j.OwnerDeviceId) {
		return nil, apicore.NotFound()
	}
	if p.Kind != apicore.Local {
		for _, scope := range d.Scopes {
			if !p.Scopes.Has(scope) {
				return nil, apicore.NotFound()
			}
		}
	}
	var input jobInput
	if json.Unmarshal(raw(d.Input), &input) != nil {
		return nil, apicore.InternalError()
	}
	return input.Archive, nil
}

func (s *Service) notifyCommitted(j api.Job) {
	switch j.Status {
	case "queued", "running", "waitingForOwner", "cancelling":
		return
	}
	if notifier, ok := s.options.Jobs.(jobs.Notifier); ok {
		notifier.Notify(jobs.Notification{Job: j, Lane: "invalidation"})
	}
}

func transferResult(archive TransferArchive) api.JobItemResult {
	value := api.SyncTransferItemResult{Kind: "syncTransferItemResult", PeerDeviceId: archive.PeerID, Direction: api.SyncTransferItemResultDirection(archive.Direction), Imported: archive.Applied, Deferred: archive.Deferred, Rejected: len(archive.Rejected)}
	if archive.PauseReason != "" {
		value.PauseReason = ptr(archive.PauseReason)
	}
	if len(archive.Rejected) > 0 {
		summary := make([]struct {
			Code     api.ErrorCode `json:"code"`
			EntityId string        `json:"entityId"`
		}, 0, min(len(archive.Rejected), 50))
		for _, r := range archive.Rejected[:min(len(archive.Rejected), 50)] {
			code := api.ErrorCode("internal_error")
			if r.Error != nil {
				code = r.Error.Code
			}
			summary = append(summary, struct {
				Code     api.ErrorCode `json:"code"`
				EntityId string        `json:"entityId"`
			}{Code: code, EntityId: archive.RejectedEntities[r.ChangeId]})
		}
		value.Rejections = &summary
	}
	var out api.JobItemResult
	_ = out.FromSyncTransferItemResult(value)
	return out
}
