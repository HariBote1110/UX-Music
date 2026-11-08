// src/renderer/js/features/normalize-view.ts — mainContent 描画用
//
// Draws the normalise page from the controller's snapshots and forwards the
// user's actions to it. No gain, clipping or base-path arithmetic lives here:
// Go decides those and the page only shows them.
import { getContractClient } from '../core/api/contract.js';
import { getEventClient } from '../core/api/events.js';
import { getNormalizeViewHtml } from './normalize-view-html.js';
import {
    createNormalizeController,
    type NormalizeConfirmation,
    type NormalizeController,
    type NormalizeRow,
    type NormalizeView,
} from './normalize-controller.js';

let activeController: NormalizeController | null = null;

/**
 * Hands a list of dropped absolute paths to the normalise page when it is the
 * visible view. Returns false when the page is not showing, so the caller can
 * route the drop elsewhere.
 */
export function offerDroppedNormalizePaths(paths: string[]): boolean {
    if (!activeController) return false;
    void activeController.addDroppedPaths(paths).catch((error) => console.error('[Normalize] drop failed:', error));
    return true;
}

const STATUS_LABELS: Record<NormalizeRow['status'], string> = {
    ready: '準備完了',
    queued: '待機中',
    done: '完了',
    failed: '失敗',
    skipped: '未処理',
};

function formatLufs(value: number | null): string {
    return value === null ? '-' : `${value.toFixed(2)} LUFS`;
}

function formatGain(value: number): string {
    return `${value.toFixed(2)} dB`;
}

function sourceSummary(view: NormalizeView): string {
    if (view.trackCount === 0 && view.grants.length === 0) return 'まだ追加されていません';
    const folders = view.grants.filter((grant) => grant.kind === 'directory').length;
    const files = view.grants.length - folders;
    const parts = [`ライブラリ ${view.trackCount} 曲`, `ファイル ${files} 件`, `フォルダ ${folders} 件`];
    return `${parts.join(' / ')}（フォルダは中の全ファイルを対象にします）`;
}

function confirmationText(question: NormalizeConfirmation): string {
    if (question.kind === 'clipping') {
        return `警告: ${question.count}個のWAV/FLACファイルで音割れ（クリッピング）が発生する可能性があります。\n\n` +
            'これらのファイルの音量をクリッピングしない最大限の音量に自動で調整しますか？\n\n' +
            '「OK」を押すと自動調整して続行します。\n' +
            '「キャンセル」を押すと処理を中止します。';
    }
    return `警告: ${question.count}個のファイルはMP3・AAC（m4a）として再エンコードされ、音質がわずかに劣化する可能性があります。\n\n` +
        'この操作は元に戻せません（バックアップ作成時を除く）。\n\n' +
        '続行しますか？';
}

/**
 * ノーマライズビューを mainContent に描画する
 * @param {HTMLElement} container
 * @param {{ signal?: AbortSignal }} [options]
 */
