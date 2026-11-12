package playback

import (
	"context"
	"math"
	"strings"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/storage"
)

// HostStateObserver accepts state-change samples from the host executor. Samples
// are display anchors only; they never choose queue transitions or issue directives.
type HostStateObserver interface {
	ObserveHostState(context.Context, api.SessionId, api.EngineInstanceId, api.Sequence, api.PlaybackPositionAnchor) error
}

var _ HostStateObserver = (*Core)(nil)

func (t *transaction) advancePositionAnchor() {
	t.anchorRuntimePosition = t.runtime.PositionSeconds
	a := &t.session.PositionAnchor
	if !a.AnchoredAt.IsZero() && a.Playing {
		a.PositionMs += max(0, t.c.options.Clock().Sub(a.AnchoredAt).Seconds()) * 1000 * a.Rate
	}
}

func (t *transaction) projectController() error {
	a := &t.session.PositionAnchor
	if !t.hostAnchor {
		if t.positionSampled || a.AnchoredAt.IsZero() || t.anchorRuntimePosition != t.runtime.PositionSeconds || !sameEntry(t.session.CurrentEntryId, t.runtime.CurrentEntryId) {
			a.PositionMs = t.runtime.PositionSeconds * 1000
		}
		a.AnchoredAt = t.c.options.Clock().UTC()
		a.Playing = t.session.State == "open" && t.session.Phase == "playing"
		if a.Rate == 0 {
			a.Rate = 1
		}
	}
	if !sameEntry(t.session.CurrentEntryId, t.runtime.CurrentEntryId) && !t.hostAnchor {
		a.DurationMs = nil
	}
	if a.DurationMs == nil && t.runtime.CurrentEntryId != nil {
		if i := t.index(*t.runtime.CurrentEntryId); i >= 0 {
			track, _, err := read[api.Track](t.snap, storage.Tracks, t.queue.Entries[i].TrackId)
			if err != nil {
				return err
			}
			if track.DurationSeconds != nil {
				a.DurationMs = ptr(*track.DurationSeconds * 1000)
			}
		}
	}
	t.session.OutputId = nil
	if t.session.State != "closed" && t.session.EngineInstanceId != nil && t.runtime.AttachmentId != nil {
		attachment, err := t.currentAttachment()
		if err != nil {
			return err
		}
		if attachment.State != "detached" {
			output := "receiver/" + t.session.TargetDeviceId
			if t.session.TargetDeviceId == t.c.options.HostDeviceID {
				output = t.hostOutputID()
			}
			t.session.OutputId = &output
		}
	}
	t.session.CurrentEntryId = t.runtime.CurrentEntryId
	t.session.Volume = t.runtime.Volume
	return nil
}

// hostOutputID names the host output in use: the stored device preference when
// that device is listed now, otherwise hostAudio, which follows the default.
func (t *transaction) hostOutputID() string {
	settings, ok, err := read[api.Settings](t.snap, storage.Settings, storage.SingletonID)
	if err != nil || !ok || settings.Platform.PreferredOutputId == nil {
		return "hostAudio"
	}
	id := string(*settings.Platform.PreferredOutputId)
	if name, named := strings.CutPrefix(id, hostDeviceOutputPrefix); named && t.c.hostDeviceListed(name) {
		return id
	}
	return "hostAudio"
}

func sameEntry(a, b *string) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }

func (c *Core) ObserveHostState(ctx context.Context, id api.SessionId, engine api.EngineInstanceId, epoch api.Sequence, anchor api.PlaybackPositionAnchor) error {
	if anchor.AnchoredAt.IsZero() || anchor.PositionMs < 0 || anchor.Rate < 0 || math.IsNaN(anchor.PositionMs) || math.IsInf(anchor.PositionMs, 0) || math.IsNaN(anchor.Rate) || math.IsInf(anchor.Rate, 0) {
		return apicore.InvalidRequest()
	}
	if anchor.DurationMs != nil && (*anchor.DurationMs < 0 || math.IsNaN(*anchor.DurationMs) || math.IsInf(*anchor.DurationMs, 0)) {
		return apicore.InvalidRequest()
	}
	caller := application.Caller{Principal: apicore.LocalPrincipal(), RequestID: c.id("hostState")}
	_, err := mutate(ctx, c, caller, "observeHostState", "", id, "", false, func(t *transaction) (bool, error) {
		if t.session.TargetDeviceId != c.options.HostDeviceID || t.session.EngineInstanceId == nil || *t.session.EngineInstanceId != engine || t.session.AuthorityEpoch != epoch || t.session.ExecutionMode != "online" {
			return false, precondition(t.previousRevision, "stale_authority")
		}
		attachment, err := t.currentAttachment()
		if err != nil {
			return false, err
		}
		if attachment.State == "detached" {
			return false, precondition(t.previousRevision, "engine_detached")
		}
		if anchor.AnchoredAt.Before(t.session.PositionAnchor.AnchoredAt) {
			return false, precondition(t.previousRevision, "stale_position_anchor")
		}
		t.session.PositionAnchor = anchor
		t.hostAnchor = true
		t.topics["playback"] = true
		// Keep the actual engine sample available to the existing command semantics.
		t.runtime.PositionSeconds = anchor.PositionMs / 1000
		t.runtime.PositionObservedAt = &anchor.AnchoredAt
		return true, nil
	})
	return err
}
