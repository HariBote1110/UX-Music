// Pure mapping between the host playback session (see playback-session.ts)
// and the renderer's `state` shape. No DOM, no bridge calls: the queue, its
// order, shuffle and repeat all belong to Go; this module only translates
// what Go reported into the fields the existing UI code reads
// (state.playbackQueue / currentSongIndex / isShuffled / playbackMode).

import { PLAYBACK_MODES } from '../core/state.js';
import type { Song } from '../../types/domain.js';
import type { PlaybackView, RepeatMode } from './playback-session.js';

export interface MappedQueueState {
    playbackQueue: Song[];
    currentSongIndex: number;
    isShuffled: boolean;
    playbackMode: string;
}

const REPEAT_TO_MODE: Record<string, string> = {
    off: PLAYBACK_MODES.NORMAL,
    all: PLAYBACK_MODES.LOOP_ALL,
    one: PLAYBACK_MODES.LOOP_ONE,
};

const MODE_TO_REPEAT: Record<string, RepeatMode> = {
    [PLAYBACK_MODES.NORMAL]: 'off',
    [PLAYBACK_MODES.LOOP_ALL]: 'all',
    [PLAYBACK_MODES.LOOP_ONE]: 'one',
};

/** Contract repeat ("off"/"all"/"one") -> JS PLAYBACK_MODES. Unknown/missing defaults to NORMAL. */
export function fromGoLoopMode(repeat: unknown): string {
    if (typeof repeat !== 'string') return PLAYBACK_MODES.NORMAL;
    return REPEAT_TO_MODE[repeat] ?? PLAYBACK_MODES.NORMAL;
}

/** JS PLAYBACK_MODES -> contract repeat. Unknown defaults to "off". */
export function toGoLoopMode(mode: unknown): RepeatMode {
    if (typeof mode !== 'string') return 'off';
    return MODE_TO_REPEAT[mode] ?? 'off';
}

/**
 * The repeat value the repeat button asks for after `current` (the value Go
 * reported). The contract only sets an explicit value, so a one-button
 * control has to name one; Go still validates and applies it.
 */
export function repeatAfter(current: RepeatMode): RepeatMode {
    return current === 'off' ? 'all' : current === 'all' ? 'one' : 'off';
}

/**
 * Resolves a queue track id to a Song for the UI. Prefers the full library
 * entry; a track the library does not know yet becomes an id-only Song.
 */
export function hydrateTrack(trackId: string, findSong: (id: string) => Song | null | undefined): Song {
    const song = trackId ? findSong(trackId) : null;
    if (song) return song;
    return { id: trackId, path: '', title: '', artist: '', album: '' };
}

/** Maps a session view into the renderer's queue-related state fields. */
export function mapViewToQueueState(
    view: PlaybackView | null | undefined,
    findSong: (id: string) => Song | null | undefined,
): MappedQueueState {
    return {
        playbackQueue: (view?.trackIds ?? []).map((trackId) => hydrateTrack(trackId, findSong)),
        currentSongIndex: view?.currentIndex ?? -1,
        isShuffled: Boolean(view?.policy.shuffle),
        playbackMode: fromGoLoopMode(view?.policy.repeat),
    };
}
