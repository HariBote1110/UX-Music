import { state, elements } from '../core/state.js';
import { renderGraphicEQ } from '../ui/equalizer.js';
import { renderCurrentView, updateAudioDevices } from '../ui/ui-manager.js';
import { showNotification, hideNotification } from '../ui/notification.js';
import { initPlaybackSettings } from '../features/playback-manager.js';
import { loadCollectionShufflePreferences } from '../features/collection-shuffle.js';
import { musicApi, getWailsApp } from '../core/bridge.js';
import { loadRendererSettings } from '../core/settings-helpers.js';
import { applyGridDensity, createGridDensityControl } from '../ui/grid-density.js';
import { updateListSpacer } from '../ui/ui.js';
import { createSettingsPage, type SectionDef } from '../ui/settings/settings-page.js';
import { save as saveSetting } from '../ui/settings/settings-store.js';
import {
    describeLANServerStatus,
    formatSyncFreeSpaceSafetyStatus,
    normaliseSyncMinFreeSpaceGB,
    normaliseSyncCachePolicy,
    normaliseSyncPreferredFormat,
    syncCachePolicyOptions,
    syncPreferredFormatOptions,
    syncTransferEncodingOptions,
    type LANServerStatus,
} from '../features/ux-sync-settings.js';
import {
    cacheFormFromPolicy,
    INVALID_PAIRING_URI_MESSAGE,
    syncFailureMessage,
    syncProgressLine,
    syncRunSummaryText,
    type SyncDirection,
    type SyncEncodingProfile,
    type SyncPeerRow,
} from '../features/ux-sync-contract.js';
import { getUxSyncService, InvalidPairingUriError, type UxSyncService, type CacheState } from '../features/ux-sync-service.js';
import { ContractError, getContractClient } from '../core/api/contract.js';
import { CODE_PAIRING_INSTRUCTION, sessionRowMessage, type PairingSessionRow } from '../features/remote-pairing-contract.js';
import {
    createRemotePairingPanel,
    createRemotePairingService,
    type RemotePairingPanel,
    type RemotePairingState,
} from '../features/remote-pairing-service.js';
let lanServerStatusUnsubscribe: (() => void) | null = null;

/**
 * <select> に選択肢を流し込む。
 * dataset.optionsInitialised を目印にして、初期化を何度呼んでも
 * 選択肢が重複して積み上がらないようにしている。
 */
export function populateSelectOptions(
    select: HTMLSelectElement | null,
    options: ReadonlyArray<{ value: string; label: string }>,
): void {
    if (!select || select.dataset.optionsInitialised) return;
    select.innerHTML = '';
    for (const option of options) {
        const el = document.createElement('option');
        el.value = option.value;
        el.textContent = option.label;
        select.appendChild(el);
    }
    select.dataset.optionsInitialised = 'true';
}

/**
 * 指定したテーマを body クラスに適用する。
 * 現状サポートするテーマ: 'default' | 'music-center'
 */
export function applyUiTheme(theme: string): void {
    document.body.classList.toggle('mc-theme', theme === 'music-center');
    // 再生バーの位置が変わるためスペーサーを再計算する
    requestAnimationFrame(() => updateListSpacer());
}

const decaySliderValues = [1, 3, 7, 14, 30];
const decaySliderLabels = ['1日', '3日', '7日', '2週間', '1ヶ月'];

/** The 携帯とのペアリング panel, created on first use over the contract client and the Go QR binding. */
let remotePairingPanel: RemotePairingPanel | null = null;

/** The panel polls and re-issues only while the 連携 section is on screen. */
function remotePairingVisible(): boolean {
    const section = document.getElementById('settings-section-integration');
    return section !== null && section.closest('.hidden') === null;
}

/** Draws the QR through the stateless Go binding. Unbound, it fails and the panel reports it. */
async function encodeQRCodeViaWails(text: string): Promise<string> {
    const encode = getWailsApp()?.EncodeQRCodeDataURL;
    if (typeof encode !== 'function') throw new Error('EncodeQRCodeDataURL is not bound');
    return encode(text);
}

function remotePairingPanelInstance(): RemotePairingPanel {
    remotePairingPanel ??= createRemotePairingPanel({
        service: createRemotePairingService({ client: getContractClient(), encodeQRCode: encodeQRCodeViaWails }),
        isActive: remotePairingVisible,
        onChange: renderRemotePairing,
        copyText: async text => {
            await navigator.clipboard.writeText(text);
        },
    });
    return remotePairingPanel;
}

