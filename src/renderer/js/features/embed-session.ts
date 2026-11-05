// The renderer's side of an official YouTube embed session (contract
// operations beginEmbedSession / listPlaybackDirectives / reportEmbedEngine /
// endEmbedSession and the engine.directive event). The embedded player is the
// engine; Go decides everything else. This module only
//   - opens and closes the session (the descriptor gives the document to load,
//     the engine instance id, the authority epoch and the first device sequence),
//   - reads the directives Go sent this engine (the normalisation gain and
//     processing come from there, never computed in TypeScript),
//   - executes the transport directives (play / pause / stop / seek) that arrive
//     on the engine's directive stream and acknowledges them,
//   - reports what the player did (started, position, paused, ended). A play
//     is counted by the observation carried in the `ended` report.

import { getContractClient, type ContractClient } from '../core/api/contract.js';
import { getEventClient, type ClassifiedEvent, type EventClient, type EventStream } from '../core/api/events.js';
import type { components } from '../../../../api/generated/ts/schema.js';

type Directive = components['schemas']['PlaybackDirective'];
export type DirectiveAction = Directive['action'];
type Processing = components['schemas']['PlaybackProcessing'];
type EngineReport = components['schemas']['EngineReport'];
type Observation = components['schemas']['PlayObservation'];

export type EmbedReportKind = 'started' | 'position' | 'paused' | 'failed';

export interface EmbedSessionDeps {
    client: Pick<ContractClient, 'invoke'>;
    /** The v2 event stream the engine's directives arrive on; the shared client when omitted. */
    events?: Pick<EventClient, 'subscribe'>;
    playbackSessionId: string;
    /** This device's id (the observation's originDeviceId). */
    deviceId: string;
    now?: () => Date;
}

export interface FinishedPlay {
    finishReason: Observation['finishReason'];
    elapsedMilliseconds: number;
    entryId: string;
    trackId: string;
    positionSeconds: number;
}

/** The tap binding takes a linear gain; Go's directive carries decibels. */
export function linearFromDb(gainDb: number): number {
    return Math.pow(10, gainDb / 20);
}

const CONSUMED_KINDS: ReadonlySet<string> = new Set(['officialEmbed', 'prepare', 'setProcessing']);
/** The directives the embedded player can carry out itself; the rest are Go's or have no operation here. */
const TRANSPORT_KINDS: ReadonlySet<string> = new Set(['play', 'pause', 'stop', 'seek']);
const RESUBSCRIBE_DELAYS_MS = [500, 2000, 5000, 10000];

export type DirectiveExecutor = (action: DirectiveAction) => void | Promise<void>;

