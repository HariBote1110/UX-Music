// src/renderer/js/visualizer.js

import { elements, state } from '../core/state.js';
import { isPlaying } from './player.js';
import { getWailsApp } from '../core/bridge.js';
import {
    createAnimatorState,
    isSettled,
    resetAnimator,
    sampleLevels,
    setTargets,
} from './visualizer-animator.js';
import {
    BAR_MIN_HEIGHT_PX,
    levelToHeightPx,
    shouldEnableWaveform,
} from './visualizer-geometry.js';

const WAVEFORM_EVENT = 'audio:waveform';

let visualizerFrameId = null;
let currentVisualizerBars = null;
let observedTarget = null;
let lastFrameTime = 0;
let visualizerObserver = null;
let isVisualizerVisible = false;
let isEcoModeEnabled = true;

const animatorState = createAnimatorState();
/** draw で使い回すレベルの一時配列（毎フレームの配列生成を避ける） */
const levelScratch = [];
/** 直前のフレームで描画が静止（全バーが目標に到達）して書き込み済みなら true */
let framesSettled = false;
let waveformSubscribed = false;
/** 最後にバックエンドへ送った有効/無効。バックエンドは起動直後は無効なので false から始める */
let lastSentWaveformEnabled = false;

/**
 * 解析器の有効判定に必要な現在の状態を集める
 */
function waveformInputs() {
    return {
        playing: isPlaying(),
        mode: state.visualizerMode,
        ecoMode: isEcoModeEnabled,
        visible: isVisualizerVisible,
        hasBars: currentVisualizerBars != null && currentVisualizerBars.length > 0,
    };
}

/**
 * バックエンドの波形解析の有効/無効を、前回送った値と異なる場合のみ同期する
 */
function syncWaveformEnabled() {
    const desired = shouldEnableWaveform(waveformInputs());
    if (desired === lastSentWaveformEnabled) return;
    const app = getWailsApp();
    if (!app?.AudioSetWaveformEnabled) return;
    lastSentWaveformEnabled = desired;
    void app.AudioSetWaveformEnabled(desired);
}

/**
 * バックエンドからの "audio:waveform"（6本のレベル 0..1）を受け取り、アニメーターの目標値にする
 */
function onWaveformEvent(payload) {
    const levels = payload;
    if (!levels || typeof levels.length !== 'number' || levels.length < 1) return;
    if (!shouldEnableWaveform(waveformInputs())) return;
    setTargets(animatorState, levels, performance.now());
    framesSettled = false;
}

/**
 * "audio:waveform" の購読を一度だけ行う（Wails ランタイムがある場合のみ）
 */
function subscribeWaveform() {
    if (waveformSubscribed) return;
    const runtime = window.runtime;
    if (!runtime?.EventsOn) return;
    runtime.EventsOn(WAVEFORM_EVENT, onWaveformEvent);
    waveformSubscribed = true;
}

/**
 * 全バーを静止高さへ戻し、アニメーターも静止状態にする
 */
function resetBarsToRest() {
    resetAnimator(animatorState, performance.now());
    framesSettled = false;
    if (currentVisualizerBars) {
        const restPx = `${BAR_MIN_HEIGHT_PX}px`;
        currentVisualizerBars.forEach(bar => {
            if (bar.style.height !== restPx) bar.style.height = restPx;
        });
    }
}

/**
 * ビジュアライザーの描画ループを開始する
 */
export function startVisualizerLoop() {
    resetAnimator(animatorState, performance.now());
    framesSettled = false;

    subscribeWaveform();
    syncWaveformEnabled();

    if (!visualizerFrameId && isPlaying()) {
        visualizerFrameId = requestAnimationFrame(draw);
    }
}

/**
 * ビジュアライザーの描画ループを停止する
 */
export function stopVisualizerLoop() {
    if (visualizerFrameId) {
        cancelAnimationFrame(visualizerFrameId);
        visualizerFrameId = null;
    }
    resetBarsToRest();
    syncWaveformEnabled();
}

/**
 * ビジュアライザーのエコモード（IntersectionObserverによる監視）を切り替える
 */
