import { describe, expect, it, vi } from 'vitest';
import { ContractError } from '../core/api/contract.js';
import { createPlaybackSessionController, type PlaybackView } from './playback-session.js';

type Call = { op: string; request: any };

/** A minimal in-memory host: just enough state to exercise the client's request shapes. */
function fakeHost(options: { sessions?: any[]; failures?: Record<string, ContractError[]>; trackCount?: number } = {}) {
    const calls: Call[] = [];
    const sessions: any[] = options.sessions ?? [];
    let revision = 1;
    let entries: { entryId: string; trackId: string; position: number; playPosition: number }[] = [];
    let playOrder: number[] | null = null;
    const failures = options.failures ?? {};
    const anchor = () => ({ durationMs: null, positionMs: 0, anchoredAt: '2026-01-01T00:00:00Z', playing: false, rate: 1 });
    const host = {
        calls,
        sessions,
        entries: () => entries,
        albums: [{ id: 'al_1', revision: '7', title: 'Blue Album', artists: [], trackOrder: [], trackCount: 2, tracksPageRef: {} }] as any[],
        playlists: [{ id: 'pl_1', revision: '9', title: 'Night Drive', entryCount: 2, entriesPageRef: {} }] as any[],
        setEntries(n: number) {
            entries = Array.from({ length: n }, (_, i) => ({ entryId: `qe_${i}`, trackId: `t${i}`, position: i, playPosition: i }));
            playOrder = null;
        },
        /** Go's resolved play order: `order[k]` is the original position played k-th. */
        setPlayOrder(order: number[]) {
            playOrder = order;
            order.forEach((position, k) => { entries[position].playPosition = k; });
        },
        bump() { revision += 1; sessions.forEach((s) => { s.revision = String(revision); }); },
        async invoke(op: string, request: any): Promise<any> {
            calls.push({ op, request });
            const queued = failures[op]?.shift();
            if (queued) throw queued;
            switch (op) {
                case 'getIdentity':
                    return { deviceId: 'dev_host', displayName: 'Mac', roles: ['host'], apiMajor: 1, contractVersion: '1', contractFingerprint: 'x' };
                case 'listPlaybackSessions':
                    return { items: sessions, revision: String(revision), snapshotCursor: 'c', eventWatermark: '0' };
                case 'createPlaybackSession': {
                    const session = { sessionId: 'ps_1', revision: String(revision), state: 'open', phase: 'idle', authorityDeviceId: 'dev_host', targetDeviceId: request.body.targetDeviceId, queueRevision: '1', resolvedPolicy: { shuffle: false, repeat: 'off', analysed: false }, currentEntryId: null, volume: 1, outputId: null, positionAnchor: anchor() };
                    sessions.push(session);
                    return session;
                }
                case 'getPlaybackSession':
                    return sessions.find((s) => s.sessionId === request.path.id);
                case 'replaceQueue': {
                    const body = request.body;
                    if (body.expectedRevision !== sessions[0].revision) throw new ContractError({ code: 'precondition_failed', message: 'stale', retryable: false, currentRevision: sessions[0].revision }, { operationId: op });
                    host.setEntries(body.source.trackIds ? body.source.trackIds.length : 3);
                    sessions[0].currentEntryId = `qe_${body.startTrackIndex ?? 0}`;
                    host.bump();
                    sessions[0].queueRevision = String(Number(sessions[0].queueRevision) + 1);
                    return { sessionId: 'ps_1', queueRevision: sessions[0].queueRevision, currentEntryId: `qe_${body.startTrackIndex ?? 0}`, policy: sessions[0].resolvedPolicy, totalEntries: entries.length, firstPageRef: { cursor: 'c', resource: 'queue', snapshotRevision: '1' } };
                }
                case 'commandPlayback': {
                    const kind = request.body.kind;
                    if (kind === 'play') sessions[0].phase = 'playing';
                    if (kind === 'pause') sessions[0].phase = 'paused';
                    host.bump();
                    return { commandId: 'cmd', acceptedRevision: sessions[0].revision, status: 'accepted', requestId: 'r' };
                }
                case 'setQueuePolicy': {
                    const body = request.body;
                    if (body.shuffle?.kind === 'set') sessions[0].resolvedPolicy.shuffle = body.shuffle.value;
                    if (body.repeat?.kind === 'set') sessions[0].resolvedPolicy.repeat = body.repeat.value;
                    host.bump();
                    sessions[0].queueRevision = String(Number(sessions[0].queueRevision) + 1);
                    return { sessionId: 'ps_1', queueRevision: sessions[0].queueRevision, currentEntryId: 'qe_0', policy: sessions[0].resolvedPolicy, totalEntries: entries.length, firstPageRef: { cursor: 'c', resource: 'queue', snapshotRevision: '1' } };
                }
                case 'getQueue': {
                    const limit = request.query?.limit ?? 100;
                    const start = request.query?.cursor ? Number(request.query.cursor) : 0;
                    const ordered = request.query?.order === 'play' && playOrder ? playOrder.map((position) => entries[position]) : entries;
                    const items = ordered.slice(start, start + limit);
                    const next = start + limit < entries.length ? String(start + limit) : undefined;
                    return { items, revision: sessions[0].queueRevision, snapshotCursor: 'c', eventWatermark: '0', nextCursor: next, queueRevision: sessions[0].queueRevision };
                }
                case 'listAlbums':
                    return { items: host.albums, revision: '1', snapshotCursor: 'c', eventWatermark: '0' };
                case 'listPlaylists':
                    return { items: host.playlists, revision: '1', snapshotCursor: 'c', eventWatermark: '0' };
                case 'listOutputs':
                    return { items: [{ outputId: 'out_1', displayName: 'Speakers', kind: 'hostAudio', isDefault: true, availability: 'available', capabilities: [], targetDeviceId: 'dev_host' }], revision: '1', snapshotCursor: 'c', eventWatermark: '0' };
                case 'setPlaybackOutput':
                case 'setPlaybackProcessing':
                    host.bump();
                    return sessions[0];
                default:
                    throw new Error(`unexpected operation ${op}`);
            }
        },
    };
    return host;
}

