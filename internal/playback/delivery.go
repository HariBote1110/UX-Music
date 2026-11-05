package playback

import (
	"context"
	"errors"
	"sort"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/storage"
)

// DeliveryError reports the most recent post-commit delivery failure. A failure
// does not undo an accepted command; receivers recover using pending directives.
func (c *Core) DeliveryError() error {
	c.deliveryMu.Lock()
	defer c.deliveryMu.Unlock()
	return c.deliveryError
}
func (c *Core) deliver(ctx context.Context, m *sessionMemory, published []api.PlaybackDirective) error {
	if c.options.Directives == nil {
		return nil
	}
	var dropErr, errorPublish error
	if len(m.retryDrops) > 0 {
		dropErr = c.options.Directives.Drop(ctx, append([]api.DirectiveId{}, m.retryDrops...))
		if dropErr == nil {
			m.retryDrops = nil
		}
	}
	if len(published) > 0 {
		errorPublish = c.options.Directives.Publish(ctx, published)
	}
	return errors.Join(dropErr, errorPublish)
}

// Redeliver resends the current in-memory lane after a connection or sink failure.
// Publish must be idempotent by directive ID. It must copy retained DTOs.
func (c *Core) Redeliver(ctx context.Context, caller application.Caller, id api.SessionId) error {
	if err := scope(caller, "receiver.report"); err != nil {
		return err
	}
	m := c.memory(id)
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := c.options.Repository.Snapshot(ctx)
	if err != nil {
		return err
	}
	session, ok, err := read[api.PlaybackSession](s, storage.PlaybackSessions, id)
	_ = s.Close()
	if err != nil {
		return err
	}
	if !ok {
		return apicore.NotFound()
	}
	if !c.owns(caller, session.TargetDeviceId) {
		return apicore.PermissionDenied()
	}
	err = c.deliver(ctx, m, append([]api.PlaybackDirective{}, m.pending...))
	c.deliveryMu.Lock()
	c.deliveryError = err
	c.deliveryMu.Unlock()
	return err
}
func (t *transaction) invalidations(repositoryRevision string) []Invalidation {
	out := []Invalidation{}
	topics := []string{}
	for topic := range t.topics {
		topics = append(topics, topic)
	}
	sort.Strings(topics)
	for _, topic := range topics {
		event := Invalidation{Topic: topic, ResourceID: t.session.SessionId, Revision: t.session.Revision, RequestID: t.caller.RequestID, OccurredAt: t.c.options.Clock()}
		switch topic {
		case "playback":
			event.Kind = "playback.transitioned"
			operation := t.reason
			if t.noPlayable {
				operation = "no_playable_entries"
			}
			// Every operation that can publish the playback topic is mapped in
			// transitionReason; TestEveryTransactionOperationIsClassified keeps it complete.
			reason, _ := transitionReason(operation)
			_ = event.Payload.FromPlaybackTransitioned(api.PlaybackTransitioned{Kind: "playback.transitioned", SessionId: t.session.SessionId, AuthorityEpoch: t.session.AuthorityEpoch, EntryId: t.runtime.CurrentEntryId, Reason: reason})
		case "queue":
			event.Kind = "queue.changed"
			event.Revision = t.queue.QueueRevision
			_ = event.Payload.FromQueueChanged(api.QueueChanged{Kind: "queue.changed", SessionId: t.session.SessionId, QueueRevision: t.queue.QueueRevision, TotalEntries: len(t.queue.Entries), PageRef: t.c.pageRef(t.caller, "queue/"+t.session.SessionId, t.queue.QueueRevision)})
		case "outputs":
			event.Kind = "outputs.changed"
			event.ResourceID = "outputs"
			event.Revision = repositoryRevision
			_ = event.Payload.FromOutputsChanged(api.OutputsChanged{Kind: "outputs.changed", OutputsRevision: repositoryRevision, DefaultOutputId: ptr("hostAudio")})
		case "history":
			event.Topic = "library"
			event.Kind = "library.statisticsChanged"
			event.ResourceID = "history"
			event.Revision = repositoryRevision
			tracks := []string{}
			for _, e := range t.request.Entities {
				if e.Collection == storage.TrackStatistics {
					tracks = append(tracks, e.ID)
				}
			}
			_ = event.Payload.FromStatisticsChanged(api.StatisticsChanged{Kind: "library.statisticsChanged", LibraryRevision: repositoryRevision, CommitId: "playback/" + repositoryRevision, TrackIds: &tracks})
		}
		out = append(out, event)
	}
	return out
}

// transitionReason is the single choke point from a transaction operation name
// to the playback.transitioned reason enum. It reports false for operations
// that never publish the playback topic.
func transitionReason(operation string) (api.PlaybackTransitionedReason, bool) {
	switch operation {
	case "createPlaybackSession":
		return api.PlaybackTransitionedReasonCreatePlaybackSession, true
	case "closePlaybackSession":
		return api.PlaybackTransitionedReasonClosePlaybackSession, true
	case "commandPlayback":
		return api.PlaybackTransitionedReasonCommandPlayback, true
	case "replaceQueue":
		return api.PlaybackTransitionedReasonReplaceQueue, true
	case "editQueue":
		return api.PlaybackTransitionedReasonEditQueue, true
	case "setQueuePolicy":
		return api.PlaybackTransitionedReasonSetQueuePolicy, true
	case "setPlaybackProcessing":
		return api.PlaybackTransitionedReasonSetPlaybackProcessing, true
	case "attachPlaybackEngine":
		return api.PlaybackTransitionedReasonAttachPlaybackEngine, true
	case "detachPlaybackEngine":
		return api.PlaybackTransitionedReasonDetachPlaybackEngine, true
	case "claimPlaybackTarget":
		return api.PlaybackTransitionedReasonClaimPlaybackTarget, true
	case "setPlaybackOutput":
		return api.PlaybackTransitionedReasonSetPlaybackOutput, true
	case "reportPlaybackEngine":
		return api.PlaybackTransitionedReasonReportPlaybackEngine, true
	case "observeHostState":
		return api.PlaybackTransitionedReasonObserveHostState, true
	case "activateOffline":
		return api.PlaybackTransitionedReasonActivateOffline, true
	case "completeOfflineReconcile":
		return api.PlaybackTransitionedReasonCompleteOfflineReconcile, true
	case "recover":
		return api.PlaybackTransitionedReasonRecover, true
	case "no_playable_entries":
		return api.PlaybackTransitionedReasonNoPlayableEntries, true
	}
	return "", false
}
