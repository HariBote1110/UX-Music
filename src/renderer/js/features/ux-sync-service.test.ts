/* eslint-disable @typescript-eslint/no-explicit-any -- the contract doubles carry loosely typed request and response shapes */
import { describe, expect, it, vi } from 'vitest';
import { ContractError, type ContractClient } from '../core/api/contract.js';
import type { EventClient, EventHandlers } from '../core/api/events.js';
import { createUxSyncService, InvalidPairingUriError } from './ux-sync-service.js';

const PIN = 'a'.repeat(43);
const VALID_URI = `uxmusic://pair?v=2&hosts=192.168.0.10,fd00::1&port=8765&invitation=inv_1&secret=sec_1&spki=${PIN}`;

type Reply = (operation: string, request: any) => unknown;

function fakeClient(reply: Reply) {
    const calls: Array<{ operation: string; request: any }> = [];
    const client = {
        async invoke(operation: string, request: any) {
            calls.push({ operation, request });
            const value = reply(operation, request);
            if (value instanceof Error) throw value;
            return value;
        },
        async cancel() {
            return true;
        },
    } as unknown as ContractClient;
    return { client, calls };
}

function fakeEvents() {
    const streams: Array<{ request: unknown; handlers: EventHandlers }> = [];
    const events = {
        async subscribe(request: unknown, handlers: EventHandlers) {
            streams.push({ request, handlers });
            return { async close() {} };
        },
    } as unknown as EventClient;
    return { events, streams };
}

function job(jobId: string, status: string, extra: Record<string, unknown> = {}) {
    return { jobId, operationId: 'op', ownerDeviceId: 'dev_host', status, revision: '1', progress: {}, resumeCapability: 'none', ...extra };
}

function progressEvent(jobId: string) {
    return {
        known: true,
        event: {
            kind: 'jobs.progress',
            payload: {
                kind: 'jobs.progress',
                progress: { kind: 'syncTransferProgress', jobId, stage: 'transferring', itemsDone: 1, itemsTotal: 3, peerId: 'dev_1', transferId: 'plan_1', renditionId: 'r_1' },
            },
        },
    } as any;
}

function completedEvent(jobId: string) {
    return { known: true, event: { kind: 'jobs.completed', payload: { kind: 'jobs.completed', jobId } } } as any;
}

describe('UX Sync サービスの探索', () => {
    it('探索の候補と端末の一覧を、接続中かどうかと合わせた行にする', async () => {
        const { client } = fakeClient((operation) => {
            switch (operation) {
                case 'discoverDevices': return job('job_d', 'queued');
                case 'getJob': return job('job_d', 'succeeded');
                case 'listJobItems': return {
                    items: [{ itemId: 'i1', status: 'succeeded', result: { kind: 'discoveryItemResult', candidate: { deviceId: 'dev_new', displayName: '新端末', roles: ['syncPeer'] } } }],
                    revision: '1', snapshotCursor: 'c', eventWatermark: '1',
                };
                case 'listDevices': return { items: [{ deviceId: 'dev_paired', displayName: 'ペア端末', roles: ['syncPeer'] }], revision: '1', snapshotCursor: 'c', eventWatermark: '1' };
                case 'getNetworkStatus': return { peers: [{ deviceId: 'dev_paired', reachable: true, addresses: [], spkiFingerprint: PIN }], revision: '1', addresses: [], port: 8765, tlsRequired: true };
                default: throw new Error(`unexpected ${operation}`);
            }
        });
        const { events } = fakeEvents();
        const service = createUxSyncService({ client, events });
        const result = await service.discover(2500);
        expect(result.discoveryError).toBeUndefined();
        expect(result.rows).toEqual([
            { deviceId: 'dev_paired', displayName: 'ペア端末', isPaired: true, isOnline: true },
            { deviceId: 'dev_new', displayName: '新端末', isPaired: false, isOnline: false },
        ]);
    });

    it('discoverDevices に timeoutMilliseconds を渡し、端末一覧は cursor をたどって全ページを読む', async () => {
        const { client, calls } = fakeClient((operation, request) => {
            switch (operation) {
                case 'discoverDevices': return job('job_d', 'queued');
                case 'getJob': return job('job_d', 'succeeded');
                case 'listJobItems': return { items: [], revision: '1', snapshotCursor: 'c', eventWatermark: '1' };
                case 'listDevices':
                    return request.query?.cursor === 'page2'
                        ? { items: [{ deviceId: 'dev_b', displayName: 'B', roles: ['syncPeer'] }], revision: '1', snapshotCursor: 'c', eventWatermark: '1' }
                        : { items: [{ deviceId: 'dev_a', displayName: 'A', roles: ['syncPeer'] }], revision: '1', snapshotCursor: 'c', eventWatermark: '1', nextCursor: 'page2' };
                case 'getNetworkStatus': return { addresses: [], port: 8765, tlsRequired: true, revision: '1' };
                default: throw new Error(operation);
            }
        });
        const service = createUxSyncService({ client, events: fakeEvents().events });
        const result = await service.discover(1500);
        expect(calls.find(c => c.operation === 'discoverDevices')?.request).toEqual({ body: { timeoutMilliseconds: 1500 } });
        expect(result.rows.map(row => row.deviceId)).toEqual(['dev_a', 'dev_b']);
    });

    it('探索だけ失敗したら、端末の一覧を出したまま discoveryError を返す', async () => {
        const { client } = fakeClient((operation) => {
            switch (operation) {
                case 'discoverDevices': return new ContractError({ code: 'internal_error', message: 'x', retryable: false });
                case 'listDevices': return { items: [{ deviceId: 'dev_a', displayName: 'A', roles: ['syncPeer'] }], revision: '1', snapshotCursor: 'c', eventWatermark: '1' };
                case 'getNetworkStatus': return { addresses: [], port: 8765, tlsRequired: true, revision: '1' };
                default: throw new Error(operation);
            }
        });
        const result = await createUxSyncService({ client, events: fakeEvents().events }).discover();
        expect(result.rows).toEqual([{ deviceId: 'dev_a', displayName: 'A', isPaired: true, isOnline: false }]);
        expect(result.discoveryError).toBeInstanceOf(ContractError);
    });

    it('探索も端末の一覧も失敗したら、例外にして投げる', async () => {
        const { client } = fakeClient(() => new ContractError({ code: 'internal_error', message: 'x', retryable: false }));
        await expect(createUxSyncService({ client, events: fakeEvents().events }).discover()).rejects.toBeInstanceOf(ContractError);
    });
});