/** Shows the panel for the 連携 section. Hidden when the Wails bindings are absent (browser development). */
function refreshRemotePairing(): void {
    const group = document.getElementById('remote-mobile-pairing-group');
    if (!group) return;
    if (!getWailsApp()) {
        group.classList.add('hidden');
        return;
    }
    group.classList.remove('hidden');
    void remotePairingPanelInstance().open();
    void refreshLANServerStatus();
}

function setElementText(id: string, text: string): void {
    const el = document.getElementById(id);
    if (el) el.textContent = text;
}

function setElementHidden(id: string, hidden: boolean): void {
    document.getElementById(id)?.classList.toggle('hidden', hidden);
}

function sessionRowElement(row: PairingSessionRow): HTMLLIElement {
    const item = document.createElement('li');
    const label = document.createElement('span');
    label.textContent = sessionRowMessage(row);
    item.appendChild(label);
    if (row.phase === 'awaitingApproval') {
        const approve = document.createElement('button');
        approve.type = 'button';
        approve.className = 'settings-button';
        approve.textContent = '承認';
        approve.addEventListener('click', () => {
            void remotePairingPanelInstance().approve(row.id);
        });
        const reject = document.createElement('button');
        reject.type = 'button';
        reject.className = 'settings-button';
        reject.textContent = '拒否';
        reject.addEventListener('click', () => {
            void remotePairingPanelInstance().reject(row.id);
        });
        item.append(approve, reject);
    }
    return item;
}

/** Draws one panel state. Device names come from the contract, so they are set as text, never as markup. */
function renderRemotePairing(state: RemotePairingState): void {
    document.getElementById('remote-pairing-mode-qr-btn')?.setAttribute('aria-pressed', String(state.mode === 'qr'));
    document.getElementById('remote-pairing-mode-code-btn')?.setAttribute('aria-pressed', String(state.mode === 'code'));
    setElementHidden('remote-pairing-qr-panel', state.mode !== 'qr');
    setElementHidden('remote-pairing-code-panel', state.mode !== 'code');

    const img = document.getElementById('remote-pairing-qr') as HTMLImageElement | null;
    if (img) {
        if (state.qrImage) img.src = state.qrImage;
        else img.removeAttribute('src');
    }
    setElementHidden('remote-pairing-qr-wrap', !state.qrImage);
    setElementText('remote-pairing-qr-expiry', state.qrExpiry);

    setElementText('remote-pairing-code-value', state.code);
    setElementText('remote-pairing-phrase-value', state.verificationPhrase);
    setElementHidden('remote-pairing-phrase-line', !state.verificationPhrase);
    setElementText('remote-pairing-code-instruction', state.code ? CODE_PAIRING_INSTRUCTION : '');
    setElementText('remote-pairing-code-expiry', state.codeExpiry);
    document.getElementById('remote-pairing-session-list')?.replaceChildren(...state.sessionRows.map(sessionRowElement));
    setElementText('remote-pairing-session-error', state.sessionError);
    setElementHidden('remote-pairing-session-error', !state.sessionError);

    setElementText('remote-pairing-qr-error', state.error);
    setElementHidden('remote-pairing-qr-error', !state.error);
    setElementText('remote-pairing-notice', state.notice);
    const copyButton = document.getElementById('remote-pairing-copy-btn') as HTMLButtonElement | null;
    if (copyButton) copyButton.disabled = !state.pairingUri;
}

function bindRemotePairingControls(): void {
    const bind = (id: string, handler: () => void) => {
        const el = document.getElementById(id);
        if (!el || el.dataset.listenerAttached) return;
        el.addEventListener('click', handler);
        el.dataset.listenerAttached = 'true';
    };
    bind('remote-pairing-mode-qr-btn', () => { void remotePairingPanelInstance().selectMode('qr'); });
    bind('remote-pairing-mode-code-btn', () => { void remotePairingPanelInstance().selectMode('code'); });
    bind('remote-pairing-refresh-btn', () => { void remotePairingPanelInstance().refresh(); });
    bind('remote-pairing-copy-btn', () => { void remotePairingPanelInstance().copyPairingUri(); });
}

