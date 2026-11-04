// The renderer's side of an official YouTube embed session (contract
// operations beginEmbedSession / listPlaybackDirectives / reportEmbedEngine /
// endEmbedSession). The embedded player is the engine; Go decides everything
// else. This module only
//   - opens and closes the session,
//   - reads the directives Go sent this engine (the normalisation gain and
//     processing come from there, never computed in TypeScript),
//   - reports what the player did (started, position, paused, ended). A play
//     is counted by the observation carried in the `ended` report.

import { getContractClient, type ContractClient } from '../core/api/contract.js';
import type { components } from '../../../../api/generated/ts/schema.js';

type Directive = components['schemas']['PlaybackDirective'];
type Processing = components['schemas']['PlaybackProcessing'];
type EngineReport = components['schemas']['EngineReport'];
type Observation = components['schemas']['PlayObservation'];

export type EmbedReportKind = 'started' | 'position' | 'paused' | 'failed';

export interface EmbedSessionDeps {
    client: Pick<ContractClient, 'invoke'>;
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

export function createEmbedSession(deps: EmbedSessionDeps) {
    const { client, playbackSessionId, deviceId } = deps;
    const now = deps.now ?? (() => new Date());
    let engineId = '';
    let authorityEpoch: string | null = null;
    let sequence = 0;
    let ended = false;
    const acknowledged = new Set<string>();

    async function directives(): Promise<Directive[]> {
        const own: Directive[] = [];
        let cursor: string | undefined;
        do {
            const page = await client.invoke('listPlaybackDirectives', {
                path: { id: playbackSessionId },
                query: { limit: 200, ...(cursor ? { cursor } : {}) },
            });
            own.push(...page.items.filter((directive) => directive.engineInstanceId === engineId));
            cursor = page.nextCursor;
        } while (cursor);
        if (own.length > 0) authorityEpoch = own[own.length - 1].authorityEpoch;
        return own;
    }

    async function send(report: Omit<EngineReport, 'engineInstanceId' | 'authorityEpoch' | 'deviceSequence'>, buildObservation?: (deviceSequence: string) => Observation): Promise<boolean> {
        if (ended) return false;
        try {
            if (authorityEpoch === null) await directives();
            if (authorityEpoch === null) return false;
            sequence += 1;
            const deviceSequence = String(sequence);
            const full: EngineReport = {
                ...report,
                engineInstanceId: engineId,
                authorityEpoch,
                deviceSequence,
                ...(buildObservation ? { observation: buildObservation(deviceSequence) } : {}),
            };
            await client.invoke('reportEmbedEngine', {
                path: { id: engineId },
                body: { sessionId: engineId, state: report.kind === 'failed' ? 'failed' : 'active', report: full },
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

    return {
        async begin(videoId: string): Promise<void> {
            const descriptor = await client.invoke('beginEmbedSession', { body: { videoId, playbackSessionId } });
            engineId = descriptor.sessionId;
            await directives().catch((error) => console.warn('[EmbedSession] reading directives failed:', error));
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
            if (ended || !engineId) return;
            ended = true;
            await client.invoke('endEmbedSession', { path: { id: engineId }, body: { id: engineId } })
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