function fakeEvents() {
    const handlers: { onEvent: (e: any) => void; onClosed: (i: any) => void }[] = [];
    const requests: any[] = [];
    return {
        requests,
        handlers,
        subscribe: vi.fn(async (request: any, h: any) => {
            requests.push(request);
            handlers.push(h);
            return { close: vi.fn(async () => undefined) };
        }),
        emitKnown(kind: string, payload: any, sessionId = 'ps_1') {
            handlers.forEach((h) => h.onEvent({ known: true, event: { eventId: 'e', sequence: '1', lane: 'invalidation', kind, occurredAt: 'now', resourceId: sessionId, payload: { kind, ...payload } } }));
        },
        emitUnknown() {
            handlers.forEach((h) => h.onEvent({ known: false, envelope: { kind: 'future.unknown' } }));
        },
    };
}

const baseSession = () => ({ sessionId: 'ps_1', revision: '1', state: 'open', phase: 'idle', authorityDeviceId: 'dev_host', targetDeviceId: 'dev_host', queueRevision: '1', resolvedPolicy: { shuffle: false, repeat: 'off', analysed: false }, currentEntryId: null, volume: 1, outputId: null, positionAnchor: { durationMs: null, positionMs: 0, anchoredAt: '2026-01-01T00:00:00Z', playing: false, rate: 1 } });

async function started(host = fakeHost(), events = fakeEvents()) {
    let n = 0;
    const controller = createPlaybackSessionController({ client: { invoke: host.invoke as any }, events: events as any, newKey: () => `key_${++n}` });
    await controller.start();
    return { host, events, controller };
}

