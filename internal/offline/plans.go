package offline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func (s *Service) CreateOfflinePlaybackPlan(ctx context.Context, c application.Caller, r api.CreateOfflinePlaybackPlanRequest) (api.Job, error) {
	for _, name := range []string{"library.read", "media.read", "playback.control"} {
		if e := scope(c, name); e != nil {
			return api.Job{}, e
		}
	}
	if s.options.Jobs == nil {
		return api.Job{}, unavailable("missingService")
	}
	owner := c.Principal
	if owner.Kind == apicore.Local && owner.DeviceID == "" {
		if s.options.Playback == nil {
			return api.Job{}, unavailable("missingService")
		}
		snapshot, e := s.options.Playback.OfflineSnapshot(ctx, r.Body.SessionId)
		if e != nil {
			return api.Job{}, e
		}
		owner.DeviceID = snapshot.Session.AuthorityDeviceId
	}
	j, e := s.options.Jobs.Accept(ctx, jobs.AcceptRequest{OperationID: "createOfflinePlaybackPlan", Owner: owner, Scopes: []string{"library.read", "media.read", "playback.control"}, Input: encode(r.Body), ResultKind: "offlinePlanBuildResult"})
	if e != nil {
		return j, e
	}
	if e = s.options.Jobs.Start(j.JobId, planRunner{service: s, caller: c, jobID: j.JobId}); e != nil {
		return j, e
	}
	return j, nil
}

type planRunner struct {
	service *Service
	caller  application.Caller
	jobID   string
}

func (r planRunner) Run(ctx context.Context, h jobs.JobHandle) error {
	input, e := h.Input(ctx)
	if e != nil {
		return e
	}
	var create api.OfflinePlaybackPlanCreate
	if e = json.Unmarshal(input, &create); e != nil {
		return e
	}
	p, items, e := r.service.build(ctx, r.caller, create, r.jobID)
	if len(items) > 0 {
		if itemErr := h.AppendItems(ctx, items); itemErr != nil {
			return itemErr
		}
	}
	if e != nil {
		return e
	}
	var result api.JobResult
	_ = result.FromOfflinePlanBuildResult(api.OfflinePlanBuildResult{Kind: "offlinePlanBuildResult", PlanRef: api.PageRef{Resource: "/offline-playback-plans/" + p.PlanId, SnapshotRevision: p.PlanRevision, Cursor: p.PlanId}})
	return h.SetResult(ctx, result)
}