function renderLANServerStatus(status: LANServerStatus | null | undefined): void {
    const infoEl = document.getElementById('lan-server-status-info');
    const errorEl = document.getElementById('lan-server-status-error');
    const errorMessageEl = document.getElementById('lan-server-status-error-message');
    const errorDetailEl = document.getElementById('lan-server-status-error-detail');
    const urlEl = document.getElementById('remote-pairing-url');
    if (!infoEl || !errorEl || !errorMessageEl || !errorDetailEl) {
        return;
    }
    const view = describeLANServerStatus(status);
    infoEl.classList.add('hidden');
    infoEl.textContent = '';
    errorEl.classList.add('hidden');
    errorMessageEl.textContent = '';
    errorDetailEl.textContent = '';
    if (view.kind === 'info') {
        infoEl.textContent = view.message;
        infoEl.classList.remove('hidden');
    } else if (view.kind === 'error') {
        errorMessageEl.textContent = view.message;
        errorDetailEl.textContent = view.detail;
        errorEl.classList.remove('hidden');
    }
    if (urlEl && view.addressText && !urlEl.textContent) {
        urlEl.textContent = view.addressText;
    }
}

async function refreshLANServerStatus() {
    const getStatus = getWailsApp()?.GetLANServerStatus;
    if (typeof getStatus !== 'function') {
        renderLANServerStatus(null);
        return;
    }
    try {
        const status = await getStatus();
        renderLANServerStatus(status as LANServerStatus);
    } catch {
        renderLANServerStatus(null);
    }
}

function bindLANServerStatus(): void {
    if (lanServerStatusUnsubscribe || !window.runtime?.EventsOn) {
        return;
    }
    lanServerStatusUnsubscribe = window.runtime.EventsOn('lan-server-status', (payload: unknown) => {
        renderLANServerStatus(payload as LANServerStatus);
    });
}

/** 相手端末ごとの転送ボタンの向き。ラベルは Mac 版と同じ。 */
const UX_SYNC_DIRECTION_LABELS: Record<SyncDirection, string> = { pull: '取得', push: '送信', both: '両方' };

let uxSyncService: UxSyncService | null = null;
let uxSyncTransferring = false;
/** The revision the storage settings were read at; a save quotes it. */
let uxSyncCacheRevision: string | null = null;

function syncService(): UxSyncService {
    uxSyncService ??= getUxSyncService();
    return uxSyncService;
}

async function refreshUxSyncPeers(): Promise<void> {
    const btn = document.getElementById('ux-sync-discover-btn') as HTMLButtonElement | null;
    const statusEl = document.getElementById('ux-sync-discovery-status');
    const listEl = document.getElementById('ux-sync-peer-list');
    if (!btn || !statusEl || !listEl) return;

    btn.disabled = true;
    btn.textContent = '探索中...';
    statusEl.textContent = 'LAN内のUX Musicを探索しています。';
    listEl.innerHTML = '';
    try {
        const discovery = await syncService().discover(2500);
        renderUxSyncPeers(listEl, discovery.rows);
        if (discovery.discoveryError) {
            statusEl.textContent = syncFailureMessage(discovery.discoveryError, 'discovery');
        } else {
            statusEl.textContent = discovery.rows.length > 0
                ? `${discovery.rows.length}台の同期端末を表示しています。`
                : '同期端末は見つかりませんでした。';
        }
    } catch (error) {
        statusEl.textContent = syncFailureMessage(error, 'deviceList');
    } finally {
        btn.disabled = false;
        btn.textContent = '同期端末を探す';
    }
}

function renderUxSyncPeers(listEl: HTMLElement, rows: SyncPeerRow[]): void {
    listEl.innerHTML = '';
    for (const row of rows) {
        const item = document.createElement('div');
        item.className = 'ux-sync-peer-item';

        const name = document.createElement('div');
        name.className = 'ux-sync-peer-name';
        const title = document.createElement('span');
        title.textContent = row.displayName;
        const stateLabel = document.createElement('span');
        stateLabel.className = 'ux-sync-peer-state';
        stateLabel.textContent = row.isPaired ? (row.isOnline ? '接続中' : 'オフライン') : '未ペアリング';
        name.append(title, stateLabel);

        const actions = document.createElement('div');
        actions.className = 'ux-sync-pairing-actions';
        if (row.isPaired) {
            actions.appendChild(renderUxSyncPeerButtons(row));
        } else {
            const hint = document.createElement('p');
            hint.className = 'ux-sync-pairing-status';
            hint.textContent = '相手の画面のペアリング URI を貼り付けてください';
            actions.appendChild(hint);
        }
        item.append(name, actions);
        listEl.appendChild(item);
    }
}