describe('session discovery', () => {
    it('creates a session targeting the identity device when none is open', async () => {
        const { host, controller } = await started();
        const ops = host.calls.map((c) => c.op);
        expect(ops.slice(0, 3)).toEqual(['getIdentity', 'listPlaybackSessions', 'createPlaybackSession']);
        expect(host.calls[2].request).toEqual({ body: { targetDeviceId: 'dev_host' } });
        expect(controller.getView()?.sessionId).toBe('ps_1');
    });

    it('reuses an open session already targeting this device', async () => {
        const host = fakeHost({ sessions: [baseSession()] });
        await started(host);
        expect(host.calls.some((c) => c.op === 'createPlaybackSession')).toBe(false);
    });

    it('ignores closed sessions and sessions for other devices', async () => {
        const host = fakeHost({ sessions: [{ ...baseSession(), sessionId: 'ps_old', state: 'closed' }, { ...baseSession(), sessionId: 'ps_other', targetDeviceId: 'dev_phone' }] });
        await started(host);
        expect(host.calls.some((c) => c.op === 'createPlaybackSession')).toBe(true);
    });

    it('subscribes to the queue and playback topics on the invalidation lane', async () => {
        const { events } = await started();
        expect(events.requests).toEqual([{ topics: ['queue', 'playback'], lanes: ['invalidation'] }]);
    });
});

describe('playQueue', () => {
    it('replaces the queue with the track ids and starts playback, without any shuffle input', async () => {
        const { host, controller } = await started();
        host.calls.length = 0;
        await controller.playQueue(['t0', 't1', 't2'], 1);
        const replace = host.calls.find((c) => c.op === 'replaceQueue')!;
        expect(replace.request.path).toEqual({ id: 'ps_1' });
        expect(replace.request.body).toEqual({ source: { kind: 'inlineTrackIds', trackIds: ['t0', 't1', 't2'] }, expectedRevision: '1', startTrackIndex: 1 });
        expect(host.calls.some((c) => c.op === 'setQueuePolicy')).toBe(false);
        const play = host.calls.find((c) => c.op === 'commandPlayback')!;
        expect(play.request.body.kind).toBe('play');
        expect(play.request.body.expectedRevision).toBe('2');
        expect(play.request.body.idempotencyKey).toMatch(/^key_/);
        expect(host.calls.map((c) => c.op).indexOf('replaceQueue')).toBeLessThan(host.calls.map((c) => c.op).indexOf('commandPlayback'));
    });

    it('does not send play again when the host reports the session is already playing after the replace', async () => {
        const session = { ...baseSession(), phase: 'playing' };
        const host = fakeHost({ sessions: [session] });
        const { controller } = await started(host);
        host.calls.length = 0;
        await controller.playQueue(['t0'], 0);
        expect(host.calls.some((c) => c.op === 'commandPlayback')).toBe(false);
    });

    it('retries once with the current revision after a stale revision failure', async () => {
        const stale = new ContractError({ code: 'precondition_failed', message: 'stale', retryable: false, currentRevision: '1' }, { operationId: 'replaceQueue' });
        const { host, controller } = await started(fakeHost({ failures: { replaceQueue: [stale] } }));
        host.calls.length = 0;
        await controller.playQueue(['t0', 't1'], 0);
        expect(host.calls.filter((c) => c.op === 'replaceQueue')).toHaveLength(2);
        expect(host.calls.some((c) => c.op === 'commandPlayback')).toBe(true);
    });

    it('propagates a failure that is not a stale revision', async () => {
        const denied = new ContractError({ code: 'permission_denied', message: 'no', retryable: false }, { operationId: 'replaceQueue' });
        const { host, controller } = await started(fakeHost({ failures: { replaceQueue: [denied] } }));
        await expect(controller.playQueue(['t0'], 0)).rejects.toMatchObject({ code: 'permission_denied' });
        expect(host.calls.filter((c) => c.op === 'replaceQueue')).toHaveLength(1);
    });
});

