package playback

import (
	"context"
	"math"
	"sort"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/storage"
)

func (c *Core) CreatePlaybackSession(ctx context.Context, caller application.Caller, r api.CreatePlaybackSessionRequest) (api.PlaybackSession, error) {
	ctx, flushLifecycle := c.lifecycleScope(ctx)
	defer flushLifecycle()
	if err := scope(caller, "playback.control"); err != nil {
		return api.PlaybackSession{}, err
	}
	c.topology.Lock()
	defer c.topology.Unlock()
	return mutate(ctx, c, caller, "createPlaybackSession", "", "", "", false, func(t *transaction) (api.PlaybackSession, error) {
		sessions, err := all[api.PlaybackSession](t.snap, storage.PlaybackSessions)
		if err != nil {
			return api.PlaybackSession{}, err
		}
		for _, s := range sessions {
			if s.State != "closed" && s.TargetDeviceId == r.Body.TargetDeviceId {
				return api.PlaybackSession{}, apicore.ResourceBusy()
			}
		}
		id := c.id("ps")
		policy := api.QueuePolicy{Repeat: "off"}
		if r.Body.PolicyOverrides != nil {
			if err := applyPolicy(&policy, *r.Body.PolicyOverrides); err != nil {
				return api.PlaybackSession{}, err
			}
		}
		t.session = api.PlaybackSession{SessionId: id, Revision: "1", State: "open", Phase: "idle", AuthorityDeviceId: c.options.HostDeviceID, TargetDeviceId: r.Body.TargetDeviceId, AuthorityEpoch: "1", BootEpoch: c.options.BootEpoch, QueueRevision: "0", ExecutionMode: "online", DirectiveWatermark: "0", AckedDirectiveWatermark: "0", ResolvedPolicy: policy}
		// A new session starts at the persisted default volume, so the host player
		// plays at the level the user saved rather than at full volume.
		volume := 1.0
		settings, found, err := read[api.Settings](t.snap, storage.Settings, storage.SingletonID)
		if err != nil {
			return api.PlaybackSession{}, err
		}
		if found {
			volume = math.Max(0, math.Min(1, settings.Playback.DefaultVolume))
		}
		t.runtime = api.PlaybackRuntimeRecord{SessionId: id, Volume: volume, LastAcceptedReportSequence: "0"}
		t.queue = api.PlaybackQueueRecord{SessionId: id, QueueRevision: "0", Entries: []api.QueueEntry{}, PlayOrder: []string{}, Policy: policy}
		t.queueChanged = true
		t.topics["playback"] = true
		return t.session, nil
	})
}
func (c *Core) ClosePlaybackSession(ctx context.Context, caller application.Caller, r api.ClosePlaybackSessionRequest) (api.PlaybackSession, error) {
	ctx, flushLifecycle := c.lifecycleScope(ctx)
	defer flushLifecycle()
	if err := scope(caller, "playback.control"); err != nil {
		return api.PlaybackSession{}, err
	}
	c.topology.Lock()
	defer c.topology.Unlock()
	return mutate(ctx, c, caller, "closePlaybackSession", "", r.Path.Id, r.Body.ExpectedRevision, false, func(t *transaction) (api.PlaybackSession, error) {
		t.session.State = "closing"
		t.session.PendingClaim = nil
		t.runtime.PreparedEntryId = nil
		detached := t.session.EngineInstanceId == nil
		if !detached {
			a, err := t.currentAttachment()
			if err != nil {
				return api.PlaybackSession{}, err
			}
			detached = a.State == "detached"
		}
		if detached {
			t.fence()
			t.session.State = "closed"
			t.session.Phase = "stopped"
			t.runtime.InterruptedReason = ptr(api.PlaybackRuntimeRecordInterruptedReason("closed"))
		} else {
			t.emitKind("stop")
		}
		t.topics["playback"] = true
		return t.session, nil
	})
}
func (c *Core) SetPlaybackProcessing(ctx context.Context, caller application.Caller, r api.SetPlaybackProcessingRequest) (api.PlaybackProcessing, error) {
	ctx, flushLifecycle := c.lifecycleScope(ctx)
	defer flushLifecycle()
	if err := scope(caller, "playback.control"); err != nil {
		return api.PlaybackProcessing{}, err
	}
	return mutate(ctx, c, caller, "setPlaybackProcessing", "", r.Path.Id, r.Body.ExpectedRevision, false, func(t *transaction) (api.PlaybackProcessing, error) {
		t.runtime.Processing = &r.Body.Processing
		var a api.DirectiveAction
		directive := api.SetProcessingDirectiveAction{Kind: "setProcessing", Processing: r.Body.Processing}
		if t.queue.Policy.Analysed && r.Body.Processing.Normalisation && t.runtime.CurrentEntryId != nil && t.c.options.Loudness != nil {
			if i := t.index(*t.runtime.CurrentEntryId); i >= 0 {
				measured, ok, err := t.c.options.Loudness.IntegratedLoudness(ctx, t.queue.Entries[i].TrackId)
				if err != nil {
					return api.PlaybackProcessing{}, err
				}
				directive.GainDb = NormalisationGainDb(t.runtime.Processing, measured, ok)
			}
		}
		_ = a.FromSetProcessingDirectiveAction(directive)
		t.emit(a, nil)
		t.topics["playback"] = true
		return r.Body.Processing, nil
	})
}
func publicAttachment(a api.EngineAttachmentRecord) api.EngineAttachment {
	return api.EngineAttachment{AttachmentId: a.AttachmentId, State: api.EngineAttachmentState(a.State), AuthorityEpoch: a.AuthorityEpoch, ReportSequence: a.ReportSequence}
}
func (c *Core) AttachPlaybackEngine(ctx context.Context, caller application.Caller, r api.AttachPlaybackEngineRequest) (api.EngineAttachment, error) {
	ctx, flushLifecycle := c.lifecycleScope(ctx)
	defer flushLifecycle()
	if err := scope(caller, "receiver.report"); err != nil {
		return api.EngineAttachment{}, err
	}
	if !c.owns(caller, r.Body.TargetDeviceId) {
		return api.EngineAttachment{}, apicore.PermissionDenied()
	}
	c.topology.Lock()
	defer c.topology.Unlock()
	snap, err := c.options.Repository.Snapshot(ctx)
	if err != nil {
		return api.EngineAttachment{}, err
	}
	sessions, err := all[api.PlaybackSession](snap, storage.PlaybackSessions)
	_ = snap.Close()
	if err != nil {
		return api.EngineAttachment{}, err
	}
	id := ""
	for _, s := range sessions {
		if s.TargetDeviceId == r.Body.TargetDeviceId && s.State != "closed" {
			id = s.SessionId
			break
		}
	}
	return mutate(ctx, c, caller, "attachPlaybackEngine", "", id, "", true, func(t *transaction) (api.EngineAttachment, error) {
		attachments, err := all[api.EngineAttachmentRecord](t.snap, storage.EngineAttachments)
		if err != nil {
			return api.EngineAttachment{}, err
		}
		for _, a := range attachments {
			if a.TargetDeviceId != r.Body.TargetDeviceId || a.State == "detached" {
				continue
			}
			if a.EngineInstanceId == r.Body.EngineInstanceId {
				return publicAttachment(a), nil
			}
			t.detachRecord(&a, "replaced")
			t.put(storage.EngineAttachments, a.AttachmentId, a)
		}
		a := api.EngineAttachmentRecord{AttachmentId: c.id("attachment"), TargetDeviceId: r.Body.TargetDeviceId, EngineInstanceId: r.Body.EngineInstanceId, OwnerDeviceId: r.Body.TargetDeviceId, BootEpoch: r.Body.BootEpoch, Profile: r.Body.Profile, SupportedActions: r.Body.SupportedActions, State: "attachedIdle", AuthorityEpoch: "0", ReportSequence: "0", AttachedAt: c.options.Clock()}
		if id != "" {
			t.fence()
			// The replaced engine is detached above without a directive;
			// stop it explicitly (after the fence, so the stop is not
			// dropped by it) before the session moves to the new engine.
			if t.session.EngineInstanceId != nil {
				t.emitKind("stop")
			}
			t.session.AuthorityEpoch = increment(t.session.AuthorityEpoch)
			t.session.EngineInstanceId = ptr(a.EngineInstanceId)
			t.runtime.AttachmentId = ptr(a.AttachmentId)
			t.runtime.LastAcceptedReportSequence = "0"
			t.runtime.PreparedEntryId = nil
			if t.session.Phase == "playing" || t.session.Phase == "preparing" {
				t.session.Phase = "interrupted"
			}
			a.AuthorityEpoch = t.session.AuthorityEpoch
			a.State = "claimed"
			t.topics["playback"] = true
		}
		t.put(storage.EngineAttachments, a.AttachmentId, a)
		t.topics["outputs"] = true
		return publicAttachment(a), nil
	})
}
func (c *Core) DetachPlaybackEngine(ctx context.Context, caller application.Caller, r api.DetachPlaybackEngineRequest) (api.MutationReceipt, error) {
	ctx, flushLifecycle := c.lifecycleScope(ctx)
	defer flushLifecycle()
	if err := scope(caller, "receiver.report"); err != nil && caller.Principal.Kind != apicore.Local {
		return api.MutationReceipt{}, err
	}
	if r.Path.Id != r.Body.AttachmentId {
		return api.MutationReceipt{}, apicore.InvalidRequest()
	}
	c.topology.Lock()
	defer c.topology.Unlock()
	snap, err := c.options.Repository.Snapshot(ctx)
	if err != nil {
		return api.MutationReceipt{}, err
	}
	a, ok, err := read[api.EngineAttachmentRecord](snap, storage.EngineAttachments, r.Path.Id)
	sessions, listErr := all[api.PlaybackSession](snap, storage.PlaybackSessions)
	_ = snap.Close()
	if err != nil {
		return api.MutationReceipt{}, err
	}
	if listErr != nil {
		return api.MutationReceipt{}, listErr
	}
	if !ok {
		return api.MutationReceipt{}, apicore.NotFound()
	}
	if caller.Principal.Kind != apicore.Local && !c.owns(caller, a.OwnerDeviceId) {
		return api.MutationReceipt{}, apicore.PermissionDenied()
	}
	id := ""
	for _, s := range sessions {
		if s.State != "closed" && (s.TargetDeviceId == a.TargetDeviceId || s.PendingClaim != nil && s.PendingClaim.TargetDeviceId == a.TargetDeviceId && s.PendingClaim.EngineInstanceId == a.EngineInstanceId) {
			id = s.SessionId
			if s.TargetDeviceId == a.TargetDeviceId {
				break
			}
		}
	}
	unlock, err := c.lockRelated(ctx, id)
	if err != nil {
		return api.MutationReceipt{}, err
	}
	defer unlock()
	return mutateLocked(ctx, c, caller, "detachPlaybackEngine", "", id, "", true, c.memory(id), func(t *transaction) (api.MutationReceipt, error) {
		a, err := t.attachment(r.Path.Id)
		if err != nil {
			return api.MutationReceipt{}, err
		}
		t.detachRecord(&a, r.Body.Reason)
		t.put(storage.EngineAttachments, a.AttachmentId, a)
		if t.session.SessionId != "" && t.session.EngineInstanceId != nil && *t.session.EngineInstanceId == a.EngineInstanceId {
			if t.session.PendingClaim == nil {
				t.session.Phase = "interrupted"
			}
			t.runtime.InterruptedReason = ptr(api.PlaybackRuntimeRecordInterruptedReason("targetDetached"))
			t.runtime.PreparedEntryId = nil
			if t.session.State == "closing" {
				t.session.State = "closed"
				t.runtime.InterruptedReason = ptr(api.PlaybackRuntimeRecordInterruptedReason("closed"))
			}
			if t.session.PendingClaim != nil {
				t.fence()
				if err = t.tryCompleteClaim(t); err != nil {
					return api.MutationReceipt{}, err
				}
			}
			t.topics["playback"] = true
		}
		if t.session.PendingClaim != nil && t.session.PendingClaim.TargetDeviceId == a.TargetDeviceId && t.session.PendingClaim.EngineInstanceId == a.EngineInstanceId {
			t.session.PendingClaim = nil
			t.session.Phase = "interrupted"
			t.runtime.InterruptedReason = ptr(api.PlaybackRuntimeRecordInterruptedReason("targetDetached"))
			t.emitKind("stop")
			t.topics["playback"] = true
		}

		if err = t.finishWaitingClaims(); err != nil {
			return api.MutationReceipt{}, err
		}
		t.topics["outputs"] = true
		revision := t.session.Revision
		if revision == "" {
			revision = increment(t.snap.Revision())
		}
		return api.MutationReceipt{CommitId: c.id("commit"), AcceptedRevision: revision, RequestId: caller.RequestID}, nil
	})
}
func (t *transaction) findEngine(target, engine string) (api.EngineAttachmentRecord, error) {
	as, err := all[api.EngineAttachmentRecord](t.snap, storage.EngineAttachments)
	if err != nil {
		return api.EngineAttachmentRecord{}, err
	}
	for _, original := range as {
		a, err := t.attachment(original.AttachmentId)
		if err != nil {
			return api.EngineAttachmentRecord{}, err
		}
		if a.TargetDeviceId == target && a.EngineInstanceId == engine && a.State != "detached" {
			return a, nil
		}
	}
	return api.EngineAttachmentRecord{}, precondition(t.previousRevision, "engine_not_attached")
}
func (t *transaction) completeClaim() error {
	claim := t.session.PendingClaim
	if claim == nil {
		return nil
	}
	a, err := t.findEngine(claim.TargetDeviceId, claim.EngineInstanceId)
	if err != nil {
		return err
	}
	t.session.TargetDeviceId = claim.TargetDeviceId
	t.session.EngineInstanceId = ptr(claim.EngineInstanceId)
	t.runtime.AttachmentId = ptr(a.AttachmentId)
	t.runtime.LastAcceptedReportSequence = a.ReportSequence
	t.session.PendingClaim = nil
	a.AuthorityEpoch = t.session.AuthorityEpoch
	a.State = "claimed"
	t.put(storage.EngineAttachments, a.AttachmentId, a)
	if t.session.Phase == "playing" {
		return t.startCurrent()
	}
	return nil
}
func (c *Core) ClaimPlaybackTarget(ctx context.Context, caller application.Caller, r api.ClaimPlaybackTargetRequest) (api.PlaybackSession, error) {
	ctx, flushLifecycle := c.lifecycleScope(ctx)
	defer flushLifecycle()
	if err := scope(caller, "playback.control"); err != nil {
		return api.PlaybackSession{}, err
	}
	c.topology.Lock()
	defer c.topology.Unlock()
	return c.claimLocked(ctx, caller, "claimPlaybackTarget", r.Path.Id, r.Body)
}
func (c *Core) claimLocked(ctx context.Context, caller application.Caller, op, id string, claim api.TargetClaim) (api.PlaybackSession, error) {
	// Topology changes lock affected sessions in ID order; ordinary commands only lock their own session.
	snap, err := c.options.Repository.Snapshot(ctx)
	if err != nil {
		return api.PlaybackSession{}, err
	}
	sessions, err := all[api.PlaybackSession](snap, storage.PlaybackSessions)
	_ = snap.Close()
	if err != nil {
		return api.PlaybackSession{}, err
	}
	ids := []string{id}
	for _, s := range sessions {
		if s.SessionId != id && s.State != "closed" && (s.TargetDeviceId == claim.TargetDeviceId || s.PendingClaim != nil && s.PendingClaim.TargetDeviceId == claim.TargetDeviceId) {
			ids = append(ids, s.SessionId)
		}
	}
	sort.Strings(ids)
	for _, sid := range ids {
		c.memory(sid).mu.Lock()
	}
	defer func() {
		for i := len(ids) - 1; i >= 0; i-- {
			c.memory(ids[i]).mu.Unlock()
		}
	}()
	return mutateLocked(ctx, c, caller, op, "", id, claim.ExpectedRevision, false, c.memory(id), func(t *transaction) (api.PlaybackSession, error) {
		if t.session.PendingClaim != nil {
			return api.PlaybackSession{}, apicore.ResourceBusy()
		}
		if t.session.AuthorityEpoch != claim.ExpectedAuthorityEpoch {
			return api.PlaybackSession{}, precondition(t.previousRevision, "authority_epoch_mismatch")
		}
		_, err := t.findEngine(claim.TargetDeviceId, claim.EngineInstanceId)
		if err != nil {
			return api.PlaybackSession{}, err
		}
		currentSessions, err := all[api.PlaybackSession](t.snap, storage.PlaybackSessions)
		if err != nil {
			return api.PlaybackSession{}, err
		}
		for _, s := range currentSessions {
			if s.SessionId == id || s.State == "closed" {
				continue
			}
			if s.TargetDeviceId == claim.TargetDeviceId || s.PendingClaim != nil && s.PendingClaim.TargetDeviceId == claim.TargetDeviceId {
				if !claim.ReleasePrevious {
					return api.PlaybackSession{}, apicore.ResourceBusy()
				}
				if s.PendingClaim != nil {
					return api.PlaybackSession{}, apicore.ResourceBusy()
				}
				previous, err := t.related(s.SessionId)
				if err != nil {
					return api.PlaybackSession{}, err
				}
				previous.fence()
				previous.session.AuthorityEpoch = increment(previous.session.AuthorityEpoch)
				previous.session.State = "closing"
				previous.emitKind("stop")
				previous.topics["playback"] = true
				if previous.session.EngineInstanceId == nil {
					previous.session.State = "closed"
					previous.session.Phase = "stopped"
				}

			}
		}
		oldEngine := t.session.EngineInstanceId
		t.fence()
		t.session.AuthorityEpoch = increment(t.session.AuthorityEpoch)
		t.session.PendingClaim = &claim
		t.runtime.PreparedEntryId = nil
		if oldEngine != nil && (*oldEngine != claim.EngineInstanceId || t.session.TargetDeviceId != claim.TargetDeviceId) {
			t.emitKind("stop")
			if old, err := t.currentAttachment(); err == nil && old.State != "detached" {
				old.State = "releasing"
				old.AuthorityEpoch = t.session.AuthorityEpoch
				t.put(storage.EngineAttachments, old.AttachmentId, old)
			} else {
				if err = t.tryCompleteClaim(t); err != nil {
					return api.PlaybackSession{}, err
				}
			}
		} else {
			if err = t.tryCompleteClaim(t); err != nil {
				return api.PlaybackSession{}, err
			}
		}

		t.topics["playback"] = true
		t.topics["outputs"] = true
		return t.session, nil
	})
}
func (c *Core) SetPlaybackOutput(ctx context.Context, caller application.Caller, r api.SetPlaybackOutputRequest) (api.PlaybackSession, error) {
	ctx, flushLifecycle := c.lifecycleScope(ctx)
	defer flushLifecycle()
	if err := scope(caller, "playback.control"); err != nil {
		return api.PlaybackSession{}, err
	}
	c.topology.Lock()
	defer c.topology.Unlock()
	snap, err := c.options.Repository.Snapshot(ctx)
	if err != nil {
		return api.PlaybackSession{}, err
	}
	s, ok, err := read[api.PlaybackSession](snap, storage.PlaybackSessions, r.Path.Id)
	if err != nil || !ok {
		_ = snap.Close()
		if err != nil {
			return api.PlaybackSession{}, err
		}
		return s, apicore.NotFound()
	}
	outputs, err := c.outputs(snap)
	if err != nil {
		_ = snap.Close()
		return s, err
	}
	target, kind, hostName := "", "", ""
	for _, o := range outputs {
		if o.OutputId == r.Body.OutputId {
			if o.Availability != "available" {
				_ = snap.Close()
				return s, apicore.CapabilityUnavailable()
			}
			target, kind, hostName = o.TargetDeviceId, string(o.Kind), o.DisplayName
		}
	}
	as, err := all[api.EngineAttachmentRecord](snap, storage.EngineAttachments)
	_ = snap.Close()
	if err != nil {
		return s, err
	}
	if target == "" {
		return s, apicore.NotFound()
	}
	for _, a := range as {
		if a.TargetDeviceId == target && a.State != "detached" {
			claimed, err := c.claimLocked(ctx, caller, "setPlaybackOutput", r.Path.Id, api.TargetClaim{TargetDeviceId: target, EngineInstanceId: a.EngineInstanceId, ExpectedRevision: r.Body.ExpectedRevision, ExpectedAuthorityEpoch: s.AuthorityEpoch})
			if err != nil {
				return claimed, err
			}
			switch kind {
			case "hostAudio":
				return claimed, c.applyHostOutput(ctx, r.Body.OutputId, "")
			case "hostDevice":
				return claimed, c.applyHostOutput(ctx, r.Body.OutputId, hostName)
			}
			return claimed, nil
		}
	}
	return s, precondition(s.Revision, "engine_not_attached")
}

// applyHostOutput moves the host player to the chosen output and then stores the
// choice as the preference. A failed selection stores nothing.
func (c *Core) applyHostOutput(ctx context.Context, outputID api.OutputId, name string) error {
	if c.options.HostOutputSelect == nil {
		return nil
	}
	if err := c.options.HostOutputSelect(name); err != nil {
		return err
	}
	if c.options.PersistPreferredOutput == nil {
		return nil
	}
	return c.options.PersistPreferredOutput(ctx, string(outputID))
}