function renderUxSyncPeerButtons(row: SyncPeerRow): HTMLElement {
    const group = document.createElement('div');
    group.className = 'ux-sync-transfer-actions';
    for (const direction of ['pull', 'push', 'both'] as const) {
        const button = document.createElement('button');
        button.type = 'button';
        button.className = 'settings-button';
        button.dataset.uxSyncDirection = direction;
        button.textContent = UX_SYNC_DIRECTION_LABELS[direction];
        button.addEventListener('click', () => {
            void runUxSyncTransfer(row, direction);
        });
        group.appendChild(button);
    }
    const removeButton = document.createElement('button');
    removeButton.type = 'button';
    removeButton.className = 'settings-button secondary';
    removeButton.textContent = '解除';
    removeButton.addEventListener('click', () => {
        void removeUxSyncPeer(row);
    });
    group.appendChild(removeButton);
    return group;
}

function setUxSyncTransferBusy(busy: boolean): void {
    document.querySelectorAll<HTMLButtonElement>('[data-ux-sync-direction]').forEach(button => {
        button.disabled = busy;
    });
}

function selectedUxSyncEncodingProfile(): SyncEncodingProfile {
    const select = document.getElementById('ux-sync-transfer-encoding-select') as HTMLSelectElement | null;
    return select?.value === 'mp3_320' ? 'mp3_320' : 'original';
}

/** 転送は一度に一つだけ。進み具合と結果は同期タブに出すので、そのタブへ切り替える。 */
async function runUxSyncTransfer(row: SyncPeerRow, direction: SyncDirection): Promise<void> {
    if (uxSyncTransferring) return;
    uxSyncTransferring = true;
    setUxSyncTransferBusy(true);
    switchUxSyncSettingsTab('sync');
    const statusEl = document.getElementById('ux-sync-transfer-status');
    if (statusEl) statusEl.textContent = `${row.displayName} と${UX_SYNC_DIRECTION_LABELS[direction]}を開始しています...`;
    try {
        const outcome = await syncService().run(row.deviceId, direction, selectedUxSyncEncodingProfile(), progress => {
            if (statusEl) statusEl.textContent = syncProgressLine(progress);
        });
        if (statusEl) statusEl.textContent = syncRunSummaryText(outcome.summary);
        if (direction !== 'push' && outcome.summary.imported > 0) {
            await musicApi.loadLibrary();
            await renderCurrentView();
        }
    } catch (error) {
        if (statusEl) statusEl.textContent = syncFailureMessage(error, 'runSync');
    } finally {
        uxSyncTransferring = false;
        setUxSyncTransferBusy(false);
    }
}

/** 相手の pairing URI を貼り付けて、`pairPeer` で組む。成功したら端末の一覧を読み直す。 */
async function runUxSyncPairing(): Promise<void> {
    const input = document.getElementById('ux-sync-pairing-uri-input') as HTMLInputElement | null;
    const button = document.getElementById('ux-sync-pair-btn') as HTMLButtonElement | null;
    const status = document.getElementById('ux-sync-pairing-status');
    if (!input || !button || !status) return;

    button.disabled = true;
    button.textContent = 'ペアリング中...';
    status.textContent = 'ペアリングしています...';
    try {
        await syncService().pairWithUri(input.value);
        input.value = '';
        status.textContent = 'ペアリングしました。';
        showNotification('ペアリングしました。', 3000);
        await refreshUxSyncPeers();
    } catch (error) {
        status.textContent = error instanceof InvalidPairingUriError
            ? INVALID_PAIRING_URI_MESSAGE
            : syncFailureMessage(error, 'pairing');
    } finally {
        button.disabled = false;
        button.textContent = 'ペアリング';
    }
}

async function removeUxSyncPeer(row: SyncPeerRow): Promise<void> {
    if (!window.confirm(`${row.displayName} を解除しますか？`)) return;
    const status = document.getElementById('ux-sync-pairing-status');
    try {
        await syncService().revoke(row.deviceId);
        if (status) status.textContent = `${row.displayName} を解除しました。`;
        await refreshUxSyncPeers();
    } catch (error) {
        if (status) status.textContent = syncFailureMessage(error, 'revoke');
    }
}

function openUxSyncSettings() {
    const overlay = document.getElementById('ux-sync-settings-modal-overlay');
    if (!overlay) return;
    overlay.classList.remove('hidden');
    switchUxSyncSettingsTab('devices');
    void refreshUxSyncPeers();
    void refreshUxSyncStorageSettings();
}

function closeUxSyncSettings() {
    document.getElementById('ux-sync-settings-modal-overlay')?.classList.add('hidden');
}