describe('transport commands', () => {
    it.each(['play', 'pause', 'toggle', 'stop', 'next', 'previous'] as const)('sends a %s command carrying the session revision and an idempotency key', async (kind) => {
        const { host, controller } = await started();
        host.calls.length = 0;
        await controller.command(kind);
        const sent = host.calls.find((c) => c.op === 'commandPlayback')!;
        expect(sent.request.path).toEqual({ id: 'ps_1' });
        expect(sent.request.body).toMatchObject({ kind, expectedRevision: '1' });
        expect(typeof sent.request.body.idempotencyKey).toBe('string');
    });

    it('sends seek with positionSeconds and setVolume with volume', async () => {
        const { host, controller } = await started();
        await controller.seek(42.5);
        await controller.setVolume(0.25);
        const bodies = host.calls.filter((c) => c.op === 'commandPlayback').map((c) => c.request.body);
        expect(bodies[0]).toMatchObject({ kind: 'seek', positionSeconds: 42.5 });
        expect(bodies[1]).toMatchObject({ kind: 'setVolume', volume: 0.25 });
    });

    it('jumps to the queue entry at the displayed index', async () => {
        const { host, controller } = await started();
        await controller.playQueue(['t0', 't1', 't2'], 0);
        host.calls.length = 0;
        await controller.jumpTo(2);
        expect(host.calls.find((c) => c.op === 'commandPlayback')!.request.body).toMatchObject({ kind: 'jump', entryId: 'qe_2' });
    });

    it('rejects a jump to an index outside the queue without calling the host', async () => {
        const { host, controller } = await started();
        host.calls.length = 0;
        await expect(controller.jumpTo(5)).rejects.toThrow();
        expect(host.calls).toHaveLength(0);
    });
});

describe('queue policy', () => {
    it('sets shuffle and repeat explicitly through setQueuePolicy', async () => {
        const { host, controller } = await started();
        host.calls.length = 0;
        await controller.setShuffle(true);
        await controller.setRepeat('all');
        const [shuffle, repeat] = host.calls.filter((c) => c.op === 'setQueuePolicy').map((c) => c.request.body);
        expect(shuffle).toMatchObject({ shuffle: { kind: 'set', value: true } });
        expect(shuffle.repeat).toBeUndefined();
        expect(repeat).toMatchObject({ repeat: { kind: 'set', value: 'all' } });
        expect(controller.getView()?.policy).toEqual({ shuffle: true, repeat: 'all', analysed: false });
    });
});

