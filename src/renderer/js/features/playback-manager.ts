// uxmusic/src/renderer/js/playback-manager.ts
//
// Renderer side of playback. Go owns the playback session (queue, order,
// shuffle, repeat, what plays next, downloads, history); this module sends
// the user's intent through the playback session controller
// (playback-session.ts, contract operations) and mirrors Go's answer into
// `state` for the existing UI. It makes no playback decisions of its own.

import { state, elements, PLAYBACK_MODES } from '../core/state.js';
import {
    playCurrent as playCurrentInPlayer,
    pauseCurrent as pauseCurrentInPlayer,
    seek as seekInPlayer,
    stop as stopSongInPlayer,
    isPlaying as isPlayingInPlayer,
    playQueueEmbedItem,
} from './player.js';
import { syncEmbedPlayerForTrack } from './youtube-embed-player.js';
import { updatePlayingIndicators, renderQueueView } from '../ui/ui-manager.js';
import { showNotification, hideNotification } from '../ui/notification.js';
import { updateNowPlayingView } from '../ui/now-playing.js';
import { updateVolumeIcon } from '../ui/player-ui.js';
import { loadLyricsForSong } from './lyrics-manager.js';
import { musicApi, isWailsMode } from '../core/bridge.js';
import { getSongById } from '../core/library-model.js';
import { loadRendererSettings } from '../core/settings-helpers.js';
import { resolveYouTubePlaybackRoute } from './youtube-embed-route.js';
import { getPlaybackSession, type CollectionTitle, type PlaybackView, type RepeatMode } from './playback-session.js';
import { fromGoLoopMode, mapViewToQueueState, toGoLoopMode } from './queue-bridge.js';

const REPEAT_LABELS: Record<RepeatMode, string> = { off: 'しない', all: 'すべて', one: '1曲' };

/** Overlapping playSong calls (queue clicks, skip spam) are sent to Go one at a time, in order. */
let playSongChain: Promise<unknown> = Promise.resolve();
// The entry Go last reported as current; a new YouTube entry starts the official embed once.
let lastCurrentEntryId: string | null = null;

/**
 * 起動時に保存された再生設定を読み込んで適用する
 */
export async function initPlaybackSettings() {
    console.log('[Debug:Playback] initPlaybackSettings を開始します。');
    const raw = await musicApi.getSettings();
    const settings = raw != null && typeof raw === 'object' ? raw : {};

    // 見た目だけを先に復元する。実際の値は Go の session が確定させる（applyPlaybackView）。
    if (typeof settings.isShuffled === 'boolean') {
        state.isShuffled = settings.isShuffled;
        elements.shuffleBtn.classList.toggle('active', state.isShuffled);
    }
    if (settings.playbackMode !== undefined) {
        state.playbackMode = settings.playbackMode;
        elements.loopBtn.classList.toggle('active', state.playbackMode !== PLAYBACK_MODES.NORMAL);
        elements.loopBtn.classList.toggle('loop-one', state.playbackMode === PLAYBACK_MODES.LOOP_ONE);
    }

    initRemoteEmbedCommandListener();

    if (isWailsMode()) {
        await initPlaybackSession({ settings });
    }
}

/**
 * Starts following the host playback session. Go keeps the session across a
 * WebView park, so a session that already exists is shown as it is; only a
 * session created just now is given the user's persisted shuffle/repeat
 * (the explicit preference, not a decision).
 */
