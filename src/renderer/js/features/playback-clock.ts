// Position, duration and play state for the UI, derived from the position
// anchor Go reports (PlaybackSession.positionAnchor). Go says where playback
// was and whether it is running at `anchoredAt`; the renderer only advances
// that by the elapsed wall-clock time times `rate`. No legacy status polling.

import type { PlaybackView } from './playback-session.js';

export interface PlaybackClock {
    position: number;
    duration: number;
    playing: boolean;
    paused: boolean;
}

/**
 * The duration is the anchor's `durationMs` (Go's engine duration, or its own track fallback).
 * `trackDuration` (seconds, 0 when unknown) is used only when the anchor reports null.
 */
export function clockFromAnchor(
    view: Pick<PlaybackView, 'phase' | 'anchor'> | null | undefined,
    nowMs: number,
    trackDuration: number,
): PlaybackClock {
    if (!view) return { position: 0, duration: 0, playing: false, paused: false };
    const { anchor } = view;
    const duration = anchor.durationMs !== null && anchor.durationMs !== undefined && Number.isFinite(anchor.durationMs)
        ? Math.max(0, anchor.durationMs) / 1000
        : trackDuration;
    const base = Number.isFinite(anchor.positionMs) ? Math.max(0, anchor.positionMs) / 1000 : 0;
    const anchoredAtMs = Date.parse(anchor.anchoredAt);
    const rate = Number.isFinite(anchor.rate) ? anchor.rate : 1;
    const elapsed = anchor.playing && Number.isFinite(anchoredAtMs) ? Math.max(0, nowMs - anchoredAtMs) / 1000 * rate : 0;
    let position = base + elapsed;
    if (Number.isFinite(duration) && duration > 0) position = Math.min(position, duration);
    return {
        position,
        duration: Number.isFinite(duration) && duration > 0 ? duration : 0,
        playing: Boolean(anchor.playing),
        paused: view.phase === 'paused',
    };
}
