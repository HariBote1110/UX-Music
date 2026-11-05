import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';

const host = vi.hoisted(() => ({ applyEqualiserToHost: vi.fn(async () => undefined) }));
vi.mock('./equaliser-processing.js', () => host);

beforeAll(() => {
    (window as unknown as { electronAPI: unknown }).electronAPI = {
        CHANNELS: { SEND: {}, ON: {}, INVOKE: {} },
        send: () => {}, invoke: () => Promise.resolve(null), on: () => {}, removeListener: () => {}, removeAllListeners: () => {},
    };
});

afterEach(() => {
    delete (window as unknown as { go?: unknown }).go;
    vi.clearAllMocks();
});

describe('applyEqualizerSettings (Wails)', () => {
    it('hands the equaliser (with its preamp) to the host as playback processing and never calls the legacy AudioSetEqualizer', async () => {
        const AudioSetEqualizer = vi.fn().mockResolvedValue(undefined);
        (window as unknown as { go: unknown }).go = { server: { App: { AudioSetEqualizer } } };
        const { applyEqualizerSettings } = await import('./audio-graph.js');

        applyEqualizerSettings({ active: true, preamp: -4, bands: [1, 2, 3, 4, 5, 6, 7, 8, 9, 10] });

        expect(host.applyEqualiserToHost).toHaveBeenCalledWith({ active: true, preamp: -4, bands: [1, 2, 3, 4, 5, 6, 7, 8, 9, 10] });
        expect(AudioSetEqualizer).not.toHaveBeenCalled();
    });
});
