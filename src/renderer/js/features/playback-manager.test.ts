import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { elements, state, PLAYBACK_MODES } from '../core/state.js';
import type { PlaybackView } from './playback-session.js';

// The playback session controller is replaced by a fake so these tests only
// assert what the manager asks Go to do (and how it mirrors Go's view).
const session = vi.hoisted(() => ({
    start: vi.fn(),
    stop: vi.fn(),
    getView: vi.fn(),
    onView: vi.fn(() => () => undefined),
    refresh: vi.fn(async () => undefined),
    settled: vi.fn(async () => undefined),
    playQueue: vi.fn(async () => undefined),
    playCollection: vi.fn(async () => false),
    command: vi.fn(async () => undefined),
    seek: vi.fn(async () => undefined),
    setVolume: vi.fn(async () => undefined),
    jumpTo: vi.fn(async () => undefined),
    setShuffle: vi.fn(async () => undefined),
    setRepeat: vi.fn(async () => undefined),
}));
vi.mock('./playback-session.js', () => ({ getPlaybackSession: () => session }));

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
        outputId: null,
        anchor: { durationMs: null, positionMs: 0, anchoredAt: '2026-01-01T00:00:00Z', playing: false, rate: 1 },
        ...overrides,
    };
}

beforeAll(() => {
    // jsdom の本物の window を使い、Electron ブリッジだけを差し込む。
    (window as unknown as { electronAPI: unknown }).electronAPI = {
        CHANNELS: { SEND: {}, ON: {}, INVOKE: {} },
        send: () => {},
        invoke: () => Promise.resolve(null),
        on: () => {},
        removeListener: () => {},
        removeAllListeners: () => {},
    };
});

beforeEach(() => {
    for (const fn of Object.values(session)) (fn as ReturnType<typeof vi.fn>).mockClear?.();
    session.getView.mockReturnValue(view());
    elements.shuffleBtn = document.createElement('button');
    elements.loopBtn = document.createElement('button');
    elements.notificationText = document.createElement('span');
    elements.notificationToast = document.createElement('div');
});

describe('playSong', () => {
    it('hands the whole list and the clicked index to Go as a new queue', async () => {
        const { playSong } = await import('./playback-manager.js');
        const songs = [{ id: 'a' }, { id: 'b' }, { id: 'c' }];

        await playSong(1, songs);

        expect(session.playQueue).toHaveBeenCalledWith(['a', 'b', 'c'], 1);
        expect(session.jumpTo).not.toHaveBeenCalled();
    });

    it('sends remote catalogue tracks too: download and availability are Go decisions', async () => {
        const { playSong } = await import('./playback-manager.js');

        await playSong(0, [{ id: 'r1', syncAvailability: 'remote', syncSourceDeviceId: 'dev_x', syncSourceTrackId: 't' }, { id: 'l1' }]);

        expect(session.playQueue).toHaveBeenCalledWith(['r1', 'l1'], 0);
    });

    it('jumps within the existing queue when no list is given', async () => {
        const { playSong } = await import('./playback-manager.js');

        await playSong(2);

        expect(session.jumpTo).toHaveBeenCalledWith(2);
        expect(session.playQueue).not.toHaveBeenCalled();
    });

    it('does nothing for an index outside the supplied list', async () => {
        const { playSong } = await import('./playback-manager.js');

        await playSong(5, [{ id: 'a' }]);

        expect(session.playQueue).not.toHaveBeenCalled();
    });

    it('keeps overlapping calls in order and survives a failed one', async () => {
        const { playSong } = await import('./playback-manager.js');
        const order: string[] = [];
        session.playQueue.mockImplementationOnce(async () => { await new Promise((r) => setTimeout(r, 5)); order.push('first'); throw new Error('boom'); });
        session.playQueue.mockImplementationOnce(async () => { order.push('second'); });
        const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);

        const first = playSong(0, [{ id: 'a' }]).catch(() => undefined);
        const second = playSong(0, [{ id: 'b' }]);
        await Promise.all([first, second]);

        expect(order).toEqual(['first', 'second']);
        warn.mockRestore();
    });
});

