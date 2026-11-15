// src/renderer/js/features/visualizer-geometry.ts
//
// 再生中バーの幾何と、バックエンド解析器を動かすべきかの判定を行う純粋モジュール。
// DOM やタイマーには依存しない。

/** 静止時の高さ（ピル形状のバー幅と同じ値なので、静止状態は丸いドットになる）。 */
export const BAR_MIN_HEIGHT_PX = 2.33;

/** 最大の高さ（中心線から上下対称に伸びる）。 */
export const BAR_MAX_HEIGHT_PX = 22;

/**
 * レベル（0..1）をバーの高さ(px)へ写す。範囲外は端に丸め、NaN は最小値とみなす。
 * 結果は 0.01px 単位に丸める。
 */
export function levelToHeightPx(level: number): number {
    const clamped = Number.isNaN(level) ? 0 : Math.min(1, Math.max(0, level));
    const px = BAR_MIN_HEIGHT_PX + (BAR_MAX_HEIGHT_PX - BAR_MIN_HEIGHT_PX) * clamped;
    return Math.round(px * 100) / 100;
}

export interface WaveformEnableInputs {
    /** 再生中かどうか。 */
    playing: boolean;
    /** 表示モード（'static' のときは解析器を動かさない）。 */
    mode: string;
    /** エコモード（画面外では処理を止める）が有効か。 */
    ecoMode: boolean;
    /** 対象行が画面内に見えているか。 */
    visible: boolean;
    /** 描画対象のバーが存在するか。 */
    hasBars: boolean;
}

/** バックエンドの波形解析を有効にすべきかを返す。 */
export function shouldEnableWaveform(s: WaveformEnableInputs): boolean {
    return s.playing && s.mode !== 'static' && s.hasBars && (!s.ecoMode || s.visible);
}
