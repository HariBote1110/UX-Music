import { describe, expect, it } from 'vitest';
import { ContractError } from '../core/api/contract.js';
import { classifyEvent, type EventEnvelope, type EventHandlers, type EventSubscription } from '../core/api/events.js';
import { createNormalizeController, type NormalizeConfirmation } from './normalize-controller.js';

type Call = { op: string; request: any };
type Measurement = { lufs: number; truePeak: number };
type Subscription = { request: EventSubscription; handlers: EventHandlers; closed: boolean };

interface HostOptions {
    /** trackId -> absolute file path in the library. */
    tracks?: Record<string, string>;
    /** absolute directory path -> the audio files inside it. */
    directories?: Record<string, string[]>;
    /** file path -> measured loudness; files not listed measure -20 LUFS / -2 dBTP. */
    measurements?: Record<string, Measurement>;
    ffmpeg?: boolean;
}

/**
 * An in-memory host for the normalise controller. It answers the contract
 * operations the controller uses, computes preview items the way Go is
 * specified to (gain, clipping and re-encoding decisions), and records the
 * events it emits so the tests can drive job progress.
 */
function fakeHost(options: HostOptions = {}) {
    const calls: Call[] = [];
    const trackPaths = options.tracks ?? {};
    const directories = options.directories ?? {};
    const measurements = options.measurements ?? {};
    const grantFiles = new Map<string, string[]>();
    const jobs = new Map<string, { job: any; items: any[] }>();
    const subscriptions: Subscription[] = [];
    const held: Array<() => void> = [];
    let nextId = 1;
    let chosenPath: string | null = null;
    let holdPreviews = false;

    const measure = (path: string): Measurement => measurements[path] ?? { lufs: -20, truePeak: -2 };

    function sourcesOf(body: any): { trackId?: string; grantId?: string; sourcePath: string }[] {
        const out: { trackId?: string; grantId?: string; sourcePath: string }[] = [];
        for (const trackId of body.trackIds ?? []) out.push({ trackId, sourcePath: trackPaths[trackId] });
        for (const grantId of body.grantIds ?? []) {
            for (const sourcePath of grantFiles.get(grantId) ?? []) out.push({ grantId, sourcePath });
        }
        return out;
    }

    function previewItem(source: { trackId?: string; grantId?: string; sourcePath: string }, body: any) {
        const m = measure(source.sourcePath);
        const reversible = /\.(flac|wav)$/i.test(source.sourcePath);
        const planned = body.targetValue - m.lufs;
        const applied = body.preventClipping && reversible ? Math.min(planned, -m.truePeak) : planned;
        return {
            kind: 'normalisationPreviewItemResult',
            ...source,
            outputPath: source.sourcePath,
            measuredValue: m.lufs,
            truePeakDbtp: m.truePeak,
            plannedGainDb: planned,
            appliedGainDb: applied,
            clips: reversible && m.truePeak + applied > 0,
            reencodesLossy: body.outputMode === 'overwrite' && /\.(mp3|m4a)$/i.test(source.sourcePath),
        };
    }

    function newJob(operationId: string, status: string, resultKind: string, items: any[]) {
        const jobId = `job_${nextId++}`;
        const job = {
            jobId,
            operationId,
            ownerDeviceId: 'dev_host',
            status,
            revision: `r${nextId}`,
            progress: { stage: status === 'succeeded' ? 'completed' : 'running', itemsDone: 0, itemsTotal: items.length },
            resultKind,
            resumeCapability: 'none',
        };
        jobs.set(jobId, { job, items });
        return job;
    }

    function previewNow(body: any) {
        const items = sourcesOf(body).map((source) => ({ itemId: `item_${source.sourcePath}`, status: 'succeeded', result: previewItem(source, body) }));
        return newJob('previewNormalisation', 'succeeded', 'normalisationPreviewResult', items);
    }

    function grantsFor(paths: string[]) {
        const grants = paths.map((path) => {
            const isDirectory = Object.prototype.hasOwnProperty.call(directories, path);
            const grantId = `grant_${nextId++}`;
            grantFiles.set(grantId, isDirectory ? directories[path] : [path]);
            return {
                grantId,
                displayName: path.split('/').pop(),
                kind: isDirectory ? 'directory' : 'file',
                expiresAt: '2026-11-09T00:00:00Z',
            };
        });
        return { grants, status: 'selected' };
    }

    const host = {
        calls,
        /** The next file or folder the simulated dialog returns. */
        choose(path: string) { chosenPath = path; },
        holdPreviews(on: boolean) { holdPreviews = on; },
        /** Resolves the n-th held preview with the answer computed when it was asked. */
        releaseHeld(n: number) { held[n](); },
        lastPreviewBody(): any {
            const previews = calls.filter((c) => c.op === 'previewNormalisation');
            return previews.at(-1)?.request.body;
        },
        jobRevision(jobId: string): string { return jobs.get(jobId)!.job.revision; },
        setItems(jobId: string, items: any[]) {
            const entry = jobs.get(jobId)!;
            entry.items = items;
            entry.job = { ...entry.job, revision: `${entry.job.revision}+` };
        },
        emitItemChanged(jobId: string) {
            host.emit({ kind: 'jobs.itemChanged', jobId, itemId: 'x', resultKind: 'normalisationItemResult' });
        },
        finish(jobId: string, status: string) {
            const entry = jobs.get(jobId)!;
            entry.job = { ...entry.job, status, revision: `${entry.job.revision}+` };
            host.emit({ kind: 'jobs.completed', jobId, jobRevision: entry.job.revision, status, resultKind: 'normalisationResult' });
        },
        emit(payload: Record<string, unknown>) {
            const envelope = {
                eventId: `ev_${nextId++}`,
                sequence: String(nextId),
                lane: 'invalidation',
                kind: payload.kind,
                occurredAt: '2026-11-08T00:00:00Z',
                resourceId: String(payload.jobId ?? 'events'),
                payload,
            } as unknown as EventEnvelope;
            for (const sub of subscriptions) {
                if (!sub.closed) sub.handlers.onEvent(classifyEvent(envelope));
            }
        },
        subscriptions,
        client: {
            async invoke(op: string, request: any): Promise<any> {
                calls.push({ op, request });
                switch (op) {
                    case 'listTracks':
                        return {
                            items: Object.keys(trackPaths).map((id) => ({ id })),
                            revision: 'tracks_1',
                            snapshotCursor: 'c',
                            eventWatermark: '0',
                        };
                    case 'selectLocalFiles':
                        return chosenPath === null
                            ? { grants: [], status: 'cancelled' }
                            : grantsFor([chosenPath]);
                    case 'grantDroppedFiles':
                        return grantsFor(request.body.paths);
                    case 'getDependencies':
                        return { dependencies: [{ name: 'ffmpeg', available: options.ffmpeg ?? true }] };
                    case 'previewNormalisation': {
                        const body = request.body;
                        if (holdPreviews) {
                            return new Promise((resolve) => held.push(() => resolve(previewNow(body))));
                        }
                        return previewNow(body);
                    }
                    case 'normaliseAudio':
                        return newJob('normaliseAudio', 'running', 'normalisationResult', []);
                    case 'getJob':
                        return jobs.get(request.path.id)!.job;
                    case 'listJobItems':
                        return {
                            items: jobs.get(request.path.id)!.items,
                            revision: 'items_1',
                            snapshotCursor: 'c',
                            eventWatermark: '0',
                        };
                    case 'cancelJob': {
                        const entry = jobs.get(request.path.id)!;
                        if (request.body.expectedRevision !== entry.job.revision) {
                            throw new ContractError({ code: 'precondition_failed', message: 'stale revision', retryable: false }, { operationId: op });
                        }
                        entry.job = { ...entry.job, status: 'cancelling', revision: `${entry.job.revision}+` };
                        return entry.job;
                    }
                    default:
                        throw new Error(`unexpected operation ${op}`);
                }
            },
            async cancel() { return true; },
        },
        events: {
            async subscribe(request: EventSubscription, handlers: EventHandlers) {
                const sub: Subscription = { request, handlers, closed: false };
                subscriptions.push(sub);
                return { async close() { sub.closed = true; } };
            },
        },
    };
    return host;
}

