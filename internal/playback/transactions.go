package playback

import (
	"context"
	"slices"
	"sort"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/storage"
)

func (t *transaction) saveInto(root *transaction) error {
	if t.session.SessionId == "" {
		return nil
	}
	if err := t.projectSession(); err != nil {
		return err
	}
	if t.queueChanged {
		t.session.QueueRevision = t.queue.QueueRevision
		root.put(storage.PlaybackQueues, t.session.SessionId, t.queue)
	}
	root.put(storage.PlaybackSessions, t.session.SessionId, t.session)
	root.put(storage.PlaybackRuntime, t.session.SessionId, t.runtime)
	if root != t {
		root.request.Entities = append(root.request.Entities, t.request.Entities...)
		root.request.ChangeLog = append(root.request.ChangeLog, t.request.ChangeLog...)
		root.published = append(root.published, t.published...)
		// t.dropped is not folded into root.dropped: acceptMemory files each
		// transaction's drops in its own session's retry lane.
	}
	return nil
}
func (t *transaction) related(id string) (*transaction, error) {
	if id == t.session.SessionId {
		return t, nil
	}
	if other := t.others[id]; other != nil {
		return other, nil
	}
	memory := t.c.memory(id)
	s, ok, err := read[api.PlaybackSession](t.snap, storage.PlaybackSessions, id)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, apicore.NotFound()
	}
	r, _, err := read[api.PlaybackRuntimeRecord](t.snap, storage.PlaybackRuntime, id)
	if err != nil {
		return nil, err
	}
	q, _, err := read[api.PlaybackQueueRecord](t.snap, storage.PlaybackQueues, id)
	if err != nil {
		return nil, err
	}
	other := &transaction{c: t.c, ctx: t.ctx, caller: t.caller, snap: t.snap, session: s, runtime: r, queue: q, pending: append([]api.PlaybackDirective{}, memory.pending...), acked: map[string]bool{}, topics: map[string]bool{}, previousRevision: s.Revision, reason: t.reason}
	other.advancePositionAnchor()
	other.root = t
	other.session.Revision = increment(s.Revision)
	for k, v := range memory.acked {
		other.acked[k] = v
	}
	if t.others == nil {
		t.others = map[string]*transaction{}
	}
	t.others[id] = other
	return other, nil
}

// lockRelated is called under the topology lock. Reports share that lock and
// still run in parallel when their sessions have no pending handoff in common.
func (c *Core) lockRelated(ctx context.Context, id string) (func(), error) {
	s, err := c.options.Repository.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	sessions, err := all[api.PlaybackSession](s, storage.PlaybackSessions)
	_ = s.Close()
	if err != nil {
		return nil, err
	}
	ids := []string{id}
	targets := map[string]bool{}
	for _, session := range sessions {
		if session.SessionId == id {
			targets[session.TargetDeviceId] = true
			if session.PendingClaim != nil {
				targets[session.PendingClaim.TargetDeviceId] = true
			}
		}
	}
	// Expand to a fixpoint: a session pulled in through a claim contributes
	// its own device and its claim's target as targets, so transitively
	// related sessions are locked too.
	included := map[string]bool{id: true}
	for changed := true; changed; {
		changed = false
		for _, session := range sessions {
			if session.State == "closed" || included[session.SessionId] {
				continue
			}
			if targets[session.TargetDeviceId] || session.PendingClaim != nil && targets[session.PendingClaim.TargetDeviceId] {
				included[session.SessionId] = true
				ids = append(ids, session.SessionId)
				if !targets[session.TargetDeviceId] {
					targets[session.TargetDeviceId] = true
					changed = true
				}
				if session.PendingClaim != nil && !targets[session.PendingClaim.TargetDeviceId] {
					targets[session.PendingClaim.TargetDeviceId] = true
					changed = true
				}
			}
		}
	}
	sort.Strings(ids)
	ids = slices.Compact(ids)
	for _, sid := range ids {
		c.memory(sid).mu.Lock()
	}
	return func() {
		for i := len(ids) - 1; i >= 0; i-- {
			c.memory(ids[i]).mu.Unlock()
		}
	}, nil
}
func (t *transaction) fence() {
	for _, d := range t.pending {
		t.dropped = append(t.dropped, d.DirectiveId)
	}
	t.pending = []api.PlaybackDirective{}
	t.acked = map[string]bool{}
	t.session.AckedDirectiveWatermark = t.session.DirectiveWatermark
	t.runtime.PreparedEntryId = nil
}
func (t *transaction) tryCompleteClaim(root *transaction) error {
	claim := t.session.PendingClaim
	if claim == nil {
		return nil
	}
	sessions, err := all[api.PlaybackSession](t.snap, storage.PlaybackSessions)
	if err != nil {
		return err
	}
	for _, s := range sessions {
		if s.SessionId == t.session.SessionId {
			continue
		}
		if other := root.others[s.SessionId]; other != nil {
			s = other.session
		}
		if s.SessionId == root.session.SessionId {
			s = root.session
		}
		if s.State != "closed" && s.TargetDeviceId == claim.TargetDeviceId {
			return nil
		}
	}
	if t.session.EngineInstanceId != nil && (t.session.TargetDeviceId != claim.TargetDeviceId || *t.session.EngineInstanceId != claim.EngineInstanceId) {
		old, err := t.currentAttachment()
		if err != nil {
			return err
		}
		if old.State != "detached" {
			for _, d := range t.pending {
				k, _ := d.Action.Discriminator()
				if k == "stop" && d.EngineInstanceId == old.EngineInstanceId {
					return nil
				}
			}
			old.State = "attachedIdle"
			t.put(storage.EngineAttachments, old.AttachmentId, old)
		}
	}
	return t.completeClaim()
}
func (t *transaction) finishWaitingClaims() error {
	sessions, err := all[api.PlaybackSession](t.snap, storage.PlaybackSessions)
	if err != nil {
		return err
	}
	for _, s := range sessions {
		if s.SessionId == t.session.SessionId {
			continue
		}
		if s.PendingClaim == nil || s.PendingClaim.TargetDeviceId != t.session.TargetDeviceId {
			continue
		}
		other, err := t.related(s.SessionId)
		if err != nil {
			return err
		}
		if err = other.tryCompleteClaim(t); err != nil {
			return err
		}
		if other.session.PendingClaim == nil {
			other.topics["playback"] = true
			other.topics["outputs"] = true
		}
	}
	return nil
}

func restoreError(dto api.ApiError) *apicore.APIError {
	e := &apicore.APIError{Code: string(dto.Code), Message: dto.Message, Retryable: dto.Retryable}
	if dto.CurrentRevision != nil {
		e.CurrentRevision = *dto.CurrentRevision
	}
	if dto.Details != nil {
		e.Details = dto.Details
	}
	if dto.ResourceId != nil {
		e.ResourceID = *dto.ResourceId
	}
	if dto.RequiredCapability != nil {
		e.RequiredCapability = *dto.RequiredCapability
	}
	return e
}
func noPlayableError() *apicore.APIError {
	e := apicore.CapabilityUnavailable()
	e.Details = api.CapabilityErrorDetails{Kind: "capability", Reason: "no_playable_entries"}
	return e
}

func (t *transaction) acceptMemory(m *sessionMemory) {
	m.pending = t.pending
	m.acked = t.acked
	m.retryDrops = append(m.retryDrops, t.dropped...)
	for sid, other := range t.others {
		if other.changed || len(other.topics) > 0 {
			memory := t.c.memory(sid)
			memory.pending = other.pending
			memory.acked = other.acked
			memory.retryDrops = append(memory.retryDrops, other.dropped...)
		}
	}
}
