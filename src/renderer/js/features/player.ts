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
import { musicApi, getWailsApp } from '../core/bridge.js';
import { deriveArtworkIdFromArtworkFilename } from './now-playing-metadata.js';
import { extractYouTubeVideoId } from './youtube-embed-route.js';
import { getPlaybackSession } from './playback-session.js';
import { clockFromAnchor } from './playback-clock.js';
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
import { getActiveEmbed, openEmbedSession, setActiveEmbed, linearFromDb, type DirectiveAction, type EmbedSession } from './embed-session.js';
import { DEFAULT_ARTWORK_URL } from '../constants/default-artwork.js';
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
let clockTimeoutId = null;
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

// 公式再生（embed）中: IFrame プレイヤーの状態を embed session の
// reportEmbedEngine で Go へ報告する。ポーリング（約1秒間隔）に加え、
// pause/seek の直後にも即時報告する。embed session がなければ何もしない。
export function reportEmbedPlaybackState(position: number, _duration: number, playing: boolean) {
    void getActiveEmbed()?.report(playing ? 'position' : 'paused', { positionSeconds: position });
}

// UI操作用の関数
// P4-DELEGATED(D068)
export async function playCurrent() {
    if (isEmbedPlayerActive()) {
        // タップは張ったまま、埋め込みプレイヤー側を再開する
        embedPlay();
        reportEmbedPlaybackState(embedGetCurrentTime(), embedGetDuration(), true);
    } else if (isWails) {
        await getPlaybackSession().command('play');
        // 表示は playback.transitioned の再読込と表示用の時計で更新されるので、ここでは状態を強制更新しない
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
        await getPlaybackSession().setOutput(deviceId);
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

/** Display clock interval; shorter while the lyrics panel is open so sync + seek UI stay responsive. It reads no host state. */
function clockDelayMs() {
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

/** Current track length (seconds) from the library entry for the queue slot Go says is current; used only while the anchor's durationMs is null. */
function currentTrackDuration(): number {
    const song = state.playbackQueue?.[state.currentSongIndex] as { duration?: unknown } | undefined;
    const duration = Number(song?.duration);
    return Number.isFinite(duration) && duration > 0 ? duration : 0;
}

// 表示用の時計。Go の位置アンカーから現在位置を出し、歌詞非表示時は間隔を延ばす。
export function startPlaybackClock() {
    if (clockTimeoutId != null) {
        clearTimeout(clockTimeoutId);
        clockTimeoutId = null;
    }

    const tick = () => {
        clockTimeoutId = null;
        try {
            let pos: number;
            let dur: number;
            let playing: boolean;
            let paused: boolean;

            if (isEmbedPlayerActive()) {
                // 公式再生（embed）中は YouTube プレイヤー自身が位置を持つ。
                pos = embedGetCurrentTime();
                dur = embedGetDuration();
                playing = embedIsPlaying();
                paused = embedIsPaused();
                // ~1回/秒で Go へ報告し、他クライアントの表示が embed 再生を反映できるようにする。
                reportEmbedPlaybackState(pos, dur, playing);
            } else {
                // Go's anchor is re-read only when playback.transitioned arrives (see playback-session.ts);
                // in between the display clock advances it locally by the elapsed time times rate.
                const clock = clockFromAnchor(getPlaybackSession().getView(), Date.now(), currentTrackDuration());
                pos = clock.position;
                dur = clock.duration;
                playing = clock.playing;
                paused = clock.paused;
                // シーク直後は、再取得したアンカーが届くまで手元の位置を保つ。
                if (Date.now() - lastSeekAtMs < 1500) pos = goState.currentTime;
            }

            const wasPlaying = goState.isPlaying;
            goState.currentTime = pos;
            goState.duration = dur;
            goState.isPlaying = playing;
            goState.isPaused = paused;

            if (playing) {
                updateSyncedLyrics(pos);
                updateSeekUI(pos); // UI側のシークバー更新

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
        }

        clockTimeoutId = setTimeout(tick, clockDelayMs());
    };

    // park からの復帰などで WebView が再生成されると表示用の状態はゼロ初期化されるが、
    // Go 側の再生は継続している。初回のみ遅延なしで即時実行する（park-resume-cold-state.md）。
    tick();
}

export async function initPlayer(playerElement, callbacks, sinkId = null) {
    savedCallbacks = { ...callbacks };
    isWails = typeof window.go !== 'undefined';
    // Wails: output routing is via Go/PortAudio; `sinkId` is ignored (Web Audio is used only by the non-Wails browser fallback).

    if (isWails) {
        console.log('[Player] Initializing in Wails mode (Go Backend)');
        localPlayer = null; // WailsではAudioElementを使わない

        startPlaybackClock();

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
 * LEGACY(P4-B3-embed-tap): 契約に対応する操作が無い（REPORT-k2.md の契約ギャップ）。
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

    // embed session を開く。descriptor の documentUrl をそのまま WebView に読み込む（ログ・永続化しない）。
    // 正規化ゲインは Go が送る directive から読み、TypeScript では算出しない。
    // session を開けなければ文書の URL が無いので、埋め込みは始められない。
    const begun = await beginEmbedSession(videoId);
    if (!begun) return false;
    const { embed, documentUrl } = begun;

    const mounted = await mountEmbedPlayer(videoId, documentUrl, {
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
            void embed?.report('started', { positionSeconds: embedGetCurrentTime() });
            // LEGACY(P4-B3-embed-tap): 契約に WebView 音声 tap の開始・unmute の操作が無い（REPORT-k2.md の契約ギャップ）。
            void getWailsApp()?.AudioStartWebViewTap?.()
                .then(() => {
                    // タップ確立後に unmute。この時点で mutedWhenTapped が
                    // ヘルパーのシステム出力を消しているため、生音は漏れず、
                    // 音声はタップ経由の Go パイプラインからのみ鳴る。
                    embedUnmute(); // LEGACY(P4-B3-embed-tap): unmute の操作が契約に無い
                    // playLiveSource が開始時に baseGain を 1.0 に戻すため、
                    // 正規化ゲインは必ずタップ開始の解決後に適用する。
                    return applyDirectiveGain(embed);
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
            // embed の自然終了は Go が観測できないので、ended を報告する。次に何を再生するかは Go が決める。
            void finishEmbedSession('ended');
            updateLrcEditorControls(false, getDuration(), getDuration());
        }
    });
    if (!mounted) {
        await finishEmbedSession('stopped');
        return false;
    }
    // 他クライアント・LAN リモートからの play / pause / stop / seek は v2 の directive stream で受ける。
    void embed.followDirectives(executeEmbedDirective).catch((err) => console.warn('[Player] directive stream を開始できませんでした:', err));

    const slider = elements.volumeSlider;
    const rawVol = slider && typeof slider.value === 'string' ? parseFloat(slider.value) : 1;
    const volume = Number.isFinite(rawVol) ? Math.min(1, Math.max(0, rawVol)) : 1;
    await getPlaybackSession().setVolume(volume);

    updatePlayingIndicators();
    updatePlaybackStateUI(true);
    updateMediaSessionState('playing');
    return true;
}

/**
 * Go が embed session の directive で指示したゲインとライブ補正をタップへ適用する。
 * ゲインは directive の値（dB）をそのまま使い、TypeScript では算出しない。
 * directive が無ければ何も変えない。
 * LEGACY(P4-B3-embed-tap): タップ側の API は旧 Audio* のまま（契約にゲイン適用・実測補正・tap の操作が無い）。
 */
async function applyDirectiveGain(embed: EmbedSession | null): Promise<void> {
    if (!embed) return;
    try {
        // 待機中に停止・曲切替が起きていたら適用しない。
        if (!isEmbedPlayerActive() || !webViewTapStarted) return;
        const gainDb = await embed.gainDb();
        if (gainDb !== undefined) {
            await getWailsApp()?.AudioSetNormalisationGain?.(linearFromDb(gainDb)); // LEGACY(P4-B3-embed-tap)
        }
        // ゲインを掛けた「後」に実測補正を開始する（補正係数は適用済みゲインとの差分で決まる）。
        const processing = await embed.processing();
        if (processing?.liveCorrection) {
            await getWailsApp()?.AudioStartLiveLoudnessCorrection?.(processing.targetLufs); // LEGACY(P4-B3-embed-tap)
        }
        await embed.acknowledgeApplied();
    } catch (err) {
        console.warn('[Player] embed のゲイン適用に失敗しました:', err);
    }
}

/** embed session を開いて現在の再生 session の曲に紐づけ、WebView が読み込む文書の URL を返す。 */
async function beginEmbedSession(videoId: string): Promise<{ embed: EmbedSession; documentUrl: string } | null> {
    try {
        const session = getPlaybackSession();
        const embed = openEmbedSession(session.getSessionId(), session.getDeviceId());
        const { documentUrl } = await embed.begin(videoId);
        activeEmbedPlay = { embed, startedAtMs: Date.now() };
        setActiveEmbed(embed);
        return { embed, documentUrl };
    } catch (err) {
        console.warn('[Player] embed session を開けませんでした:', err);
        return null;
    }
}

/** Go の directive（engine.directive）を埋め込みプレイヤーで実行する。操作が無い kind は embed-session 側で除かれる。 */
async function executeEmbedDirective(action: DirectiveAction): Promise<void> {
    switch (action.kind) {
        case 'play':
            await playCurrent();
            break;
        case 'pause':
            await pauseCurrent();
            break;
        case 'seek':
            await seek(action.positionSeconds);
            break;
        case 'stop':
            // stop は embed session を閉じるため、ack を先に送れるよう待たない。
            void stop().catch((err) => console.warn('[Player] stop directive:', err));
            break;
        default:
            break;
    }
}

let activeEmbedPlay: { embed: EmbedSession; startedAtMs: number } | null = null;

/** The current queue slot Go reported, as the observation's entry and track. */
function currentPlayTarget(): { entryId: string; trackId: string } | null {
    const view = getPlaybackSession().getView();
    if (!view || view.currentIndex < 0) return null;
    return { entryId: view.entryIds[view.currentIndex], trackId: view.trackIds[view.currentIndex] };
}

async function reportEmbedFinished(embed: EmbedSession | null, finishReason: 'ended' | 'stopped'): Promise<void> {
    const target = currentPlayTarget();
    if (!embed || !target) return;
    const startedAtMs = activeEmbedPlay?.embed === embed ? activeEmbedPlay.startedAtMs : Date.now();
    await embed.reportFinished({
        finishReason,
        elapsedMilliseconds: Date.now() - startedAtMs,
        positionSeconds: embedGetCurrentTime(),
        ...target,
    });
}

/** Reports how the play finished (ended, or stopped when cut short) and closes the embed session once. */
async function finishEmbedSession(finishReason: 'ended' | 'stopped'): Promise<void> {
    const current = activeEmbedPlay;
    if (!current) return;
    activeEmbedPlay = null;
    setActiveEmbed(null);
    if (isEmbedPlayerActive()) await reportEmbedFinished(current.embed, finishReason);
    await current.embed.end();
}

/** 公式再生（embed）のタップ・正規化・LAN 中継を畳む。embed でなければ何もしない。 */
async function releaseEmbed() {
    const wasEmbed = isEmbedPlayerActive() || webViewTapStarted;
    await finishEmbedSession('stopped');
    destroyEmbedPlayer();
    if (isWails && wasEmbed) {
        try {
            notifyRelayPlaybackState(false, '', '');
            // 実測補正は曲に紐づく状態なので、次の曲へ持ち越さない。
            // LEGACY(P4-B3-embed-tap): 以下の tap 停止・ゲイン解除も契約に操作が無い。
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
