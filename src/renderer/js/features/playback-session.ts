// The renderer's side of the host playback session (contract operations
// createPlaybackSession / replaceQueue / commandPlayback / setQueuePolicy /
// getQueue / getPlaybackSession and the queue + playback invalidation events).
//
// Go owns every playback decision: queue order, shuffle, repeat, what plays
// next, when to download, history. This controller only sends the user's
// intent (play this list from here, pause, seek, set shuffle on) with the
// current session revision, and mirrors Go's answer into a read-only
// PlaybackView for the UI.

import { ContractError, getContractClient, type ContractClient } from '../core/api/contract.js';
import { getEventClient, type ClassifiedEvent, type EventClient, type EventStream } from '../core/api/events.js';
import type { components } from '../../../../api/generated/ts/schema.js';

type Session = components['schemas']['PlaybackSession'];
type QueueEntry = components['schemas']['QueueEntry'];
export type QueuePolicy = components['schemas']['QueuePolicy'];
export type RepeatMode = QueuePolicy['repeat'];
export type TransportCommand = 'play' | 'pause' | 'toggle' | 'stop' | 'next' | 'previous';

/** Read-only projection of the session for the UI. */
export interface PlaybackView {
    sessionId: string;
    sessionRevision: string;
    phase: Session['phase'];
    policy: QueuePolicy;
    /** Queue entries in the play order Go resolved (shuffled when shuffle is on). */
    entryIds: string[];
    trackIds: string[];
    currentEntryId: string | null;
    /** Index of the current entry in `entryIds`, or -1 when nothing is current. */
    currentIndex: number;
    /** Session volume (0..1) as Go holds it. */
    volume: number;
    /** The logical output (from listOutputs) the session has claimed, or null when none. */
    outputId: string | null;
    /** Where Go says playback was at `anchoredAt`; the UI interpolates from it with `rate`. */
    anchor: PositionAnchor;
}

export type PositionAnchor = components['schemas']['PlaybackPositionAnchor'];
export type PlaybackProcessing = components['schemas']['PlaybackProcessing'];
export type Output = components['schemas']['Output'];
/** A library collection the renderer knows by title; Go's id and revision come from its own listing. */
export interface CollectionTitle {
    kind: 'album' | 'playlist';
    title: string;
}

export interface PlaybackSessionDeps {
    client: Pick<ContractClient, 'invoke'>;
    events: Pick<EventClient, 'subscribe'>;
    newKey?: () => string;
}

const QUEUE_PAGE_LIMIT = 200;
const COLLECTION_PAGE_LIMIT = 200;
const COLLECTION_MAX_PAGES = 25;
const RESUBSCRIBE_DELAYS_MS = [500, 2000, 5000, 10000];

function defaultKey(): string {
    return typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
        ? `cmd_${crypto.randomUUID()}`
        : `cmd_${Date.now().toString(36)}${Math.random().toString(36).slice(2)}`;
}

function isStaleRevision(error: unknown): boolean {
    return error instanceof ContractError && (error.code === 'precondition_failed' || error.code === 'revision_conflict');
}

