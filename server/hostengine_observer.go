package server

import api "ux-music-sidecar/api/generated/go"

// observeHostState samples state changes on the executor writer, never on reads
// or periodic ticks. The caller deliberately ignores stale-authority errors.
func (h *hostEngine) observeHostState() error {
	if h.observer == nil || h.session == "" {
		return nil
	}
	snapshot := h.player.Snapshot()
	playing := snapshot.Playing && !snapshot.Paused
	rate := 0.0
	if playing {
		rate = 1
	}
	var duration *float64
	if snapshot.Duration > 0 {
		ms := snapshot.Duration * 1000
		duration = &ms
	}
	return h.observer.ObserveHostState(h.ctx, h.session, h.instance, h.epoch, api.PlaybackPositionAnchor{
		PositionMs: snapshot.Position * 1000,
		DurationMs: duration,
		AnchoredAt: h.clock().UTC(),
		Playing:    playing,
		Rate:       rate,
	})
}
