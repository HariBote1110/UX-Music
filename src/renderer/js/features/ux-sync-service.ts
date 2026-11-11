// Windows UX Sync screen: calls the contract operations for discovery, pairing, sync runs, the cache policy and
// device removal. Go does the work; this sequences the calls, waits for each job, and reads its items. The pure
// mapping lives in ux-sync-contract.ts.

import type { components } from '../../../../api/generated/ts/schema.js';
import { ContractError, getContractClient, type ContractClient } from '../core/api/contract.js';
import { getEventClient, type ClassifiedEvent, type EventClient, type EventStream } from '../core/api/events.js';
import {
    cachePolicyFromForm,
    encodingFor,
    INVALID_PAIRING_URI_MESSAGE,
    mergeSyncPeers,
    pairingAddresses,
    parsePeerPairingUri,
    summariseSyncResults,
    type CacheForm,
    type SyncDirection,
    type SyncEncodingProfile,
    type SyncItemTally,
    type SyncPeerRow,
    type SyncRunSummary,
} from './ux-sync-contract.js';

type Schemas = components['schemas'];
export type Job = Schemas['Job'];
export type JobItem = Schemas['JobItem'];
export type CacheState = Schemas['CacheState'];
export type SyncTransferProgress = Schemas['SyncTransferProgress'];

export interface SyncDiscovery {
    rows: SyncPeerRow[];
    /** Set when the LAN search failed but the paired devices could still be listed. */
    discoveryError?: unknown;
}

export interface SyncRunOutcome {
    jobId: string;
    summary: SyncRunSummary;
}

export class InvalidPairingUriError extends Error {
    constructor() {
        super(INVALID_PAIRING_URI_MESSAGE);
        this.name = 'InvalidPairingUriError';
    }
}

export interface UxSyncService {
    discover(timeoutMilliseconds?: number): Promise<SyncDiscovery>;
    pairWithUri(text: string): Promise<{ deviceId: string; address: string }>;
    run(peerId: string, direction: SyncDirection, encoding: SyncEncodingProfile, onProgress?: (progress: SyncTransferProgress) => void): Promise<SyncRunOutcome>;
    getCachePolicy(): Promise<CacheState>;
    setCachePolicy(revision: string, form: CacheForm): Promise<CacheState>;
    revoke(deviceId: string): Promise<Schemas['MutationReceipt']>;
}

export interface UxSyncServiceDeps {
    client: ContractClient;
    events: EventClient;
}

const LIST_PAGE_LIMIT = 200;
const TERMINAL_STATUSES: ReadonlySet<string> = new Set(['succeeded', 'partiallySucceeded', 'failed', 'cancelled', 'interrupted']);
const FAILED_RUN_STATUSES: ReadonlySet<string> = new Set(['failed', 'cancelled', 'interrupted']);