describe('transport and policy', () => {
    it('playNextSong and playPrevSong ask Go to move; the renderer picks nothing', async () => {
        const { playNextSong, playPrevSong } = await import('./playback-manager.js');

        playNextSong();
        playPrevSong();

        expect(session.command).toHaveBeenNthCalledWith(1, 'next');
        expect(session.command).toHaveBeenNthCalledWith(2, 'previous');
    });

    it('toggleShuffle requests the opposite of the shuffle Go reported and saves the user preference', async () => {
        const bridge = await import('../core/bridge.js');
        const { toggleShuffle } = await import('./playback-manager.js');
        const saveSettings = vi.spyOn(bridge.musicApi, 'saveSettings').mockImplementation(() => undefined as any);
        session.getView.mockReturnValue(view({ policy: { shuffle: false, repeat: 'off', analysed: false } }));

        toggleShuffle();

        expect(session.setShuffle).toHaveBeenCalledWith(true);
        expect(saveSettings).toHaveBeenCalledWith({ isShuffled: true });
        saveSettings.mockRestore();
    });

    it('setRepeatMode sends exactly the chosen repeat and saves the user preference', async () => {
        const bridge = await import('../core/bridge.js');
        const { setRepeatMode } = await import('./playback-manager.js');
        const saveSettings = vi.spyOn(bridge.musicApi, 'saveSettings').mockImplementation(() => undefined as any);

        setRepeatMode('one');

        expect(session.setRepeat).toHaveBeenCalledWith('one');
        expect(saveSettings).toHaveBeenCalledWith({ playbackMode: PLAYBACK_MODES.LOOP_ONE });
        saveSettings.mockRestore();
    });

    it('currentRepeat reports the repeat Go holds', async () => {
        const { currentRepeat } = await import('./playback-manager.js');
        session.getView.mockReturnValue(view({ policy: { shuffle: false, repeat: 'all', analysed: false } }));

        expect(currentRepeat()).toBe('all');
    });

    it('no longer exports a cycling toggle or the playback-work helper', async () => {
        const manager = await import('./playback-manager.js') as Record<string, unknown>;

        expect(manager.toggleLoopMode).toBeUndefined();
        expect(manager.runPlaySongWork).toBeUndefined();
    });
});

describe('playSong with a collection', () => {
    it('starts an album or playlist by reference and sends no track ids when Go knows it', async () => {
        const { playSong } = await import('./playback-manager.js');
        session.playCollection.mockResolvedValueOnce(true);

        await playSong(2, [{ id: 'a' }, { id: 'b' }, { id: 'c' }], { kind: 'album', title: 'Blue Album' });

        expect(session.playCollection).toHaveBeenCalledWith({ kind: 'album', title: 'Blue Album' }, 2);
        expect(session.playQueue).not.toHaveBeenCalled();
    });

    it('falls back to the track ids when Go does not list the collection', async () => {
        const { playSong } = await import('./playback-manager.js');
        session.playCollection.mockResolvedValueOnce(false);

        await playSong(1, [{ id: 'a' }, { id: 'b' }], { kind: 'playlist', title: 'Night Drive' });

        expect(session.playQueue).toHaveBeenCalledWith(['a', 'b'], 1);
    });
});

