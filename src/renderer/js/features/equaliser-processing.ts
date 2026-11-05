// Hands the graphic equaliser to the host as playback processing
// (setPlaybackProcessing, carrying Equaliser.preampDb). The renderer supplies
// the user's switch, preamp and band gains; Go's own band table (frequency and
// Q) and the other playback settings (normalisation, live correction, target
// loudness) are read from the settings Go holds and sent back unchanged. The
// host applies the preamp and the gains; nothing is computed here.

import { getContractClient, type ContractClient } from '../core/api/contract.js';
import { getPlaybackSession, type PlaybackProcessing, type PlaybackSessionController } from './playback-session.js';

export interface EqualiserInput {
    active: boolean;
    /** Preamp in dB. */
    preamp: number;
    /** Band gains in dB, by band index. */
    bands: number[];
}

export interface EqualiserApplierDeps {
    client: Pick<ContractClient, 'invoke'>;
    session: Pick<PlaybackSessionController, 'getSessionId' | 'setProcessing'>;
}

/** The contract's Equaliser.preampDb range. */
const PREAMP_LIMIT_DB = 24;

function contractPreamp(preamp: number): number {
    if (!Number.isFinite(preamp)) return 0;
    return Math.min(PREAMP_LIMIT_DB, Math.max(-PREAMP_LIMIT_DB, preamp));
}

export function createEqualiserApplier(deps: EqualiserApplierDeps) {
    const { client, session } = deps;
    let pending: EqualiserInput | null = null;
    let running: Promise<void> | null = null;
    let warned = false;

    async function send(input: EqualiserInput): Promise<void> {
        const playback = (await client.invoke('getSettings', {})).playback;
        const processing: PlaybackProcessing = {
            equaliser: {
                preampDb: contractPreamp(input.preamp),
                enabled: input.active,
                bands: playback.equaliser.bands.map((band, index) => ({
                    ...band,
                    gainDb: Number.isFinite(input.bands[index]) ? input.bands[index] : 0,
                })),
            },
            normalisation: playback.normalisation,
            liveCorrection: playback.liveCorrection,
            targetLufs: playback.targetLufs,
        };
        await session.setProcessing(processing);
    }

    /** Sends the latest pending settings one at a time; superseded ones are dropped. */
    function drain(): Promise<void> {
        if (running) return running;
        running = (async () => {
            // Let `running` be assigned before the loop can finish and clear it.
            await Promise.resolve();
            try {
                while (pending && session.getSessionId() !== '') {
                    const input = pending;
                    pending = null;
                    try {
                        await send(input);
                    } catch (error) {
                        if (!warned) {
                            warned = true;
                            console.warn('[Equaliser] setPlaybackProcessing failed:', error);
                        }
                    }
                }
            } finally {
                running = null;
            }
        })();
        return running;
    }

    return {
        /** Applies `input`; held until the playback session exists, then sent by `flush`. */
        apply(input: EqualiserInput): Promise<void> {
            pending = input;
            return drain();
        },
        /** Sends settings that were held because the session did not exist yet. */
        flush: drain,
    };
}

let shared: ReturnType<typeof createEqualiserApplier> | undefined;
function sharedApplier() {
    shared ??= createEqualiserApplier({ client: getContractClient(), session: getPlaybackSession() });
    return shared;
}

export async function applyEqualiserToHost(input: EqualiserInput): Promise<void> {
    return sharedApplier().apply(input);
}

export async function flushEqualiserToHost(): Promise<void> {
    return sharedApplier().flush();
}