export function createUxSyncService({ client, events }: UxSyncServiceDeps): UxSyncService {
    /** Follows one job until it is terminal. Each job event is a trigger; every trigger is followed by a snapshot. */
    function waitForJob(jobId: string, onProgress?: (progress: SyncTransferProgress) => void): Promise<Job> {
        return new Promise<Job>((resolve, reject) => {
            let settled = false;
            let stream: EventStream | null = null;
            const release = () => {
                const current = stream;
                stream = null;
                current?.close().catch(() => undefined);
            };
            const finish = (job: Job) => {
                if (settled) return;
                settled = true;
                release();
                resolve(job);
            };
            const fail = (error: unknown) => {
                if (settled) return;
                settled = true;
                release();
                reject(error);
            };
            const snapshot = async () => {
                const job = await client.invoke('getJob', { path: { id: jobId } });
                if (settled) return;
                if (TERMINAL_STATUSES.has(job.status)) finish(job);
            };
            const onEvent = (event: ClassifiedEvent) => {
                if (settled) return;
                if (!event.known) {
                    snapshot().catch(fail);
                    return;
                }
                const payload = event.event.payload as unknown as { jobId?: string; progress?: SyncTransferProgress };
                if (event.event.kind === 'jobs.progress') {
                    if (payload.progress?.jobId === jobId) onProgress?.(payload.progress);
                    return;
                }
                if (event.event.kind !== 'jobs.itemChanged' && event.event.kind !== 'jobs.completed') return;
                if (payload.jobId !== jobId) return;
                snapshot().catch(fail);
            };
            const attach = async (): Promise<void> => {
                const next = await events.subscribe({ topics: ['jobs'] }, {
                    onEvent,
                    onClosed: () => {
                        if (!settled) attach().catch(fail);
                    },
                });
                if (settled) {
                    await next.close();
                    return;
                }
                stream = next;
                await snapshot();
            };
            attach().catch(fail);
        });
    }

    async function listAllItems(jobId: string): Promise<JobItem[]> {
        const items: JobItem[] = [];
        let cursor: string | undefined;
        do {
            const page = await client.invoke('listJobItems', {
                path: { id: jobId },
                query: { limit: LIST_PAGE_LIMIT, ...(cursor ? { cursor } : {}) },
            });
            items.push(...page.items);
            cursor = page.nextCursor;
        } while (cursor);
        return items;
    }

    async function listAllDevices(): Promise<Schemas['Device'][]> {
        const devices: Schemas['Device'][] = [];
        let cursor: string | undefined;
        do {
            const page = await client.invoke('listDevices', {
                query: { limit: LIST_PAGE_LIMIT, ...(cursor ? { cursor } : {}) },
            });
            devices.push(...page.items);
            cursor = page.nextCursor;
        } while (cursor);
        return devices;
    }

    async function reachableDeviceIds(): Promise<Set<string>> {
        const status = await client.invoke('getNetworkStatus', {});
        return new Set((status.peers ?? []).filter(peer => peer.reachable).map(peer => peer.deviceId));
    }

    /** The error a job that did not succeed reports: its own failure, or a generic one when it gave none. */
    function jobFailure(job: Job): ContractError {
        if (job.error) return new ContractError(job.error, { operationId: job.operationId });
        const code = job.status === 'cancelled' ? 'cancelled' : 'internal_error';
        return new ContractError({ code, message: `job ended as ${job.status}`, retryable: false }, { operationId: job.operationId });
    }

    async function discover(timeoutMilliseconds = 2500): Promise<SyncDiscovery> {
        const found = await settle(async () => {
            const started = await client.invoke('discoverDevices', { body: { timeoutMilliseconds } });
            const finished = await waitForJob(started.jobId);
            if (finished.status !== 'succeeded' && finished.status !== 'partiallySucceeded') throw jobFailure(finished);
            const items = await listAllItems(started.jobId);
            return items.flatMap(item => (item.status === 'succeeded' && item.result?.kind === 'discoveryItemResult' ? [item.result.candidate] : []));
        });
        const devices = await settle(listAllDevices);
        const online = await settle(reachableDeviceIds);
        if (!found.ok && !devices.ok) throw devices.error;
        const rows = mergeSyncPeers(
            found.ok ? found.value : [],
            devices.ok ? devices.value : [],
            online.ok ? online.value : new Set<string>(),
        );
        return { rows, discoveryError: found.ok ? undefined : found.error };
    }

    async function pairWithUri(text: string): Promise<{ deviceId: string; address: string }> {
        const uri = parsePeerPairingUri(text);
        if (!uri) throw new InvalidPairingUriError();
        let lastFailure: unknown = new ContractError({ code: 'internal_error', message: 'no address to pair with', retryable: false });
        for (const address of pairingAddresses(uri)) {
            try {
                const started = await client.invoke('pairPeer', {
                    body: { address, spkiFingerprint: uri.spkiFingerprint, invitationId: uri.invitationId, secret: uri.secret },
                });
                const finished = await waitForJob(started.jobId);
                if (finished.status === 'succeeded' && finished.result?.kind === 'peerPairingResult') {
                    return { deviceId: finished.result.deviceId, address };
                }
                throw jobFailure(finished);
            } catch (error) {
                lastFailure = error;
            }
        }
        throw lastFailure;
    }

    async function run(
        peerId: string,
        direction: SyncDirection,
        encoding: SyncEncodingProfile,
        onProgress?: (progress: SyncTransferProgress) => void,
    ): Promise<SyncRunOutcome> {
        const started = await client.invoke('runSync', {
            body: { peerIds: [peerId], direction, catalogueOnly: false, encoding: encodingFor(encoding) },
        });
        const finished = await waitForJob(started.jobId, onProgress);
        const items = await listAllItems(started.jobId);
        const tallies: SyncItemTally[] = items.flatMap(item => (
            item.result?.kind === 'syncTransferItemResult'
                ? [{ imported: item.result.imported, deferred: item.result.deferred, rejected: item.result.rejected, pauseReason: item.result.pauseReason }]
                : []
        ));
        if (finished.result?.kind === 'syncRunResult' && finished.result.pauseReason) {
            tallies.push({ imported: 0, deferred: 0, rejected: 0, pauseReason: finished.result.pauseReason });
        }
        if (items.length === 0 && FAILED_RUN_STATUSES.has(finished.status)) throw jobFailure(finished);
        return { jobId: started.jobId, summary: summariseSyncResults(tallies) };
    }

    async function getCachePolicy(): Promise<CacheState> {
        return client.invoke('getCache', {});
    }

    async function setCachePolicy(revision: string, form: CacheForm): Promise<CacheState> {
        const fields = cachePolicyFromForm(form);
        return client.invoke('setCachePolicy', {
            body: {
                expectedRevision: revision,
                minimumFreeBytes: { kind: 'set', value: fields.minimumFreeBytes },
                evictionPolicy: { kind: 'set', value: fields.evictionPolicy },
                preferredProfile: { kind: 'set', value: fields.preferredProfile },
            },
        });
    }

    async function revoke(deviceId: string): Promise<Schemas['MutationReceipt']> {
        return client.invoke('revokeDevice', { path: { id: deviceId }, body: { id: deviceId } });
    }

    return { discover, pairWithUri, run, getCachePolicy, setCachePolicy, revoke };
}

// A plain shape rather than a tagged union: the renderer runs without strictNullChecks, so `ok` does not narrow.
interface Settled<T> {
    ok: boolean;
    value?: T;
    error?: unknown;
}

async function settle<T>(work: () => Promise<T>): Promise<Settled<T>> {
    try {
        return { ok: true, value: await work() };
    } catch (error) {
        return { ok: false, error };
    }
}

let defaultService: UxSyncService | undefined;

/** The service over the window's contract binding and event bridge. */
export function getUxSyncService(): UxSyncService {
    defaultService ??= createUxSyncService({ client: getContractClient(), events: getEventClient() });
    return defaultService;
}