function switchUxSyncSettingsTab(tabName: string): void {
    document.querySelectorAll<HTMLButtonElement>('.ux-sync-settings-tab[data-ux-sync-tab]').forEach(tab => {
        const active = tab.dataset.uxSyncTab === tabName;
        tab.classList.toggle('active', active);
        tab.setAttribute('aria-selected', active ? 'true' : 'false');
    });
    document.querySelectorAll<HTMLElement>('.ux-sync-settings-panel[data-ux-sync-panel]').forEach(panel => {
        panel.classList.toggle('hidden', panel.dataset.uxSyncPanel !== tabName);
    });
    if (tabName === 'storage') {
        void refreshUxSyncStorageSettings();
    }
}

/** 保存設定（キャッシュ方針・空き容量・音質）を `getCache` から読み、フォームへ入れる。 */
function applyUxSyncCacheState(state: CacheState): void {
    const input = document.getElementById('ux-sync-min-free-space-gb-input') as HTMLInputElement | null;
    const cachePolicySelect = document.getElementById('ux-sync-cache-policy-select') as HTMLSelectElement | null;
    const preferredFormatSelect = document.getElementById('ux-sync-preferred-format-select') as HTMLSelectElement | null;
    const status = document.getElementById('ux-sync-storage-status');
    const form = cacheFormFromPolicy(state.policy);
    uxSyncCacheRevision = state.revision;
    if (input) input.value = String(form.minFreeSpaceGB);
    if (cachePolicySelect) cachePolicySelect.value = form.cachePolicy;
    if (preferredFormatSelect) preferredFormatSelect.value = form.preferredFormat;
    if (status) status.textContent = formatSyncFreeSpaceSafetyStatus(form.minFreeSpaceGB);
}

async function refreshUxSyncStorageSettings(): Promise<void> {
    const status = document.getElementById('ux-sync-storage-status');
    if (!status) return;
    try {
        applyUxSyncCacheState(await syncService().getCachePolicy());
    } catch (error) {
        status.textContent = syncFailureMessage(error, 'cacheLoad');
    }
}

async function saveUxSyncStorageSettings(): Promise<void> {
    const input = document.getElementById('ux-sync-min-free-space-gb-input') as HTMLInputElement | null;
    const cachePolicySelect = document.getElementById('ux-sync-cache-policy-select') as HTMLSelectElement | null;
    const preferredFormatSelect = document.getElementById('ux-sync-preferred-format-select') as HTMLSelectElement | null;
    const status = document.getElementById('ux-sync-storage-status');
    if (!input || !status) return;
    const minFreeSpaceGB = normaliseSyncMinFreeSpaceGB(input.value);
    input.value = String(minFreeSpaceGB);
    if (uxSyncCacheRevision === null) {
        status.textContent = '保存設定を読み込めていないため保存できません。';
        await refreshUxSyncStorageSettings();
        return;
    }
    try {
        const state = await syncService().setCachePolicy(uxSyncCacheRevision, {
            cachePolicy: normaliseSyncCachePolicy(cachePolicySelect?.value),
            minFreeSpaceGB,
            preferredFormat: normaliseSyncPreferredFormat(preferredFormatSelect?.value),
        });
        applyUxSyncCacheState(state);
    } catch (error) {
        // A revision Go has moved past: reload the settings first, then say so (the reload sets its own status).
        if (error instanceof ContractError && error.code === 'revision_conflict') {
            await refreshUxSyncStorageSettings();
        }
        status.textContent = syncFailureMessage(error, 'cacheSave');
    }
}

/**
 * 「表示するデバイスを管理...」トグルで開くインライン展開リスト（旧: 別モーダル）。
 * チェックのオン/オフごとに即時 `hiddenDeviceIds` を保存する。
 */
async function toggleAudioDevicesList(): Promise<void> {
    const btn = document.getElementById('manage-devices-btn') as HTMLButtonElement | null;
    const listEl = document.getElementById('settings-audio-devices-list');
    if (!btn || !listEl) return;

    const willOpen = listEl.classList.contains('hidden');
    if (!willOpen) {
        listEl.classList.add('hidden');
        btn.setAttribute('aria-expanded', 'false');
        return;
    }

    const devices = await navigator.mediaDevices.enumerateDevices();
    const audioDevices = devices.filter(d => d.kind === 'audiooutput');
    const settings = await loadRendererSettings();
    const hiddenDevices = (settings.hiddenDeviceIds as string[] | undefined) || [];

    listEl.innerHTML = '';
    audioDevices.forEach((device, index) => {
        const isHidden = hiddenDevices.includes(device.deviceId);
        const label = document.createElement('label');
        const checkbox = document.createElement('input');
        checkbox.type = 'checkbox';
        checkbox.dataset.deviceId = device.deviceId;
        checkbox.checked = !isHidden;
        const span = document.createElement('span');
        span.textContent = device.label || `スピーカー ${index + 1}`;
        label.append(checkbox, span);
        listEl.appendChild(label);

        checkbox.addEventListener('change', async () => {
            const hiddenDeviceIds = Array.from(listEl.querySelectorAll('input:not(:checked)'))
                .map(cb => (cb as HTMLInputElement).dataset.deviceId);
            await saveSetting({ hiddenDeviceIds });
            updateAudioDevices();
        });
    });

    listEl.classList.remove('hidden');
    btn.setAttribute('aria-expanded', 'true');
}

