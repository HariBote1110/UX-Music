import { describe, expect, it, vi } from 'vitest';
import { createEmbedSession, linearFromDb } from './embed-session.js';

const directive = (overrides: Record<string, unknown>) => ({
    kind: 'engine.directive', directiveId: 'd1', sessionId: 'ps_1', authorityDeviceId: 'dev_host', targetDeviceId: 'dev_host',
    engineInstanceId: 'embed_1', authorityEpoch: '4', directiveSequence: '1', action: { kind: 'officialEmbed', videoId: 'abc' },
    ...overrides,
});

function host(pending: unknown[] = []) {
    const calls: { op: string; request: any }[] = [];
    const invoke = vi.fn(async (op: string, request: any) => {
        calls.push({ op, request });
        switch (op) {
            case 'beginEmbedSession':
                return { sessionId: 'embed_1', officialVideoId: request.body.videoId, originPolicy: 'officialOnly', localDocumentHandle: 'embed_1', expiresAt: 'later' };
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

const open = async (pending: unknown[] = [directive({})]) => {
    const h = host(pending);
    const embed = createEmbedSession({ client: { invoke: h.invoke as never }, playbackSessionId: 'ps_1', deviceId: 'dev_host', now: () => new Date('2026-01-01T00:00:00Z') });
    await embed.begin('abc');
    return { h, embed };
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

    it('reports engine events with its own instance id, the directive epoch and a rising device sequence', async () => {
        const { h, embed } = await open();
        h.calls.length = 0;
        await embed.report('started', { positionSeconds: 0 });
        await embed.report('position', { positionSeconds: 12.5 });
        const reports = h.calls.filter((c) => c.op === 'reportEmbedEngine').map((c) => c.request);
        expect(reports[0].path).toEqual({ id: 'embed_1' });
        expect(reports[0].body).toMatchObject({ sessionId: 'embed_1', state: 'active', report: { kind: 'started', engineInstanceId: 'embed_1', authorityEpoch: '4', deviceSequence: '1', positionSeconds: 0 } });
        expect(reports[1].body.report).toMatchObject({ kind: 'position', deviceSequence: '2', positionSeconds: 12.5 });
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
    });

    it('does not report when Go has not told this engine its authority epoch', async () => {
        const { h, embed } = await open([]);
        h.calls.length = 0;
        expect(await embed.report('position', { positionSeconds: 1 })).toBe(false);
        expect(h.calls.some((c) => c.op === 'reportEmbedEngine')).toBe(false);
    });

    it('acknowledges the directives it consumed as applied', async () => {
        const { h, embed } = await open([directive({ directiveId: 'd9', directiveSequence: '7' })]);
        h.calls.length = 0;
        await embed.acknowledgeApplied();
        const report = h.calls.find((c) => c.op === 'reportEmbedEngine')!.request.body.report;
        expect(report).toMatchObject({ kind: 'directiveAck', directiveAck: { directiveId: 'd9', directiveSequence: '7', outcome: 'applied' } });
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
