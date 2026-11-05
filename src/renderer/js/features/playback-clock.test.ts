import { describe, expect, it } from 'vitest';
import { clockFromAnchor } from './playback-clock.js';

const anchor = (overrides: Partial<{ durationMs: number | null; positionMs: number; anchoredAt: string; playing: boolean; rate: number }> = {}) => ({
    durationMs: null as number | null,
    positionMs: 10_000,
    anchoredAt: '2026-01-01T00:00:00.000Z',
    playing: true,
    rate: 1,
    ...overrides,
});
const at = (seconds: number) => Date.parse('2026-01-01T00:00:00.000Z') + seconds * 1000;

describe('clockFromAnchor', () => {
    it('interpolates a playing anchor with its rate', () => {
        expect(clockFromAnchor({ phase: 'playing', anchor: anchor() }, at(3), 200).position).toBeCloseTo(13);
        expect(clockFromAnchor({ phase: 'playing', anchor: anchor({ rate: 2 }) }, at(3), 200).position).toBeCloseTo(16);
    });

    it('holds the anchored position while not playing', () => {
        const clock = clockFromAnchor({ phase: 'paused', anchor: anchor({ playing: false }) }, at(30), 200);
        expect(clock).toEqual({ position: 10, duration: 200, playing: false, paused: true });
    });

    it('never runs past the duration or before zero', () => {
        expect(clockFromAnchor({ phase: 'playing', anchor: anchor() }, at(500), 200).position).toBe(200);
        expect(clockFromAnchor({ phase: 'playing', anchor: anchor() }, at(-50), 200).position).toBe(10);
    });

    it('leaves the position unclamped while the duration is unknown', () => {
        expect(clockFromAnchor({ phase: 'playing', anchor: anchor() }, at(5), 0).position).toBeCloseTo(15);
    });

    it('takes the duration from the engine anchor when Go reports one, ignoring the track length', () => {
        const clock = clockFromAnchor({ phase: 'playing', anchor: anchor({ durationMs: 180_000 }) }, at(500), 200);
        expect(clock.duration).toBe(180);
        expect(clock.position).toBe(180);
    });

    it('uses the track duration only when the anchor duration is null', () => {
        expect(clockFromAnchor({ phase: 'playing', anchor: anchor({ durationMs: null }) }, at(1), 200).duration).toBe(200);
        expect(clockFromAnchor({ phase: 'playing', anchor: anchor({ durationMs: null }) }, at(1), 0).duration).toBe(0);
    });

    it('is idle at zero without a view', () => {
        expect(clockFromAnchor(null, at(1), 0)).toEqual({ position: 0, duration: 0, playing: false, paused: false });
    });

    it('tolerates a malformed anchor', () => {
        const clock = clockFromAnchor({ phase: 'playing', anchor: anchor({ anchoredAt: 'nope', positionMs: Number.NaN }) }, at(1), 100);
        expect(clock.position).toBe(0);
    });
});
