import { describe, expect, it, vi } from 'vitest';
import { createEmbedSession, linearFromDb } from './embed-session.js';

// A beginEmbedSession descriptor: the session id differs from the engine instance id, and the first device
// sequence is Go's. documentUrl is a loopback bearer URL.
const descriptor = (overrides: Record<string, unknown> = {}) => ({
    sessionId: 'embed_1', officialVideoId: 'abc', originPolicy: 'officialOnly', engineInstanceId: 'eng_1',
    authorityEpoch: '4', deviceSequence: '7', documentUrl: 'http://127.0.0.1:5000/doc/secret-token', expiresAt: 'later',
    ...overrides,
});

const directive = (overrides: Record<string, unknown>) => ({
    kind: 'engine.directive', directiveId: 'd1', sessionId: 'ps_1', authorityDeviceId: 'dev_host', targetDeviceId: 'dev_host',
    engineInstanceId: 'eng_1', authorityEpoch: '4', directiveSequence: '1', action: { kind: 'officialEmbed', videoId: 'abc' },
    ...overrides,
});

function host(pending: unknown[] = []) {
    const calls: { op: string; request: any }[] = [];
    const invoke = vi.fn(async (op: string, request: any) => {
        calls.push({ op, request });
        switch (op) {
            case 'beginEmbedSession':
                return descriptor({ officialVideoId: request.body.videoId });
            case 'listPlaybackDirectives':
                return { items: pending, revision: '1', snapshotCursor: 'c', eventWatermark: '0' };
            case 'reportEmbedEngine':
                return { kind: 'onlineAck', acceptedThrough: '1', directiveWatermark: '0', observationReceipts: [] };
            case 'endEmbedSession':
                return { receiptId: 'r' };
            default:
                throw new Error(`unexpected ${op}`);
        }
    });
    return { calls, invoke };
}

function fakeEvents() {
    const handlers: { onEvent: (e: any) => void; onClosed: (i: any) => void }[] = [];
    const requests: any[] = [];
    const close = vi.fn(async () => undefined);
    return {
        requests, close,
        subscribe: vi.fn(async (request: any, h: any) => { requests.push(request); handlers.push(h); return { close }; }),
        emit(payload: any) {
            handlers.forEach((h) => h.onEvent({ known: true, event: { eventId: 'e', sequence: '1', lane: 'directive', kind: 'engine.directive', occurredAt: 'now', resourceId: 'eng_1', payload } }));
        },
        emitUnknown() { handlers.forEach((h) => h.onEvent({ known: false, envelope: { kind: 'future.unknown' } })); },
    };
}

const open = async (pending: unknown[] = [directive({})]) => {
    const h = host(pending);
    const events = fakeEvents();
    const embed = createEmbedSession({ client: { invoke: h.invoke as never }, events: events as never, playbackSessionId: 'ps_1', deviceId: 'dev_host', now: () => new Date('2026-01-01T00:00:00Z') });
    const begun = await embed.begin('abc');
    return { h, embed, events, begun };
};

