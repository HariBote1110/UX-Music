// src/renderer/js/features/visualizer-animator.test.ts
//
// visualizer-animator.ts の単体テスト。各バーは現在の表示値から新しい目標値へ
// 一定速度（線形）で移動し、上昇 RISE_DURATION_MS、下降 FALL_DURATION_MS の固定時間で到達する。

import { describe, expect, it } from 'vitest';

import {
    BAR_COUNT,
    FALL_DURATION_MS,
    RISE_DURATION_MS,
    createAnimatorState,
    isSettled,
    resetAnimator,
    sampleBar,
    sampleLevels,
    setTargets,
} from './visualizer-animator.js';

const T0 = 1000;

describe('createAnimatorState', () => {
    it('creates BAR_COUNT bars that all sample to 0 and are settled', () => {
        const state = createAnimatorState(T0);
        expect(state).toHaveLength(BAR_COUNT);
        expect(BAR_COUNT).toBe(6);
        expect(sampleLevels(state, T0)).toEqual([0, 0, 0, 0, 0, 0]);
        expect(isSettled(state, T0)).toBe(true);
    });

    it('defaults nowMs to 0', () => {
        const state = createAnimatorState();
        expect(isSettled(state, 0)).toBe(true);
        expect(sampleLevels(state, 0)).toEqual([0, 0, 0, 0, 0, 0]);
    });
});

describe('rise', () => {
    it('moves linearly from 0 to 1 over RISE_DURATION_MS', () => {
        const state = createAnimatorState(T0);
        setTargets(state, [1, 1, 1, 1, 1, 1], T0);

        expect(sampleLevels(state, T0)[0]).toBeCloseTo(0, 9);
        expect(sampleLevels(state, T0 + RISE_DURATION_MS / 2)[0]).toBeCloseTo(0.5, 9);
        expect(sampleLevels(state, T0 + RISE_DURATION_MS)[0]).toBeCloseTo(1, 9);
        expect(sampleLevels(state, T0 + RISE_DURATION_MS + 500)[0]).toBe(1);
    });

    it('is not settled before RISE_DURATION_MS and settled at or after it', () => {
        const state = createAnimatorState(T0);
        setTargets(state, [1, 1, 1, 1, 1, 1], T0);

        expect(isSettled(state, T0)).toBe(false);
        expect(isSettled(state, T0 + RISE_DURATION_MS - 1)).toBe(false);
        expect(isSettled(state, T0 + RISE_DURATION_MS)).toBe(true);
        expect(isSettled(state, T0 + RISE_DURATION_MS + 100)).toBe(true);
    });
});

describe('fall', () => {
    it('takes FALL_DURATION_MS from settled 1 down to 0, midpoint 0.5', () => {
        const state = createAnimatorState(T0);
        setTargets(state, [1, 1, 1, 1, 1, 1], T0);
        const settledAt = T0 + RISE_DURATION_MS;
        expect(isSettled(state, settledAt)).toBe(true);

        setTargets(state, [0, 0, 0, 0, 0, 0], settledAt);
        expect(sampleLevels(state, settledAt)[0]).toBeCloseTo(1, 9);
        expect(sampleLevels(state, settledAt + FALL_DURATION_MS / 2)[0]).toBeCloseTo(0.5, 9);
        expect(sampleLevels(state, settledAt + FALL_DURATION_MS)[0]).toBe(0);
        expect(isSettled(state, settledAt + FALL_DURATION_MS - 1)).toBe(false);
        expect(isSettled(state, settledAt + FALL_DURATION_MS)).toBe(true);
    });
});

describe('per-bar independence', () => {
    it('gives each bar its own duration for up, down and equal targets', () => {
        const state = createAnimatorState(T0);
        // まず全バーを 0.5 に置く
        setTargets(state, [0.5, 0.5, 0.5, 0.5, 0.5, 0.5], T0);
        const settledAt = T0 + FALL_DURATION_MS;
        expect(isSettled(state, settledAt)).toBe(true);

        // バーごとに上昇・下降・同値を混在させる
        setTargets(state, [0.9, 0.1, 0.5, 0.7, 0.3, 0.5], settledAt);

        expect(state[0].durationMs).toBe(RISE_DURATION_MS);
        expect(state[1].durationMs).toBe(FALL_DURATION_MS);
        expect(state[2].durationMs).toBe(0);
        expect(state[3].durationMs).toBe(RISE_DURATION_MS);
        expect(state[4].durationMs).toBe(FALL_DURATION_MS);
        expect(state[5].durationMs).toBe(0);
    });

    it('settles equal-target bars immediately', () => {
        const state = createAnimatorState(T0);
        setTargets(state, [0.5, 0, 0, 0, 0, 0], T0);
        // バー 1..5 は目標 0 と現在 0 で同値、バー 0 は上昇中
        expect(state[1].durationMs).toBe(0);
        expect(sampleBar(state[1], T0)).toBe(0);
        expect(isSettled(state, T0 + 1)).toBe(false);
        expect(isSettled(state, T0 + RISE_DURATION_MS)).toBe(true);
    });
});