/** Lets pending promise chains (job snapshots, item pages) run to completion. */
async function flush() {
    for (let i = 0; i < 10; i++) await new Promise((resolve) => setTimeout(resolve, 0));
}

function controllerFor(host: ReturnType<typeof fakeHost>) {
    return createNormalizeController({ client: host.client as any, events: host.events as any });
}

describe('createNormalizeController', () => {
    it('adding a folder grant runs a preview and builds one row per file', async () => {
        const host = fakeHost({ directories: { '/Music/album': ['/Music/album/01.flac', '/Music/album/02.flac'] } });
        host.choose('/Music/album');
        const controller = controllerFor(host);

        await controller.addFolder();

        expect(host.lastPreviewBody()).toMatchObject({
            grantIds: [expect.any(String)],
            targetMetric: 'integratedLufs',
            targetValue: -18,
            outputMode: 'overwrite',
            backup: true,
            preserveRelativeHierarchy: true,
        });
        const view = controller.getView();
        expect(view.preview).toBe('ready');
        expect(view.rows.map((row) => row.sourcePath)).toEqual(['/Music/album/01.flac', '/Music/album/02.flac']);
        expect(view.rows[0].appliedGainDb).toBeCloseTo(2);
    });

    it('a target change discards the stale preview and a late answer for the old target is ignored', async () => {
        const host = fakeHost({ tracks: { t1: '/Music/t1.flac' } });
        const controller = controllerFor(host);
        await controller.addLibraryTracks();
        expect(controller.getView().rows).toHaveLength(1);

        host.holdPreviews(true);
        const first = controller.setTargetLufs(-18);
        const second = controller.setTargetLufs(-14);

        // The stale preview is gone as soon as the target moves, before any answer.
        expect(controller.getView().rows).toEqual([]);
        expect(controller.getView().preview).toBe('loading');

        host.releaseHeld(1);
        await second;
        host.releaseHeld(0);
        await first;

        const view = controller.getView();
        expect(view.targetLufs).toBe(-14);
        expect(view.rows[0].appliedGainDb).toBeCloseTo(6);
    });

    it('mixed trackIds and grantIds are sent together in the preview and the apply', async () => {
        const host = fakeHost({ tracks: { t1: '/Music/t1.flac' } });
        host.choose('/Drop/b.flac');
        const controller = controllerFor(host);
        await controller.addLibraryTracks();
        await controller.addFiles();

        const body = host.lastPreviewBody();
        expect(body.trackIds).toEqual(['t1']);
        expect(body.grantIds).toHaveLength(1);
        expect(controller.getView().rows).toHaveLength(2);

        await controller.apply(() => true);
        const submitted = host.calls.find((c) => c.op === 'normaliseAudio');
        expect(submitted?.request.body).toEqual(body);
    });

    it('a clipping preview asks before applying and only applies once the user agrees to prevent it', async () => {
        const host = fakeHost({
            tracks: { loud: '/Music/loud.flac' },
            measurements: { '/Music/loud.flac': { lufs: -24, truePeak: -2 } },
        });
        const controller = controllerFor(host);
        await controller.addLibraryTracks();
        expect(controller.getView().clipCount).toBe(1);

        const asked: NormalizeConfirmation[] = [];
        await controller.apply((question) => { asked.push(question); return false; });
        expect(asked).toEqual([{ kind: 'clipping', count: 1 }]);
        expect(host.calls.some((c) => c.op === 'normaliseAudio')).toBe(false);

        await controller.apply((question) => { asked.push(question); return true; });
        expect(asked).toEqual([{ kind: 'clipping', count: 1 }, { kind: 'clipping', count: 1 }]);
        const previews = host.calls.filter((c) => c.op === 'previewNormalisation');
        expect(previews.at(-1)?.request.body.preventClipping).toBe(true);
        expect(controller.getView().clipCount).toBe(0);
        const submitted = host.calls.find((c) => c.op === 'normaliseAudio');
        expect(submitted?.request.body).toEqual(host.lastPreviewBody());
        expect(submitted?.request.body.preventClipping).toBe(true);
    });

    it('overwrite of lossy files asks once for the re-encoding and sends nothing when declined', async () => {
        const host = fakeHost({ tracks: { m1: '/Music/m1.mp3', m2: '/Music/m2.m4a' } });
        const controller = controllerFor(host);
        await controller.addLibraryTracks();
        expect(controller.getView().lossyCount).toBe(2);

        const asked: NormalizeConfirmation[] = [];
        await controller.apply((question) => { asked.push(question); return false; });
        expect(asked).toEqual([{ kind: 'lossy', count: 2 }]);
        expect(host.calls.some((c) => c.op === 'normaliseAudio')).toBe(false);

        await controller.apply((question) => { asked.push(question); return true; });
        expect(host.calls.filter((c) => c.op === 'normaliseAudio')).toHaveLength(1);
    });

    it('separate output without a folder does not preview, and choosing one sends its grant', async () => {
        const host = fakeHost({ tracks: { t1: '/Music/t1.flac' } });
        const controller = controllerFor(host);
        await controller.addLibraryTracks();
        await controller.setOutputMode('separate');
        expect(controller.getView().preview).toBe('idle');
        expect(controller.getView().notice).toContain('出力フォルダ');

        host.choose('/Export');
        await controller.chooseOutputFolder();
        expect(host.lastPreviewBody()).toMatchObject({ outputMode: 'separate', outputGrantId: expect.any(String) });
        expect(controller.getView().rows).toHaveLength(1);
    });

    it('a dropped set of paths goes through grantDroppedFiles and then previews', async () => {
        const host = fakeHost({ directories: { '/Drop/album': ['/Drop/album/01.flac'] } });
        const controller = controllerFor(host);

        await controller.addDroppedPaths(['/Drop/a.flac', '/Drop/album']);

        const granted = host.calls.find((c) => c.op === 'grantDroppedFiles');
        expect(granted?.request).toEqual({ body: { paths: ['/Drop/a.flac', '/Drop/album'] } });
        const view = controller.getView();
        expect(view.grants.map((grant) => grant.kind)).toEqual(['file', 'directory']);
        expect(view.rows.map((row) => row.sourcePath)).toEqual(['/Drop/a.flac', '/Drop/album/01.flac']);
    });

    it('removing a row from a folder grant removes the whole grant and says so', async () => {
        const host = fakeHost({ directories: { '/Music/album': ['/Music/album/01.flac', '/Music/album/02.flac'] } });
        host.choose('/Music/album');
        const controller = controllerFor(host);
        await controller.addFolder();
        const [first] = controller.getView().rows;
        const previewsBefore = host.calls.filter((c) => c.op === 'previewNormalisation').length;

        await controller.removeRow(first.sourcePath);

        const view = controller.getView();
        expect(view.grants).toEqual([]);
        expect(view.rows).toEqual([]);
        expect(view.notice).toContain('フォルダ全体');
        // Nothing is left to preview, so no new preview is asked for.
        expect(host.calls.filter((c) => c.op === 'previewNormalisation')).toHaveLength(previewsBefore);
    });

    it('apply submits the job and cancel sends cancelJob with the job revision', async () => {
        const host = fakeHost({ tracks: { t1: '/Music/t1.flac' } });
        const controller = controllerFor(host);
        await controller.addLibraryTracks();

        await controller.apply(() => true);
        const submitted = host.calls.find((c) => c.op === 'normaliseAudio');
        const jobId = controller.getView().job?.jobId;
        expect(jobId).toBe('job_2');
        expect(controller.getView().canCancel).toBe(true);

        const revision = host.jobRevision(jobId!);
        await controller.cancel();

        const cancelled = host.calls.find((c) => c.op === 'cancelJob');
        expect(cancelled?.request.path).toEqual({ id: jobId });
        expect(cancelled?.request.body).toEqual({ expectedRevision: revision });
        expect(controller.getView().job?.status).toBe('cancelling');
        expect(submitted).toBeDefined();
    });

    it('job events update the rows from the item results and finish the job', async () => {
        const host = fakeHost({ tracks: { t1: '/Music/t1.flac', t2: '/Music/t2.flac' } });
        const controller = controllerFor(host);
        await controller.addLibraryTracks();
        await controller.apply(() => true);
        await flush();
        const jobId = controller.getView().job!.jobId;

        host.setItems(jobId, [
            { itemId: 'i1', status: 'succeeded', result: { kind: 'normalisationItemResult', trackId: 't1', sourcePath: '/Music/t1.flac', outputPath: '/Music/t1.flac', gainDb: 2 } },
            { itemId: 'i2', status: 'failed', error: { code: 'precondition_failed', message: 'gone', retryable: false }, result: { kind: 'normalisationItemResult', trackId: 't2', sourcePath: '/Music/t2.flac', outputPath: '/Music/t2.flac', gainDb: 0 } },
        ]);
        host.emitItemChanged(jobId);
        await flush();
        expect(controller.getView().rows.map((row) => row.status)).toEqual(['done', 'failed']);

        host.finish(jobId, 'partiallySucceeded');
        await flush();
        const view = controller.getView();
        expect(view.job?.status).toBe('partiallySucceeded');
        expect(view.canApply).toBe(false);
        expect(view.canCancel).toBe(false);
    });

    it('apply stays disabled when ffmpeg is not available', async () => {
        const host = fakeHost({ tracks: { t1: '/Music/t1.flac' }, ffmpeg: false });
        const controller = controllerFor(host);
        await controller.init();
        await controller.addLibraryTracks();

        expect(controller.getView().ffmpegAvailable).toBe(false);
        expect(controller.getView().canApply).toBe(false);
        expect(controller.getView().notice).toContain('ffmpeg');
    });
});
