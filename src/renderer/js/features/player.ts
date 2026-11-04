// src/renderer/js/player.js

import { elements, state } from '../core/state.js';
import { updateSyncedLyrics } from './lyrics-manager.js';
import { updatePlayingIndicators } from '../ui/ui-manager.js';
import { updateLrcEditorControls } from './lrc-editor.js';
import { setEqualizerColorFromArtwork } from '../ui/utils.js';
import {
    startVisualizerLoop,
    stopVisualizerLoop,
    setVisualizerTarget,
    toggleVisualizerEcoMode,
    setVisualizerFpsLimit,
    disconnectVisualizerObserver
} from './visualizer.js';
import {
    initPlayerControls,
    updatePlaybackStateUI,
    updateMetadataUI,
    resetPlaybackUI,
    updateSeekUI
} from '../ui/player-ui.js';
import {
    initAudioGraph,
    resumeAudioContext,
    applyEqualizerSettings,
    setAudioOutput as setAudioOutputDevice,
    analyser,
    dataArray
} from './audio-graph.js';
import { musicApi, getWailsApp, isWailsMode } from '../core/bridge.js';
import { deriveArtworkIdFromArtworkFilename } from './now-playing-metadata.js';
import { extractYouTubeVideoId } from './youtube-embed-route.js';
import { getPlaybackSession } from './playback-session.js';
import { resolveRelayThumbnailCandidate } from './youtube-thumbnail.js';
import {
    mountEmbedPlayer,
    destroyEmbedPlayer,
    isEmbedPlayerActive,
    embedGetCurrentTime,
    embedGetDuration,
    embedIsPlaying,
    embedIsPaused,
    embedSeekTo,
    embedPlay,
    embedPause,
    embedUnmute
} from './youtube-embed-player.js';
import { fetchEmbedEffectiveLoudness } from './youtube-embed-loudness.js';
import { resolveEmbedPlaybackGain } from './playback-gain.js';
import * as WailsApp from '../../wailsjs/go/server/App.js';
import { DEFAULT_ARTWORK_URL } from '../constants/default-artwork.js';
import { loadRendererSettings } from '../core/settings-helpers.js';
const electronAPI = window.electronAPI;

let localPlayer; // Web用（Go環境ではnullまたは未使用）
let isWails = false; // Wails環境フラグ

// Goバックエンドの状態キャッシュ
const goState = {
    currentTime: 0,
    duration: 0,
    isPlaying: false,
    isPaused: false
};
/** @type {ReturnType<typeof setTimeout> | null} */
let goPollTimeoutId = null;
let goPollInFlight = false;
let lastSeekAtMs = 0;
/** 公式再生（embed）中に WebView タップを開始済みかどうか */
let webViewTapStarted = false;

let savedCallbacks = {
    onSongEnded: () => { },
    onNextSong: () => { },
    onPrevSong: () => { }
};

// 状態取得関数の変更
export function getCurrentTime() {
    if (isEmbedPlayerActive()) return embedGetCurrentTime();
    if (isWails) return goState.currentTime;
    return localPlayer ? localPlayer.currentTime : 0;
}
export function getDuration() {
    if (isEmbedPlayerActive()) return embedGetDuration();
    if (isWails) return goState.duration;
    return localPlayer && Number.isFinite(localPlayer.duration) ? localPlayer.duration : 0;
}
export function isPlaying() {
    if (isEmbedPlayerActive()) return embedIsPlaying();
    if (isWails) return goState.isPlaying;
    return localPlayer && !localPlayer.paused && !localPlayer.ended && localPlayer.readyState > 2;
}

// 公式再生（embed）中: Go 側の /v1/remote/state がライブ再生の position/
// duration/playing をそのまま反映できるよう、IFrame プレイヤーの状態を
// Wails 経由で Go へ報告する。ポーリング（約1秒間隔）に加え、pause/seek の
// 直後にも即時報告する。Wails 環境でなければ何もしない（非 Wails の
// ブラウザフォールバックには対応する Go バインドが存在しない）。
export function reportEmbedPlaybackState(position: number, duration: number, playing: boolean) {
    if (!isWailsMode()) return;
    const app = getWailsApp();
    void app?.ReportEmbedPlaybackState?.(position, duration, playing);
}