// BuildPlan executes the deterministic runner body synchronously for integration
// harnesses. Production callers should use CreateOfflinePlaybackPlan.
func (s *Service) BuildPlan(ctx context.Context, c application.Caller, r api.OfflinePlaybackPlanCreate, jobID string) (api.OfflinePlaybackPlan, error) {
	p, _, e := s.build(ctx, c, r, jobID)
	return p, e
}
func (s *Service) build(ctx context.Context, c application.Caller, r api.OfflinePlaybackPlanCreate, jobID string) (api.OfflinePlaybackPlan, []api.JobItem, error) {
	var zero api.OfflinePlaybackPlan
	for _, name := range []string{"library.read", "media.read", "playback.control"} {
		if e := scope(c, name); e != nil {
			return zero, nil, e
		}
	}
	if s.options.Playback == nil || s.options.Assets == nil {
		return zero, nil, unavailable("missingService")
	}
	snapshot, e := s.options.Playback.OfflineSnapshot(ctx, r.SessionId)
	if e != nil {
		return zero, nil, e
	}
	if r.TargetKind != "iPhone" && r.TargetKind != "watch" || string(r.EngineProfile.Kind) != string(r.TargetKind) {
		return zero, nil, unavailable("offline_target_unsupported")
	}
	if snapshot.Session.TargetDeviceId != r.TargetDeviceId || snapshot.Session.State != "open" {
		return zero, nil, precondition("target_mismatch")
	}
	if len(snapshot.Queue.Entries) > 1000 {
		return zero, nil, maximum(uint64(len(snapshot.Queue.Entries)), 1000)
	}
	id := s.id("plan")
	entries := []api.OfflineManifestEntry{}
	items := []api.JobItem{}
	total := uint64(0)
	for _, q := range snapshot.Queue.Entries {
		if e = ctx.Err(); e != nil {
			return zero, items, e
		}
		var entry api.OfflineManifestEntry
		var available bool
		var err error
		if resolver, ok := s.options.Assets.(SnapshotAssetResolver); ok {
			entry, available, err = resolver.ResolveSnapshotAsset(ctx, c, q.TrackId, r.EngineProfile, snapshot)
		} else {
			entry, available, err = s.options.Assets.ResolveAsset(ctx, c, q.TrackId, r.EngineProfile)
		}
		if err != nil {
			return zero, items, err
		}
		if !available {
			failure := unavailable("offline_asset_unavailable").ErrorDTO()
			items = append(items, api.JobItem{ItemId: q.EntryId, Status: "failed", Error: &failure})
			continue
		}
		entry.EntryId = q.EntryId
		entry.TrackId = q.TrackId
		if entry.Processing.Equaliser.Bands == nil {
			entry.Processing.Equaliser.Bands = []api.EqualiserBand{}
		}
		if _, err := json.Marshal(entry); err != nil {
			return zero, items, apicore.InvalidRequest()
		}
		hash, err := hex.DecodeString(entry.Sha256)
		if err != nil || len(hash) != 32 || entry.AssetId == "" || entry.RenditionId == "" {
			return zero, items, apicore.InvalidRequest()
		}
		n, err := number(entry.ByteSize)
		if err != nil {
			return zero, items, err
		}
		if n > math.MaxUint64-total {
			return zero, items, maximum(math.MaxUint64, s.options.MaxOfflineBytes)
		}
		total += n
		entries = append(entries, entry)
	}
	if len(entries) == 0 {
		return zero, items, unavailable("offline_assets_unavailable")
	}
	if total > s.options.MaxOfflineBytes {
		return zero, items, maximum(total, s.options.MaxOfflineBytes)
	}
	h := sha256.New()
	for _, entry := range entries {
		_, _ = h.Write(encode(entry))
		_, _ = h.Write([]byte("\n"))
	}
	current := snapshot.Queue.CurrentEntryId
	position := snapshot.Runtime.PositionSeconds
	if current == nil || !slices.ContainsFunc(entries, func(e api.OfflineManifestEntry) bool { return e.EntryId == *current }) {
		current = pointer(entries[0].EntryId)
		position = 0
	}
	repeat := string(snapshot.Queue.Policy.Repeat)
	if repeat == "" {
		repeat = "off"
	}
	orders := ordersFor(id, entries, current)
	mode := 0
	if snapshot.Queue.Policy.Shuffle {
		mode = 1
	}
	initial := api.OfflineState{StateId: stateID(slices.Index(orders[mode], *current), mode == 1, repeat), EntryId: *current, Shuffle: mode == 1, Repeat: api.OfflineStateRepeat(repeat), PositionSeconds: position}
	now := s.options.Clock()
	until := now.Add(30 * 24 * time.Hour)
	if s.options.CredentialExpiry != nil {
		if expiry, ok := s.options.CredentialExpiry(r.TargetDeviceId); ok && expiry.Before(until) {
			until = expiry
		}
	}
	if !now.Before(until) {
		return zero, items, unavailable("offline_plan_expired")
	}
	epoch := "1"
	if snapshot.Session.OfflineExecution != nil {
		epoch = next(snapshot.Session.OfflineExecution.ExecutionEpoch)
	}
	actions := []api.OfflineAction{}
	for _, a := range actionNames {
		actions = append(actions, api.OfflineAction(a))
	}
	p := api.OfflinePlaybackPlan{PlanId: id, PlanRevision: "1", SessionId: r.SessionId, AuthorityDeviceId: snapshot.Session.AuthorityDeviceId, TargetDeviceId: r.TargetDeviceId, TargetKind: r.TargetKind, EngineProfile: r.EngineProfile, AuthorityEpoch: snapshot.Session.AuthorityEpoch, ExecutionEpoch: epoch, QueueRevision: snapshot.Queue.QueueRevision, EntryCount: len(entries), ManifestHash: hex.EncodeToString(h.Sum(nil)), ManifestPageRef: api.PageRef{Resource: "/offline-playback-plans/" + id + "/entries", SnapshotRevision: "1", Cursor: id}, TransitionPageRef: api.PageRef{Resource: "/offline-playback-plans/" + id + "/transitions", SnapshotRevision: "1", Cursor: id}, InitialState: initial, PreviousRestartThresholdMs: 3000, TransferState: api.OfflinePlanTransferState{PlanId: id, State: "receiving", MissingAssetIds: []string{}, Revision: "1"}, AllowedActions: actions, CreatedAt: now, ValidUntil: until}
	for _, entry := range entries {
		p.TransferState.MissingAssetIds = append(p.TransferState.MissingAssetIds, entry.AssetId)
	}
	transitions := makeTransitions(id, entries, current)
	record := api.OfflinePlanRecord{PlanId: id, State: "ready", ManifestPages: (len(entries) + 199) / 200, TransitionPages: (len(transitions) + 199) / 200}
	if jobID != "" {
		record.JobId = &jobID
	}
	e = s.update(ctx, func(snap repository.Snapshot, q *repository.CommitRequest) error {
		if e := ctx.Err(); e != nil {
			return e
		}
		session, e := load[api.PlaybackSession](snap, storage.PlaybackSessions, r.SessionId)
		if e != nil {
			return e
		}
		if session.Revision != snapshot.Session.Revision {
			return precondition("session_changed")
		}
		if jobID != "" {
			j, ok := snap.Job(jobID)
			if !ok {
				return apicore.NotFound()
			}
			var job api.Job
			if e = json.Unmarshal(j.Value, &job); e != nil {
				return e
			}
			if job.Status != "running" {
				return precondition("job_not_running")
			}
		}
		for i := 0; i < record.ManifestPages; i++ {
			add(q, storage.OfflineManifestPages, pageID(id, i), api.OfflineManifestPageRecord{PlanId: id, PageIndex: i, Items: entries[i*200 : min((i+1)*200, len(entries))]})
		}
		for i := 0; i < record.TransitionPages; i++ {
			add(q, storage.OfflineTransitionPages, pageID(id, i), api.OfflineTransitionPageRecord{PlanId: id, PageIndex: i, Items: transitions[i*200 : min((i+1)*200, len(transitions))]})
		}
		add(q, storage.OfflinePlanRecords, id, record)
		add(q, storage.OfflinePlans, id, p)
		return nil
	})
	return p, items, e
}
func (s *Service) AckOfflinePlaybackPlan(ctx context.Context, c application.Caller, r api.AckOfflinePlaybackPlanRequest) (api.OfflinePlanTransferState, error) {
	if e := scope(c, "receiver.report"); e != nil {
		return api.OfflinePlanTransferState{}, e
	}
	unlock := s.lock(r.Path.Id)
	defer unlock()
	var result api.OfflinePlanTransferState
	incomplete := false
	e := s.update(ctx, func(snap repository.Snapshot, q *repository.CommitRequest) error {
		p, record, e := s.planAt(snap, r.Path.Id)
		if e != nil {
			return e
		}
		if e = valid(record); e != nil {
			return e
		}
		if c.Principal.Kind != apicore.Device || c.Principal.DeviceID != p.TargetDeviceId {
			return apicore.PermissionDenied()
		}
		if r.Body.ExecutionEpoch != p.ExecutionEpoch {
			return precondition("execution_epoch_mismatch")
		}
		if r.Body.ManifestHash != p.ManifestHash {
			return precondition("manifest_hash_mismatch")
		}
		if record.State != "ready" && record.State != "transferring" && record.State != "verified" {
			return precondition("plan_not_ready")
		}
		entries, e := readPages[api.OfflineManifestEntry](snap, storage.OfflineManifestPages, p.PlanId, record.ManifestPages)
		if e != nil {
			return e
		}
		received, _, e := receipt[map[string]api.AssetReceipt](snap, "offline/assets/"+p.PlanId)
		if e != nil {
			return e
		}
		if received == nil {
			received = map[string]api.AssetReceipt{}
		}
		if len(r.Body.AssetReceipts) > 200 {
			return maximum(uint64(len(r.Body.AssetReceipts)), 200)
		}
		required := map[string]api.OfflineManifestEntry{}
		for _, entry := range entries {
			required[entry.AssetId] = entry
		}
		for _, a := range r.Body.AssetReceipts {
			expected, ok := required[a.AssetId]
			if !ok || a.Sha256 != expected.Sha256 || a.ByteSize != expected.ByteSize {
				return precondition("assets_incomplete")
			}
			received[a.AssetId] = a
		}
		missing := []string{}
		for _, a := range entries {
			receipt, ok := received[a.AssetId]
			if !ok || receipt.Sha256 != a.Sha256 || receipt.ByteSize != a.ByteSize {
				missing = append(missing, a.AssetId)
			}
		}
		incomplete = len(missing) > 0
		record.State = "transferring"
		if !incomplete {
			record.State = "verified"
			record.AckedAt = pointer(s.options.Clock())
		}
		q.Receipts = append(q.Receipts, repository.Receipt{Key: "offline/assets/" + p.PlanId, Response: encode(received)})
		add(q, storage.OfflinePlanRecords, p.PlanId, record)
		result = api.OfflinePlanTransferState{PlanId: p.PlanId, State: "verified", MissingAssetIds: []string{}, Revision: p.PlanRevision}
		return nil
	})
	if e == nil && incomplete {
		return result, precondition("assets_incomplete")
	}
	return result, e
}
func (s *Service) ActivateOfflinePlaybackPlan(ctx context.Context, c application.Caller, r api.ActivateOfflinePlaybackPlanRequest) (api.CommandReceipt, error) {
	if e := scope(c, "playback.control"); e != nil {
		return api.CommandReceipt{}, e
	}
	unlock := s.lock(r.Path.Id)
	defer unlock()
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return api.CommandReceipt{}, e
	}
	p, record, e := s.planAt(snap, r.Path.Id)
	snap.Close()
	if e != nil {
		return api.CommandReceipt{}, e
	}
	if e = valid(record); e != nil {
		return api.CommandReceipt{}, e
	}
	if r.Body.ExpectedRevision != p.PlanRevision {
		return api.CommandReceipt{}, precondition("revision_mismatch")
	}
	if r.Body.TargetDeviceId != p.TargetDeviceId {
		return api.CommandReceipt{}, precondition("target_mismatch")
	}
	if record.State != "verified" && record.State != "active" {
		return api.CommandReceipt{}, precondition("plan_not_verified")
	}
	start, e := s.startingSequence(ctx, p.TargetDeviceId)
	if e != nil {
		return api.CommandReceipt{}, e
	}
	session, e := s.options.Playback.ActivateOffline(ctx, c, p.SessionId, p, start, func(snap repository.Snapshot, session api.PlaybackSession, _ api.ObservationAck) (repository.CommitRequest, error) {
		_, record, e := s.planAt(snap, p.PlanId)
		if e != nil {
			return repository.CommitRequest{}, e
		}
		if e = valid(record); e != nil {
			return repository.CommitRequest{}, e
		}
		if record.State != "verified" {
			return repository.CommitRequest{}, precondition("plan_not_verified")
		}
		if _, exists, err := receipt[string](snap, successorKey(p.PlanId)); err != nil {
			return repository.CommitRequest{}, err
		} else if exists {
			return repository.CommitRequest{}, precondition("plan_superseded")
		}
		record.State = "active"
		record.ActivatedAt = pointer(s.options.Clock())
		record.StartingDeviceSequence = pointer(session.OfflineExecution.StartingDeviceSequence)
		q := repository.CommitRequest{Entities: []repository.EntityChange{change(storage.OfflinePlanRecords, p.PlanId, record)}}
		ancestor := p.BasePlanId
		for ancestor != nil {
			base, old, err := s.planAt(snap, *ancestor)
			if err != nil {
				return repository.CommitRequest{}, err
			}
			if old.State == "retired" && base.PlanId != *p.BasePlanId {
				break
			}
			if old.State == "expired" || old.State == "retired" {
				return repository.CommitRequest{}, precondition("revision_base_unavailable")
			}
			old.State = "retired"
			old.RetiredAt = pointer(s.options.Clock())
			q.Entities = append(q.Entities, change(storage.OfflinePlanRecords, base.PlanId, old))
			ancestor = base.BasePlanId
		}
		return q, nil
	})
	if e != nil {
		return api.CommandReceipt{}, e
	}
	return api.CommandReceipt{CommandId: "activate/" + p.PlanId + "/" + p.ExecutionEpoch, AcceptedRevision: session.Revision, Status: "applied", RequestId: c.RequestID}, nil
}
func (s *Service) startingSequence(ctx context.Context, origin string) (string, error) {
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return "", e
	}
	defer snap.Close()
	maxSequence := uint64(0)
	after := ""
	for {
		es, next := snap.List(storage.ObservationReceipts, repository.ListOptions{After: after, Limit: 1000})
		for _, item := range es {
			var receipt api.ObservationReceiptRecord
			if e = json.Unmarshal(item.Value, &receipt); e != nil {
				return "", e
			}
			if receipt.OriginDeviceId == origin {
				n, e := number(receipt.DeviceSequence)
				if e != nil {
					return "", e
				}
				maxSequence = max(maxSequence, n)
			}
		}
		if next == "" {
			break
		}
		after = next
	}
	if maxSequence == math.MaxUint64 {
		return "", apicore.InvalidRequest()
	}
	return fmt.Sprint(maxSequence + 1), snap.Err()
}
func (s *Service) RetireOfflinePlaybackPlan(ctx context.Context, c application.Caller, r api.RetireOfflinePlaybackPlanRequest) (api.OfflinePlanState, error) {
	if e := scope(c, "playback.control"); e != nil {
		return api.OfflinePlanState{}, e
	}
	unlock := s.lock(r.Path.Id)
	defer unlock()
	var result api.OfflinePlanState
	e := s.update(ctx, func(snap repository.Snapshot, q *repository.CommitRequest) error {
		p, record, e := s.planAt(snap, r.Path.Id)
		if e != nil {
			return e
		}
		if e = valid(record); e != nil {
			return e
		}
		if r.Body.ExpectedRevision != p.PlanRevision {
			return precondition("revision_mismatch")
		}
		switch record.State {
		case "active":
			record.State = "retiring"
		case "verified":
			record.State = "retired"
			record.RetiredAt = pointer(s.options.Clock())
		case "retiring", "retired":
		default:
			return precondition("plan_not_retirable")
		}
		add(q, storage.OfflinePlanRecords, p.PlanId, record)
		result = api.OfflinePlanState{PlanId: p.PlanId, State: api.OfflinePlanStateState(record.State), StopConfirmed: record.State == "retired", Revision: p.PlanRevision}
		return nil
	})
	return result, e
}
