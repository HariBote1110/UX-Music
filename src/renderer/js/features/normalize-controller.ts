// The renderer's side of the normalise page (contract operations
// selectLocalFiles / grantDroppedFiles / listTracks / previewNormalisation /
// normaliseAudio / getJob / listJobItems / cancelJob / getDependencies and the
// jobs events).
//
// Go decides the gains, clipping and warnings: every number shown here comes
// from a preview item. This controller only keeps the page's sources and
// settings, sends them as one NormalisationCreate body, and mirrors the
// answers. A preview is discarded as soon as any input changes; a late answer
// for an older input is ignored.

import { ContractError, type ContractClient } from '../core/api/contract.js';
import type { ClassifiedEvent, EventClient, EventStream } from '../core/api/events.js';
import type { components } from '../../../../api/generated/ts/schema.js';

type Job = components['schemas']['Job'];
type JobItem = components['schemas']['JobItem'];
type FileGrant = components['schemas']['FileGrant'];
type FileSelection = components['schemas']['FileSelection'];
type NormalisationCreate = components['schemas']['NormalisationCreate'];
type PreviewItemResult = components['schemas']['NormalisationPreviewItemResult'];

export type OutputMode = 'overwrite' | 'separate';
export type NormalizeRowStatus = 'ready' | 'queued' | 'done' | 'failed' | 'skipped';
export type NormalizeConfirmation = { kind: 'clipping'; count: number } | { kind: 'lossy'; count: number };

export interface NormalizeRow {
    sourcePath: string;
    name: string;
    trackId?: string;
    grantId?: string;
    measuredLufs: number | null;
    appliedGainDb: number;
    clips: boolean;
    reencodesLossy: boolean;
    status: NormalizeRowStatus;
}

export interface NormalizeSourceGrant {
    grantId: string;
    displayName: string;
    kind: 'file' | 'directory';
}

export interface NormalizeJobView {
    jobId: string;
    status: string;
    itemsDone: number;
    itemsTotal: number;
}

/** Everything the page shows, as one read-only snapshot. */
export interface NormalizeView {
    trackCount: number;
    grants: NormalizeSourceGrant[];
    targetLufs: number;
    outputMode: OutputMode;
    outputFolder: string | null;
    backup: boolean;
    preventClipping: boolean;
    preview: 'idle' | 'loading' | 'ready' | 'failed';
    previewError: string | null;
    rows: NormalizeRow[];
    clipCount: number;
    lossyCount: number;
    job: NormalizeJobView | null;
    ffmpegAvailable: boolean | null;
    notice: string | null;
    canApply: boolean;
    canCancel: boolean;
}

export interface NormalizeControllerDeps {
    client: Pick<ContractClient, 'invoke'>;
    events: Pick<EventClient, 'subscribe'>;
}

export interface NormalizeController {
    subscribe(listener: (view: NormalizeView) => void): () => void;
    getView(): NormalizeView;
    /** Reads the ffmpeg status; apply stays disabled while it is known to be missing. */
    init(): Promise<void>;
    addLibraryTracks(): Promise<void>;
    addFiles(): Promise<void>;
    addFolder(): Promise<void>;
    addDroppedPaths(paths: string[]): Promise<void>;
    /** Removes the row's source. A row from a folder grant removes the whole grant. */
    removeRow(sourcePath: string): Promise<void>;
    setTargetLufs(value: number): Promise<void>;
    setOutputMode(mode: OutputMode): Promise<void>;
    setBackup(on: boolean): Promise<void>;
    setPreventClipping(on: boolean): Promise<void>;
    chooseOutputFolder(): Promise<void>;
    /** Applies the latest preview's body, asking first when clipping or re-encoding would happen. */
    apply(confirm: (question: NormalizeConfirmation) => boolean): Promise<void>;
    cancel(): Promise<void>;
}

/** Upper bound of trackIds plus grantIds in one request (openapi NormalisationCreate). */
export const NORMALIZE_SOURCE_LIMIT = 5000;
export const NORMALIZE_DEFAULT_TARGET_LUFS = -18;
const SELECTION_TIMEOUT_MS = 300000;
const LIBRARY_PAGE_LIMIT = 200;
const ITEM_PAGE_LIMIT = 200;
const TERMINAL_STATUSES: ReadonlySet<string> = new Set(['succeeded', 'partiallySucceeded', 'failed', 'cancelled', 'interrupted']);

interface JobState {
    jobId: string;
    status: string;
    revision: string;
    itemsDone: number;
    itemsTotal: number;
}

