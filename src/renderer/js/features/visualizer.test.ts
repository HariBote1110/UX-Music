import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { RISE_DURATION_MS } from './visualizer-animator.js';
import { BAR_MAX_HEIGHT_PX, BAR_MIN_HEIGHT_PX } from './visualizer-geometry.js';

type Visualizer = typeof import('./visualizer.js');

interface FakeObserver {
    callback: (entries: Array<{ isIntersecting: boolean }>) => void;
    observe: ReturnType<typeof vi.fn>;
    disconnect: ReturnType<typeof vi.fn>;
}

const env = vi.hoisted(() => ({
    playing: true,
    app: null as null | Record<string, unknown>,
    state: { visualizerMode: 'dynamic', userPreferredVisualizerFps: 0 } as {
        visualizerMode: string;
        userPreferredVisualizerFps: number;
    },
    clock: { now: 1000 },
    frameQueue: [] as Array<(ts: number) => void>,
    observers: [] as FakeObserver[],
}));

vi.mock('../core/state.js', () => ({
    state: env.state,
    elements: { mainContent: null },
}));
vi.mock('./player.js', () => ({ isPlaying: () => env.playing }));
vi.mock('../core/bridge.js', () => ({ getWailsApp: () => env.app }));

let visualizer: Visualizer;
let handlers: Record<string, (payload: unknown) => void> = {};

function makeTarget(): HTMLElement {
    const el = document.createElement('div');
    el.className = 'playing-indicator';
    for (let i = 0; i < 6; i++) {
        const bar = document.createElement('div');
        bar.className = 'playing-indicator-bar';
        el.appendChild(bar);
    }
    document.body.appendChild(el);
    return el;
}

function barHeights(target: HTMLElement): string[] {
    return Array.from(target.querySelectorAll<HTMLElement>('.playing-indicator-bar')).map((b) => b.style.height);
}

/** Runs the frames queued so far (draw re-queues itself, so the next frame waits for the next call). */
function runFrame(): void {
    const queued = env.frameQueue.splice(0);
    queued.forEach((cb) => cb(env.clock.now));
}

/** Sets the target and reports it visible through the mocked IntersectionObserver. */
function showTarget(target: HTMLElement): void {
    visualizer.setVisualizerTarget(target);
    const observer = env.observers[env.observers.length - 1];
    observer.callback([{ isIntersecting: true }]);
}

beforeEach(async () => {
    vi.resetModules();
    env.playing = true;
    env.state.visualizerMode = 'dynamic';
    env.state.userPreferredVisualizerFps = 0;
    env.clock.now = 1000;
    env.frameQueue.length = 0;
    env.observers.length = 0;
    handlers = {};
    env.app = { AudioSetWaveformEnabled: vi.fn() };

    (window as unknown as { runtime: unknown }).runtime = {
        EventsOn: vi.fn((name: string, cb: (payload: unknown) => void) => {
            handlers[name] = cb;
            return () => {};
        }),
    };

    vi.stubGlobal('requestAnimationFrame', (cb: (ts: number) => void) => {
        env.frameQueue.push(cb);
        return env.frameQueue.length;
    });
    vi.stubGlobal('cancelAnimationFrame', () => {});
    vi.spyOn(performance, 'now').mockImplementation(() => env.clock.now);

    class FakeIntersectionObserver {
        callback: FakeObserver['callback'];
        observe = vi.fn();
        disconnect = vi.fn();
        constructor(callback: FakeObserver['callback']) {
            this.callback = callback;
            env.observers.push(this as unknown as FakeObserver);
        }
    }
    vi.stubGlobal('IntersectionObserver', FakeIntersectionObserver);

    visualizer = await import('./visualizer.js');
});

afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
    delete (window as unknown as { runtime?: unknown }).runtime;
    document.body.innerHTML = '';
});

describe('visualizer waveform event path', () => {
    it('subscribes to audio:waveform exactly once across repeated starts', () => {
        const target = makeTarget();
        visualizer.setVisualizerTarget(target);

        visualizer.startVisualizerLoop();
        visualizer.startVisualizerLoop();

        const runtime = (window as unknown as { runtime: { EventsOn: ReturnType<typeof vi.fn> } }).runtime;
        expect(runtime.EventsOn).toHaveBeenCalledTimes(1);
        expect(runtime.EventsOn.mock.calls[0][0]).toBe('audio:waveform');
    });

    it('enables the backend analyser once when playing with a visible target, and disables it once on stop', () => {
        const target = makeTarget();
        const setWaveform = env.app?.AudioSetWaveformEnabled as ReturnType<typeof vi.fn>;

        showTarget(target);
        visualizer.startVisualizerLoop();
        runFrame();
        visualizer.startVisualizerLoop();
        runFrame();
        expect(setWaveform.mock.calls).toEqual([[true]]);

        env.playing = false;
        visualizer.stopVisualizerLoop();
        visualizer.stopVisualizerLoop();
        expect(setWaveform.mock.calls).toEqual([[true], [false]]);
    });

    it('moves every bar to the maximum height after an all-ones event has risen', () => {
        const target = makeTarget();
        showTarget(target);
        visualizer.startVisualizerLoop();

        handlers['audio:waveform']([1, 1, 1, 1, 1, 1]);
        env.clock.now += RISE_DURATION_MS + 1;
        runFrame();

        expect(barHeights(target)).toEqual(Array(6).fill(`${BAR_MAX_HEIGHT_PX}px`));
    });

    it('resets every bar to the resting height on stop', () => {
        const target = makeTarget();
        showTarget(target);
        visualizer.startVisualizerLoop();

        handlers['audio:waveform']([1, 1, 1, 1, 1, 1]);
        env.clock.now += RISE_DURATION_MS + 1;
        runFrame();

        env.playing = false;
        visualizer.stopVisualizerLoop();

        expect(barHeights(target)).toEqual(Array(6).fill(`${BAR_MIN_HEIGHT_PX}px`));
    });

    it('ignores events in static mode: bars stay at rest and the analyser is never enabled', () => {
        const target = makeTarget();
        const setWaveform = env.app?.AudioSetWaveformEnabled as ReturnType<typeof vi.fn>;
        env.state.visualizerMode = 'static';

        showTarget(target);
        visualizer.startVisualizerLoop();
        visualizer.stopVisualizerLoop();

        handlers['audio:waveform']([1, 1, 1, 1, 1, 1]);
        env.clock.now += RISE_DURATION_MS + 1;
        runFrame();

        expect(barHeights(target)).toEqual(Array(6).fill(`${BAR_MIN_HEIGHT_PX}px`));
        expect(setWaveform).not.toHaveBeenCalledWith(true);
    });
});
