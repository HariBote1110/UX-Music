package playback

import (
	"context"
	"fmt"
	"math"
	"slices"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// OfflineSnapshot fixes all three records at one repository revision.
type OfflineSnapshot struct {
	Session api.PlaybackSession
	Queue   api.PlaybackQueueRecord
	Runtime api.PlaybackRuntimeRecord
}

func (c *Core) OfflineSnapshot(ctx context.Context, id api.SessionId) (OfflineSnapshot, error) {
	if c.options.Repository == nil {
		return OfflineSnapshot{}, missing()
	}
	s, err := c.options.Repository.Snapshot(ctx)
	if err != nil {
		return OfflineSnapshot{}, err
	}
	defer s.Close()
	var v OfflineSnapshot
	var ok bool
	v.Session, ok, err = read[api.PlaybackSession](s, storage.PlaybackSessions, id)
	if err != nil {
		return v, err
	}
	if !ok {
		return v, apicore.NotFound()
	}
	v.Queue, ok, err = read[api.PlaybackQueueRecord](s, storage.PlaybackQueues, id)
	if err != nil {
		return v, err
	}
	if !ok {
		return v, apicore.InternalError()
	}
	v.Runtime, ok, err = read[api.PlaybackRuntimeRecord](s, storage.PlaybackRuntime, id)
	if err == nil && !ok {
		err = apicore.InternalError()
	}
	return v, err
}

// OfflineCommitHook joins offline records to the playback transaction. It must
// be pure: revision conflicts can invoke it again against a fresh snapshot.
type OfflineCommitHook func(repository.Snapshot, api.PlaybackSession, api.ObservationAck) (repository.CommitRequest, error)

func (t *transaction) offlineHooks(hooks []OfflineCommitHook, ack api.ObservationAck) error {
	for _, hook := range hooks {
		changes, err := hook(t.snap, t.session, ack)
		if err != nil {
			return err
		}
		t.request.Receipts = append(t.request.Receipts, changes.Receipts...)
		for _, e := range changes.Entities {
			if e.Delete {
				return apicore.InvalidRequest()
			}
			t.putRaw(e)
		}
	}
	return nil
}
func (t *transaction) putRaw(e repository.EntityChange) {
	t.request.Entities = append(t.request.Entities, e)
	t.request.ChangeLog = append(t.request.ChangeLog, repository.ChangeLogEntry{Collection: e.Collection, ID: e.ID, Value: e.Value})
	t.changed = true
}
func (c *Core) ActivateOffline(ctx context.Context, caller application.Caller, id api.SessionId, plan api.OfflinePlaybackPlan, start api.Sequence, hooks ...OfflineCommitHook) (api.PlaybackSession, error) {
	ctx, flushLifecycle := c.lifecycleScope(ctx)
	defer flushLifecycle()
	if err := scope(caller, "playback.control"); err != nil {
		return api.PlaybackSession{}, err
	}
	return mutate(ctx, c, caller, "activateOffline", plan.PlanId+"/"+plan.ExecutionEpoch, id, "", false, func(t *transaction) (api.PlaybackSession, error) {
		if plan.SessionId != id || t.session.TargetDeviceId != plan.TargetDeviceId || t.session.AuthorityEpoch != plan.AuthorityEpoch || t.session.QueueRevision != plan.QueueRevision {
			return api.PlaybackSession{}, precondition(t.previousRevision, "stale_plan")
		}
		epoch := "0"
		if t.session.OfflineExecution != nil {
			epoch = t.session.OfflineExecution.ExecutionEpoch
			if t.session.OfflineExecution.State != "retired" && plan.BasePlanId == nil {
				return api.PlaybackSession{}, precondition(t.previousRevision, "offline_execution_active")
			}
		}
		if (plan.BasePlanId == nil && increment(epoch) != plan.ExecutionEpoch) || (plan.BasePlanId != nil && number(plan.ExecutionEpoch) <= number(epoch)) {
			return api.PlaybackSession{}, precondition(t.previousRevision, "execution_epoch_mismatch")
		}
		if t.session.EngineInstanceId == nil {
			return api.PlaybackSession{}, precondition(t.previousRevision, "engine_required")
		}
		start, err := t.offlineStartingSequence(start, plan.TargetDeviceId)
		if err != nil {
			return api.PlaybackSession{}, err
		}
		if plan.BasePlanId != nil {
			ancestor := plan.BasePlanId
			matched := t.session.OfflineExecution == nil
			for ancestor != nil {
				base, ok, err := read[api.OfflinePlaybackPlan](t.snap, storage.OfflinePlans, *ancestor)
				if err != nil {
					return api.PlaybackSession{}, err
				}
				if !ok || base.SessionId != plan.SessionId {
					return api.PlaybackSession{}, precondition(t.previousRevision, "invalid_plan_ancestry")
				}
				if t.session.OfflineExecution != nil && base.PlanId == t.session.OfflineExecution.PlanId {
					matched = true
				}
				ancestor = base.BasePlanId
			}
			if !matched {
				return api.PlaybackSession{}, precondition(t.previousRevision, "unrelated_plan")
			}
			record, ok, err := read[api.OfflinePlanRecord](t.snap, storage.OfflinePlanRecords, plan.PlanId)
			if err != nil {
				return api.PlaybackSession{}, err
			}
			if !ok {
				return api.PlaybackSession{}, apicore.NotFound()
			}
			t.queue.Entries = []api.QueueEntry{}
			t.queue.PlayOrder = []string{}
			for page := 0; page < record.ManifestPages; page++ {
				manifest, ok, err := read[api.OfflineManifestPageRecord](t.snap, storage.OfflineManifestPages, fmt.Sprintf("%s/%020d", plan.PlanId, page))
				if err != nil {
					return api.PlaybackSession{}, err
				}
				if !ok {
					return api.PlaybackSession{}, apicore.InternalError()
				}
				for _, entry := range manifest.Items {
					t.queue.Entries = append(t.queue.Entries, api.QueueEntry{EntryId: entry.EntryId, TrackId: entry.TrackId, Position: len(t.queue.Entries)})
					t.queue.PlayOrder = append(t.queue.PlayOrder, entry.EntryId)
				}
			}
			t.queue.CurrentEntryId = ptr(plan.InitialState.EntryId)
			t.runtime.CurrentEntryId = ptr(plan.InitialState.EntryId)
			t.runtime.PositionSeconds = plan.InitialState.PositionSeconds
			t.runtime.PositionObservedAt = ptr(c.options.Clock())
			t.positionSampled = true
			t.queue.Policy.Shuffle = plan.InitialState.Shuffle
			t.queue.Policy.Repeat = api.QueuePolicyRepeat(plan.InitialState.Repeat)
			t.queueUpdated()
		}

		t.fence()
		t.session.ExecutionMode = "offlineExecuting"
		t.session.OfflineExecution = &api.OfflineExecution{PlanId: plan.PlanId, ExecutionEpoch: plan.ExecutionEpoch, StartingDeviceSequence: start, State: "activated", TargetKind: plan.TargetKind}
		var action api.DirectiveAction
		_ = action.FromActivateOfflinePlanDirectiveAction(api.ActivateOfflinePlanDirectiveAction{Kind: "activateOfflinePlan", PlanId: plan.PlanId, ExecutionEpoch: plan.ExecutionEpoch})
		t.emit(action, nil)
		t.topics["playback"] = true
		if err := t.offlineHooks(hooks, api.ObservationAck{}); err != nil {
			return api.PlaybackSession{}, err
		}
		return t.session, nil
	})
}

// OfflineFinalState carries phase separately because the public OfflineState
// currently describes only entry, modes and position.
type OfflineFinalState struct {
	State          api.OfflineState
	Phase          api.PlaybackSessionPhase
	TargetDeviceID api.DeviceId
	AuthorityEpoch api.Sequence
}

func (c *Core) CompleteOfflineReconcile(ctx context.Context, caller application.Caller, id api.SessionId, epoch api.Sequence, final OfflineFinalState, adopt bool, hooks ...OfflineCommitHook) (api.PlaybackSession, error) {
	ctx, flushLifecycle := c.lifecycleScope(ctx)
	defer flushLifecycle()
	if err := scope(caller, "receiver.report"); err != nil {
		return api.PlaybackSession{}, err
	}
	return mutate(ctx, c, caller, "completeOfflineReconcile", id+"/"+epoch, id, "", true, func(t *transaction) (api.PlaybackSession, error) {
		if t.session.OfflineExecution == nil || t.session.OfflineExecution.ExecutionEpoch != epoch {
			if t.session.OfflineExecution != nil && number(t.session.OfflineExecution.ExecutionEpoch) > number(epoch) {
				// Durable reports from an older plan may finish after activation.
				// Only complete their receipts; never adopt their playback state.
				if err := t.offlineHooks(hooks, api.ObservationAck{}); err != nil {
					return api.PlaybackSession{}, err
				}
				return t.session, nil
			}
			return api.PlaybackSession{}, precondition(t.previousRevision, "execution_epoch_mismatch")
		}
		if t.session.OfflineExecution.State == "retired" {
			return t.session, nil
		}
		adoptPosition := adopt && t.session.State != "closed" && t.session.TargetDeviceId == final.TargetDeviceID && t.session.AuthorityEpoch == final.AuthorityEpoch
		t.fence()
		t.session.AuthorityEpoch = increment(t.session.AuthorityEpoch)
		t.session.ExecutionMode = "online"
		t.session.OfflineExecution.State = "retired"
		if adoptPosition {
			if final.Phase != "playing" && final.Phase != "paused" && final.Phase != "stopped" && final.Phase != "preparing" {
				return api.PlaybackSession{}, apicore.InvalidRequest()
			}
			if final.State.EntryId == "" || t.index(final.State.EntryId) < 0 || math.IsNaN(final.State.PositionSeconds) || math.IsInf(final.State.PositionSeconds, 0) || final.State.PositionSeconds < 0 {
				return api.PlaybackSession{}, apicore.InvalidRequest()
			}
			t.queue.CurrentEntryId = ptr(final.State.EntryId)
			t.runtime.CurrentEntryId = ptr(final.State.EntryId)
			t.runtime.PositionSeconds = final.State.PositionSeconds
			t.positionSampled = true
			t.runtime.PositionObservedAt = ptr(c.options.Clock())
			t.queue.Policy.Shuffle = final.State.Shuffle
			t.queue.Policy.Repeat = api.QueuePolicyRepeat(final.State.Repeat)
			t.order()
			t.queueUpdated()
			t.session.Phase = final.Phase
		}
		if t.session.EngineInstanceId != nil && t.session.State != "closed" {
			phase := t.session.Phase
			if (phase == "playing" || phase == "paused" || phase == "preparing") && t.runtime.CurrentEntryId != nil {
				index := t.index(*t.runtime.CurrentEntryId)
				if index < 0 {
					return api.PlaybackSession{}, precondition(t.previousRevision, "current_entry_missing")
				}
				entry := t.queue.Entries[index]
				media, err := t.resolve(entry)
				if err != nil {
					return api.PlaybackSession{}, err
				}
				kind, err := media.Discriminator()
				if err != nil {
					return api.PlaybackSession{}, err
				}
				if kind == "unavailable" {
					t.session.Phase = "stopped"
					t.emitKind("stop")
				} else {
					if err = t.prepare(entry, media, t.runtime.EntryOccurrence, nil); err != nil {
						return api.PlaybackSession{}, err
					}
					dependency := t.session.DirectiveWatermark
					if t.runtime.PositionSeconds > 0 {
						var action api.DirectiveAction
						_ = action.FromSeekDirectiveAction(api.SeekDirectiveAction{Kind: "seek", PositionSeconds: t.runtime.PositionSeconds})
						dependency = t.emit(action, &dependency)
					}
					if phase == "playing" || phase == "preparing" {
						var action api.DirectiveAction
						_ = action.FromPlayDirectiveAction(api.PlayDirectiveAction{Kind: "play"})
						t.emit(action, &dependency)
					} else {
						t.emitKind("pause")
					}
				}
			} else {
				t.emitKind("stop")
			}
		}
		t.topics["playback"] = true
		if err := t.offlineHooks(hooks, api.ObservationAck{}); err != nil {
			return api.PlaybackSession{}, err
		}
		return t.session, nil
	})
}
func (c *Core) AcceptObservations(ctx context.Context, caller application.Caller, origin api.DeviceId, os []api.PlayObservation, epoch api.Sequence, planID api.PlanId, hooks ...OfflineCommitHook) (api.ObservationAck, error) {
	ctx, flushLifecycle := c.lifecycleScope(ctx)
	defer flushLifecycle()
	if err := scope(caller, "receiver.report"); err != nil {
		return api.ObservationAck{}, err
	}
	observations := slices.Clone(os)
	for i := range observations {
		o := &observations[i]
		if o.OriginDeviceId != origin || o.ExecutionEpoch != nil && *o.ExecutionEpoch != epoch || o.PlanId != nil && *o.PlanId != planID {
			return api.ObservationAck{}, apicore.InvalidRequest()
		}
		o.ExecutionEpoch = ptr(epoch)
		o.PlanId = ptr(planID)
	}
	return mutate(ctx, c, caller, "acceptOfflineObservations", "", "", "", true, func(t *transaction) (api.ObservationAck, error) {
		ack, err := t.acceptObservations(observations)
		if err == nil {
			err = t.offlineHooks(hooks, ack)
		}
		return ack, err
	})
}

func (t *transaction) offlineStartingSequence(requested, origin string) (string, error) {
	start := number(requested)
	if start == 0 {
		return "", apicore.InvalidRequest()
	}
	// A previous execution on this session reserved its starting sequence;
	// a rebase or re-activation must not undercut that floor even when the
	// earlier execution persisted no receipts.
	if t.session.OfflineExecution != nil {
		start = max(start, number(t.session.OfflineExecution.StartingDeviceSequence))
	}
	receipts, err := all[api.ObservationReceiptRecord](t.snap, storage.ObservationReceipts)
	if err != nil {
		return "", err
	}
	for _, r := range receipts {
		if r.OriginDeviceId == origin {
			if number(r.DeviceSequence) == math.MaxUint64 {
				return "", apicore.InvalidRequest()
			}
			start = max(start, number(r.DeviceSequence)+1)
		}
	}
	attachments, err := all[api.EngineAttachmentRecord](t.snap, storage.EngineAttachments)
	if err != nil {
		return "", err
	}
	for _, a := range attachments {
		if a.TargetDeviceId == origin {
			if number(a.ReportSequence) == math.MaxUint64 {
				return "", apicore.InvalidRequest()
			}
			start = max(start, number(a.ReportSequence)+1)
		}
	}
	reconciles, err := all[api.ReconcileRecord](t.snap, storage.OfflineReconciles)
	if err != nil {
		return "", err
	}
	for _, r := range reconciles {
		if r.OriginDeviceId == origin {
			for _, interval := range r.ReceivedRanges {
				if number(interval.Last) == math.MaxUint64 {
					return "", apicore.InvalidRequest()
				}
				start = max(start, number(interval.Last)+1)
			}
		}
	}
	return fmt.Sprint(start), nil
}

// OfflineSource pins and validates a queue source using the plan snapshot.
func (c *Core) OfflineSource(ctx context.Context, caller application.Caller, snap repository.Snapshot, source api.QueueSource) ([]string, error) {
	t := transaction{c: c, ctx: ctx, caller: caller, snap: snap}
	ids, err := t.source(source)
	if err == nil {
		err = t.validateTracks(ids)
	}
	return ids, err
}