// UI操作用の関数
export async function playCurrent() {
    if (isEmbedPlayerActive()) {
        // タップは張ったまま、埋め込みプレイヤー側を再開する
        embedPlay();
        reportEmbedPlaybackState(embedGetCurrentTime(), embedGetDuration(), true);
    } else if (isWails) {
        await getPlaybackSession().command('play');
        // ポーリングでUI更新されるのでここでは状態強制更新しない
    } else if (localPlayer) {
        try {
            await localPlayer.play();
        } catch (e) {
            if ((e as Error).name !== 'AbortError') console.error("Playback failed:", e);
        }
    }
}
export async function pauseCurrent() {
    if (isEmbedPlayerActive()) {
        // タップは張ったまま、埋め込みプレイヤー側を一時停止する
        embedPause();
        reportEmbedPlaybackState(embedGetCurrentTime(), embedGetDuration(), false);
    } else if (isWails) {
        await getPlaybackSession().command('pause');
    } else if (localPlayer) {
        localPlayer.pause();
    }
}

/**
 * シーク先の要求時刻を duration にクランプする（seek 用）。
 * park からの復帰直後などで goState.duration がまだ 0（未取得）の間、
 * 0 へクランプしてしまうと毎回位置 0 へシークし直されてしまうため、
 * duration が未確定（0 以下・非有限）の間は要求時刻をそのまま通す
 * （0 未満だけは引き続き 0 に floor する）。
 */
export function clampSeekTarget(time: number, duration: number): number {
    if (!Number.isFinite(duration) || duration <= 0) return Math.max(0, time);
    return Math.max(0, Math.min(time, duration));
}

export async function seek(time) {
    const duration = getDuration();
    const seekTime = clampSeekTarget(time, duration);

    if (isEmbedPlayerActive()) {
        embedSeekTo(seekTime);
        lastSeekAtMs = Date.now();
        goState.currentTime = seekTime; // 即時反映
        updateSeekUI(seekTime);
        reportEmbedPlaybackState(seekTime, duration, embedIsPlaying());
    } else if (isWails) {
        await getPlaybackSession().seek(seekTime);
        lastSeekAtMs = Date.now();
        goState.currentTime = seekTime; // 即時反映
        updateSeekUI(seekTime);
    } else if (localPlayer && !isNaN(time)) {
        localPlayer.currentTime = seekTime;
        updateSeekUI(seekTime);
    }
}
export async function setAudioOutput(deviceId) {
    console.log('[Player] setAudioOutput called with deviceId:', deviceId);
    if (isWails) {
        await getWailsApp()?.AudioSetDevice?.(deviceId);
        musicApi.saveSettings({ audioOutputId: deviceId });
    } else {
        await setAudioOutputDevice(deviceId, localPlayer);
    }
}

export {
    toggleVisualizerEcoMode,
    setVisualizerFpsLimit,
    setVisualizerTarget,
    disconnectVisualizerObserver,
    resumeAudioContext,
    applyEqualizerSettings,
    analyser,
    dataArray,
    setEqualizerColorFromArtwork
};

function attachPlayerListeners(player) {
    if (!player) return;

    player.onended = () => {
        if (typeof savedCallbacks.onSongEnded === 'function') savedCallbacks.onSongEnded();
        updateLrcEditorControls(false, getDuration(), getDuration());
    };
    player.ontimeupdate = () => {
        updateSyncedLyrics(player.currentTime);
    };
    player.onloadedmetadata = () => {
        updateMetadataUI();
        updateMediaSessionHandlers();
    };

    player.onplaying = () => {
        updatePlaybackStateUI(true);
        resumeAudioContext();
        updatePlayingIndicators();
        startVisualizerLoop();
        updateMediaSessionState('playing');
    };

    player.onpause = () => {
        updatePlaybackStateUI(false);
        stopVisualizerLoop();
        updateMediaSessionState('paused');
    };
}

/**
 * ポーリング結果の巻き戻り防止ガード（startGoStatePolling 用）。
 * 非同期ポーリングの応答が入れ替わって position が一瞬だけ巻き戻る事象を
 * 吸収する一方、曲送り（isPlaying が途切れず新曲の position が 0 付近に
 * リセットされるケース）を巻き戻りと誤検知しないよう、pos が 0 付近まで
 * 落ちている場合はガードを適用しない（progress/... のシークバー固着バグ）。
 */
