import { describe, expect, it, vi } from 'vitest';
import { loadFixture } from './fixtures.js';
import { ContractError, createContractClient, type WailsAPIBinding } from './contract.js';

function fakeBinding(reply: (request: any) => unknown): WailsAPIBinding & { sent: any[]; cancelled: string[] } {
    const sent: any[] = [];
    const cancelled: string[] = [];
    return {
        sent,
        cancelled,
        Invoke: vi.fn(async (json: string) => {
            const request = JSON.parse(json);
            sent.push(request);
            const value = reply(request);
            if (value instanceof Error) throw value;
            return typeof value === 'string' ? value : JSON.stringify(value);
        }),
        CancelRequest: vi.fn(async (id: string) => {
            cancelled.push(id);
            return true;
        }),
        Subscribe: vi.fn(async () => '1'),
        Unsubscribe: vi.fn(async () => undefined),
    };
}

describe('contract client request encoding', () => {
    it('sends requestId, operationId and the typed request as input', async () => {
        const binding = fakeBinding((r) => ({ requestId: r.requestId, ok: true, status: 200, result: { deviceId: 'dev_host' } }));
        const client = createContractClient(() => binding, () => 'req_1');
        await client.invoke('getIdentity', {});
        expect(binding.sent).toEqual([{ requestId: 'req_1', operationId: 'getIdentity', input: {} }]);
    });

    it('passes path and body through untouched, keeping 64-bit revisions as strings', async () => {
        const command = loadFixture<{ kind: string; expectedRevision: string }>('union-PlaybackCommand-4.json');
        const binding = fakeBinding((r) => ({ requestId: r.requestId, ok: true, status: 202, result: { commandId: 'c', acceptedRevision: '9007199254740993', status: 'accepted', requestId: r.requestId } }));
        const client = createContractClient(() => binding, () => 'req_2');
        await client.invoke('commandPlayback', { path: { id: 'ps_1' }, body: command as any });
        const sent = binding.sent[0];
        expect(sent.input.path).toEqual({ id: 'ps_1' });
        expect(sent.input.body.expectedRevision).toBe('9007199254740993');
        expect(sent.input.body.kind).toBe('seek');
    });

    it('generates distinct request ids by default', async () => {
        const binding = fakeBinding((r) => ({ requestId: r.requestId, ok: true, status: 200, result: {} }));
        const client = createContractClient(() => binding);
        await client.invoke('getIdentity', {});
        await client.invoke('getIdentity', {});
        expect(binding.sent[0].requestId).not.toBe(binding.sent[1].requestId);
        expect(binding.sent[0].requestId.length).toBeGreaterThan(0);
    });
});

describe('contract client completion decoding', () => {
    it('returns the result of a success completion', async () => {
        const binding = fakeBinding((r) => ({ requestId: r.requestId, ok: true, status: 200, result: { sessionId: 'ps_1', revision: '3' } }));
        const client = createContractClient(() => binding);
        await expect(client.invoke('getPlaybackSession', { path: { id: 'ps_1' } })).resolves.toEqual({ sessionId: 'ps_1', revision: '3' });
    });

    it('unwraps the common response envelope when the host sends one', async () => {
        const binding = fakeBinding((r) => ({
            requestId: r.requestId, ok: true, status: 200,
            result: { apiMajor: 1, requestId: r.requestId, operation: 'getPlaybackSession', result: { sessionId: 'ps_1' }, snapshotCursor: 'c', eventWatermark: '4' },
        }));
        const client = createContractClient(() => binding);
        await expect(client.invoke('getPlaybackSession', { path: { id: 'ps_1' } })).resolves.toEqual({ sessionId: 'ps_1' });
    });

    it('does not unwrap a resource that merely has a result field', async () => {
        const binding = fakeBinding((r) => ({ requestId: r.requestId, ok: true, status: 200, result: { result: 'x' } }));
        const client = createContractClient(() => binding);
        await expect(client.invoke('getIdentity', {})).resolves.toEqual({ result: 'x' });
    });

    it.each(['revision_conflict', 'precondition_failed', 'cancelled'])('throws a typed ContractError for failure code %s', async (code) => {
        const fixture = loadFixture<{ error: any }>(`failure-${code}.json`);
        const binding = fakeBinding((r) => ({ requestId: r.requestId, ok: false, error: fixture.error }));
        const client = createContractClient(() => binding);
        const error = await client.invoke('commandPlayback', { path: { id: 'ps_1' }, body: { kind: 'play', expectedRevision: '1', idempotencyKey: 'k' } }).catch((e) => e);
        expect(error).toBeInstanceOf(ContractError);
        expect(error.code).toBe(code);
        expect(error.retryable).toBe(false);
        expect(error.operationId).toBe('commandPlayback');
    });

    it('carries currentRevision and details from the ApiError', async () => {
        const binding = fakeBinding((r) => ({ requestId: r.requestId, ok: false, error: { code: 'precondition_failed', message: 'stale', retryable: true, currentRevision: '12', resourceId: 'ps_1', retryAfterMilliseconds: 50 } }));
        const client = createContractClient(() => binding);
        const error = (await client.invoke('getIdentity', {}).catch((e) => e)) as ContractError;
        expect(error.currentRevision).toBe('12');
        expect(error.resourceId).toBe('ps_1');
        expect(error.retryAfterMilliseconds).toBe(50);
        expect(error.retryable).toBe(true);
        expect(error.message).toBe('stale');
    });

    it('converts a rejected binding call (decode failure before dispatch) into a ContractError', async () => {
        const binding = fakeBinding(() => new Error('invalid_request'));
        const client = createContractClient(() => binding);
        const error = (await client.invoke('getIdentity', {}).catch((e) => e)) as ContractError;
        expect(error).toBeInstanceOf(ContractError);
        expect(error.code).toBe('invalid_request');
    });

    it('rejects with capability_unavailable when the binding is absent', async () => {
        const client = createContractClient(() => undefined);
        const error = (await client.invoke('getIdentity', {}).catch((e) => e)) as ContractError;
        expect(error).toBeInstanceOf(ContractError);
        expect(error.code).toBe('capability_unavailable');
    });

    it('rejects with internal_error when the completion is not JSON', async () => {
        const binding = fakeBinding(() => 'not json');
        const client = createContractClient(() => binding);
        const error = (await client.invoke('getIdentity', {}).catch((e) => e)) as ContractError;
        expect(error.code).toBe('internal_error');
    });
});

describe('contract client cancellation', () => {
    it('asks the host to cancel the request id when the signal aborts', async () => {
        let release: (v: string) => void = () => undefined;
        const binding = fakeBinding(() => new Error('unused'));
        binding.Invoke = vi.fn(() => new Promise<string>((resolve) => { release = resolve; }));
        const client = createContractClient(() => binding, () => 'req_cancel');
        const controller = new AbortController();
        const pending = client.invoke('getIdentity', {}, { signal: controller.signal });
        controller.abort();
        expect(binding.CancelRequest).toHaveBeenCalledWith('req_cancel');
        release(JSON.stringify({ requestId: 'req_cancel', ok: false, error: { code: 'cancelled', message: 'x', retryable: false } }));
        const error = (await pending.catch((e) => e)) as ContractError;
        expect(error.code).toBe('cancelled');
    });

    it('cancel() forwards to CancelRequest', async () => {
        const binding = fakeBinding(() => ({}));
        const client = createContractClient(() => binding);
        await expect(client.cancel('req_9')).resolves.toBe(true);
        expect(binding.cancelled).toEqual(['req_9']);
    });
});