export function renderNormalizeView(container: HTMLElement, options: { signal?: AbortSignal } = {}) {
    const { signal } = options;
    container.innerHTML = `<div class="normalize-view-inner" id="normalize-view">${getNormalizeViewHtml()}</div>`;

    const dropZone = document.getElementById('normalize-drop-zone');
    if (!dropZone) return;

    const controller = createNormalizeController({ client: getContractClient(), events: getEventClient() });
    activeController = controller;

    const byId = <T extends HTMLElement = HTMLElement>(id: string) => document.getElementById(id) as T | null;
    const on = (target: EventTarget | null, type: string, listener: (event: Event) => void) => {
        if (!target) return;
        target.addEventListener(type, listener, signal ? { signal } : undefined);
    };
    const run = (action: () => Promise<void>) => {
        action().catch((error) => console.error('[Normalize] action failed:', error));
    };

    const unsubscribe = controller.subscribe((view) => render(view));
    signal?.addEventListener('abort', () => {
        unsubscribe();
        if (activeController === controller) activeController = null;
    }, { once: true });

    // Drops: a path list only reaches the page through offerDroppedNormalizePaths.
    // Browser drop events carry no absolute path, so they are not used here.
    on(dropZone, 'dragover', (e) => { e.preventDefault(); e.stopPropagation(); dropZone.classList.add('drag-over'); });
    on(dropZone, 'dragleave', (e) => { e.preventDefault(); e.stopPropagation(); dropZone.classList.remove('drag-over'); });
    on(dropZone, 'drop', (e) => {
        e.preventDefault();
        e.stopPropagation();
        dropZone.classList.remove('drag-over');
        const paths = Array.from((e as DragEvent).dataTransfer?.files ?? [])
            .map((file) => (file as File & { path?: string }).path)
            .filter((path): path is string => typeof path === 'string' && path !== '');
        if (paths.length > 0) offerDroppedNormalizePaths(paths);
    });

    on(byId('normalize-add-files-btn'), 'click', () => run(() => controller.addFiles()));
    on(byId('normalize-add-folder-btn'), 'click', () => run(() => controller.addFolder()));
    on(byId('normalize-load-library-btn'), 'click', () => run(() => controller.addLibraryTracks()));

    const slider = byId<HTMLInputElement>('target-lufs-slider');
    const sliderValue = byId('target-lufs-value');
    on(slider, 'input', () => {
        if (slider && sliderValue) sliderValue.textContent = `${parseFloat(slider.value).toFixed(1)} LUFS`;
    });
    on(slider, 'change', () => {
        if (slider) run(() => controller.setTargetLufs(parseFloat(slider.value)));
    });

    const outputFolderContainer = byId('output-folder-container');
    const backupContainer = byId('backup-container');
    document.querySelectorAll<HTMLInputElement>('input[name="output-mode"]').forEach((radio) => {
        on(radio, 'change', () => {
            const mode = radio.value === 'separate' ? 'separate' : 'overwrite';
            outputFolderContainer?.classList.toggle('hidden', mode !== 'separate');
            backupContainer?.classList.toggle('hidden', mode !== 'overwrite');
            run(() => controller.setOutputMode(mode));
        });
    });
    const backupToggle = byId<HTMLInputElement>('backup-toggle');
    on(backupToggle, 'change', () => {
        if (backupToggle) run(() => controller.setBackup(backupToggle.checked));
    });
    on(byId('select-output-folder-btn'), 'click', () => run(() => controller.chooseOutputFolder()));

    on(byId('normalize-apply-btn'), 'click', () => run(() => controller.apply((question) => window.confirm(confirmationText(question)))));
    on(byId('normalize-cancel-btn'), 'click', () => run(() => controller.cancel()));

    // The remove buttons carry the row's index in the latest snapshot.
    let latestRows: NormalizeRow[] = [];
    on(byId('normalize-file-list'), 'click', (e) => {
        const button = (e.target as HTMLElement | null)?.closest<HTMLButtonElement>('button[data-row-index]');
        const row = button ? latestRows[Number(button.dataset.rowIndex)] : undefined;
        if (row) run(() => controller.removeRow(row.sourcePath));
    });

    function render(view: NormalizeView) {
        latestRows = view.rows;
        const summary = byId('normalize-source-summary');
        if (summary) summary.textContent = sourceSummary(view);

        const folderLabel = byId('output-folder-path');
        if (folderLabel) folderLabel.textContent = view.outputFolder ?? '選択されていません';

        const applyBtn = byId<HTMLButtonElement>('normalize-apply-btn');
        if (applyBtn) applyBtn.disabled = !view.canApply;

        const cancelBtn = byId<HTMLButtonElement>('normalize-cancel-btn');
        if (cancelBtn) {
            cancelBtn.classList.toggle('hidden', !view.canCancel);
            cancelBtn.disabled = !view.canCancel;
        }

        // Inputs stay still while a job runs, so the rows match the job.
        const busy = view.canCancel;
        for (const id of ['normalize-add-files-btn', 'normalize-add-folder-btn', 'normalize-load-library-btn', 'select-output-folder-btn']) {
            const el = byId<HTMLButtonElement>(id);
            if (el) el.disabled = busy;
        }
        if (slider) slider.disabled = busy;

        const notice = byId('normalize-notice');
        if (notice) {
            notice.textContent = view.notice ?? '';
            notice.classList.toggle('hidden', !view.notice);
        }

        const progressContainer = byId('normalize-progress-container');
        const progressBar = byId<HTMLProgressElement>('normalize-progress-bar');
        const progressLabel = byId('normalize-progress-label');
        if (progressContainer && progressBar && progressLabel) {
            if (view.job && busy) {
                progressContainer.classList.remove('hidden');
                progressBar.max = Math.max(view.job.itemsTotal, 1);
                progressBar.value = view.job.itemsDone;
                progressLabel.textContent = `適用中 (${view.job.itemsDone} / ${view.job.itemsTotal})...`;
            } else if (view.preview === 'loading') {
                progressContainer.classList.remove('hidden');
                progressBar.removeAttribute('value');
                progressLabel.textContent = '解析中...';
            } else {
                progressContainer.classList.add('hidden');
            }
        }

        const tbody = byId('normalize-file-list');
        if (!tbody) return;
        tbody.replaceChildren(...view.rows.map((row, index) => buildRow(row, index, view)));
    }

    function buildRow(row: NormalizeRow, index: number, view: NormalizeView): HTMLTableRowElement {
        const tr = document.createElement('tr');
        const cell = (text: string, className?: string) => {
            const td = document.createElement('td');
            td.textContent = text;
            if (className) td.className = className;
            return td;
        };
        const remove = document.createElement('button');
        remove.type = 'button';
        remove.textContent = '外す';
        remove.dataset.rowIndex = String(index);
        const fromFolder = row.grantId !== undefined && view.grants.some((grant) => grant.grantId === row.grantId && grant.kind === 'directory');
        remove.title = fromFolder ? 'このフォルダ全体（中の全ファイル）を外します' : '';
        remove.disabled = view.canCancel;

        tr.append(
            cell(row.name),
            cell(formatLufs(row.measuredLufs)),
            cell(formatGain(row.appliedGainDb)),
            cell(row.clips ? '音割れ注意' : '', row.clips ? 'clip-marker' : ''),
            cell(STATUS_LABELS[row.status], `status-${row.status}`),
        );
        const actionCell = document.createElement('td');
        actionCell.append(remove);
        tr.append(actionCell);
        return tr;
    }

    // 既存データがあれば初期表示に反映する
    run(() => controller.init());
}