export function createEmbedSession(deps: EmbedSessionDeps) {
    const { client, playbackSessionId, deviceId } = deps;
    const now = deps.now ?? (() => new Date());
    // The descriptor's ids. The document URL is a bearer capability and is deliberately not kept.
    let sessionId = '';
    let engineInstanceId = '';
    let authorityEpoch = '';
    let nextSequence = 0n;
    let ended = false;
    const acknowledged = new Set<string>();
    const executed = new Set<string>();
    let directiveStream: EventStream | null = null;
    let executor: DirectiveExecutor | null = null;
    let executing: Promise<void> = Promise.resolve();

    async function directives(): Promise<Directive[]> {
        const own: Directive[] = [];
        let cursor: string | undefined;
        do {
            const page = await client.invoke('listPlaybackDirectives', {
                path: { id: playbackSessionId },
                query: { limit: 200, ...(cursor ? { cursor } : {}) },
            });
            own.push(...page.items.filter((directive) => directive.engineInstanceId === engineInstanceId));
            cursor = page.nextCursor;
        } while (cursor);
        return own;
    }

    async function send(report: Omit<EngineReport, 'engineInstanceId' | 'authorityEpoch' | 'deviceSequence'>, buildObservation?: (deviceSequence: string) => Observation): Promise<boolean> {
        if (ended || !engineInstanceId) return false;
        try {
            const deviceSequence = String(nextSequence);
            nextSequence += 1n;
            const full: EngineReport = {
                ...report,
                engineInstanceId,
                authorityEpoch,
                deviceSequence,
                ...(buildObservation ? { observation: buildObservation(deviceSequence) } : {}),
            };
            await client.invoke('reportEmbedEngine', {
                path: { id: sessionId },
                body: { sessionId, state: report.kind === 'failed' ? 'failed' : 'active', report: full },
            });
            return true;
        } catch (error) {
            console.warn('[EmbedSession] reportEmbedEngine failed:', error);
            return false;
        }
    }

    function actionGain(directive: Directive): number | undefined {
        const action = directive.action as { kind: string; gainDb?: number };
        return (action.kind === 'prepare' || action.kind === 'setProcessing') && typeof action.gainDb === 'number' && Number.isFinite(action.gainDb)
            ? action.gainDb
            : undefined;
    }

    function enqueue(directive: Directive): void {
        if (ended || directive.engineInstanceId !== engineInstanceId || !TRANSPORT_KINDS.has(directive.action.kind)) return;
        if (executed.has(directive.directiveId)) return;
        executed.add(directive.directiveId);
        executing = executing.then(async () => {
            let outcome: 'applied' | 'failed' = 'applied';
            try {
                await executor?.(directive.action);
            } catch (error) {
                console.warn('[EmbedSession] executing a directive failed:', error);
                outcome = 'failed';
            }
            await send({
                kind: 'directiveAck',
                directiveAck: { directiveId: directive.directiveId, directiveSequence: directive.directiveSequence, outcome },
            });
        });
    }

    function handleEvent(classified: ClassifiedEvent): void {
        if (!classified.known) {
            catchUp();
            return;
        }
        if (classified.event.kind === 'engine.directive') enqueue(classified.event.payload);
    }

    /** Reads what is pending now, so nothing sent while the stream was not listening is lost. */
    function catchUp(): void {
        directives()
            .then((own) => own.forEach(enqueue))
            .catch((error) => console.warn('[EmbedSession] reading directives failed:', error));
    }

    async function subscribeDirectives(recovering = false): Promise<void> {
        const events = deps.events ?? getEventClient();
        directiveStream = await events.subscribe({ topics: ['engine'], lanes: ['directive'], engineInstanceId }, {
            onEvent: handleEvent,
            onClosed: () => {
                directiveStream = null;
                if (!ended) void resubscribe(0);
            },
        });
        if (recovering) catchUp();
    }

    async function resubscribe(attempt: number): Promise<void> {
        await new Promise((resolve) => setTimeout(resolve, RESUBSCRIBE_DELAYS_MS[Math.min(attempt, RESUBSCRIBE_DELAYS_MS.length - 1)]));
        if (ended) return;
        try {
            await subscribeDirectives(true);
        } catch (error) {
            console.warn('[EmbedSession] resubscribing to directives failed:', error);
            void resubscribe(attempt + 1);
        }
    }

    return {
        /** Opens the session; resolves with the document URL the WebView loads as-is (never log or persist it). */
        async begin(videoId: string): Promise<{ documentUrl: string }> {
            const descriptor = await client.invoke('beginEmbedSession', { body: { videoId, playbackSessionId } });
            sessionId = descriptor.sessionId;
            engineInstanceId = descriptor.engineInstanceId;
            authorityEpoch = descriptor.authorityEpoch;
            nextSequence = BigInt(descriptor.deviceSequence);
            return { documentUrl: descriptor.documentUrl };
        },

        /**
         * Executes the engine's play / pause / stop / seek directives, in sequence, as they arrive on the
         * v2 directive stream, and acknowledges each (applied, or failed when the executor throws).
         * After the stream was lost and reopened, what is pending is read and executed too (the recovery rule).
         */
        async followDirectives(execute: DirectiveExecutor): Promise<void> {
            executor = execute;
            await subscribeDirectives();
        },

        /** The normalisation gain (dB) in the latest directive that carries one, if Go sent any. */
        async gainDb(): Promise<number | undefined> {
            const own = await directives();
            for (let i = own.length - 1; i >= 0; i--) {
                const gain = actionGain(own[i]);
                if (gain !== undefined) return gain;
            }
            return undefined;
        },

        /** The processing block of the latest setProcessing directive, if Go sent one. */
        async processing(): Promise<Processing | undefined> {
            const own = await directives();
            for (let i = own.length - 1; i >= 0; i--) {
                const action = own[i].action as { kind: string; processing?: Processing };
                if (action.kind === 'setProcessing' && action.processing) return action.processing;
            }
            return undefined;
        },

        report(kind: EmbedReportKind, detail: { positionSeconds: number }): Promise<boolean> {
            return send({ kind, positionSeconds: detail.positionSeconds });
        },

        /** The player stopped or finished: one `ended` report whose observation lets Go count the play. */
        reportFinished(play: FinishedPlay): Promise<boolean> {
            return send({ kind: 'ended', positionSeconds: play.positionSeconds }, (deviceSequence) => ({
                observationId: `obs_${typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function' ? crypto.randomUUID() : `${Date.now().toString(36)}${Math.random().toString(36).slice(2)}`}`,
                originDeviceId: deviceId,
                deviceSequence,
                playbackSessionId,
                entryId: play.entryId,
                trackId: play.trackId,
                occurredAt: now().toISOString(),
                elapsedMilliseconds: Math.max(0, Math.round(play.elapsedMilliseconds)),
                finishReason: play.finishReason,
            }));
        },

        /** Tells Go the directives this engine acted on were applied. */
        async acknowledgeApplied(): Promise<void> {
            let own: Directive[];
            try {
                own = await directives();
            } catch (error) {
                console.warn('[EmbedSession] reading directives failed:', error);
                return;
            }
            for (const directive of own) {
                if (acknowledged.has(directive.directiveId) || !CONSUMED_KINDS.has(directive.action.kind)) continue;
                acknowledged.add(directive.directiveId);
                await send({
                    kind: 'directiveAck',
                    directiveAck: { directiveId: directive.directiveId, directiveSequence: directive.directiveSequence, outcome: 'applied' },
                });
            }
        },

        async end(): Promise<void> {
            if (ended || !sessionId) return;
            ended = true;
            const stream = directiveStream;
            directiveStream = null;
            await stream?.close().catch(() => undefined);
            await client.invoke('endEmbedSession', { path: { id: sessionId }, body: { id: sessionId } })
                .catch((error) => console.warn('[EmbedSession] endEmbedSession failed:', error));
        },
    };
}

export type EmbedSession = ReturnType<typeof createEmbedSession>;

let active: EmbedSession | null = null;
/** The embed session of the track the embedded player is showing, if any. */
export function getActiveEmbed(): EmbedSession | null {
    return active;
}
export function setActiveEmbed(session: EmbedSession | null): void {
    active = session;
}

export function openEmbedSession(playbackSessionId: string, deviceId: string): EmbedSession {
    return createEmbedSession({ client: getContractClient(), playbackSessionId, deviceId });
}
