import { describe, expect, it, vi } from 'vitest';
import { createEqualiserApplier } from './equaliser-processing.js';

// Go's own band table (frequency and Q); the renderer only supplies gains.
const FREQUENCIES = [31, 62, 125, 250, 500, 1000, 2000, 4000, 8000, 16000];
const goBands = () => FREQUENCIES.map((frequencyHz, index) => ({ frequencyHz, gainDb: 0, q: index === 0 || index === 9 ? 0.71 : 1.41 }));
const settings = () => ({
    revision: '3',
    playback: {
        defaultShuffle: false, defaultRepeat: 'off', defaultVolume: 1, normalisation: true, liveCorrection: true, targetLufs: -16,
        equaliser: { preampDb: 0, enabled: false, bands: goBands() }, selectionPolicy: 'normal',
    },
});

function fixture(sessionId = 'ps_1') {
    const invoke = vi.fn(async (op: string) => {
        if (op === 'getSettings') return settings();
        throw new Error(`unexpected ${op}`);
    });
    const setProcessing = vi.fn(async (_processing: unknown) => undefined);
    let id = sessionId;
    const applier = createEqualiserApplier({ client: { invoke: invoke as never }, session: { getSessionId: () => id, setProcessing: setProcessing as never } });
    return { applier, invoke, setProcessing, setId: (next: string) => { id = next; } };
}

describe('equaliser through setPlaybackProcessing', () => {
    it('carries the preamp in the processing payload with the band gains, keeping Go\'s frequencies, Q and the other playback settings', async () => {
        const { applier, setProcessing } = fixture();
        const gains = [1, 2, 3, 4, 5, -1, -2, -3, -4, -5];

        await applier.apply({ active: true, preamp: 3.5, bands: gains });

        expect(setProcessing).toHaveBeenCalledTimes(1);
        expect(setProcessing).toHaveBeenCalledWith({
            equaliser: { preampDb: 3.5, enabled: true, bands: goBands().map((band, index) => ({ ...band, gainDb: gains[index] })) },
            normalisation: true,
            liveCorrection: true,
            targetLufs: -16,
        });
    });

    it('sends the switch off with a flat curve and zero preamp when the equaliser is inactive', async () => {
        const { applier, setProcessing } = fixture();

        await applier.apply({ active: false, preamp: 0, bands: Array(10).fill(0) });

        const sent = setProcessing.mock.calls[0][0] as { equaliser: { preampDb: number; enabled: boolean; bands: { gainDb: number }[] } };
        expect(sent.equaliser.enabled).toBe(false);
        expect(sent.equaliser.preampDb).toBe(0);
        expect(sent.equaliser.bands.every((band) => band.gainDb === 0)).toBe(true);
    });

    it('keeps the preamp inside the contract range (-24..+24 dB) and treats a non-finite one as 0', async () => {
        const { applier, setProcessing } = fixture();

        await applier.apply({ active: true, preamp: 40, bands: Array(10).fill(0) });
        await applier.apply({ active: true, preamp: -99, bands: Array(10).fill(0) });
        await applier.apply({ active: true, preamp: Number.NaN, bands: Array(10).fill(0) });

        expect(setProcessing.mock.calls.map((call) => (call[0] as { equaliser: { preampDb: number } }).equaliser.preampDb)).toEqual([24, -24, 0]);
    });

    it('holds the latest settings until the playback session exists, then sends only the latest on flush', async () => {
        const { applier, setProcessing, setId } = fixture('');

        await applier.apply({ active: true, preamp: 1, bands: Array(10).fill(1) });
        await applier.apply({ active: true, preamp: 2, bands: Array(10).fill(2) });
        expect(setProcessing).not.toHaveBeenCalled();

        setId('ps_1');
        await applier.flush();

        expect(setProcessing).toHaveBeenCalledTimes(1);
        expect((setProcessing.mock.calls[0][0] as { equaliser: { preampDb: number } }).equaliser.preampDb).toBe(2);
    });

    it('runs applies one after another and drops superseded ones, so the last change is what Go ends up with', async () => {
        const { applier, setProcessing } = fixture();
        let release: () => void = () => undefined;
        setProcessing.mockImplementationOnce(() => new Promise<undefined>((resolve) => { release = () => resolve(undefined); }));

        const first = applier.apply({ active: true, preamp: 1, bands: Array(10).fill(0) });
        await vi.waitFor(() => expect(setProcessing).toHaveBeenCalledTimes(1));
        const second = applier.apply({ active: true, preamp: 2, bands: Array(10).fill(0) });
        const third = applier.apply({ active: true, preamp: 3, bands: Array(10).fill(0) });
        release();
        await Promise.all([first, second, third]);

        expect(setProcessing.mock.calls.map((call) => (call[0] as { equaliser: { preampDb: number } }).equaliser.preampDb)).toEqual([1, 3]);
    });
});