export function createPlaybackSessionController(deps: PlaybackSessionDeps) {
    const { client, events } = deps;
    const newKey = deps.newKey ?? defaultKey;
    const listeners = new Set<(view: PlaybackView) => void>();
    let sessionId = '';
    let deviceId = '';
    let stream: EventStream | null = null;
    let stopped = false;
    let queueCache: { key: string; entries: QueueEntry[] } | null = null;
    let view: PlaybackView | null = null;
    let inflight: Promise<void> | null = null;
    let dirty = false;

    async function fetchSession(): Promise<Session> {
        return client.invoke('getPlaybackSession', { path: { id: sessionId } });
    }

    async function fetchEntries(): Promise<QueueEntry[]> {
        for (let attempt = 0; ; attempt++) {
            try {
                const entries: QueueEntry[] = [];
                let cursor: string | undefined;
                let pinned: string | undefined;
                do {
                    const page = await client.invoke('getQueue', {
                        path: { id: sessionId },
                        query: { limit: QUEUE_PAGE_LIMIT, order: 'play', ...(cursor ? { cursor } : {}), ...(pinned ? { snapshotRevision: pinned } : {}) },
                    });
                    entries.push(...page.items);
                    pinned ??= page.revision;
                    cursor = page.nextCursor;
                } while (cursor);
                return entries;
            } catch (error) {
                // A page cursor outlived its snapshot: start the read again once.
                if (attempt === 0 && error instanceof ContractError && error.code === 'cursor_expired') continue;
                throw error;
            }
        }
    }

    function buildView(session: Session, entries: QueueEntry[]): PlaybackView {
        const entryIds = entries.map((entry) => entry.entryId);
        const currentEntryId = session.currentEntryId ?? null;
        return {
            sessionId: session.sessionId,
            sessionRevision: session.revision,
            phase: session.phase,
            policy: session.resolvedPolicy,
            entryIds,
            trackIds: entries.map((entry) => entry.trackId),
            currentEntryId,
            currentIndex: currentEntryId ? entryIds.indexOf(currentEntryId) : -1,
            volume: session.volume,
            outputId: session.outputId ?? null,
            anchor: session.positionAnchor,
        };
    }

    async function refreshOnce(): Promise<void> {
        const session = await fetchSession();
        // The play order changes with shuffle even when the entries do not.
        const key = `${session.queueRevision}|${session.resolvedPolicy.shuffle}`;
        if (!queueCache || queueCache.key !== key) {
            queueCache = { key, entries: await fetchEntries() };
        }
        view = buildView(session, queueCache.entries);
        for (const listener of [...listeners]) listener(view);
    }

    /** Coalesces overlapping refreshes: a request made mid-flight reruns once afterwards. */
    function refresh(): Promise<void> {
        if (inflight) {
            dirty = true;
            return inflight;
        }
        inflight = (async () => {
            try {
                do {
                    dirty = false;
                    await refreshOnce();
                } while (dirty);
            } finally {
                inflight = null;
            }
        })();
        return inflight;
    }

    function refreshQuietly(): void {
        refresh().catch((error) => console.warn('[PlaybackSession] refresh failed:', error));
    }

    /** Runs `send` with the session's current revision; a stale revision is retried once. */
    async function withRevision<T>(send: (revision: string) => Promise<T>): Promise<T> {
        const attempt = async () => send((await fetchSession()).revision);
        try {
            return await attempt();
        } catch (error) {
            if (isStaleRevision(error)) return attempt();
            throw error;
        }
    }

    async function sendCommand(body: Record<string, unknown>): Promise<void> {
        await withRevision((revision) => client.invoke('commandPlayback', {
            path: { id: sessionId },
            body: { ...body, expectedRevision: revision, idempotencyKey: newKey() } as never,
        }));
    }

    function handleEvent(classified: ClassifiedEvent): void {
        if (!classified.known) {
            refreshQuietly();
            return;
        }
        const event = classified.event;
        if (event.kind === 'playback.transitioned') {
            if (event.payload.sessionId !== sessionId) return;
            refreshQuietly();
        } else if (event.kind === 'queue.changed') {
            if (event.payload.sessionId !== sessionId) return;
            refreshQuietly();
        }
    }

    async function subscribe(): Promise<void> {
        stream = await events.subscribe({ topics: ['queue', 'playback'], lanes: ['invalidation'] }, {
            onEvent: handleEvent,
            onClosed: () => {
                stream = null;
                if (!stopped) void resubscribe(0);
            },
        });
    }

    async function resubscribe(attempt: number): Promise<void> {
        const delay = RESUBSCRIBE_DELAYS_MS[Math.min(attempt, RESUBSCRIBE_DELAYS_MS.length - 1)];
        await new Promise((resolve) => setTimeout(resolve, delay));
        if (stopped) return;
        try {
            await subscribe();
            await refresh();
        } catch (error) {
            console.warn('[PlaybackSession] resubscribe failed:', error);
            void resubscribe(attempt + 1);
        }
    }

    async function replaceAndPlay(source: components['schemas']['QueueSource'], startIndex: number): Promise<void> {
        await withRevision((revision) => client.invoke('replaceQueue', {
            path: { id: sessionId },
            body: { source, expectedRevision: revision, startTrackIndex: startIndex },
        }));
        if ((await fetchSession()).phase !== 'playing') {
            await sendCommand({ kind: 'play' });
        }
        await refresh();
    }

    /** Looks the collection up in Go's own album/playlist listing (id and revision are Go's). */
    async function findCollection(collection: CollectionTitle): Promise<components['schemas']['CollectionRef'] | null> {
        const wanted = collection.title.trim().toLowerCase();
        let cursor: string | undefined;
        for (let page = 0; page < COLLECTION_MAX_PAGES; page++) {
            const query = { limit: COLLECTION_PAGE_LIMIT, ...(cursor ? { cursor } : {}) };
            const result = collection.kind === 'album'
                ? await client.invoke('listAlbums', { query })
                : await client.invoke('listPlaylists', { query });
            const hit = result.items.find((item) => item.title.trim().toLowerCase() === wanted);
            if (hit) return { kind: collection.kind, id: hit.id, revision: hit.revision };
            cursor = result.nextCursor;
            if (!cursor) break;
        }
        return null;
    }

    return {
        /**
         * Finds this device's open session (or creates one) and starts
         * following it. `created` is true when no session existed.
         */
        async start(): Promise<{ created: boolean }> {
            stopped = false;
            const identity = await client.invoke('getIdentity', {});
            deviceId = identity.deviceId;
            let found: Session | undefined;
            let cursor: string | undefined;
            for (let page = 0; page < 5 && !found; page++) {
                const result = await client.invoke('listPlaybackSessions', { query: { limit: 200, ...(cursor ? { cursor } : {}) } });
                found = result.items.find((session) => session.state === 'open' && session.targetDeviceId === identity.deviceId);
                cursor = result.nextCursor;
                if (!cursor) break;
            }
            const created = !found;
            const session = found ?? await client.invoke('createPlaybackSession', { body: { targetDeviceId: identity.deviceId } });
            sessionId = session.sessionId;
            queueCache = null;
            await subscribe();
            await refresh();
            return { created };
        },

        async stop(): Promise<void> {
            stopped = true;
            const current = stream;
            stream = null;
            await current?.close();
        },

        getView: (): PlaybackView | null => view,

        getSessionId: (): string => sessionId,

        /** This device's id, for observations the renderer reports as an engine. */
        getDeviceId: (): string => deviceId,

        onView(listener: (view: PlaybackView) => void): () => void {
            listeners.add(listener);
            return () => listeners.delete(listener);
        },

        /** Resolves once no refresh is running or pending. */
        async settled(): Promise<void> {
            while (inflight) await inflight.catch(() => undefined);
        },

        refresh,

        /** Replaces the queue with `trackIds`, positioned at `startIndex`, and starts playing it. */
        async playQueue(trackIds: string[], startIndex: number): Promise<void> {
            await replaceAndPlay({ kind: 'inlineTrackIds', trackIds }, startIndex);
        },

        /**
         * Starts a library album/playlist from `startIndex` (its original order). Go applies
         * the collection's shuffle preference. Returns false, touching nothing, when Go's own
         * listing has no collection with that title (the caller then falls back to the track ids).
         */
        async playCollection(collection: CollectionTitle, startIndex: number): Promise<boolean> {
            const ref = await findCollection(collection);
            if (!ref) return false;
            await replaceAndPlay(ref, startIndex);
            return true;
        },

        async listOutputs(): Promise<Output[]> {
            const outputs: Output[] = [];
            let cursor: string | undefined;
            do {
                const page = await client.invoke('listOutputs', { query: { limit: 200, ...(cursor ? { cursor } : {}) } });
                outputs.push(...page.items);
                cursor = page.nextCursor;
            } while (cursor);
            return outputs;
        },

        async setOutput(outputId: string): Promise<void> {
            await withRevision((revision) => client.invoke('setPlaybackOutput', {
                path: { id: sessionId },
                body: { expectedRevision: revision, outputId },
            }));
            refreshQuietly();
        },

        async setProcessing(processing: PlaybackProcessing): Promise<void> {
            await withRevision((revision) => client.invoke('setPlaybackProcessing', {
                path: { id: sessionId },
                body: { expectedRevision: revision, processing },
            }));
            refreshQuietly();
        },

        async command(kind: TransportCommand): Promise<void> {
            await sendCommand({ kind });
            refreshQuietly();
        },

        async seek(positionSeconds: number): Promise<void> {
            await sendCommand({ kind: 'seek', positionSeconds });
            refreshQuietly();
        },

        async setVolume(volume: number): Promise<void> {
            await sendCommand({ kind: 'setVolume', volume });
            refreshQuietly();
        },

        /** Jumps to the queue entry shown at `index`. */
        async jumpTo(index: number): Promise<void> {
            const entryId = view?.entryIds[index];
            if (!entryId) throw new RangeError(`no queue entry at index ${index}`);
            await sendCommand({ kind: 'jump', entryId });
            refreshQuietly();
        },

        async setShuffle(shuffle: boolean): Promise<void> {
            await withRevision((revision) => client.invoke('setQueuePolicy', {
                path: { id: sessionId },
                body: { expectedRevision: revision, shuffle: { kind: 'set', value: shuffle } },
            }));
            await refresh();
        },

        async setRepeat(repeat: RepeatMode): Promise<void> {
            await withRevision((revision) => client.invoke('setQueuePolicy', {
                path: { id: sessionId },
                body: { expectedRevision: revision, repeat: { kind: 'set', value: repeat } },
            }));
            await refresh();
        },
    };
}

export type PlaybackSessionController = ReturnType<typeof createPlaybackSessionController>;

let shared: PlaybackSessionController | undefined;
/** The window's single playback session controller, bound to the Wails contract client. */
export function getPlaybackSession(): PlaybackSessionController {
    shared ??= createPlaybackSessionController({ client: getContractClient(), events: getEventClient() });
    return shared;
}