export function shouldSuppressPollRewind(params: {
    playing: boolean;
    wasPlaying: boolean;
    recentSeek: boolean;
    prevPos: number;
    pos: number;
}): boolean {
    const { playing, wasPlaying, recentSeek, prevPos, pos } = params;
    if (!playing || !wasPlaying || recentSeek) return false;
    if (!Number.isFinite(prevPos)) return false;
    if (pos <= 1.0) return false; // 0付近への落下は曲送りとみなし、巻き戻りガードの対象外にする
    return pos + 0.15 < prevPos;
}

/**
 * Wails バインド呼び出しにタイムアウトを付与する（startGoStatePolling 用）。
 * WebView 破棄中などでプロミスが確定しないと goPollInFlight が true のまま
 * 固まりポーリングが停止するため、一定時間で強制的に reject させる。
 */
export function withPollTimeout<T>(promise: Promise<T>, timeoutMs = 3000): Promise<T> {
    return new Promise<T>((resolve, reject) => {
        const timer = setTimeout(() => {
            reject(new Error('goPollTimeout'));
        }, timeoutMs);
        promise.then(
            (value) => { clearTimeout(timer); resolve(value); },
            (err) => { clearTimeout(timer); reject(err); }
        );
    });
}

/** Lyrics panel open: tighter IPC so sync + seek UI stay responsive. */
function goPollDelayMs() {
    try {
        const lyricsEl = document.getElementById('lyrics-container');
        if (lyricsEl?.classList.contains('active')) {
            return 500;
        }
    } catch {
        /* ignore */
    }
    return 1000;
}

// Goバックエンドの状態をポーリングする関数（歌詞非表示時は間隔を延ばして IPC を削減）
export function startGoStatePolling() {
    if (goPollTimeoutId != null) {
        clearTimeout(goPollTimeoutId);
        goPollTimeoutId = null;
    }

    const tick = async () => {
        goPollTimeoutId = null;
        if (!getWailsApp()) {
            goPollTimeoutId = setTimeout(tick, goPollDelayMs());
            return;
        }
        if (goPollInFlight) {
            goPollTimeoutId = setTimeout(tick, goPollDelayMs());
            return;
        }

        goPollInFlight = true;
        try {
            let pos;
            let dur;
            let playing;
            let paused;

            const app = getWailsApp();
            if (isEmbedPlayerActive()) {
                // 公式再生（embed）中: Go 側はライブ再生で位置・長さが 0 を
                // 返すため、YouTube プレイヤーから時間情報を取得する。
                pos = embedGetCurrentTime();
                dur = embedGetDuration();
                playing = embedIsPlaying();
                paused = embedIsPaused();
                // ~1回/秒（このポーリング間隔そのもの）で Go 側へ報告し、
                // /v1/remote/state の position/duration/playing が embed
                // 再生を反映できるようにする。
                reportEmbedPlaybackState(pos, dur, playing);
            } else if (typeof app?.AudioGetStatus === 'function') {
                const status = await withPollTimeout(app.AudioGetStatus()) as {
                    position?: unknown;
                    duration?: unknown;
                    playing?: unknown;
                    paused?: unknown;
                } | null | undefined;
                pos = Number(status?.position);
                dur = Number(status?.duration);
                playing = Boolean(status?.playing);
                paused = Boolean(status?.paused);
            } else {
                [pos, dur, playing, paused] = await withPollTimeout(Promise.all([
                    app.AudioGetPosition(),
                    app.AudioGetDuration(),
                    app.AudioIsPlaying(),
                    app.AudioIsPaused()
                ]));
            }

            if (!Number.isFinite(pos)) pos = 0;
            if (!Number.isFinite(dur)) dur = 0;
            playing = Boolean(playing);
            paused = Boolean(paused);

            const wasPlaying = goState.isPlaying;
            const prevPos = goState.currentTime;
            const recentSeek = Date.now() - lastSeekAtMs < 1500;
            let nextPos = pos;

            // Guard against out-of-order async poll results that momentarily rewind time.
            if (shouldSuppressPollRewind({ playing, wasPlaying, recentSeek, prevPos, pos })) {
                nextPos = prevPos;
            }

            goState.currentTime = nextPos;
            goState.duration = dur;
            goState.isPlaying = playing;
            goState.isPaused = paused;

            if (playing) {
                updateSyncedLyrics(nextPos);
                updateSeekUI(nextPos); // UI側のシークバー更新

                if (!wasPlaying) {
                    // 再生開始時イベント相当
                    updatePlaybackStateUI(true);
                    updatePlayingIndicators();
                    updateMediaSessionState('playing');
                    startVisualizerLoop();
                }
            } else if (paused && wasPlaying) {
                // 一時停止イベント相当
                updatePlaybackStateUI(false);
                updateMediaSessionState('paused');
                stopVisualizerLoop();
            }

            // duration更新（ロード完了検知など）
            if (dur > 0 && Math.abs((state as any).currentDuration - dur) > 0.5) {
                (state as any).currentDuration = dur; // state.jsの更新はしていないが、UI更新用
                updateMetadataUI();
                updateMediaSessionHandlers();
            }

        } catch (e) {
            // エラー時は何もしない
        } finally {
            goPollInFlight = false;
        }

        goPollTimeoutId = setTimeout(tick, goPollDelayMs());
    };

    // park からの復帰などで WebView が再生成されると goState はゼロ初期化
    // されるが、Go 側の再生は継続している。goPollDelayMs()（最大1000ms）待って
    // から初回 tick を発火すると、その間 togglePlayPause/seek が stale な
    // goState を読んでしまう（park-resume-cold-state.md）。初回のみ遅延なしで
    // 即時実行し、以降の再スケジュールは従来どおり tick 内で行う。
    void tick();
}