describe('embed session', () => {
    it('begins an embed session for the video on the playback session', async () => {
        const { h } = await open();
        expect(h.calls[0]).toEqual({ op: 'beginEmbedSession', request: { body: { videoId: 'abc', playbackSessionId: 'ps_1' } } });
        expect(h.calls[1]).toMatchObject({ op: 'listPlaybackDirectives', request: { path: { id: 'ps_1' } } });
    });

    it('takes the gain from the directive Go sent this engine, never computing one', async () => {
        const { embed } = await open([
            directive({ directiveSequence: '1', action: { kind: 'officialEmbed', videoId: 'abc' } }),
            directive({ directiveId: 'd2', directiveSequence: '2', action: { kind: 'prepare', entryId: 'qe_0', media: {}, gainDb: -3.5 } }),
            directive({ directiveId: 'd3', directiveSequence: '3', engineInstanceId: 'other_engine', action: { kind: 'setProcessing', processing: {}, gainDb: -9 } }),
        ]);
        expect(await embed.gainDb()).toBe(-3.5);
    });

    it('has no gain when Go sent none', async () => {
        const { embed } = await open([directive({})]);
        expect(await embed.gainDb()).toBeUndefined();
    });

    it('reports the live-correction request carried by the latest processing directive', async () => {
        const processing = { equaliser: { enabled: false, bands: [] }, normalisation: true, liveCorrection: true, targetLufs: -16 };
        const { embed } = await open([directive({ directiveSequence: '2', action: { kind: 'setProcessing', processing, gainDb: -2 } })]);
        expect(await embed.processing()).toEqual(processing);
        expect(await embed.gainDb()).toBe(-2);
    });

    it('returns the descriptor document URL to load, without keeping it', async () => {
        const { begun, embed } = await open();
        expect(begun.documentUrl).toBe('http://127.0.0.1:5000/doc/secret-token');
        expect(JSON.stringify(Object.values(embed))).not.toContain('secret-token');
    });

    it('reports with the descriptor engineInstanceId, authorityEpoch and a device sequence that starts at the descriptor one', async () => {
        const { h, embed } = await open();
        h.calls.length = 0;
        await embed.report('started', { positionSeconds: 0 });
        await embed.report('position', { positionSeconds: 12.5 });
        const reports = h.calls.filter((c) => c.op === 'reportEmbedEngine').map((c) => c.request);
        expect(reports[0].path).toEqual({ id: 'embed_1' });
        expect(reports[0].body).toMatchObject({ sessionId: 'embed_1', state: 'active', report: { kind: 'started', engineInstanceId: 'eng_1', authorityEpoch: '4', deviceSequence: '7', positionSeconds: 0 } });
        expect(reports[1].body.report).toMatchObject({ kind: 'position', engineInstanceId: 'eng_1', authorityEpoch: '4', deviceSequence: '8', positionSeconds: 12.5 });
    });

    it('does not need to read directives before it can report', async () => {
        const { h, embed } = await open([]);
        h.calls.length = 0;
        expect(await embed.report('position', { positionSeconds: 1 })).toBe(true);
        expect(h.calls.map((c) => c.op)).toEqual(['reportEmbedEngine']);
    });

    it('counts a play with an observation inside the ended report', async () => {
        const { h, embed } = await open();
        h.calls.length = 0;
        await embed.reportFinished({ finishReason: 'ended', elapsedMilliseconds: 183000, entryId: 'qe_0', trackId: 't0', positionSeconds: 183 });
        const report = h.calls.find((c) => c.op === 'reportEmbedEngine')!.request.body.report;
        expect(report.kind).toBe('ended');
        expect(report.observation).toMatchObject({
            originDeviceId: 'dev_host', playbackSessionId: 'ps_1', entryId: 'qe_0', trackId: 't0',
            elapsedMilliseconds: 183000, finishReason: 'ended', occurredAt: '2026-01-01T00:00:00.000Z',
        });
        expect(typeof report.observation.observationId).toBe('string');
        expect(report.observation.deviceSequence).toBe(report.deviceSequence);
        expect(report).toMatchObject({ engineInstanceId: 'eng_1', authorityEpoch: '4', deviceSequence: '7' });
    });

    it('acknowledges the directives it consumed as applied', async () => {
        const { h, embed } = await open([directive({ directiveId: 'd9', directiveSequence: '7' })]);
        h.calls.length = 0;
        await embed.acknowledgeApplied();
        const report = h.calls.find((c) => c.op === 'reportEmbedEngine')!.request.body.report;
        expect(report).toMatchObject({ kind: 'directiveAck', directiveAck: { directiveId: 'd9', directiveSequence: '7', outcome: 'applied' } });
    });

    it('receives the engine directives of this engine instance on the v2 event stream (directive lane)', async () => {
        const { events, embed } = await open();
        await embed.followDirectives(async () => undefined);
        expect(events.requests).toEqual([{ topics: ['engine'], lanes: ['directive'], engineInstanceId: 'eng_1' }]);
    });

    it('executes play, pause, stop and seek directives in order and acknowledges each as applied', async () => {
        const { h, events, embed } = await open([]);
        const executed: unknown[] = [];
        await embed.followDirectives(async (action) => { executed.push(action); });
        h.calls.length = 0;
        events.emit(directive({ directiveId: 'd10', directiveSequence: '10', action: { kind: 'play' } }));
        events.emit(directive({ directiveId: 'd11', directiveSequence: '11', action: { kind: 'seek', positionSeconds: 42.5 } }));
        events.emit(directive({ directiveId: 'd12', directiveSequence: '12', action: { kind: 'pause' } }));
        events.emit(directive({ directiveId: 'd13', directiveSequence: '13', action: { kind: 'stop' } }));
        await vi.waitFor(() => expect(h.calls.filter((c) => c.op === 'reportEmbedEngine')).toHaveLength(4));
        expect(executed).toEqual([{ kind: 'play' }, { kind: 'seek', positionSeconds: 42.5 }, { kind: 'pause' }, { kind: 'stop' }]);
        const acks = h.calls.filter((c) => c.op === 'reportEmbedEngine').map((c) => c.request.body.report);
        expect(acks.map((r: any) => r.directiveAck)).toEqual([
            { directiveId: 'd10', directiveSequence: '10', outcome: 'applied' },
            { directiveId: 'd11', directiveSequence: '11', outcome: 'applied' },
            { directiveId: 'd12', directiveSequence: '12', outcome: 'applied' },
            { directiveId: 'd13', directiveSequence: '13', outcome: 'applied' },
        ]);
        expect(acks.every((r: any) => r.kind === 'directiveAck' && r.engineInstanceId === 'eng_1')).toBe(true);
    });

    it('acknowledges a directive whose execution threw as failed', async () => {
        const { h, events, embed } = await open([]);
        await embed.followDirectives(async () => { throw new Error('player gone'); });
        h.calls.length = 0;
        events.emit(directive({ directiveId: 'd20', directiveSequence: '20', action: { kind: 'play' } }));
        await vi.waitFor(() => expect(h.calls.some((c) => c.op === 'reportEmbedEngine')).toBe(true));
        expect(h.calls.find((c) => c.op === 'reportEmbedEngine')!.request.body.report.directiveAck).toMatchObject({ directiveId: 'd20', outcome: 'failed' });
    });

    it('ignores directives for other engines, repeats, and actions the embed player has no operation for', async () => {
        const { h, events, embed } = await open([]);
        const executed: unknown[] = [];
        await embed.followDirectives(async (action) => { executed.push(action); });
        events.emit(directive({ directiveId: 'x1', directiveSequence: '30', engineInstanceId: 'other', action: { kind: 'play' } }));
        events.emit(directive({ directiveId: 'd31', directiveSequence: '31', action: { kind: 'play' } }));
        events.emit(directive({ directiveId: 'd31', directiveSequence: '31', action: { kind: 'play' } }));
        events.emit(directive({ directiveId: 'd32', directiveSequence: '32', action: { kind: 'setVolume', volume: 0.3 } }));
        await vi.waitFor(() => expect(h.calls.filter((c) => c.op === 'reportEmbedEngine').length).toBeGreaterThan(0));
        expect(executed).toEqual([{ kind: 'play' }]);
    });

    it('closes the directive stream when the session ends', async () => {
        const { events, embed } = await open();
        await embed.followDirectives(async () => undefined);
        await embed.end();
        expect(events.close).toHaveBeenCalledTimes(1);
    });

    it('ends the session once', async () => {
        const { h, embed } = await open();
        await embed.end();
        await embed.end();
        expect(h.calls.filter((c) => c.op === 'endEmbedSession')).toEqual([{ op: 'endEmbedSession', request: { path: { id: 'embed_1' }, body: { id: 'embed_1' } } }]);
    });
});

describe('linearFromDb', () => {
    it('converts the dB Go sent into the linear value the tap binding takes', () => {
        expect(linearFromDb(0)).toBe(1);
        expect(linearFromDb(-6.0206)).toBeCloseTo(0.5, 3);
    });
});
