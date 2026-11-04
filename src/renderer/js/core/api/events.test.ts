import { describe, expect, it, vi } from 'vitest';
import { loadFixture } from './fixtures.js';
import { classifyEvent, createEventClient } from './events.js';
import type { WailsAPIBinding } from './contract.js';

function fakeRuntime() {
    const listeners = new Map<string, (...data: unknown[]) => void>();
    return {
        listeners,
        EventsOn: vi.fn((name: string, cb: (...data: unknown[]) => void) => {
            listeners.set(name, cb);
            return () => listeners.delete(name);
        }),
        emit(name: string, data: unknown) {
            listeners.get(name)?.(data);
        },
    };
}

function fakeBinding(id = '7'): WailsAPIBinding {
    return {
        Invoke: vi.fn(),
        CancelRequest: vi.fn(),
        Subscribe: vi.fn(async () => id),
        Unsubscribe: vi.fn(async () => undefined),
    } as unknown as WailsAPIBinding;
}

describe('classifyEvent', () => {
    it('decodes a known kind into a typed event keeping string sequences', () => {
        const envelope = loadFixture<any>('event-known.json');
        const result = classifyEvent(envelope);
        expect(result.known).toBe(true);
        if (result.known) {
            expect(result.event.kind).toBe('library.albumChanged');
            expect(result.event.sequence).toBe('9007199254740993');
        }
    });

    it('flags an unknown kind without decoding its payload', () => {
        const result = classifyEvent(loadFixture<any>('event-unknown.json'));
        expect(result.known).toBe(false);
        expect(result).toMatchObject({ envelope: { kind: 'future.unknown' } });
    });

    it('classifies by the payload discriminator, as the shared fixture does (its envelope kind is a placeholder)', () => {
        const envelope = loadFixture<any>('event-known.json');
        expect(envelope.kind).not.toBe(envelope.payload.kind);
        expect(classifyEvent(envelope).known).toBe(true);
    });

    it('decodes playback.transitioned and queue.changed payload fixtures', () => {
        for (const [file, kind] of [['union-EventPayload-10.json', 'playback.transitioned'], ['union-EventPayload-11.json', 'queue.changed']] as const) {
            const payload = loadFixture<any>(file);
            const result = classifyEvent({ eventId: 'e', sequence: '1', lane: 'invalidation', kind, occurredAt: '2026-11-02T00:00:00Z', payload, resourceId: 'ps_1' });
            expect(result.known).toBe(true);
        }
    });
});

describe('event client', () => {
    it('subscribes through the binding and listens on the returned subscription id', async () => {
        const binding = fakeBinding('42');
        const runtime = fakeRuntime();
        const client = createEventClient(() => binding, () => runtime);
        const events: unknown[] = [];
        await client.subscribe({ topics: ['queue', 'playback'], lanes: ['invalidation'] }, { onEvent: (e) => events.push(e), onClosed: vi.fn() });
        expect(JSON.parse((binding.Subscribe as any).mock.calls[0][0])).toEqual({ topics: ['queue', 'playback'], lanes: ['invalidation'] });
        expect(runtime.EventsOn).toHaveBeenCalledWith('42', expect.any(Function));

        runtime.emit('42', loadFixture('event-known.json'));
        runtime.emit('42', loadFixture('event-unknown.json'));
        expect(events).toHaveLength(2);
        expect((events[0] as any).known).toBe(true);
        expect((events[1] as any).known).toBe(false);
    });

    it('reports a closed frame, with its error, to onClosed', async () => {
        const runtime = fakeRuntime();
        const client = createEventClient(() => fakeBinding('1'), () => runtime);
        const onClosed = vi.fn();
        await client.subscribe({ topics: ['queue'] }, { onEvent: vi.fn(), onClosed });
        runtime.emit('1', { action: 'closed', error: { code: 'resync_required', message: 'x', retryable: false } });
        expect(onClosed).toHaveBeenCalledWith({ error: { code: 'resync_required', message: 'x', retryable: false } });
        runtime.emit('1', { action: 'closed' });
        expect(onClosed).toHaveBeenCalledTimes(1);
    });

    it('close() unsubscribes in the host and stops listening', async () => {
        const binding = fakeBinding('5');
        const runtime = fakeRuntime();
        const client = createEventClient(() => binding, () => runtime);
        const onEvent = vi.fn();
        const stream = await client.subscribe({ topics: ['queue'] }, { onEvent, onClosed: vi.fn() });
        await stream.close();
        expect(binding.Unsubscribe).toHaveBeenCalledWith('5');
        runtime.emit('5', loadFixture('event-known.json'));
        expect(onEvent).not.toHaveBeenCalled();
    });

    it('rejects when the host refuses the subscription', async () => {
        const binding = fakeBinding();
        binding.Subscribe = vi.fn(async () => { throw new Error('capability_unavailable'); });
        const client = createEventClient(() => binding, () => fakeRuntime());
        await expect(client.subscribe({ topics: ['queue'] }, { onEvent: vi.fn(), onClosed: vi.fn() })).rejects.toMatchObject({ code: 'capability_unavailable' });
    });
});