describe('applyPlaybackView', () => {
    const noop = () => undefined;

    it('shows the volume Go reports on the slider unless the user is dragging it', async () => {
        const { applyPlaybackView } = await import('./playback-manager.js');
        const slider = document.createElement('input');
        document.body.appendChild(slider);
        elements.volumeSlider = slider;
        const deps = { updatePlayingIndicators: noop, renderQueueView: noop, updateNowPlayingView: noop, loadLyricsForSong: noop, updateShuffleLoopButtons: noop, syncEmbedPlayerForTrack: noop, startEmbed: noop };

        applyPlaybackView(view({ volume: 0.4 }), deps);
        expect(slider.value).toBe('0.4');

        slider.focus();
        applyPlaybackView(view({ volume: 0.9 }), deps);
        expect(slider.value).toBe('0.4');
        slider.remove();
    });

    it('mirrors the session view into the renderer state and redraws', async () => {
        const { applyPlaybackView } = await import('./playback-manager.js');
        const findSong = (id: string) => (id === 'a' ? { id: 'a', title: 'A' } : null);
        const updatePlayingIndicators = vi.fn();
        const renderQueueView = vi.fn();
        const updateNowPlayingView = vi.fn();
        const loadLyricsForSong = vi.fn();
        const updateShuffleLoopButtons = vi.fn();

        applyPlaybackView(view({
            trackIds: ['a', 'b'], entryIds: ['qe_0', 'qe_1'], currentEntryId: 'qe_1', currentIndex: 1,
            policy: { shuffle: true, repeat: 'one', analysed: false },
        }), {
            findSong, updatePlayingIndicators, renderQueueView, updateNowPlayingView, loadLyricsForSong,
            updateShuffleLoopButtons, syncEmbedPlayerForTrack: noop, startEmbed: noop,
        });

        expect(state.playbackQueue).toEqual([{ id: 'a', title: 'A' }, { id: 'b', path: '', title: '', artist: '', album: '' }]);
        expect(state.currentSongIndex).toBe(1);
        expect(state.isShuffled).toBe(true);
        expect(state.playbackMode).toBe(PLAYBACK_MODES.LOOP_ONE);
        expect(updatePlayingIndicators).toHaveBeenCalledOnce();
        expect(renderQueueView).toHaveBeenCalledOnce();
        expect(updateShuffleLoopButtons).toHaveBeenCalledWith(true, PLAYBACK_MODES.LOOP_ONE);
        expect(updateNowPlayingView).toHaveBeenCalledWith(state.playbackQueue[1]);
        expect(loadLyricsForSong).toHaveBeenCalledWith(state.playbackQueue[1]);
    });

    it('reflects an empty session as no current song', async () => {
        const { applyPlaybackView } = await import('./playback-manager.js');
        const updateNowPlayingView = vi.fn();

        applyPlaybackView(view(), {
            findSong: () => null, updatePlayingIndicators: noop, renderQueueView: noop, updateNowPlayingView,
            loadLyricsForSong: noop, updateShuffleLoopButtons: noop, syncEmbedPlayerForTrack: noop, startEmbed: noop,
        });

        expect(state.playbackQueue).toEqual([]);
        expect(state.currentSongIndex).toBe(-1);
        expect(updateNowPlayingView).toHaveBeenCalledWith(null);
    });

    it('starts the official YouTube embed once per newly current YouTube entry (embed stays on its own path until B3b)', async () => {
        const { applyPlaybackView } = await import('./playback-manager.js');
        const startEmbed = vi.fn();
        const deps = {
            findSong: (id: string) => ({ id, type: id.startsWith('yt') ? 'youtube' : 'local', title: id }),
            updatePlayingIndicators: noop, renderQueueView: noop, updateNowPlayingView: noop, loadLyricsForSong: noop,
            updateShuffleLoopButtons: noop, syncEmbedPlayerForTrack: noop, startEmbed,
        };
        applyPlaybackView(view({ trackIds: ['l1'], entryIds: ['qe_0'], currentEntryId: 'qe_0', currentIndex: 0 }), deps);
        const youtubeView = view({ trackIds: ['l1', 'yt1'], entryIds: ['qe_0', 'qe_1'], currentEntryId: 'qe_1', currentIndex: 1 });

        applyPlaybackView(youtubeView, deps);
        applyPlaybackView(youtubeView, deps);
        expect(startEmbed).toHaveBeenCalledTimes(1);
        expect(startEmbed).toHaveBeenCalledWith(expect.objectContaining({ id: 'yt1' }));

        applyPlaybackView(view({ trackIds: ['l1', 'yt1'], entryIds: ['qe_0', 'qe_1'], currentEntryId: 'qe_0', currentIndex: 0 }), deps);
        expect(startEmbed).toHaveBeenCalledTimes(1);
    });
});

describe('refreshQueueDisplayFromGoState', () => {
    it('re-reads the session once the library has loaded so queue items gain library data', async () => {
        const { refreshQueueDisplayFromGoState } = await import('./playback-manager.js');

        await refreshQueueDisplayFromGoState({ isWails: () => true });

        expect(session.refresh).toHaveBeenCalledOnce();
    });

    it('does nothing outside Wails', async () => {
        const { refreshQueueDisplayFromGoState } = await import('./playback-manager.js');

        await refreshQueueDisplayFromGoState({ isWails: () => false });

        expect(session.refresh).not.toHaveBeenCalled();
    });
});