interface State {
    trackIds: string[];
    grants: FileGrant[];
    outputMode: OutputMode;
    outputGrant: FileGrant | null;
    backup: boolean;
    targetLufs: number;
    preventClipping: boolean;
    /** Increases on every preview start; an answer for an older value is dropped. */
    previewSeq: number;
    preview: 'idle' | 'loading' | 'ready' | 'failed';
    previewBody: NormalisationCreate | null;
    previewError: string | null;
    rows: NormalizeRow[];
    job: JobState | null;
    submitting: boolean;
    ffmpegAvailable: boolean | null;
    notice: string | null;
}

function isTerminal(status: string): boolean {
    return TERMINAL_STATUSES.has(status);
}

function basename(path: string): string {
    return path.split(/[\\/]/).pop() ?? path;
}

function describe(error: unknown): string {
    return error instanceof Error ? error.message : String(error);
}

function noop() { /* intentionally empty */ }

function toJobState(job: Job): JobState {
    return {
        jobId: job.jobId,
        status: job.status,
        revision: job.revision,
        itemsDone: job.progress?.itemsDone ?? 0,
        itemsTotal: job.progress?.itemsTotal ?? 0,
    };
}

function toRow(item: JobItem): NormalizeRow | null {
    const result = item.result as PreviewItemResult | undefined;
    if (!result || result.kind !== 'normalisationPreviewItemResult') return null;
    return {
        sourcePath: result.sourcePath,
        name: basename(result.sourcePath),
        trackId: result.trackId,
        grantId: result.grantId,
        measuredLufs: typeof result.measuredValue === 'number' ? result.measuredValue : null,
        appliedGainDb: result.appliedGainDb,
        clips: result.clips,
        reencodesLossy: result.reencodesLossy,
        status: item.status === 'succeeded' ? 'ready' : 'failed',
    };
}

