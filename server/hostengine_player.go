package server

import (
	"math"
	"strings"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/pkg/audio"
)

// HostPlayer is exclusively owned by the executor while it is attached.
// Product startup leaves this nil until the legacy callback cutover in
// progress/api-redesign/phase2-plan.md (Phase 4/5).
type HostPlayer interface {
	Play(string, float64) error
	Pause() error
	Resume() error
	Stop() error
	Seek(float64) error
	SetVolume(float64)
	SetNormalisationGain(float64)
	SetOnFinished(func())
	Snapshot() audio.PlaybackSnapshot
}

// AudioHostPlayer adapts an existing player without taking ownership of Close.
type AudioHostPlayer struct{ *audio.Player }

var _ HostPlayer = AudioHostPlayer{}

type hostPrepared struct {
	entry, track, path string
	gain               float64
	occurrence         int
}

func hostPrepareKey(session, epoch, sequence string) string {
	return session + "/" + epoch + "/" + sequence
}
func (h *hostEngine) execute(d api.PlaybackDirective) error {
	kind, err := d.Action.Discriminator()
	if err != nil {
		return apicore.CapabilityUnavailable()
	}
	switch kind {
	case "prepare":
		a, err := d.Action.AsPrepareDirectiveAction()
		if err != nil {
			return err
		}
		snap, err := h.runtime.repo.Snapshot(h.ctx)
		if err != nil {
			return err
		}
		defer snap.Close()
		queue, err := runtimeRead[api.PlaybackQueueRecord](snap, storage.PlaybackQueues, d.SessionId)
		if err != nil {
			return err
		}
		for _, entry := range queue.Entries {
			if entry.EntryId == a.EntryId {
				locator, err := runtimeRead[api.FileLocator](snap, storage.FileLocators, entry.TrackId)
				if err != nil {
					return err
				}
				p := hostPrepared{entry: a.EntryId, track: entry.TrackId, path: locator.Path}
				if a.GainDb != nil {
					p.gain = *a.GainDb
				}
				if a.EntryOccurrence != nil {
					p.occurrence = *a.EntryOccurrence
				}
				h.prepared[hostPrepareKey(d.SessionId, d.AuthorityEpoch, d.DirectiveSequence)] = p
				return nil
			}
		}
		return apicore.NotFound()
	case "play":
		if d.DependsOnSequence == nil {
			return apicore.CapabilityUnavailable()
		}
		key := hostPrepareKey(d.SessionId, d.AuthorityEpoch, *d.DependsOnSequence)
		prepared, ok := h.prepared[key]
		if !ok {
			return apicore.NotFound()
		}
		// Prefetch prepares never change the active entry. The play directive
		// identifies its prepare even if a later command has changed the queue.
		for preparedKey := range h.prepared {
			prefix := hostPrepareKey(d.SessionId, d.AuthorityEpoch, "")
			if strings.HasPrefix(preparedKey, prefix) && hostNumber(strings.TrimPrefix(preparedKey, prefix)) <= hostNumber(d.DirectiveSequence) {
				delete(h.prepared, preparedKey)
			}
		}
		previous := h.current
		h.current = prepared
		finish := hostFinish{session: d.SessionId, epoch: d.AuthorityEpoch, entry: prepared}
		h.player.SetOnFinished(func() {
			event := finish
			event.snapshot = h.player.Snapshot()
			select {
			case h.finished <- event:
			case <-h.ctx.Done():
			default:
			}
		})
		if previous.entry == prepared.entry && h.player.Snapshot().Paused {
			h.current.gain = previous.gain
			h.player.SetNormalisationGain(math.Pow(10, (prepared.gain-previous.gain)/20))
			return h.player.Resume()
		}
		h.player.SetNormalisationGain(1)
		return h.player.Play(prepared.path, math.Pow(10, prepared.gain/20))
	case "pause":
		return h.player.Pause()
	case "stop":
		h.current = hostPrepared{}
		return h.player.Stop()
	case "seek":
		a, err := d.Action.AsSeekDirectiveAction()
		if err != nil {
			return err
		}
		return h.player.Seek(a.PositionSeconds)
	case "setVolume":
		a, err := d.Action.AsSetVolumeDirectiveAction()
		if err != nil {
			return err
		}
		h.player.SetVolume(math.Max(0, math.Min(1, a.Volume)))
		return nil
	case "setProcessing":
		a, err := d.Action.AsSetProcessingDirectiveAction()
		if err != nil {
			return err
		}
		gain := 1.0
		if h.current.entry != "" {
			desiredDb := 0.0
			snap, err := h.runtime.repo.Snapshot(h.ctx)
			if err != nil {
				return err
			}
			queue, err := runtimeRead[api.PlaybackQueueRecord](snap, storage.PlaybackQueues, d.SessionId)
			_ = snap.Close()
			if err != nil {
				return err
			}
			if a.Processing.Normalisation && queue.Policy.Analysed {
				measured, ok, err := (runtimeLoudness{repo: h.runtime.repo}).IntegratedLoudness(h.ctx, h.current.track)
				if err != nil {
					return err
				}
				if ok && !math.IsNaN(measured) && !math.IsInf(measured, 0) {
					desiredDb = math.Max(-24, math.Min(12, a.Processing.TargetLufs-measured))
				}
			}
			gain = math.Pow(10, (desiredDb-h.current.gain)/20)
		}
		h.player.SetNormalisationGain(gain)
		return nil
	default:
		return apicore.CapabilityUnavailable()
	}
}