export async function initPlaybackSession(deps: {
    settings?: Record<string, unknown>;
    restorePark?: () => Promise<void>;
} = {}) {
    const session = getPlaybackSession();
    const settings = deps.settings ?? {};
    session.onView((view) => applyPlaybackView(view));
    try {
        const { created } = await session.start();
        if (created) {
            if (typeof settings.isShuffled === 'boolean') {
                await session.setShuffle(settings.isShuffled);
            }
            if (typeof settings.playbackMode === 'string') {
                await session.setRepeat(toGoLoopMode(settings.playbackMode));
            }
            if (typeof settings.volume === 'number' && Number.isFinite(settings.volume)) {
                await session.setVolume(Math.min(1, Math.max(0, settings.volume)));
            }
        }
    } catch (error) {
        console.error('[Playback] 再生 session を開始できませんでした:', error);
        return;
    }

    // restoreFromPark() は session の復元後に走らせる（park.ts 参照）。
    const restore = deps.restorePark ?? (async () => {
        const { initParkBridge, restoreFromPark } = await import('./park.js');
        initParkBridge();
        await restoreFromPark();
    });
    await restore();
}

/**
 * Go 側 (server/app_remote.go の remoteCommandHandler) が、YouTube 公式埋め込み
 * セッション中 (remoteRelay がアクティブ) に emit する "remote-embed-command"
 * イベントを購読する。実際に鳴っているのはレンダラー内の IFrame プレイヤー
 * なので、embed 用の経路（B3b で契約へ移行する）はそのまま残している。
 */
function initRemoteEmbedCommandListener() {
    if (!window.runtime || typeof window.runtime.EventsOn !== 'function') {
        return;
    }
    window.runtime.EventsOn('remote-embed-command', (payload: unknown) => {
        handleRemoteEmbedCommandEvent(payload);
    });
}

export function handleRemoteEmbedCommandEvent(payload: unknown, deps: {
    playCurrent?: () => void;
    pauseCurrent?: () => void;
    stop?: () => void;
    seek?: (time: number) => void;
    isPlaying?: () => boolean;
} = {}) {
    const doPlay = deps.playCurrent ?? playCurrentInPlayer;
    const doPause = deps.pauseCurrent ?? pauseCurrentInPlayer;
    const doStop = deps.stop ?? stopSongInPlayer;
    const doSeek = deps.seek ?? seekInPlayer;
    const checkIsPlaying = deps.isPlaying ?? isPlayingInPlayer;

    if (payload === null || typeof payload !== 'object') {
        return;
    }
    const { action, value } = payload as { action?: unknown; value?: unknown };

    switch (action) {
        case 'toggle':
            if (checkIsPlaying()) {
                doPause();
            } else {
                doPlay();
            }
            break;
        case 'play':
            doPlay();
            break;
        case 'pause':
            doPause();
            break;
        case 'stop':
            doStop();
            break;
        case 'seek':
            if (typeof value === 'number' && Number.isFinite(value)) {
                doSeek(value);
            }
            break;
        default:
            break;
    }
}

type PlayableList = readonly unknown[];

/**
 * Plays `index`. With a `sourceList` (track list, album, playlist...) that
 * list becomes Go's queue starting at `index`; without one the click is a
 * move within the queue Go already holds. When the list is a library album
 * or playlist, `collection` lets Go start it by reference (and apply the
 * collection's shuffle preference); the track ids are only the fallback for
 * a collection Go does not list.
 */
export function playSong(index: number, sourceList: PlayableList | null = null, collection: CollectionTitle | null = null) {
    const run = playSongChain.then(() => startPlayback(index, sourceList, collection));
    playSongChain = run.catch((err) => {
        console.warn('[Playback] playSong failed:', err);
        showNotification('再生を開始できませんでした。');
        hideNotification(4000);
    });
    return run;
}

async function startPlayback(index: number, sourceList: PlayableList | null, collection: CollectionTitle | null) {
    const session = getPlaybackSession();
    if (sourceList) {
        if (!sourceList[index]) {
            console.warn('[Debug:Playback] 再生対象が見つかりません。');
            return;
        }
        if (collection && await session.playCollection(collection, index)) return;
        await session.playQueue(sourceList.map((song) => String((song as { id?: string }).id ?? '')), index);
        return;
    }
    await session.jumpTo(index);
}

// P4-DELEGATED(D063)
export function playNextSong() {
    void getPlaybackSession().command('next').catch((err) => console.warn('[Playback] next failed:', err));
}