/** 各コントロールの現在値を、保存済み設定から復元する（ページ表示のたびに呼ぶ）。 */
async function populateSettingsFields(): Promise<void> {
    const settings = await loadRendererSettings();

    const currentYoutubeMode = settings.youtubePlaybackMode || 'embed';
    (document.querySelector(`input[name="youtube-mode"][value="${currentYoutubeMode}"]`) as HTMLInputElement).checked = true;

    const currentQuality = settings.youtubeDownloadQuality || 'full';
    (document.querySelector(`input[name="youtube-quality"][value="${currentQuality}"]`) as HTMLInputElement).checked = true;

    updateQualityGroupState();

    const currentImportMode = settings.importMode || 'balanced';
    (document.querySelector(`input[name="import-mode"][value="${currentImportMode}"]`) as HTMLInputElement).checked = true;

    const currentCdRipMode = settings.cdRipMode || 'paranoia';
    (document.querySelector(`input[name="cd-rip-mode"][value="${currentCdRipMode}"]`) as HTMLInputElement).checked = true;

    const currentVisualizerMode = settings.visualizerMode || 'active';
    (document.querySelector(`input[name="visualizer-mode"][value="${currentVisualizerMode}"]`) as HTMLInputElement).checked = true;

    // groupAlbumArt は常に有効のため設定項目から除外

    const analysedQueueEnabled = settings.analysedQueue?.enabled === true;
    const analysedQueueCheckbox = document.querySelector('input[name="enable-analysed-queue"]') as HTMLInputElement;
    analysedQueueCheckbox.checked = analysedQueueEnabled;
    document.getElementById('analysed-queue-options').classList.toggle('hidden', !analysedQueueEnabled);

    const currentDecayDays = settings.analysedQueue?.decayDays || 7;
    const decaySlider = document.getElementById('analysed-queue-decay-slider') as HTMLInputElement;
    const decayValueLabel = document.getElementById('analysed-queue-decay-value');
    const sliderIndex = decaySliderValues.indexOf(currentDecayDays);
    decaySlider.value = String(sliderIndex > -1 ? sliderIndex : 2);
    if (decayValueLabel) decayValueLabel.textContent = decaySliderLabels[parseInt(decaySlider.value)];

    (document.querySelector('input[name="enable-easter-eggs"]') as HTMLInputElement).checked = settings.enableEasterEggs !== false;

    const currentUiTheme = settings.uiTheme || 'default';
    (document.querySelector(`input[name="ui-theme"][value="${currentUiTheme}"]`) as HTMLInputElement).checked = true;

    const gridDensityMount = document.getElementById('settings-grid-density-mount');
    if (gridDensityMount) {
        gridDensityMount.innerHTML = '';
        gridDensityMount.appendChild(createGridDensityControl());
    }

    refreshRemotePairing();
}