describe('views and events', () => {
    it('publishes a view with the queue entries and the current index', async () => {
        const { controller, events, host } = await started();
        const views: PlaybackView[] = [];
        controller.onView((v) => views.push(v));
        await controller.playQueue(['t0', 't1', 't2'], 1);
        events.emitKnown('queue.changed', { sessionId: 'ps_1', queueRevision: '2', totalEntries: 3 });
        await controller.settled();
        const view = controller.getView()!;
        expect(view.trackIds).toEqual(['t0', 't1', 't2']);
        expect(view.entryIds).toEqual(['qe_0', 'qe_1', 'qe_2']);
        expect(view.currentIndex).toBe(1);
        expect(views.length).toBeGreaterThan(0);
        expect(host.entries()).toHaveLength(3);
    });

    it('follows playback.transitioned to the new current entry', async () => {
        const { controller, events, host } = await started();
        await controller.playQueue(['t0', 't1', 't2'], 0);
        host.sessions[0].currentEntryId = 'qe_2';
        events.emitKnown('playback.transitioned', { sessionId: 'ps_1', entryId: 'qe_2', reason: 'reportPlaybackEngine', authorityEpoch: '1' });
        await controller.settled();
        expect(controller.getView()!.currentIndex).toBe(2);
    });

    it('re-reads the session on playback.transitioned even when the entry is unchanged (pause, resume, seek)', async () => {
        const { controller, events, host } = await started();
        await controller.playQueue(['t0', 't1'], 0);
        host.calls.length = 0;
        host.sessions[0].phase = 'paused';
        host.sessions[0].positionAnchor = { durationMs: 200_000, positionMs: 42_000, anchoredAt: '2026-01-01T00:00:10Z', playing: false, rate: 1 };
        events.emitKnown('playback.transitioned', { sessionId: 'ps_1', entryId: 'qe_0', reason: 'paused', authorityEpoch: '1' });
        await controller.settled();
        expect(host.calls.filter((c) => c.op === 'getPlaybackSession')).toHaveLength(1);
        expect(controller.getView()!.phase).toBe('paused');
        expect(controller.getView()!.anchor).toMatchObject({ durationMs: 200_000, positionMs: 42_000, playing: false });
    });

    it('carries the claimed output id of the session in the view, null when none', async () => {
        const { controller, events, host } = await started();
        expect(controller.getView()!.outputId).toBeNull();
        host.sessions[0].outputId = 'hostAudio';
        events.emitKnown('playback.transitioned', { sessionId: 'ps_1', reason: 'outputChanged', authorityEpoch: '1' });
        await controller.settled();
        expect(controller.getView()!.outputId).toBe('hostAudio');
    });

    it('never re-reads the session on a timer: only events cause a read', async () => {
        vi.useFakeTimers();
        try {
            const { controller, host } = await started();
            await controller.playQueue(['t0'], 0);
            host.calls.length = 0;
            await vi.advanceTimersByTimeAsync(120_000);
            expect(host.calls).toEqual([]);
            expect(vi.getTimerCount()).toBe(0);
        } finally {
            vi.useRealTimers();
        }
    });

    it('clears the current index when the transition has no entry', async () => {
        const { controller, events, host } = await started();
        await controller.playQueue(['t0'], 0);
        host.sessions[0].currentEntryId = null;
        events.emitKnown('playback.transitioned', { sessionId: 'ps_1', reason: 'no_playable_entries', authorityEpoch: '1' });
        await controller.settled();
        expect(controller.getView()!.currentIndex).toBe(-1);
    });

    it('reads a queue larger than one page', async () => {
        const { controller, host, events } = await started();
        await controller.playQueue(['t0'], 0);
        host.setEntries(250);
        host.sessions[0].queueRevision = '9';
        events.emitKnown('queue.changed', { sessionId: 'ps_1', queueRevision: '9', totalEntries: 250 });
        await controller.settled();
        expect(controller.getView()!.trackIds).toHaveLength(250);
        expect(host.calls.filter((c) => c.op === 'getQueue').length).toBeGreaterThanOrEqual(2);
    });

    it('ignores events about other sessions', async () => {
        const { controller, events, host } = await started();
        host.calls.length = 0;
        events.emitKnown('queue.changed', { sessionId: 'ps_other', queueRevision: '2', totalEntries: 0 }, 'ps_other');
        await controller.settled();
        expect(host.calls).toHaveLength(0);
    });

    it('refetches the snapshot after an unknown event kind', async () => {
        const { controller, events, host } = await started();
        host.calls.length = 0;
        events.emitUnknown();
        await controller.settled();
        expect(host.calls.some((c) => c.op === 'getPlaybackSession')).toBe(true);
    });

    it('resubscribes and refreshes after the stream closes', async () => {
        vi.useFakeTimers();
        try {
            const { controller, events } = await started();
            events.handlers[0].onClosed({ error: { code: 'resync_required', message: 'x', retryable: false } });
            await vi.advanceTimersByTimeAsync(1000);
            await controller.settled();
            expect(events.subscribe).toHaveBeenCalledTimes(2);
        } finally {
            vi.useRealTimers();
        }
    });
});