// P4-DELEGATED(D064)
export function playPrevSong() {
    void getPlaybackSession().command('previous').catch((err) => console.warn('[Playback] previous failed:', err));
}

/** The slider shows the volume Go holds, except while the user is holding it. */
function showSessionVolume(volume: number | undefined) {
    const slider = elements.volumeSlider;
    if (!slider || typeof volume !== 'number' || !Number.isFinite(volume)) return;
    if (document.activeElement === slider) return;
    slider.value = String(volume);
    updateVolumeIcon();
}

/** state.isShuffled/state.playbackMode を shuffle/loop ボタンの見た目に反映する。 */
function updateShuffleLoopButtonsUI(isShuffled: boolean, playbackMode: string) {
    elements.shuffleBtn.classList.toggle('active', isShuffled);
    elements.loopBtn.classList.toggle('active', playbackMode !== PLAYBACK_MODES.NORMAL);
    elements.loopBtn.classList.toggle('loop-one', playbackMode === PLAYBACK_MODES.LOOP_ONE);
    elements.loopBtn.setAttribute('aria-label', `リピート: ${REPEAT_LABELS[toGoLoopMode(playbackMode)]}`);
}

// P4-DELEGATED(D060)
/** The shuffle button asks Go for the opposite of the shuffle Go last reported. */
export function toggleShuffle() {
    const session = getPlaybackSession();
    const next = !(session.getView()?.policy.shuffle ?? state.isShuffled);
    musicApi.saveSettings({ isShuffled: next });
    void session.setShuffle(next).catch((err) => console.warn('[Playback] setShuffle failed:', err));
}

/** The repeat Go last reported (the preference shown until the session answers). */
export function currentRepeat(): RepeatMode {
    return getPlaybackSession().getView()?.policy.repeat ?? toGoLoopMode(state.playbackMode);
}

/** The repeat menu sends exactly the repeat the user chose; Go validates and applies it. */
export function setRepeatMode(mode: RepeatMode) {
    musicApi.saveSettings({ playbackMode: fromGoLoopMode(mode) });
    void getPlaybackSession().setRepeat(mode).catch((err) => console.warn('[Playback] setRepeat failed:', err));
}

/**
 * Official YouTube playback still runs in the renderer's embed player
 * (unit B3b moves it to the contract). Go does not play such an entry itself.
 */
async function startOfficialEmbed(song: { type?: unknown }) {
    const settings = await loadRendererSettings();
    if (resolveYouTubePlaybackRoute(song.type, settings.youtubePlaybackMode) !== 'embed') return;
    await handleQueuePlayEmbedEvent(song);
}

/**
 * Mirrors the host session view into state.playbackQueue/currentSongIndex/
 * isShuffled/playbackMode and redraws with the existing UI functions. Go is
 * the only source of truth, so this only displays.
 */
export function applyPlaybackView(view: PlaybackView | null | undefined, deps: any = {}) {
    const findSong = deps.findSong ?? getSongById;
    const doUpdatePlayingIndicators = deps.updatePlayingIndicators ?? updatePlayingIndicators;
    const doRenderQueueView = deps.renderQueueView ?? renderQueueView;
    const doUpdateNowPlayingView = deps.updateNowPlayingView ?? updateNowPlayingView;
    const doLoadLyricsForSong = deps.loadLyricsForSong ?? loadLyricsForSong;
    const doUpdateShuffleLoopButtons = deps.updateShuffleLoopButtons ?? updateShuffleLoopButtonsUI;
    const doSyncEmbedPlayerForTrack = deps.syncEmbedPlayerForTrack ?? syncEmbedPlayerForTrack;
    const doStartEmbed = deps.startEmbed ?? startOfficialEmbed;

    const mapped = mapViewToQueueState(view, findSong);

    state.playbackQueue = mapped.playbackQueue;
    state.currentSongIndex = mapped.currentSongIndex;
    state.isShuffled = mapped.isShuffled;
    state.playbackMode = mapped.playbackMode;

    doUpdateShuffleLoopButtons(mapped.isShuffled, mapped.playbackMode);
    showSessionVolume(view?.volume);
    doUpdatePlayingIndicators();
    doRenderQueueView();

    const currentSong = mapped.currentSongIndex >= 0 ? mapped.playbackQueue[mapped.currentSongIndex] : null;
    doSyncEmbedPlayerForTrack(currentSong);
    doUpdateNowPlayingView(currentSong);
    doLoadLyricsForSong(currentSong);

    const currentEntryId = view?.currentEntryId ?? null;
    if (currentEntryId !== lastCurrentEntryId) {
        lastCurrentEntryId = currentEntryId;
        if (currentSong?.type === 'youtube') {
            void doStartEmbed(currentSong);
        }
    }
}