describe('UX Sync サービスのペアリング', () => {
    it('pairing URI の hosts を順に pairPeer で試し、最初に成功したものを採用する', async () => {
        const { client, calls } = fakeClient((operation, request) => {
            if (operation === 'pairPeer') return job(`job_${request.body.address}`, 'queued');
            if (operation === 'getJob') {
                const jobId = request.path.id as string;
                return jobId.startsWith('job_192.168.0.10')
                    ? job(jobId, 'failed', { error: { code: 'dependency_unavailable', message: 'x', retryable: true } })
                    : job(jobId, 'succeeded', { result: { kind: 'peerPairingResult', deviceId: 'dev_remote' } });
            }
            throw new Error(operation);
        });
        const service = createUxSyncService({ client, events: fakeEvents().events });
        await expect(service.pairWithUri(VALID_URI)).resolves.toEqual({ deviceId: 'dev_remote', address: '[fd00::1]:8765' });
        const pairCalls = calls.filter(c => c.operation === 'pairPeer').map(c => c.request.body);
        expect(pairCalls).toEqual([
            { address: '192.168.0.10:8765', spkiFingerprint: PIN, invitationId: 'inv_1', secret: 'sec_1' },
            { address: '[fd00::1]:8765', spkiFingerprint: PIN, invitationId: 'inv_1', secret: 'sec_1' },
        ]);
    });

    it('すべての host が失敗したら、最後の失敗を投げる', async () => {
        const { client } = fakeClient((operation, request) => {
            if (operation === 'pairPeer') return job(`job_${request.body.address}`, 'queued');
            if (operation === 'getJob') {
                return job(request.path.id, 'failed', { error: { code: 'not_found', message: 'x', retryable: false } });
            }
            throw new Error(operation);
        });
        const service = createUxSyncService({ client, events: fakeEvents().events });
        await expect(service.pairWithUri(VALID_URI)).rejects.toMatchObject({ code: 'not_found' });
    });

    it('形式の正しくない URI は、通信をせずに InvalidPairingUriError で止める', async () => {
        const { client, calls } = fakeClient(() => { throw new Error('should not call'); });
        const service = createUxSyncService({ client, events: fakeEvents().events });
        await expect(service.pairWithUri('not a uri')).rejects.toBeInstanceOf(InvalidPairingUriError);
        expect(calls).toHaveLength(0);
    });
});