/** ラジオ/チェックボックスの変更を即時保存するリスナーを一度だけ配線する。 */
function wireImmediateSaveControls(): void {
    document.querySelectorAll('input[name="youtube-mode"]').forEach(radio => {
        radio.addEventListener('change', () => {
            updateQualityGroupState();
            void saveSetting({ youtubePlaybackMode: (radio as HTMLInputElement).value });
        });
    });

    document.querySelectorAll('input[name="youtube-quality"]').forEach(radio => {
        radio.addEventListener('change', () => {
            void saveSetting({ youtubeDownloadQuality: (radio as HTMLInputElement).value });
        });
    });

    document.querySelectorAll('input[name="import-mode"]').forEach(radio => {
        radio.addEventListener('change', () => {
            void saveSetting({ importMode: (radio as HTMLInputElement).value });
        });
    });

    document.querySelectorAll('input[name="cd-rip-mode"]').forEach(radio => {
        radio.addEventListener('change', () => {
            void saveSetting({ cdRipMode: (radio as HTMLInputElement).value });
        });
    });

    document.querySelectorAll('input[name="visualizer-mode"]').forEach(radio => {
        radio.addEventListener('change', () => {
            const value = (radio as HTMLInputElement).value;
            state.visualizerMode = value;
            void saveSetting({ visualizerMode: value });
        });
    });

    document.querySelectorAll('input[name="ui-theme"]').forEach(radio => {
        radio.addEventListener('change', () => {
            const value = (radio as HTMLInputElement).value;
            applyUiTheme(value);
            void saveSetting({ uiTheme: value });
        });
    });

    function currentAnalysedQueuePatch() {
        const decaySliderValue = parseInt((document.getElementById('analysed-queue-decay-slider') as HTMLInputElement).value);
        const analysedQueue = {
            enabled: (document.querySelector('input[name="enable-analysed-queue"]') as HTMLInputElement).checked,
            decayDays: decaySliderValues[decaySliderValue],
        };
        state.analysedQueue = analysedQueue;
        return analysedQueue;
    }

    (document.querySelector('input[name="enable-analysed-queue"]') as HTMLInputElement).addEventListener('change', (e) => {
        document.getElementById('analysed-queue-options')!.classList.toggle('hidden', !(e.target as HTMLInputElement).checked);
        void saveSetting({ analysedQueue: currentAnalysedQueuePatch() });
    });

    document.getElementById('analysed-queue-decay-slider')!.addEventListener('input', (e) => {
        const val = parseInt((e.target as HTMLInputElement).value);
        document.getElementById('analysed-queue-decay-value')!.textContent = decaySliderLabels[val];
    });
    document.getElementById('analysed-queue-decay-slider')!.addEventListener('change', () => {
        void saveSetting({ analysedQueue: currentAnalysedQueuePatch() });
    });

    (document.querySelector('input[name="enable-easter-eggs"]') as HTMLInputElement).addEventListener('change', (e) => {
        void saveSetting({ enableEasterEggs: (e.target as HTMLInputElement).checked });
    });

    document.getElementById('manage-devices-btn')?.addEventListener('click', () => {
        void toggleAudioDevicesList();
    });
}

/** 設定ページの各セクション定義。EQ はセクション表示のたびに再描画する（冪等）。 */
function buildSettingsSections(): SectionDef[] {
    return [
        { id: 'general', title: '一般' },
        { id: 'playback', title: '再生・オーディオ', onShow: () => renderGraphicEQ() },
        { id: 'library', title: 'ライブラリ' },
        { id: 'appearance', title: '外観' },
        { id: 'youtube', title: 'YouTube' },
        { id: 'integration', title: '連携' },
        { id: 'advanced', title: '詳細' },
    ];
}