/**
 * ライブラリ読み込み完了後に一度だけ session を再取得し、ライブラリ由来の
 * （artwork を含む）本物の Song へ再描画する（駐機復帰でフォールバック Song が
 * 入るのを防ぐ。progress/webview-parking.md）。呼び出し元は renderer.ts の
 * musicApi.onLoadLibrary ハンドラ。
 */
export async function refreshQueueDisplayFromGoState(deps: { isWails?: () => boolean } = {}) {
    const wails = deps.isWails ?? isWailsMode;
    if (!wails()) return;
    await getPlaybackSession().refresh();
}

/**
 * YouTube 公式再生（embed）をレンダラー側で開始する（B3b で契約へ移行）。
 * 失敗時は一度だけ短い遅延後にリトライし、それでも駄目なら再生状態を戻す。
 * 埋め込み経路の再生回数計上はここが唯一の起点（Go は embed を再生しない）。
 */
export async function handleQueuePlayEmbedEvent(payload: unknown, deps: any = {}) {
    if (!payload || typeof payload !== 'object') return;

    const findSong = deps.findSong ?? getSongById;
    const doPlayEmbedItem = deps.playEmbedItem ?? playQueueEmbedItem;
    const doPlaybackStarted = deps.playbackStarted ?? musicApi.playbackStarted;
    const doLoadLyricsForSong = deps.loadLyricsForSong ?? loadLyricsForSong;
    const doSleep = deps.sleep ?? ((ms: number) => new Promise((resolve) => setTimeout(resolve, ms)));
    const doResetGoState = deps.resetGoState ?? stopSongInPlayer;
    const retryDelayMs = typeof deps.retryDelayMs === 'number' ? deps.retryDelayMs : 300;

    const raw = payload as { id?: unknown; type?: unknown; path?: unknown; title?: unknown; artist?: unknown; album?: unknown };
    const id = typeof raw.id === 'string' ? raw.id : '';
    const song = (id ? findSong(id) : null) ?? {
        id,
        type: 'youtube',
        path: typeof raw.path === 'string' ? raw.path : '',
        title: typeof raw.title === 'string' ? raw.title : '',
        artist: typeof raw.artist === 'string' ? raw.artist : '',
        album: typeof raw.album === 'string' ? raw.album : '',
    };

    doLoadLyricsForSong(song);
    let started = await doPlayEmbedItem(song);
    if (!started) {
        // DOM未準備など一過性のマウント失敗を想定し、1回だけ短い遅延後にリトライする。
        await doSleep(retryDelayMs);
        started = await doPlayEmbedItem(song);
    }
    if (started) {
        doPlaybackStarted(song);
    } else {
        // リトライしても失敗した場合、レンダラーは何も再生していない状態になる
        // （UI固着・play/pauseが無反応になる）ため、再生状態をリセットして復旧する。
        console.error('[Playback] embed の再生開始に失敗しました（リトライ後も失敗）:', song.id || song.path);
        try {
            await doResetGoState();
        } catch (err) {
            console.warn('[Playback] embed 失敗後の状態リセットに失敗:', err);
        }
    }
}