describe('UX Sync サービスの同期', () => {
    it('runSync に端末 ID・方向・音質を渡し、結果の項目を合計する', async () => {
        const { client, calls } = fakeClient((operation) => {
            switch (operation) {
                case 'runSync': return job('job_s', 'queued');
                case 'getJob': return job('job_s', 'succeeded', { result: { kind: 'syncRunResult', resumable: false, transfersRef: { cursor: 'c', resource: 'r' }, pauseReason: 'peerUnreachable' } });
                case 'listJobItems': return {
                    items: [
                        { itemId: 'i1', status: 'succeeded', result: { kind: 'syncTransferItemResult', peerDeviceId: 'dev_1', direction: 'pull', imported: 2, deferred: 0, rejected: 1 } },
                        { itemId: 'i2', status: 'succeeded', result: { kind: 'discoveryItemResult', candidate: { deviceId: 'x', displayName: 'x', roles: [] } } },
                    ],
                    revision: '1', snapshotCursor: 'c', eventWatermark: '1',
                };
                default: throw new Error(operation);
            }
        });
        const service = createUxSyncService({ client, events: fakeEvents().events });
        const outcome = await service.run('dev_1', 'pull', 'original');
        expect(calls.find(c => c.operation === 'runSync')?.request).toEqual({
            body: { peerIds: ['dev_1'], direction: 'pull', catalogueOnly: false, encoding: { format: 'flac' } },
        });
        expect(outcome.summary).toEqual({ imported: 2, deferred: 0, rejected: 1, pauseReason: 'peerUnreachable' });
    });

    it('mp3_320 では bitrateKbps 320 の mp3 を指定する', async () => {
        const { client, calls } = fakeClient((operation) => {
            if (operation === 'runSync') return job('job_s', 'queued');
            if (operation === 'getJob') return job('job_s', 'succeeded', { result: { kind: 'syncRunResult', resumable: false, transfersRef: { cursor: 'c', resource: 'r' } } });
            if (operation === 'listJobItems') return { items: [], revision: '1', snapshotCursor: 'c', eventWatermark: '1' };
            throw new Error(operation);
        });
        await createUxSyncService({ client, events: fakeEvents().events }).run('dev_1', 'both', 'mp3_320');
        expect(calls.find(c => c.operation === 'runSync')?.request.body.encoding).toEqual({ format: 'mp3', bitrateKbps: 320 });
    });

    it('項目が無まま失敗で終わったら、ジョブの失敗を投げる', async () => {
        const { client } = fakeClient((operation) => {
            if (operation === 'runSync') return job('job_s', 'queued');
            if (operation === 'getJob') return job('job_s', 'failed', { error: { code: 'insufficient_storage', message: 'x', retryable: false } });
            if (operation === 'listJobItems') return { items: [], revision: '1', snapshotCursor: 'c', eventWatermark: '1' };
            throw new Error(operation);
        });
        await expect(createUxSyncService({ client, events: fakeEvents().events }).run('dev_1', 'pull', 'original'))
            .rejects.toMatchObject({ code: 'insufficient_storage' });
    });

    it('進み具合は、そのジョブの jobs.progress だけを onProgress に渡す', async () => {
        let getJobCalls = 0;
        const { client } = fakeClient((operation) => {
            if (operation === 'runSync') return job('job_run', 'queued');
            if (operation === 'getJob') {
                getJobCalls += 1;
                return getJobCalls === 1 ? job('job_run', 'running') : job('job_run', 'succeeded', { result: { kind: 'syncRunResult', resumable: false, transfersRef: { cursor: 'c', resource: 'r' } } });
            }
            if (operation === 'listJobItems') return { items: [], revision: '1', snapshotCursor: 'c', eventWatermark: '1' };
            throw new Error(operation);
        });
        const { events, streams } = fakeEvents();
        const seen: unknown[] = [];
        const running = createUxSyncService({ client, events }).run('dev_1', 'pull', 'original', progress => seen.push(progress));
        await vi.waitFor(() => expect(streams).toHaveLength(1));
        expect(streams[0].request).toEqual({ topics: ['jobs'] });

        streams[0].handlers.onEvent(progressEvent('job_other'));
        streams[0].handlers.onEvent(progressEvent('job_run'));
        expect(seen).toEqual([expect.objectContaining({ jobId: 'job_run', itemsDone: 1 })]);

        streams[0].handlers.onEvent(completedEvent('job_run'));
        await running;
        expect(getJobCalls).toBe(2);
    });
});

describe('UX Sync サービスの保存設定と解除', () => {
    it('getCache の結果をそのまま返す', async () => {
        const state = { revision: '7', policy: { minimumFreeBytes: '5000000000', quotaBytes: '0', evictionPolicy: 'manual', preferredProfile: 'original' }, usedBytes: '0', freeBytes: '0' };
        const { client, calls } = fakeClient(() => state);
        await expect(createUxSyncService({ client, events: fakeEvents().events }).getCachePolicy()).resolves.toEqual(state);
        expect(calls[0]).toEqual({ operation: 'getCache', request: {} });
    });

    it('setCachePolicy は読んだ revision を expectedRevision にして、三つの項目を set で送る', async () => {
        const { client, calls } = fakeClient(() => ({ revision: '8', policy: {}, usedBytes: '0', freeBytes: '0' }));
        await createUxSyncService({ client, events: fakeEvents().events }).setCachePolicy('7', {
            cachePolicy: 'mirror', minFreeSpaceGB: 5, preferredFormat: 'original',
        });
        expect(calls[0]).toEqual({
            operation: 'setCachePolicy',
            request: {
                body: {
                    expectedRevision: '7',
                    minimumFreeBytes: { kind: 'set', value: '5000000000' },
                    evictionPolicy: { kind: 'set', value: 'manual' },
                    preferredProfile: { kind: 'set', value: 'original' },
                },
            },
        });
    });

    it('revoke は端末 ID を path と body の両方に入れて revokeDevice を呼ぶ', async () => {
        const { client, calls } = fakeClient(() => ({ revision: '3' }));
        await createUxSyncService({ client, events: fakeEvents().events }).revoke('dev_1');
        expect(calls[0]).toEqual({ operation: 'revokeDevice', request: { path: { id: 'dev_1' }, body: { id: 'dev_1' } } });
    });
});