describe('initPlaybackSession', () => {
    it('applies the persisted shuffle and repeat to a session it had to create', async () => {
        const { initPlaybackSession } = await import('./playback-manager.js');
        session.start.mockResolvedValue({ created: true });

        await initPlaybackSession({ settings: { isShuffled: true, playbackMode: PLAYBACK_MODES.LOOP_ALL }, restorePark: async () => undefined });

        expect(session.setShuffle).toHaveBeenCalledWith(true);
        expect(session.setRepeat).toHaveBeenCalledWith('all');
    });

    it('applies the persisted volume to a session it had to create', async () => {
        const { initPlaybackSession } = await import('./playback-manager.js');
        session.start.mockResolvedValue({ created: true });

        await initPlaybackSession({ settings: { volume: 0.4 }, restorePark: async () => undefined });

        expect(session.setVolume).toHaveBeenCalledWith(0.4);
    });

    it('leaves a session that already existed exactly as Go holds it', async () => {
        const { initPlaybackSession } = await import('./playback-manager.js');
        session.start.mockResolvedValue({ created: false });

        await initPlaybackSession({ settings: { isShuffled: true, playbackMode: PLAYBACK_MODES.LOOP_ALL }, restorePark: async () => undefined });

        expect(session.setShuffle).not.toHaveBeenCalled();
        expect(session.setRepeat).not.toHaveBeenCalled();
    });

    it('follows the session view and restores the parked UI after the session is up', async () => {
        const { initPlaybackSession } = await import('./playback-manager.js');
        session.start.mockResolvedValue({ created: false });
        const restorePark = vi.fn(async () => undefined);

        await initPlaybackSession({ settings: {}, restorePark });

        expect(session.onView).toHaveBeenCalledOnce();
        expect(restorePark).toHaveBeenCalledOnce();
    });
});

describe('handleRemoteEmbedCommandEvent', () => {
    it('plays when toggled while paused', async () => {
        const { handleRemoteEmbedCommandEvent } = await import('./playback-manager.js');
        const playCurrent = vi.fn();
        const pauseCurrent = vi.fn();
        const isPlaying = vi.fn(() => false);

        handleRemoteEmbedCommandEvent({ action: 'toggle' }, { playCurrent, pauseCurrent, isPlaying });

        expect(playCurrent).toHaveBeenCalledOnce();
        expect(pauseCurrent).not.toHaveBeenCalled();
    });

    it('pauses when toggled while playing', async () => {
        const { handleRemoteEmbedCommandEvent } = await import('./playback-manager.js');
        const playCurrent = vi.fn();
        const pauseCurrent = vi.fn();
        const isPlaying = vi.fn(() => true);

        handleRemoteEmbedCommandEvent({ action: 'toggle' }, { playCurrent, pauseCurrent, isPlaying });

        expect(pauseCurrent).toHaveBeenCalledOnce();
        expect(playCurrent).not.toHaveBeenCalled();
    });

    it('routes play/pause/stop to their respective embed-aware player functions', async () => {
        const { handleRemoteEmbedCommandEvent } = await import('./playback-manager.js');
        const playCurrent = vi.fn();
        const pauseCurrent = vi.fn();
        const stop = vi.fn();

        handleRemoteEmbedCommandEvent({ action: 'play' }, { playCurrent, pauseCurrent, stop });
        handleRemoteEmbedCommandEvent({ action: 'pause' }, { playCurrent, pauseCurrent, stop });
        handleRemoteEmbedCommandEvent({ action: 'stop' }, { playCurrent, pauseCurrent, stop });

        expect(playCurrent).toHaveBeenCalledOnce();
        expect(pauseCurrent).toHaveBeenCalledOnce();
        expect(stop).toHaveBeenCalledOnce();
    });

    it('seeks to the numeric value carried by the payload', async () => {
        const { handleRemoteEmbedCommandEvent } = await import('./playback-manager.js');
        const seek = vi.fn();

        handleRemoteEmbedCommandEvent({ action: 'seek', value: 42.5 }, { seek });

        expect(seek).toHaveBeenCalledWith(42.5);
    });

    it('ignores a seek payload with a non-numeric value', async () => {
        const { handleRemoteEmbedCommandEvent } = await import('./playback-manager.js');
        const seek = vi.fn();

        handleRemoteEmbedCommandEvent({ action: 'seek', value: 'nope' }, { seek });

        expect(seek).not.toHaveBeenCalled();
    });

    it('ignores non-object or malformed payloads', async () => {
        const { handleRemoteEmbedCommandEvent } = await import('./playback-manager.js');
        const playCurrent = vi.fn();
        const pauseCurrent = vi.fn();
        const stop = vi.fn();
        const seek = vi.fn();

        handleRemoteEmbedCommandEvent(null, { playCurrent, pauseCurrent, stop, seek });
        handleRemoteEmbedCommandEvent(undefined, { playCurrent, pauseCurrent, stop, seek });
        handleRemoteEmbedCommandEvent('toggle', { playCurrent, pauseCurrent, stop, seek });

        expect(playCurrent).not.toHaveBeenCalled();
        expect(pauseCurrent).not.toHaveBeenCalled();
        expect(stop).not.toHaveBeenCalled();
        expect(seek).not.toHaveBeenCalled();
    });
});