export function initSettings() {
    // Initialise playback settings from storage
    initPlaybackSettings();
    void loadCollectionShufflePreferences();

    // 起動時にユーザーが選択したUIテーマを復元する
    void loadRendererSettings().then(settings => {
        applyUiTheme(settings.uiTheme || 'default');
        applyGridDensity(settings.gridDensity);
        // 開発用クエリフラグ `?theme=mc`: 見た目確認用に MusicCenter テーマを強制する。
        // 非同期のテーマ復元より後に適用しないと上書きされてしまうためここで処理する。
        try {
            if (new URLSearchParams(location.search).get('theme') === 'mc') {
                document.body.classList.add('mc-theme');
            }
        } catch {
            // location が使えない環境（テスト等）では何もしない
        }
    });

    let settingsClickCount = 0;
    let settingsClickTimer;

    const settingsPage = createSettingsPage(buildSettingsSections());
    settingsPage.mount();
    wireImmediateSaveControls();

    elements.openSettingsBtn.addEventListener('click', async () => {
        await populateSettingsFields();
        settingsPage.open();

        const settingsTitle = document.getElementById('settings-title');
        if (settingsTitle && !settingsTitle.dataset.listenerAttached) {
            settingsTitle.addEventListener('click', () => {
                clearTimeout(settingsClickTimer);
                settingsClickCount++;
                if (settingsClickCount >= 7) {
                    const quizBtn = document.getElementById('quiz-view-btn');
                    if (quizBtn) {
                        quizBtn.classList.remove('hidden');
                        showNotification('隠し機能がアンロックされました！');
                        hideNotification(3000);
                    }
                    settingsClickCount = 0;
                }
                settingsClickTimer = setTimeout(() => { settingsClickCount = 0; }, 1000);
            });
            settingsTitle.dataset.listenerAttached = 'true';
        }
    });

    bindLANServerStatus();
    bindRemotePairingControls();

    const syncDiscoverBtn = document.getElementById('ux-sync-discover-btn');
    if (syncDiscoverBtn && !syncDiscoverBtn.dataset.listenerAttached) {
        syncDiscoverBtn.addEventListener('click', () => {
            void refreshUxSyncPeers();
        });
        syncDiscoverBtn.dataset.listenerAttached = 'true';
    }

    const syncPairBtn = document.getElementById('ux-sync-pair-btn');
    if (syncPairBtn && !syncPairBtn.dataset.listenerAttached) {
        syncPairBtn.addEventListener('click', () => {
            void runUxSyncPairing();
        });
        syncPairBtn.dataset.listenerAttached = 'true';
    }

    const syncSettingsOpenBtn = document.getElementById('ux-sync-settings-open-btn');
    if (syncSettingsOpenBtn && !syncSettingsOpenBtn.dataset.listenerAttached) {
        syncSettingsOpenBtn.addEventListener('click', openUxSyncSettings);
        syncSettingsOpenBtn.dataset.listenerAttached = 'true';
    }

    const syncSettingsCloseBtn = document.getElementById('ux-sync-settings-close-btn');
    if (syncSettingsCloseBtn && !syncSettingsCloseBtn.dataset.listenerAttached) {
        syncSettingsCloseBtn.addEventListener('click', closeUxSyncSettings);
        syncSettingsCloseBtn.dataset.listenerAttached = 'true';
    }

    document.querySelectorAll<HTMLButtonElement>('.ux-sync-settings-tab[data-ux-sync-tab]').forEach(tab => {
        if (tab.dataset.listenerAttached) return;
        tab.addEventListener('click', () => {
            if (tab.dataset.uxSyncTab) {
                switchUxSyncSettingsTab(tab.dataset.uxSyncTab);
            }
        });
        tab.dataset.listenerAttached = 'true';
    });

    const syncTransferEncodingSelect = document.getElementById('ux-sync-transfer-encoding-select') as HTMLSelectElement | null;
    populateSelectOptions(syncTransferEncodingSelect, syncTransferEncodingOptions());

    const syncCachePolicySelect = document.getElementById('ux-sync-cache-policy-select') as HTMLSelectElement | null;
    populateSelectOptions(syncCachePolicySelect, syncCachePolicyOptions());

    const syncPreferredFormatSelect = document.getElementById('ux-sync-preferred-format-select') as HTMLSelectElement | null;
    populateSelectOptions(syncPreferredFormatSelect, syncPreferredFormatOptions());

    const syncMinFreeSpaceInput = document.getElementById('ux-sync-min-free-space-gb-input') as HTMLInputElement | null;
    if (syncMinFreeSpaceInput && !syncMinFreeSpaceInput.dataset.listenerAttached) {
        syncMinFreeSpaceInput.addEventListener('input', () => {
            const status = document.getElementById('ux-sync-storage-status');
            if (status) {
                status.textContent = formatSyncFreeSpaceSafetyStatus(normaliseSyncMinFreeSpaceGB(syncMinFreeSpaceInput.value));
            }
        });
        syncMinFreeSpaceInput.dataset.listenerAttached = 'true';
    }

    const syncStorageSaveBtn = document.getElementById('ux-sync-storage-save-btn');
    if (syncStorageSaveBtn && !syncStorageSaveBtn.dataset.listenerAttached) {
        syncStorageSaveBtn.addEventListener('click', () => {
            void saveUxSyncStorageSettings();
        });
        syncStorageSaveBtn.dataset.listenerAttached = 'true';
    }

}

function updateQualityGroupState() {
    const youtubeMode = (document.querySelector('input[name="youtube-mode"]:checked') as HTMLInputElement | null)?.value;
    const qualityGroup = document.getElementById('youtube-quality-group');
    // ダウンロード品質はダウンロードモード選択時のみ意味を持つ（stream / embed ではグレーアウト）
    if (youtubeMode !== 'download') {
        qualityGroup?.classList.add('disabled');
        document.querySelectorAll<HTMLInputElement>('input[name="youtube-quality"]').forEach(radio => radio.disabled = true);
    } else {
        qualityGroup?.classList.remove('disabled');
        document.querySelectorAll<HTMLInputElement>('input[name="youtube-quality"]').forEach(radio => radio.disabled = false);
    }
}
