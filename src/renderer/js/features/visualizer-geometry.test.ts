import { describe, expect, it } from 'vitest';

import {
    BAR_MAX_HEIGHT_PX,
    BAR_MIN_HEIGHT_PX,
    levelToHeightPx,
    shouldEnableWaveform,
} from './visualizer-geometry.js';

describe('levelToHeightPx', () => {
    it('level 0 maps to the resting dot height', () => {
        expect(levelToHeightPx(0)).toBe(BAR_MIN_HEIGHT_PX);
    });

    it('level 1 maps to the maximum height', () => {
        expect(levelToHeightPx(1)).toBe(BAR_MAX_HEIGHT_PX);
    });

    it('midpoint is the arithmetic mean of min and max (within 0.01 px)', () => {
        const mean = (BAR_MIN_HEIGHT_PX + BAR_MAX_HEIGHT_PX) / 2;
        expect(Math.abs(levelToHeightPx(0.5) - mean)).toBeLessThanOrEqual(0.01);
    });

    it('clamps levels below 0 and above 1', () => {
        expect(levelToHeightPx(-3)).toBe(BAR_MIN_HEIGHT_PX);
        expect(levelToHeightPx(7)).toBe(BAR_MAX_HEIGHT_PX);
    });

    it('maps NaN to the minimum height', () => {
        expect(levelToHeightPx(Number.NaN)).toBe(BAR_MIN_HEIGHT_PX);
    });

    it('is monotonic non-decreasing over 0..1 in 0.01 steps', () => {
        let previous = levelToHeightPx(0);
        for (let i = 1; i <= 100; i++) {
            const current = levelToHeightPx(i / 100);
            expect(current).toBeGreaterThanOrEqual(previous);
            previous = current;
        }
    });

    it('rounds to 0.01 px', () => {
        const h = levelToHeightPx(0.333);
        expect(Math.round(h * 100) / 100).toBe(h);
    });
});

describe('shouldEnableWaveform', () => {
    const active = { playing: true, mode: 'dynamic', ecoMode: true, visible: true, hasBars: true };

    it('is true when playing, not static, bars present and visible', () => {
        expect(shouldEnableWaveform(active)).toBe(true);
    });

    it('is true with eco mode off even when the row is off-screen', () => {
        expect(shouldEnableWaveform({ ...active, ecoMode: false, visible: false })).toBe(true);
    });

    it('is false when not playing', () => {
        expect(shouldEnableWaveform({ ...active, playing: false })).toBe(false);
    });

    it('is false in static mode', () => {
        expect(shouldEnableWaveform({ ...active, mode: 'static' })).toBe(false);
    });

    it('is false when there are no bars', () => {
        expect(shouldEnableWaveform({ ...active, hasBars: false })).toBe(false);
    });

    it('is false with eco mode on and the row off-screen', () => {
        expect(shouldEnableWaveform({ ...active, ecoMode: true, visible: false })).toBe(false);
    });

    it('matches the truth table over all 32 input combinations', () => {
        for (const playing of [true, false]) {
            for (const mode of ['dynamic', 'static']) {
                for (const ecoMode of [true, false]) {
                    for (const visible of [true, false]) {
                        for (const hasBars of [true, false]) {
                            const expected = playing && mode !== 'static' && hasBars && (!ecoMode || visible);
                            expect(shouldEnableWaveform({ playing, mode, ecoMode, visible, hasBars })).toBe(expected);
                        }
                    }
                }
            }
        }
    });
});