export function toggleVisualizerEcoMode(enabled) {
    isEcoModeEnabled = enabled;
    console.log(`[Visualizer] Eco Mode ${enabled ? 'ENABLED' : 'DISABLED'}.`);
    if (enabled) {
        if (observedTarget) setupVisualizerObserver(observedTarget);
    } else {
        disconnectVisualizerObserver();
        isVisualizerVisible = true;
        if (isPlaying()) {
            startVisualizerLoop();
        }
    }
    syncWaveformEnabled();
}

/**
 * ビジュアライザーのIntersectionObserverをセットアップする
 */
function setupVisualizerObserver(targetElement) {
    disconnectVisualizerObserver();
    if (!isEcoModeEnabled || !targetElement) return;

    const options = {
        root: document.getElementById('music-list') || elements.mainContent,
        threshold: 0.1
    };

    visualizerObserver = new IntersectionObserver((entries) => {
        entries.forEach(entry => {
            const wasVisible = isVisualizerVisible;
            isVisualizerVisible = entry.isIntersecting;

            if (isVisualizerVisible) {
                if (!wasVisible && isPlaying()) {
                    startVisualizerLoop();
                }
            } else {
                resetBarsToRest();
            }
        });
        syncWaveformEnabled();
    }, options);

    if (visualizerObserver) {
        visualizerObserver.observe(targetElement);
    }
}

/**
 * ビジュアライザーのIntersectionObserverを停止する
 */
export function disconnectVisualizerObserver() {
    if (visualizerObserver) {
        visualizerObserver.disconnect();
        visualizerObserver = null;
    }
}

/**
 * ビジュアライザーのFPS上限を設定する
 */
export function setVisualizerFpsLimit(fps) {
    const newFps = parseInt(fps, 10);
    if (isNaN(newFps) || newFps <= 0) {
        state.userPreferredVisualizerFps = 0;
        console.log('[Visualizer] FPS limit removed.');
    } else {
        state.userPreferredVisualizerFps = newFps;
        console.log(`[Visualizer] FPS limit set to ${newFps} FPS.`);
    }
}

/**
 * ビジュアライザーの描画関数 (requestAnimationFrameでループ)
 */
function draw(timestamp) {
    if (!isPlaying()) {
        visualizerFrameId = null;
        return;
    }
    visualizerFrameId = requestAnimationFrame(draw);

    syncWaveformEnabled();

    if (isEcoModeEnabled && !isVisualizerVisible) return;
    if (state.visualizerMode === 'static') return;

    if (state.userPreferredVisualizerFps > 0) {
        const frameInterval = 1000 / state.userPreferredVisualizerFps;
        const elapsed = timestamp - lastFrameTime;
        if (elapsed < frameInterval) return;
        lastFrameTime = timestamp - (elapsed % frameInterval);
    }

    if (!currentVisualizerBars) return;
    // 目標到達済みで書き込み済みなら、次の波形イベントまで DOM 操作は不要
    if (framesSettled) return;

    const now = performance.now();
    sampleLevels(animatorState, now, levelScratch);
    currentVisualizerBars.forEach((bar, index) => {
        const newHeightPx = `${levelToHeightPx(levelScratch[index])}px`;
        if (bar.style.height !== newHeightPx) {
            bar.style.height = newHeightPx;
        }
    });
    framesSettled = isSettled(animatorState, now);
}

/**
 * ビジュアライザーの描画対象となる要素（インジケーター）を設定する
 */
export function setVisualizerTarget(targetElement) {
    // ターゲットが既に同じ要素なら、描画対象は変わらないので同期だけ行う
    if (observedTarget === targetElement) {
        syncWaveformEnabled();
        return;
    }

    document.querySelectorAll('.indicator-ready').forEach(item => {
        item.classList.remove('indicator-ready');
    });

    observedTarget = targetElement; // 監視対象を更新

    if (targetElement) {
        const bars = targetElement.querySelectorAll('.playing-indicator-bar');
        if (bars.length > 0) {
            targetElement.classList.add('indicator-ready');
            currentVisualizerBars = bars; // 現在の描画対象バーを更新
            setupVisualizerObserver(targetElement); // 新しいターゲットでObserverをセットアップ
        } else {
            currentVisualizerBars = null;
        }
    } else {
        // ターゲットがnull（再生停止時など）
        currentVisualizerBars = null;
        disconnectVisualizerObserver(); // Observerを停止
    }
    syncWaveformEnabled();
}