describe('handleQueuePlayEmbedEvent', () => {
    it('plays the full library song when the embed item id is known', async () => {
        const { handleQueuePlayEmbedEvent } = await import('./playback-manager.js');
        const librarySong = { id: 'yt1', type: 'youtube', title: 'Known', sourceURL: 'https://youtu.be/xyz' };
        const playEmbedItem = vi.fn(async () => true);
        const playbackStarted = vi.fn();
        const loadLyricsForSong = vi.fn();

        await handleQueuePlayEmbedEvent({ id: 'yt1', type: 'youtube', path: 'https://youtu.be/xyz', title: 'Stub' }, {
            findSong: () => librarySong,
            playEmbedItem,
            playbackStarted,
            loadLyricsForSong,
        });

        expect(playEmbedItem).toHaveBeenCalledWith(librarySong);
        expect(loadLyricsForSong).toHaveBeenCalledWith(librarySong);
        expect(playbackStarted).not.toHaveBeenCalled();
    });

    it('falls back to a reconstructed song when the item is not in the library', async () => {
        const { handleQueuePlayEmbedEvent } = await import('./playback-manager.js');
        const playEmbedItem = vi.fn(async () => true);

        await handleQueuePlayEmbedEvent(
            { id: 'yt2', type: 'youtube', path: 'https://youtu.be/abc', title: 'Fallback', artist: 'A', album: 'Al' },
            { findSong: () => null, playEmbedItem, playbackStarted: vi.fn(), loadLyricsForSong: vi.fn() },
        );

        expect(playEmbedItem).toHaveBeenCalledWith({
            id: 'yt2', type: 'youtube', path: 'https://youtu.be/abc', title: 'Fallback', artist: 'A', album: 'Al',
        });
    });

    it('does not count a play when the embed player failed to mount', async () => {
        const { handleQueuePlayEmbedEvent } = await import('./playback-manager.js');
        const playbackStarted = vi.fn();

        await handleQueuePlayEmbedEvent({ id: 'yt1', type: 'youtube', path: 'https://youtu.be/xyz' }, {
            findSong: () => ({ id: 'yt1' }),
            playEmbedItem: vi.fn(async () => false),
            playbackStarted,
            loadLyricsForSong: vi.fn(),
        });

        expect(playbackStarted).not.toHaveBeenCalled();
    });

    it('ignores a malformed payload', async () => {
        const { handleQueuePlayEmbedEvent } = await import('./playback-manager.js');
        const playEmbedItem = vi.fn();

        await handleQueuePlayEmbedEvent(null, { playEmbedItem });
        await handleQueuePlayEmbedEvent(undefined, { playEmbedItem });

        expect(playEmbedItem).not.toHaveBeenCalled();
    });
});
