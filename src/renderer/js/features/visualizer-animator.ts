// src/renderer/js/features/visualizer-animator.ts
//
// 6本のバーの表示レベルを、目標値へ一定速度（線形）で移動させる純粋モジュール。
// 解析器は約10回/秒で新しい目標値を届けるが、表示はジャンプもスプリングも指数平滑化もせず、
// 現在値から新しい目標値へ上昇 RISE_DURATION_MS・下降 FALL_DURATION_MS の固定時間で線形に到達し、
// 到達後は保持する（オーバーシュートなし）。DOM やタイマーには依存しない。

/** バーの本数。 */
export const BAR_COUNT = 6;

/** 上昇（目標が現在より高い）の移動時間(ms)。 */
export const RISE_DURATION_MS = 70;

/** 下降（目標が現在より低い）の移動時間(ms)。 */
export const FALL_DURATION_MS = 200;

export interface BarAnimation {
    /** Level at the moment the current animation started (0..1). */
    from: number;
    /** Level the bar is heading to (0..1). */
    target: number;
    /** Timestamp (ms) at which the current animation started. */
    startMs: number;
    /** Duration (ms) of the current animation; 0 means already at target. */
    durationMs: number;
}
export type AnimatorState = BarAnimation[];

function clampLevel(value: unknown): number {
    if (typeof value !== 'number' || Number.isNaN(value)) return 0;
    if (value < 0) return 0;
    if (value > 1) return 1;
    return value;
}

/** Six bars resting at level 0. */
export function createAnimatorState(nowMs = 0): AnimatorState {
    const state: AnimatorState = [];
    for (let i = 0; i < BAR_COUNT; i++) {
        state.push({ from: 0, target: 0, startMs: nowMs, durationMs: 0 });
    }
    return state;
}

/** Current displayed level of one bar at nowMs. */
export function sampleBar(bar: BarAnimation, nowMs: number): number {
    if (bar.durationMs <= 0 || nowMs >= bar.startMs + bar.durationMs) return bar.target;
    if (nowMs <= bar.startMs) return bar.from;
    const progress = (nowMs - bar.startMs) / bar.durationMs;
    return bar.from + (bar.target - bar.from) * progress;
}

/** Current displayed levels of all bars (length BAR_COUNT). Writes into `out` when given and returns it. */
export function sampleLevels(state: AnimatorState, nowMs: number, out?: number[]): number[] {
    const result = out ?? [];
    for (let i = 0; i < BAR_COUNT; i++) {
        result[i] = sampleBar(state[i], nowMs);
    }
    return result;
}

/** Starts a new linear animation for every bar from its currently displayed level to the new target. Mutates state. */
export function setTargets(state: AnimatorState, levels: ArrayLike<number>, nowMs: number): void {
    for (let i = 0; i < BAR_COUNT; i++) {
        const bar = state[i];
        const current = sampleBar(bar, nowMs);
        const target = clampLevel(levels[i]);
        bar.from = current;
        bar.target = target;
        bar.startMs = nowMs;
        if (target > current) {
            bar.durationMs = RISE_DURATION_MS;
        } else if (target < current) {
            bar.durationMs = FALL_DURATION_MS;
        } else {
            bar.durationMs = 0;
        }
    }
}

/** True when every bar has reached its target at nowMs. */
export function isSettled(state: AnimatorState, nowMs: number): boolean {
    return state.every((bar) => bar.durationMs <= 0 || nowMs >= bar.startMs + bar.durationMs);
}

/** Immediately puts every bar at level 0 with no animation. Mutates state. */
export function resetAnimator(state: AnimatorState, nowMs = 0): void {
    for (let i = 0; i < BAR_COUNT; i++) {
        const bar = state[i];
        bar.from = 0;
        bar.target = 0;
        bar.startMs = nowMs;
        bar.durationMs = 0;
    }
}