describe('retarget mid-animation', () => {
    it('keeps the displayed value continuous across the call', () => {
        const state = createAnimatorState(T0);
        setTargets(state, [1, 1, 1, 1, 1, 1], T0);
        const mid = T0 + RISE_DURATION_MS / 2;

        const before = sampleLevels(state, mid)[0];
        setTargets(state, [0.25, 0.25, 0.25, 0.25, 0.25, 0.25], mid);
        const after = sampleLevels(state, mid)[0];

        expect(before).toBeCloseTo(0.5, 9);
        expect(after).toBe(before);
    });

    it('uses the direction of the new move to choose the new duration', () => {
        const state = createAnimatorState(T0);
        setTargets(state, [1, 1, 1, 1, 1, 1], T0);
        const mid = T0 + RISE_DURATION_MS / 2;

        // 0.5 から 0.25 へ下降 → FALL_DURATION_MS で移動
        setTargets(state, [0.25, 0.25, 0.25, 0.25, 0.25, 0.25], mid);
        expect(state[0].durationMs).toBe(FALL_DURATION_MS);
        expect(sampleLevels(state, mid + FALL_DURATION_MS / 2)[0]).toBeCloseTo(0.375, 9);
        expect(sampleLevels(state, mid + FALL_DURATION_MS)[0]).toBe(0.25);
        expect(isSettled(state, mid + FALL_DURATION_MS)).toBe(true);
    });
});

describe('monotonic and no overshoot', () => {
    it('never leaves the [from, target] range and never reverses direction', () => {
        const state = createAnimatorState(T0);

        const check = (from: number, target: number, startMs: number, durationMs: number): void => {
            const lo = Math.min(from, target);
            const hi = Math.max(from, target);
            const sign = Math.sign(target - from);
            let prev = from;
            for (let t = startMs; t <= startMs + durationMs + 5; t += 1) {
                const v = sampleBar(state[0], t);
                expect(v).toBeGreaterThanOrEqual(lo - 1e-12);
                expect(v).toBeLessThanOrEqual(hi + 1e-12);
                if (sign !== 0) {
                    expect((v - prev) * sign).toBeGreaterThanOrEqual(-1e-12);
                }
                prev = v;
            }
        };

        setTargets(state, [1, 1, 1, 1, 1, 1], T0);
        check(0, 1, T0, RISE_DURATION_MS);

        const settledAt = T0 + RISE_DURATION_MS;
        setTargets(state, [0.2, 0.2, 0.2, 0.2, 0.2, 0.2], settledAt);
        check(1, 0.2, settledAt, FALL_DURATION_MS);
    });
});

describe('clamping and bad input', () => {
    it('clamps out-of-range values and treats NaN and missing entries as 0', () => {
        const state = createAnimatorState(T0);
        // 長さ 4 の不足配列: インデックス 4, 5 は欠落
        setTargets(state, [-1, 2, Number.NaN, 0.5] as ArrayLike<number>, T0);
        expect(state[0].target).toBe(0);
        expect(state[1].target).toBe(1);
        expect(state[2].target).toBe(0);
        expect(state[3].target).toBe(0.5);
        expect(state[4].target).toBe(0);
        expect(state[5].target).toBe(0);
    });

    it('treats undefined entries as 0', () => {
        const state = createAnimatorState(T0);
        setTargets(state, [undefined, 1] as unknown as ArrayLike<number>, T0);
        expect(state[0].target).toBe(0);
        expect(state[1].target).toBe(1);
    });
});

describe('sampleLevels with out', () => {
    it('returns the same array and fills BAR_COUNT entries', () => {
        const state = createAnimatorState(T0);
        setTargets(state, [1, 1, 1, 1, 1, 1], T0);
        const out: number[] = [];
        const result = sampleLevels(state, T0 + RISE_DURATION_MS / 2, out);
        expect(result).toBe(out);
        expect(out).toHaveLength(BAR_COUNT);
        out.forEach((v) => expect(v).toBeCloseTo(0.5, 9));
    });
});

describe('resetAnimator', () => {
    it('puts every bar at 0 with no animation and settled', () => {
        const state = createAnimatorState(T0);
        setTargets(state, [1, 0.5, 1, 0.5, 1, 0.5], T0);
        expect(isSettled(state, T0)).toBe(false);

        resetAnimator(state, T0 + 10);
        expect(sampleLevels(state, T0 + 10)).toEqual([0, 0, 0, 0, 0, 0]);
        expect(isSettled(state, T0 + 10)).toBe(true);
    });

    it('defaults nowMs to 0', () => {
        const state = createAnimatorState(T0);
        setTargets(state, [1, 1, 1, 1, 1, 1], T0);
        resetAnimator(state);
        expect(sampleLevels(state, 0)).toEqual([0, 0, 0, 0, 0, 0]);
        expect(isSettled(state, 0)).toBe(true);
    });
});

describe('sampleBar edge cases', () => {
    it('returns from before startMs', () => {
        const bar = { from: 0.3, target: 0.9, startMs: 500, durationMs: RISE_DURATION_MS };
        expect(sampleBar(bar, 0)).toBe(0.3);
        expect(sampleBar(bar, 500)).toBe(0.3);
    });

    it('returns target when durationMs is 0', () => {
        const bar = { from: 0.3, target: 0.3, startMs: 500, durationMs: 0 };
        expect(sampleBar(bar, 0)).toBe(0.3);
        expect(sampleBar(bar, 500)).toBe(0.3);
    });
});
