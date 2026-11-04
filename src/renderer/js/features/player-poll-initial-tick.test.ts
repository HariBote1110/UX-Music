import { beforeAll, afterEach, describe, expect, it, vi } from 'vitest';

const session = vi.hoisted(() => ({
    getView: vi.fn(),
    refresh: vi.fn(async () => undefined),
    command: vi.fn(async () => undefined),
    seek: vi.fn(async () => undefined),
    onView: vi.fn(() => () => undefined),
}));
vi.mock('./playback-session.js', () => ({ getPlaybackSession: () => session }));

beforeAll(() => {
    (window as unknown as { electronAPI: unknown }).electronAPI = {
        CHANNELS: { SEND: {}, ON: {}, INVOKE: {} },
        send: () => {},
        invoke: () => Promise.resolve(null),
        on: () => {},
        removeListener: () => {},
        removeAllListeners: () => {},
    };
});

afterEach(() => {
    delete (window as unknown as { go?: unknown }).go;
    vi.useRealTimers();
    vi.resetModules();
    document.body.innerHTML = '';
});

async function mountControls() {
    const { initElements } = await import('../core/state.js');
    document.body.innerHTML = `
        <button id="play-pause-btn"></button><input id="progress-bar" /><input id="volume-slider" value="1" />
        <button id="volume-icon-btn"></button><button id="shuffle-btn"></button><button id="loop-btn"></button>
        <span id="current-time"></span><span id="total-duration"></span>
    `;
    initElements();
}

// park からの復帰直後は WebView 再生成で表示用の時計がゼロ初期化されるが、Go の再生は続いている。
// 最初の tick は待たずに発火し、Go が返した位置アンカーから現在位置を出す。
describe('playback clock', () => {
    it('reads position, duration and playing from the session anchor on the first tick, never from AudioGetStatus', async () => {
        vi.useFakeTimers();
        vi.setSystemTime(new Date('2026-01-01T00:00:02.000Z'));
        const AudioGetStatus = vi.fn();
        (window as unknown as { go: unknown }).go = { server: { App: { AudioGetStatus } } };
        session.getView.mockReturnValue({
            phase: 'playing',
            currentIndex: 0,
            anchor: { positionMs: 10_000, anchoredAt: '2026-01-01T00:00:00.000Z', playing: true, rate: 1 },
        });
        const { state } = await import('../core/state.js');
        state.playbackQueue = [{ id: 'a', duration: 200 }] as never;
        state.currentSongIndex = 0;
        await mountControls();

        const { initPlayer, getCurrentTime, getDuration, isPlaying } = await import('./player.js');
        await initPlayer(null, { onNextSong: () => {}, onPrevSong: () => {} });
        await vi.advanceTimersByTimeAsync(0);

        expect(getCurrentTime()).toBeCloseTo(12, 1);
        expect(getDuration()).toBe(200);
        expect(isPlaying()).toBe(true);
        expect(AudioGetStatus).not.toHaveBeenCalled();
    });

    it('asks the session for a fresh anchor now and then, because pause and seek from other clients raise no event', async () => {
        vi.useFakeTimers();
        (window as unknown as { go: unknown }).go = { server: { App: {} } };
        session.getView.mockReturnValue(null);
        session.refresh.mockClear();
        await mountControls();

        const { initPlayer } = await import('./player.js');
        await initPlayer(null, { onNextSong: () => {}, onPrevSong: () => {} });
        await vi.advanceTimersByTimeAsync(10_000);

        expect(session.refresh).toHaveBeenCalled();
    });
});