describe('read model from the session (unit K1)', () => {
    it('shows the current track after a reload without waiting for playback.transitioned', async () => {
        const session = { ...baseSession(), currentEntryId: 'qe_1', queueRevision: '4' };
        const host = fakeHost({ sessions: [session] });
        host.setEntries(3);
        const { controller } = await started(host);
        expect(controller.getView()!.currentEntryId).toBe('qe_1');
        expect(controller.getView()!.currentIndex).toBe(1);
    });

    it('lists the queue in the play order Go resolved and indexes the current entry in it', async () => {
        const session = { ...baseSession(), currentEntryId: 'qe_0', queueRevision: '4', resolvedPolicy: { shuffle: true, repeat: 'off', analysed: false } };
        const host = fakeHost({ sessions: [session] });
        host.setEntries(3);
        host.setPlayOrder([2, 0, 1]);
        const { controller } = await started(host);
        const query = host.calls.find((c) => c.op === 'getQueue')!.request.query;
        expect(query.order).toBe('play');
        expect(controller.getView()!.trackIds).toEqual(['t2', 't0', 't1']);
        expect(controller.getView()!.currentIndex).toBe(1);
        host.calls.length = 0;
        await controller.jumpTo(0);
        expect(host.calls.find((c) => c.op === 'commandPlayback')!.request.body).toMatchObject({ kind: 'jump', entryId: 'qe_2' });
    });

    it('reads the queue again when only the shuffle policy changed', async () => {
        const { controller, host } = await started();
        await controller.playQueue(['t0', 't1', 't2'], 0);
        host.calls.length = 0;
        host.sessions[0].resolvedPolicy = { shuffle: true, repeat: 'off', analysed: false };
        host.setPlayOrder([1, 2, 0]);
        await controller.refresh();
        expect(host.calls.some((c) => c.op === 'getQueue')).toBe(true);
        expect(controller.getView()!.trackIds).toEqual(['t1', 't2', 't0']);
    });

    it('carries volume and the position anchor in the view', async () => {
        const anchor = { positionMs: 12000, anchoredAt: '2026-01-01T00:00:05Z', playing: true, rate: 1 };
        const host = fakeHost({ sessions: [{ ...baseSession(), volume: 0.4, positionAnchor: anchor }] });
        const { controller } = await started(host);
        expect(controller.getView()!.volume).toBe(0.4);
        expect(controller.getView()!.anchor).toEqual(anchor);
    });

    it('refreshes only the session (no queue read) when asked for the latest anchor', async () => {
        const { controller, host } = await started();
        host.calls.length = 0;
        host.sessions[0].positionAnchor = { positionMs: 5000, anchoredAt: '2026-01-01T00:00:10Z', playing: true, rate: 1 };
        await controller.refresh();
        expect(host.calls.map((c) => c.op)).toEqual(['getPlaybackSession']);
        expect(controller.getView()!.anchor.positionMs).toBe(5000);
    });
});

describe('collection sources', () => {
    it('starts an album with a CollectionRef source carrying the revision Go listed', async () => {
        const { host, controller } = await started();
        host.calls.length = 0;
        const resolved = await controller.playCollection({ kind: 'album', title: 'blue album' }, 1);
        expect(resolved).toBe(true);
        const replace = host.calls.find((c) => c.op === 'replaceQueue')!;
        expect(replace.request.body.source).toEqual({ kind: 'album', id: 'al_1', revision: '7' });
        expect(replace.request.body.startTrackIndex).toBe(1);
        expect(host.calls.some((c) => c.op === 'commandPlayback')).toBe(true);
    });

    it('starts a playlist with a CollectionRef source', async () => {
        const { host, controller } = await started();
        await controller.playCollection({ kind: 'playlist', title: 'Night Drive' }, 0);
        expect(host.calls.find((c) => c.op === 'replaceQueue')!.request.body.source).toEqual({ kind: 'playlist', id: 'pl_1', revision: '9' });
    });

    it('reports false without touching the queue when Go does not list the collection', async () => {
        const { host, controller } = await started();
        host.calls.length = 0;
        expect(await controller.playCollection({ kind: 'album', title: 'Unknown' }, 0)).toBe(false);
        expect(host.calls.some((c) => c.op === 'replaceQueue')).toBe(false);
    });
});

describe('output and processing', () => {
    it('lists outputs and selects one with the session revision', async () => {
        const { host, controller } = await started();
        const outputs = await controller.listOutputs();
        expect(outputs.map((o) => o.outputId)).toEqual(['out_1']);
        host.calls.length = 0;
        await controller.setOutput('out_1');
        const sent = host.calls.find((c) => c.op === 'setPlaybackOutput')!;
        expect(sent.request).toEqual({ path: { id: 'ps_1' }, body: { expectedRevision: '1', outputId: 'out_1' } });
    });

    it('sets the processing block with the session revision', async () => {
        const { host, controller } = await started();
        const processing = { equaliser: { preampDb: 0, enabled: true, bands: [] }, normalisation: true, liveCorrection: false, targetLufs: -18 };
        host.calls.length = 0;
        await controller.setProcessing(processing);
        const sent = host.calls.find((c) => c.op === 'setPlaybackProcessing')!;
        expect(sent.request).toEqual({ path: { id: 'ps_1' }, body: { expectedRevision: '1', processing } });
    });
});