export async function initPlayer(playerElement, callbacks, sinkId = null) {
    savedCallbacks = { ...callbacks };
    isWails = typeof window.go !== 'undefined';
    // Wails: output routing is via Go/PortAudio; `sinkId` is ignored (Web Audio is used only by the non-Wails browser fallback).

    if (isWails) {
        console.log('[Player] Initializing in Wails mode (Go Backend)');
        localPlayer = null; // WailsではAudioElementを使わない

        startGoStatePolling();

    } else {
        localPlayer = playerElement;
        await initAudioGraph(localPlayer, sinkId);
        attachPlayerListeners(localPlayer);
    }

    // コントロールの初期化
    initPlayerControls(localPlayer, {
        onNextSong: savedCallbacks.onNextSong,
        onPrevSong: savedCallbacks.onPrevSong
    });
    updateMediaSessionHandlers();
}

function updateMediaSessionState(state) {
    if ('mediaSession' in navigator) navigator.mediaSession.playbackState = state;
}

function setMediaSessionAction(action, handler) {
    if (!('mediaSession' in navigator)) return;
    try {
        navigator.mediaSession.setActionHandler(action, handler);
    } catch (e) {
        // Some webviews do not support every media action.
    }
}

function updateMediaSessionHandlers() {
    setMediaSessionAction('play', () => {
        if (!isPlaying()) void playCurrent();
    });
    setMediaSessionAction('pause', () => {
        if (isPlaying()) void pauseCurrent();
    });
    setMediaSessionAction('stop', () => {
        void stop();
    });
    setMediaSessionAction(
        'previoustrack',
        typeof savedCallbacks.onPrevSong === 'function' ? () => savedCallbacks.onPrevSong() : null
    );
    setMediaSessionAction(
        'nexttrack',
        typeof savedCallbacks.onNextSong === 'function' ? () => savedCallbacks.onNextSong() : null
    );
    setMediaSessionAction('seekto', (details) => {
        if (details && Number.isFinite(details.seekTime)) void seek(details.seekTime);
    });
}
async function setMediaSessionMetadata(song) {
    if (!('mediaSession' in navigator)) return;
    const artwork = [];
    const album = state.albums.get(song.albumKey);
    let artworkSource = song.artwork || (album ? album.artwork : null);
    if (typeof artworkSource === 'object' && artworkSource !== null) artworkSource = artworkSource.thumbnail || artworkSource.full;

    if (typeof artworkSource === 'string' && artworkSource) {
        let src = artworkSource;
        if (!src.startsWith('http') && !src.startsWith('https') && !src.startsWith('data:') && !src.startsWith('blob:')) {
            const normalised = src.replace(/\\/g, '/').replace(/^safe-artwork:\/\//, '/safe-artwork/');
            src = normalised.startsWith('/safe-artwork/') ? normalised : `/safe-artwork/${encodeURI(normalised).replace(/#/g, '%23')}`;
        }
        ['128x128', '256x256'].forEach(size => artwork.push({ src, sizes: size, type: 'image/png' }));
    }
    if (artwork.length === 0) artwork.push({ src: DEFAULT_ARTWORK_URL, sizes: '512x512', type: 'image/png' });
    navigator.mediaSession.metadata = new MediaMetadata({ title: song.title || 'Unknown', artist: song.artist || 'Unknown', album: song.album || '', artwork });
}

function resolveNowPlayingArtworkSource(song) {
    const album = state.albums.get(song.albumKey);
    let artworkSource = song.artwork || (album ? album.artwork : null);
    if (typeof artworkSource === 'object' && artworkSource !== null) {
        artworkSource = artworkSource.full || artworkSource.thumbnail || '';
    }

    if (typeof artworkSource !== 'string') return '';

    let source = artworkSource.trim();
    if (!source) return '';
    if (source.startsWith('http://') || source.startsWith('https://') || source.startsWith('data:') || source.startsWith('blob:')) return '';
    if (source.startsWith('./assets/')) return '';

    if (source.startsWith('/safe-artwork/')) {
        source = source.replace('/safe-artwork/', '');
    } else if (source.startsWith('safe-artwork://')) {
        source = source.replace('safe-artwork://', '');
    }

    try {
        source = decodeURIComponent(source);
    } catch (e) {
        // keep raw source when decoding fails
    }

    return source.replace(/^[/\\]+/, '');
}

async function updateOSNowPlayingMetadata(song) {
    if (!isWails) return;
    if (!getWailsApp()?.AudioSetNowPlayingMetadata) return;
    if (!song) return;

    const artworkFilename = typeof song.artwork === 'object' && song.artwork !== null
        ? song.artwork.full
        : undefined;

    const payload = {
        title: song.title || 'Unknown',
        artist: song.artist || 'Unknown',
        album: song.album || '',
        artwork: resolveNowPlayingArtworkSource(song),
        // サイドカー/リモート状態(GET /v1/remote/state)向け。song.id はライブラリの曲ID、
        // artworkId はアートワークファイル名（SHA256ハッシュ）に対応する。
        songId: song.id || '',
        artworkId: deriveArtworkIdFromArtworkFilename(artworkFilename)
    };

    try {
        await getWailsApp()?.AudioSetNowPlayingMetadata?.(payload);
    } catch (error) {
        console.warn('[Player] Failed to update OS now playing metadata:', error);
    }
}

/**
 * 公式再生（embed）: Now Playing 領域に YouTube 公式プレイヤーを表示して
 * 再生し、その音声を Core Audio プロセスタップ経由でネイティブ
 * パイプライン（EQ・音量・ビジュアライザー）から出力する。
 */
/**
 * LAN 中継（/v1/remote/relay）へ「YouTube 公式再生の開始/終了」を伝える。
 * ヘッドレス時やバインディング未提供時は Go 側が no-op になる設計なので、
 * ここでは失敗をログするだけで再生自体は止めない（中継はあくまで付随機能）。
 */
function notifyRelayPlaybackState(active: boolean, title: string, thumbnailURL: string): void {
    try {
        void getWailsApp()?.NotifyYouTubePlaybackState?.(active, title, thumbnailURL)
            ?.catch((err) => console.warn('[Player] NotifyYouTubePlaybackState 失敗:', err));
    } catch (err) {
        console.warn('[Player] NotifyYouTubePlaybackState 呼び出し失敗:', err);
    }
}

/**
 * Go の "queue-play-embed" イベント（server/app_queue.go の startQueueItem
 * embed 経路）を受けてレンダラー側に委譲された YouTube 公式再生を開始する。
 * play() の `song.type === 'youtube' && isWails` 分岐と同じ手順（stop →
 * メディアセッション/Now Playing 更新 → playEmbed）を踏むが、経路判定
 * （resolveYouTubePlaybackRoute）は既に Go 側で完了しているため、
 * ここでは無条件に embed で再生する。
 */
export async function playQueueEmbedItem(song): Promise<boolean> {
    await releaseEmbed();
    resetPlayerState();
    if (!song) return false;

    const filePath = typeof song.path === 'string' ? song.path.trim() : '';

    setMediaSessionMetadata(song).catch(() => { });
    try {
        await updateOSNowPlayingMetadata(song);
    } catch (err) {
        console.warn('[Player] updateOSNowPlayingMetadata failed:', err);
    }

    return await playEmbed(song, filePath);
}

async function playEmbed(song, sourceCandidate) {
    const sourceUrl = typeof song.sourceURL === 'string' && song.sourceURL.trim() !== ''
        ? song.sourceURL.trim()
        : sourceCandidate;
    const videoId = extractYouTubeVideoId(sourceUrl);
    if (!videoId) {
        console.error('[Player] YouTube 動画 ID の抽出に失敗しました:', sourceUrl);
        return false;
    }

    webViewTapStarted = false;

    // ラウドネス取得は再生開始と並行して先に走らせておく（正規化なしでも
    // 再生自体は始められるため、mount をブロックしない）。
    const loudnessPromise = fetchEmbedEffectiveLoudness(videoId);

    const mounted = await mountEmbedPlayer(videoId, {
        onPlaying: () => {
            // 埋め込みはミュートで開始する（タップ確立前の生音爆音を防ぐ）。
            // タップが確立して初めて unmute する。順序が安全性の要。
            if (webViewTapStarted) {
                // reattach などで再度 PLAYING になった場合。タップは張った
                // ままなので、ミュートで再開したメディアの音を出し直す。
                embedUnmute();
                return;
            }
            webViewTapStarted = true;
            // ローカル再生用タップ（AudioStartWebViewTap）とは別に、LAN 中継用の
            // プロセスタップも同じヘルパーを対象に独立して起動する。中継側の
            // 成否はローカル再生を妨げないため、await せず fire-and-forget。
            notifyRelayPlaybackState(true, song.title || 'Unknown', resolveRelayThumbnailCandidate(song, videoId));
            void getWailsApp()?.AudioStartWebViewTap?.()
                .then(() => {
                    // タップ確立後に unmute。この時点で mutedWhenTapped が
                    // ヘルパーのシステム出力を消しているため、生音は漏れず、
                    // 音声はタップ経由の Go パイプラインからのみ鳴る。
                    embedUnmute();
                    // playLiveSource が開始時に baseGain を 1.0 に戻すため、
                    // 正規化ゲインは必ずタップ開始の解決後に適用する。
                    return applyEmbedNormalisationGain(loudnessPromise);
                })
                .catch((err) => {
                    webViewTapStarted = false;
                    console.error('[Player] WebView タップの開始に失敗しました:', err);
                    // タップを張れない場合（例: システム音声録音の許可未付与）は
                    // 無音のままにせず、フォールバックでミュートを解除して素の
                    // 音を出す。これはタップ機能導入前の挙動と同じで、爆音（開始
                    // 直後の一瞬）ではなく定常的な素の音になる。
                    embedUnmute();
                });
        },
        onEnded: () => {
            notifyRelayPlaybackState(false, '', '');
            // embed の自然終了は Go が観測できないため、次の曲へ進める依頼を session に送る
            // （再生履歴の報告は B3b で reportEmbedEngine に移す）。
            void getPlaybackSession().command('next').catch((err) => console.warn('[Player] embed 終了後の next に失敗:', err));
            updateLrcEditorControls(false, getDuration(), getDuration());
        }
    });
    if (!mounted) return false;

    const slider = elements.volumeSlider;
    const rawVol = slider && typeof slider.value === 'string' ? parseFloat(slider.value) : 1;
    const volume = Number.isFinite(rawVol) ? Math.min(1, Math.max(0, rawVol)) : 1;
    await WailsApp.AudioSetVolume(volume);

    updatePlayingIndicators();
    updatePlaybackStateUI(true);
    updateMediaSessionState('playing');
    return true;
}

/**
 * 公式再生（embed）のラウドネス正規化ゲインを適用する。
 * 実効ラウドネスが取れない動画は正規化なし（1.0）のまま通常再生する。
 *
 * ここで掛けるのは「YouTube 側の減衰後ラウドネス」の推定に基づく暫定値。
 * 実際の減衰量はクロスオリジンの iframe 越しには取れないため、適用後に
 * Go 側の実測ラウドネス補正（AudioStartLiveLoudnessCorrection）を起動し、
 * タップ音声の実測値でこのゲインを補正させる。
 */
async function applyEmbedNormalisationGain(loudnessPromise: Promise<number | null>): Promise<void> {
    try {
        const [effectiveLoudness, settings] = await Promise.all([
            loudnessPromise,
            loadRendererSettings()
        ]);
        // 待機中に停止・曲切替が起きていたら適用しない（ローカル曲経路の
        // ゲインは AudioPlay が曲ごとに設定するため、上書きしない）。
        if (!isEmbedPlayerActive() || !webViewTapStarted) return;

        const targetLoudness =
            typeof settings.targetLoudness === 'number' && Number.isFinite(settings.targetLoudness)
                ? settings.targetLoudness
                : -18.0;
        const gain = resolveEmbedPlaybackGain({ effectiveLoudness, targetLoudness });
        await getWailsApp()?.AudioSetNormalisationGain?.(gain);
        // 推定ゲインを掛けた「後」に実測補正を開始する。補正係数は推定ゲインとの
        // 差分として決まるため、順序を逆にすると 1 周期ぶん誤った補正が乗る。
        await getWailsApp()?.AudioStartLiveLoudnessCorrection?.(targetLoudness);
        const loudnessLabel = effectiveLoudness === null ? 'n/a' : effectiveLoudness.toFixed(2);
        console.log(`[Player] embed 正規化ゲイン適用: loudness=${loudnessLabel} target=${targetLoudness} gain=${gain.toFixed(4)}`);
        void getWailsApp()?.EmbedDebugLog?.(`gain-applied loudness=${loudnessLabel} target=${targetLoudness} gain=${gain.toFixed(4)}`);
    } catch (err) {
        console.warn('[Player] embed 正規化ゲインの適用に失敗しました:', err);
    }
}

/** 公式再生（embed）のタップ・正規化・LAN 中継を畳む。embed でなければ何もしない。 */
async function releaseEmbed() {
    const wasEmbed = isEmbedPlayerActive() || webViewTapStarted;
    destroyEmbedPlayer();
    if (isWails && wasEmbed) {
        try {
            notifyRelayPlaybackState(false, '', '');
            // 実測補正は曲に紐づく状態なので、次の曲へ持ち越さない。
            await getWailsApp()?.AudioStopLiveLoudnessCorrection?.();
            // タップ捕捉を停止する（内部で Player.Stop も行われる）
            await getWailsApp()?.AudioStopWebViewTap?.();
            // embed 用の正規化ゲインを解除する。
            await getWailsApp()?.AudioSetNormalisationGain?.(1.0);
        } catch (err) {
            console.warn('[Player] embed の後始末:', err);
        }
    }
    webViewTapStarted = false;
}

function resetPlayerState() {
    goState.isPlaying = false;
    goState.isPaused = false;
    goState.currentTime = 0;
    stopVisualizerLoop();
    resetPlaybackUI();
    updateMediaSessionState('none');
}

export async function stop() {
    await releaseEmbed();
    if (isWails) {
        try {
            await getPlaybackSession().command('stop');
        } catch (err) {
            console.warn('[Player] stop:', err);
        }
    } else if (localPlayer) {
        localPlayer.pause();
    }
    resetPlayerState();
}

export async function togglePlayPause() {
    if (isEmbedPlayerActive()) {
        if (embedIsPlaying()) {
            embedPause();
        } else {
            embedPlay();
        }
        return;
    }
    if (isWails) {
        await getPlaybackSession().command('toggle');
        return;
    }

    await resumeAudioContext();
    if (!localPlayer) return;
    if (!localPlayer.paused) {
        localPlayer.pause();
    } else {
        try { await localPlayer.play(); } catch (e) { }
    }
}
export async function seekToStart() { seek(0); }
