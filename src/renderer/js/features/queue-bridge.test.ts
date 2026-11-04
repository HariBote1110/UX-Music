import { describe, expect, it, vi } from 'vitest';
import {
    fromGoLoopMode,
    hydrateTrack,
    mapViewToQueueState,
    repeatAfter,
    toGoLoopMode,
} from './queue-bridge.js';
import { PLAYBACK_MODES } from '../core/state.js';
import type { PlaybackView } from './playback-session.js';

function view(overrides: Partial<PlaybackView> = {}): PlaybackView {
    return {
        sessionId: 'ps_1',
        sessionRevision: '3',
        phase: 'playing',
        policy: { shuffle: false, repeat: 'off', analysed: false },
        entryIds: [],
        trackIds: [],
        currentEntryId: null,
        currentIndex: -1,
        volume: 1,
        anchor: { positionMs: 0, anchoredAt: '2026-01-01T00:00:00Z', playing: false, rate: 1 },
        ...overrides,
    };
}

describe('toGoLoopMode / fromGoLoopMode', () => {
    it('maps every JS playback mode to its contract repeat value', () => {
        expect(toGoLoopMode(PLAYBACK_MODES.NORMAL)).toBe('off');
        expect(toGoLoopMode(PLAYBACK_MODES.LOOP_ALL)).toBe('all');
        expect(toGoLoopMode(PLAYBACK_MODES.LOOP_ONE)).toBe('one');
    });

    it('falls back to "off" for an unknown JS mode', () => {
        expect(toGoLoopMode('bogus')).toBe('off');
    });

    it('maps every contract repeat value back to its JS counterpart', () => {
        expect(fromGoLoopMode('off')).toBe(PLAYBACK_MODES.NORMAL);
        expect(fromGoLoopMode('all')).toBe(PLAYBACK_MODES.LOOP_ALL);
        expect(fromGoLoopMode('one')).toBe(PLAYBACK_MODES.LOOP_ONE);
    });

    it('falls back to NORMAL for an unknown/missing value', () => {
        expect(fromGoLoopMode('bogus')).toBe(PLAYBACK_MODES.NORMAL);
        expect(fromGoLoopMode(undefined)).toBe(PLAYBACK_MODES.NORMAL);
    });
});

describe('repeatAfter', () => {
    it('names the value the repeat button requests next, from the repeat Go reported', () => {
        expect(repeatAfter('off')).toBe('all');
        expect(repeatAfter('all')).toBe('one');
        expect(repeatAfter('one')).toBe('off');
    });
});

describe('hydrateTrack', () => {
    it('prefers the full library song when found by id', () => {
        const librarySong = { id: 's1', title: 'Full', artist: 'A', artwork: { full: 'x.webp' } };
        const findSong = vi.fn(() => librarySong);

        expect(hydrateTrack('s1', findSong)).toBe(librarySong);
        expect(findSong).toHaveBeenCalledWith('s1');
    });

    it('falls back to an id-only song when the track is not in the library yet', () => {
        expect(hydrateTrack('s9', () => null)).toEqual({ id: 's9', path: '', title: '', artist: '', album: '' });
    });
});

describe('mapViewToQueueState', () => {
    it('hydrates the tracks and carries the current index and Go policy through', () => {
        const findSong = (id: string) => (id === 'a' ? { id: 'a', title: 'A' } : null);
        const result = mapViewToQueueState(view({
            trackIds: ['a', 'b'],
            entryIds: ['qe_0', 'qe_1'],
            currentIndex: 1,
            policy: { shuffle: true, repeat: 'all', analysed: false },
        }), findSong);

        expect(result.playbackQueue).toEqual([
            { id: 'a', title: 'A' },
            { id: 'b', path: '', title: '', artist: '', album: '' },
        ]);
        expect(result.currentSongIndex).toBe(1);
        expect(result.isShuffled).toBe(true);
        expect(result.playbackMode).toBe(PLAYBACK_MODES.LOOP_ALL);
    });

    it('maps an empty session to an empty queue with no current song', () => {
        expect(mapViewToQueueState(view(), () => null)).toEqual({
            playbackQueue: [],
            currentSongIndex: -1,
            isShuffled: false,
            playbackMode: PLAYBACK_MODES.NORMAL,
        });
    });

    it('degrades gracefully on a missing view', () => {
        expect(mapViewToQueueState(null, () => null)).toEqual({
            playbackQueue: [],
            currentSongIndex: -1,
            isShuffled: false,
            playbackMode: PLAYBACK_MODES.NORMAL,
        });
    });
});
