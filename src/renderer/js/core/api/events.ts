// Typed contract events over `WailsAPI.Subscribe` / `Unsubscribe`.
//
// Subscribe returns a subscription id; the host then emits each frame with
// `runtime.EventsEmit(id, frame)` where a frame is an EventEnvelope or
// {action: "closed", error?}. Events emitted between Subscribe resolving and
// the listener being registered can be lost, so every consumer must take a
// snapshot after subscribing (and again after a close) — the contract's
// recovery rule.

import type { components } from '../../../../../api/generated/ts/schema.js';
import { ContractError, getWailsAPIBinding, type ApiError, type WailsAPIBinding } from './contract.js';

export type EventEnvelope = components['schemas']['EventEnvelope'];
export type EventPayload = components['schemas']['EventPayload'];
export type EventSubscription = components['schemas']['EventSubscription'];
export type KnownEventKind = EventPayload['kind'];

/** An envelope narrowed to one known kind: `payload` is the matching variant. */
export type TypedEvent<K extends KnownEventKind = KnownEventKind> = Omit<EventEnvelope, 'kind' | 'payload'> & {
    kind: K;
    payload: Extract<EventPayload, { kind: K }>;
};

export type ClassifiedEvent =
    | { known: true; event: { [K in KnownEventKind]: TypedEvent<K> }[KnownEventKind] }
    | { known: false; envelope: EventEnvelope };

const KNOWN_KINDS: ReadonlySet<string> = new Set<KnownEventKind>([
    'library.albumChanged', 'outputs.changed', 'library.changed', 'jobs.completed', 'engine.directive',
    'local.network.changed', 'jobs.itemChanged', 'local.mtp.changed', 'library.statisticsChanged',
    'library.playlistChanged', 'playback.transitioned', 'queue.changed', 'local.settings.changed',
    'library.tracksChanged', 'library.tracksDeleted', 'availability.changed', 'jobs.progress',
]);

/**
 * Detects the kind before any typed decode, using the payload's discriminator
 * (the field the generated unions switch on). An unknown kind is
 * `known: false` and the consumer must refetch the affected snapshot.
 */
export function classifyEvent(envelope: EventEnvelope): ClassifiedEvent {
    const payloadKind = (envelope?.payload as { kind?: unknown } | undefined)?.kind;
    if (typeof payloadKind === 'string' && KNOWN_KINDS.has(payloadKind)) {
        return { known: true, event: { ...envelope, kind: payloadKind } as unknown as Extract<ClassifiedEvent, { known: true }>['event'] };
    }
    return { known: false, envelope };
}

export interface EventHandlers {
    onEvent(event: ClassifiedEvent): void;
    onClosed(info: { error?: ApiError }): void;
}

export interface EventStream {
    close(): Promise<void>;
}

export interface EventRuntime {
    EventsOn(eventName: string, callback: (...data: unknown[]) => void): () => void;
}

export interface EventClient {
    subscribe(request: EventSubscription, handlers: EventHandlers): Promise<EventStream>;
}

export function createEventClient(
    binding: () => WailsAPIBinding | undefined,
    runtime: () => EventRuntime | undefined,
): EventClient {
    return {
        async subscribe(request, handlers) {
            const api = binding();
            const events = runtime();
            if (!api || !events) {
                throw new ContractError({ code: 'capability_unavailable', message: 'event bridge is not available', retryable: false });
            }
            let id: string;
            try {
                id = await api.Subscribe(JSON.stringify(request));
            } catch (error) {
                const message = error instanceof Error ? error.message : String(error);
                throw new ContractError({ code: /^[a-z_]+$/.test(message) ? message : 'invalid_request', message, retryable: false });
            }
            let open = true;
            const off = events.EventsOn(id, (...data: unknown[]) => {
                if (!open) return;
                const frame = data[0] as (EventEnvelope & { action?: string; error?: ApiError }) | undefined;
                if (!frame || typeof frame !== 'object') return;
                if (frame.action === 'closed') {
                    open = false;
                    off();
                    handlers.onClosed(frame.error ? { error: frame.error } : {});
                    return;
                }
                handlers.onEvent(classifyEvent(frame));
            });
            return {
                async close() {
                    if (open) {
                        open = false;
                        off();
                    }
                    await api.Unsubscribe(id);
                },
            };
        },
    };
}

export function getEventClient(): EventClient {
    return createEventClient(getWailsAPIBinding, () => (window as unknown as { runtime?: EventRuntime }).runtime);
}