export function createNormalizeController(deps: NormalizeControllerDeps): NormalizeController {
    const { client, events } = deps;
    const listeners = new Set<(view: NormalizeView) => void>();
    const state: State = {
        trackIds: [],
        grants: [],
        outputMode: 'overwrite',
        outputGrant: null,
        backup: true,
        targetLufs: NORMALIZE_DEFAULT_TARGET_LUFS,
        preventClipping: false,
        previewSeq: 0,
        preview: 'idle',
        previewBody: null,
        previewError: null,
        rows: [],
        job: null,
        submitting: false,
        ffmpegAvailable: null,
        notice: null,
    };

    function notify(): void {
        const view = getView();
        for (const listener of [...listeners]) listener(view);
    }

    function sourceCount(): number {
        return state.trackIds.length + state.grants.length;
    }

    function buildBody(): NormalisationCreate | null {
        const trackIds = [...state.trackIds];
        const grantIds = state.grants.map((grant) => grant.grantId);
        if (trackIds.length + grantIds.length === 0 || sourceCount() > NORMALIZE_SOURCE_LIMIT) return null;
        if (state.outputMode === 'separate' && !state.outputGrant) return null;
        return {
            ...(trackIds.length > 0 ? { trackIds } : {}),
            ...(grantIds.length > 0 ? { grantIds } : {}),
            preventClipping: state.preventClipping,
            targetMetric: 'integratedLufs',
            targetValue: state.targetLufs,
            backup: state.outputMode === 'overwrite' && state.backup,
            outputMode: state.outputMode,
            ...(state.outputMode === 'separate' && state.outputGrant ? { outputGrantId: state.outputGrant.grantId } : {}),
            preserveRelativeHierarchy: true,
        };
    }

    async function listAllItems(jobId: string): Promise<JobItem[]> {
        const items: JobItem[] = [];
        let cursor: string | undefined;
        do {
            const page = await client.invoke('listJobItems', {
                path: { id: jobId },
                query: { limit: ITEM_PAGE_LIMIT, ...(cursor ? { cursor } : {}) },
            });
            items.push(...page.items);
            cursor = page.nextCursor;
        } while (cursor);
        return items;
    }

    /**
     * Follows one job until it is terminal. The job's events are the trigger;
     * every trigger is followed by a snapshot (the contract's recovery rule),
     * and the snapshot is also taken right after subscribing.
     */
    function watchJob(jobId: string, onJob: (job: Job) => void, onItemChanged: () => void): Promise<Job> {
        return new Promise<Job>((resolve, reject) => {
            let settled = false;
            let stream: EventStream | null = null;
            const release = () => { stream?.close().catch(noop); stream = null; };
            const finish = (job: Job) => {
                if (settled) return;
                settled = true;
                release();
                resolve(job);
            };
            const fail = (error: unknown) => {
                if (settled) return;
                settled = true;
                release();
                reject(error);
            };
            const snapshot = async () => {
                const job = await client.invoke('getJob', { path: { id: jobId } });
                if (settled) return;
                onJob(job);
                if (isTerminal(job.status)) finish(job);
            };
            const onEvent = (event: ClassifiedEvent) => {
                if (settled) return;
                if (!event.known) {
                    snapshot().catch(fail);
                    return;
                }
                const kind = event.event.kind;
                if (kind !== 'jobs.itemChanged' && kind !== 'jobs.completed') return;
                if ((event.event.payload as { jobId?: string }).jobId !== jobId) return;
                if (kind === 'jobs.itemChanged') onItemChanged();
                snapshot().catch(fail);
            };
            const attach = async (): Promise<void> => {
                const next = await events.subscribe({ topics: ['jobs'] }, {
                    onEvent,
                    onClosed: () => { if (!settled) attach().catch(fail); },
                });
                if (settled) {
                    await next.close();
                    return;
                }
                stream = next;
                await snapshot();
            };
            attach().catch(fail);
        });
    }

    async function syncItems(jobId: string): Promise<void> {
        const items = await listAllItems(jobId);
        for (const item of items) {
            const sourcePath = (item.result as { sourcePath?: string } | undefined)?.sourcePath;
            const row = sourcePath ? state.rows.find((candidate) => candidate.sourcePath === sourcePath) : undefined;
            if (row) row.status = item.status === 'succeeded' ? 'done' : 'failed';
        }
        notify();
    }

    /** Starts a preview for the current inputs. The stale rows go at once; a late answer is ignored. */
    async function refreshPreview(): Promise<void> {
        const seq = ++state.previewSeq;
        if (state.job && isTerminal(state.job.status)) state.job = null;
        state.previewBody = null;
        state.previewError = null;
        state.rows = [];
        const body = buildBody();
        if (!body) {
            state.preview = 'idle';
            notify();
            return;
        }
        state.preview = 'loading';
        notify();
        try {
            const started = await client.invoke('previewNormalisation', { body });
            const job = isTerminal(started.status) ? started : await watchJob(started.jobId, noop, noop);
            const items = await listAllItems(job.jobId);
            if (seq !== state.previewSeq) return;
            if (job.status !== 'succeeded' && job.status !== 'partiallySucceeded') {
                throw new ContractError({
                    code: job.error?.code ?? 'internal_error',
                    message: job.error?.message ?? 'プレビューに失敗しました。',
                    retryable: false,
                });
            }
            state.rows = items.map(toRow).filter((row): row is NormalizeRow => row !== null);
            state.previewBody = body;
            state.preview = 'ready';
        } catch (error) {
            if (seq !== state.previewSeq) return;
            state.preview = 'failed';
            state.previewError = describe(error);
        }
        notify();
    }

    async function addGrants(selection: FileSelection): Promise<void> {
        if (selection.status !== 'selected' || selection.grants.length === 0) return;
        state.grants = [...state.grants, ...selection.grants];
        state.notice = null;
        await refreshPreview();
    }

    function canApply(): boolean {
        return state.preview === 'ready'
            && state.rows.length > 0
            && state.previewBody !== null
            && state.job === null
            && !state.submitting
            && state.ffmpegAvailable !== false;
    }

    function clipCount(): number {
        return state.rows.filter((row) => row.clips).length;
    }

    function lossyCount(): number {
        return state.rows.filter((row) => row.reencodesLossy).length;
    }

    function derivedNotice(): string | null {
        if (state.ffmpegAvailable === false) return 'ffmpeg が見つからないため適用できません。';
        if (state.outputMode === 'separate' && !state.outputGrant) return '分けて保存するには出力フォルダを選んでください。';
        if (sourceCount() > NORMALIZE_SOURCE_LIMIT) return `一度に処理できるのは ${NORMALIZE_SOURCE_LIMIT} 件までです。`;
        if (state.preview === 'failed') return state.previewError;
        return null;
    }

    function getView(): NormalizeView {
        return {
            trackCount: state.trackIds.length,
            grants: state.grants.map((grant) => ({ grantId: grant.grantId, displayName: grant.displayName, kind: grant.kind })),
            targetLufs: state.targetLufs,
            outputMode: state.outputMode,
            outputFolder: state.outputGrant?.displayName ?? null,
            backup: state.backup,
            preventClipping: state.preventClipping,
            preview: state.preview,
            previewError: state.previewError,
            rows: state.rows.map((row) => ({ ...row })),
            clipCount: clipCount(),
            lossyCount: lossyCount(),
            job: state.job ? { jobId: state.job.jobId, status: state.job.status, itemsDone: state.job.itemsDone, itemsTotal: state.job.itemsTotal } : null,
            ffmpegAvailable: state.ffmpegAvailable,
            notice: derivedNotice() ?? state.notice,
            canApply: canApply(),
            canCancel: state.job !== null && !isTerminal(state.job.status),
        };
    }

    function submit(body: NormalisationCreate): Promise<void> {
        state.submitting = true;
        notify();
        return client.invoke('normaliseAudio', { body }).then((started) => {
            state.submitting = false;
            state.job = toJobState(started);
            for (const row of state.rows) row.status = 'queued';
            notify();
            void watchJob(
                started.jobId,
                (job) => { state.job = toJobState(job); notify(); },
                () => { void syncItems(started.jobId).catch((error) => { state.notice = describe(error); notify(); }); },
            ).then(async (final) => {
                await syncItems(final.jobId);
                for (const row of state.rows) if (row.status === 'queued') row.status = 'skipped';
                notify();
            }).catch((error) => {
                state.notice = describe(error);
                notify();
            });
        }, (error) => {
            state.submitting = false;
            state.notice = describe(error);
            notify();
        });
    }

    return {
        subscribe(listener) {
            listeners.add(listener);
            return () => { listeners.delete(listener); };
        },
        getView,
        async init() {
            try {
                const status = await client.invoke('getDependencies', {});
                state.ffmpegAvailable = status.dependencies.some((dependency) => dependency.name === 'ffmpeg' && dependency.available);
            } catch {
                state.ffmpegAvailable = null;
            }
            notify();
        },
        async addLibraryTracks() {
            const ids: string[] = [];
            let cursor: string | undefined;
            do {
                const page = await client.invoke('listTracks', {
                    query: { limit: LIBRARY_PAGE_LIMIT, ...(cursor ? { cursor } : {}) },
                });
                for (const track of page.items) ids.push(track.id);
                cursor = page.nextCursor;
            } while (cursor);
            state.trackIds = [...new Set([...state.trackIds, ...ids])];
            state.notice = null;
            await refreshPreview();
        },
        async addFiles() {
            const selection = await client.invoke('selectLocalFiles', {
                body: { kind: 'files', purpose: 'import', filters: ['*.mp3;*.flac;*.wav;*.m4a;*.ogg'], timeoutMilliseconds: SELECTION_TIMEOUT_MS },
            });
            await addGrants(selection);
        },
        async addFolder() {
            const selection = await client.invoke('selectLocalFiles', {
                body: { kind: 'folder', purpose: 'import', timeoutMilliseconds: SELECTION_TIMEOUT_MS },
            });
            await addGrants(selection);
        },
        async addDroppedPaths(paths) {
            const cleaned = paths.filter((path) => typeof path === 'string' && path.trim() !== '').map((path) => path.trim());
            if (cleaned.length === 0) return;
            try {
                const selection = await client.invoke('grantDroppedFiles', { body: { paths: cleaned } });
                await addGrants(selection);
            } catch (error) {
                state.notice = describe(error);
                notify();
            }
        },
        async removeRow(sourcePath) {
            const row = state.rows.find((candidate) => candidate.sourcePath === sourcePath);
            if (!row) return;
            if (row.grantId) {
                const grant = state.grants.find((candidate) => candidate.grantId === row.grantId);
                state.grants = state.grants.filter((candidate) => candidate.grantId !== row.grantId);
                state.notice = grant?.kind === 'directory'
                    ? `フォルダ「${grant.displayName}」はフォルダ全体（この中の全ファイル）を一度に外しました。`
                    : null;
            } else if (row.trackId) {
                state.trackIds = state.trackIds.filter((id) => id !== row.trackId);
                state.notice = null;
            }
            await refreshPreview();
        },
        setTargetLufs(value) {
            state.targetLufs = value;
            return refreshPreview();
        },
        setOutputMode(mode) {
            state.outputMode = mode;
            return refreshPreview();
        },
        setBackup(on) {
            state.backup = on;
            return refreshPreview();
        },
        setPreventClipping(on) {
            state.preventClipping = on;
            return refreshPreview();
        },
        async chooseOutputFolder() {
            const selection = await client.invoke('selectLocalFiles', {
                body: { kind: 'folder', purpose: 'export', timeoutMilliseconds: SELECTION_TIMEOUT_MS },
            });
            if (selection.status !== 'selected' || selection.grants.length === 0) return;
            state.outputGrant = selection.grants[0];
            await refreshPreview();
        },
        async apply(confirm) {
            if (!canApply()) return;
            if (clipCount() > 0 && !state.preventClipping) {
                if (!confirm({ kind: 'clipping', count: clipCount() })) return;
                state.preventClipping = true;
                await refreshPreview();
                if (!canApply() || clipCount() > 0) return;
            }
            if (state.outputMode === 'overwrite' && lossyCount() > 0 && !confirm({ kind: 'lossy', count: lossyCount() })) return;
            const body = state.previewBody;
            if (!body) return;
            await submit(body);
        },
        async cancel() {
            const job = state.job;
            if (!job || isTerminal(job.status)) return;
            try {
                const next = await client.invoke('cancelJob', { path: { id: job.jobId }, body: { expectedRevision: job.revision } });
                state.job = toJobState(next);
            } catch (error) {
                state.notice = describe(error);
            }
            notify();
        },
    };
}
