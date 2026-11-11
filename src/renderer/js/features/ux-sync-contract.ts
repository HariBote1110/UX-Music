// Pure logic for the Windows UX Sync screen (the contract operations are called in ux-sync-service.ts).
// It mirrors the Mac screen's pure helpers (UX-Music-Mac/Sources/Core/Sync: PeerPairingURI, SyncRunModels,
// SyncPeerList, SyncFailureText, UXSyncSettings), so the two platforms read the same contract the same way.

import { ContractError } from '../core/api/contract.js';
import { normaliseSyncMinFreeSpaceGB } from './ux-sync-settings.js';

export type SyncDirection = 'pull' | 'push' | 'both';
/** The 転送時の音質 and 優先フォーマット choices: the contract's `original` or `mp3_320` profile. */
export type SyncEncodingProfile = 'original' | 'mp3_320';

// MARK: - Pairing URI (PeerPairingURI.swift)

export interface PeerPairingURI {
    hosts: string[];
    port: number;
    invitationId: string;
    secret: string;
    spkiFingerprint: string;
}

export const INVALID_PAIRING_URI_MESSAGE =
    'URI の形式が正しくありません。相手の画面の「URI をコピー」で得た文字列を貼り付けてください。';

/**
 * Parses `uxmusic://pair?v=2&hosts=a,b&port=p&invitation=id&secret=s&spki=pin`. Returns null unless the text is a
 * version 2 pairing URI with at least one host, a valid port, an invitation, a secret and a well-formed pin.
 */
export function parsePeerPairingUri(text: string): PeerPairingURI | null {
    if (typeof text !== 'string') return null;
    let url: URL;
    try {
        url = new URL(text.trim());
    } catch {
        return null;
    }
    if (url.protocol !== 'uxmusic:' || url.host.toLowerCase() !== 'pair') return null;
    const value = (name: string): string => (url.searchParams.get(name) ?? '').trim();
    if (value('v') !== '2') return null;
    const hosts = value('hosts').split(',').map(host => host.trim()).filter(Boolean);
    if (hosts.length === 0) return null;
    const portText = value('port');
    const port = /^\d+$/.test(portText) ? Number(portText) : Number.NaN;
    if (!Number.isInteger(port) || port < 1 || port > 65535) return null;
    const invitationId = value('invitation');
    const secret = value('secret');
    const spkiFingerprint = value('spki');
    if (!invitationId || !secret || !/^[A-Za-z0-9_-]{43}$/.test(spkiFingerprint)) return null;
    return { hosts, port, invitationId, secret, spkiFingerprint };
}

/** `host:port` for each host, the form `pairPeer` takes; an IPv6 host goes in brackets. */
export function pairingAddresses(uri: PeerPairingURI): string[] {
    return uri.hosts.map(host => {
        const bracketed = host.includes(':') && !host.startsWith('[') ? `[${host}]` : host;
        return `${bracketed}:${uri.port}`;
    });
}

// MARK: - Transfer encoding (SyncRunModels / UXSyncSettings.EncodingMode)

export type SyncEncoding = { format: 'flac' } | { format: 'mp3'; bitrateKbps: 320 };

/** The `DiscEncoding` of a `runSync` request. Original stays FLAC; MP3 is 320 kbps. */
export function encodingFor(profile: SyncEncodingProfile): SyncEncoding {
    return profile === 'mp3_320' ? { format: 'mp3', bitrateKbps: 320 } : { format: 'flac' };
}

// MARK: - Storage settings (UXSyncSettings CachePolicy / PreferredFormat / minimumFreeBytes)

export interface CacheForm {
    cachePolicy: 'mirror' | 'selective';
    minFreeSpaceGB: number;
    preferredFormat: SyncEncodingProfile;
}

export interface CachePolicyFields {
    /** Decimal bytes as a string, as the contract carries a ByteSize. */
    minimumFreeBytes: string;
    /** `mirror` is the contract's `manual` eviction; `selective` is `lru`. */
    evictionPolicy: 'manual' | 'lru';
    preferredProfile: SyncEncodingProfile;
}

export function cachePolicyFromForm(form: CacheForm): CachePolicyFields {
    const gb = normaliseSyncMinFreeSpaceGB(form.minFreeSpaceGB);
    return {
        minimumFreeBytes: String(Math.round(gb * 1_000_000_000)),
        evictionPolicy: form.cachePolicy === 'selective' ? 'lru' : 'manual',
        preferredProfile: form.preferredFormat === 'mp3_320' ? 'mp3_320' : 'original',
    };
}

export function cacheFormFromPolicy(policy: { minimumFreeBytes: string; evictionPolicy: string; preferredProfile: string }): CacheForm {
    return {
        cachePolicy: policy.evictionPolicy === 'manual' ? 'mirror' : 'selective',
        minFreeSpaceGB: minimumFreeSpaceGBFromBytes(policy.minimumFreeBytes),
        preferredFormat: policy.preferredProfile === 'mp3_320' ? 'mp3_320' : 'original',
    };
}

function minimumFreeSpaceGBFromBytes(bytes: string): number {
    const text = String(bytes ?? '').trim();
    if (!/^\d+$/.test(text)) return 0;
    return normaliseSyncMinFreeSpaceGB(Number(text) / 1_000_000_000);
}

// MARK: - Peer list (SyncPeerList.swift)

export interface PeerCandidate {
    deviceId: string;
    displayName: string;
    roles?: readonly string[];
}

export interface PeerDevice {
    deviceId: string;
    displayName: string;
    roles: readonly string[];
    revokedAt?: string;
}

export interface SyncPeerRow {
    deviceId: string;
    displayName: string;
    isPaired: boolean;
    isOnline: boolean;
}

const SYNC_PEER_ROLE = 'syncPeer';

/**
 * The 端末 rows: the paired sync peers first (devices with the `syncPeer` role that are not revoked), then the
 * discovered candidates that are not paired. `reachable` holds the ids `getNetworkStatus` reports as reachable.
 */
export function mergeSyncPeers(
    candidates: readonly PeerCandidate[],
    devices: readonly PeerDevice[],
    reachable: ReadonlySet<string> = new Set(),
): SyncPeerRow[] {
    const paired = devices.filter(device => device.roles.includes(SYNC_PEER_ROLE) && !device.revokedAt);
    const rows: SyncPeerRow[] = paired.map(device => ({
        deviceId: device.deviceId,
        displayName: displayNameOrId(device.displayName, device.deviceId),
        isPaired: true,
        isOnline: reachable.has(device.deviceId),
    }));
    const seen = new Set(paired.map(device => device.deviceId));
    for (const candidate of candidates) {
        if (seen.has(candidate.deviceId)) continue;
        seen.add(candidate.deviceId);
        rows.push({
            deviceId: candidate.deviceId,
            displayName: displayNameOrId(candidate.displayName, candidate.deviceId),
            isPaired: false,
            isOnline: false,
        });
    }
    return rows;
}

function displayNameOrId(displayName: string, deviceId: string): string {
    return (displayName ?? '').trim() || deviceId;
}

// MARK: - Run summary (SyncRunModels.swift)

/** What one transfer item of a `runSync` job reported (`SyncTransferItemResult`), or a run-level pause. */
export interface SyncItemTally {
    imported: number;
    deferred: number;
    rejected: number;
    pauseReason?: string;
}

export interface SyncRunSummary {
    imported: number;
    deferred: number;
    rejected: number;
    pauseReason?: string;
}

/** Sums the counts over every item and keeps the first pause reason. */
export function summariseSyncResults(items: readonly SyncItemTally[]): SyncRunSummary {
    const summary: SyncRunSummary = {
        imported: items.reduce((total, item) => total + item.imported, 0),
        deferred: items.reduce((total, item) => total + item.deferred, 0),
        rejected: items.reduce((total, item) => total + item.rejected, 0),
    };
    const pauseReason = items.find(item => item.pauseReason)?.pauseReason;
    if (pauseReason) summary.pauseReason = pauseReason;
    return summary;
}

/** `取り込み N件・保留 N件・拒否 N件`, with the pause reason in brackets when the run paused. */
export function syncRunSummaryText(summary: SyncRunSummary): string {
    // Go's `imported` counts applied entities (tracks, albums, playlists, tombstones), so it is not a track count.
    let text = `取り込み ${summary.imported}件・保留 ${summary.deferred}件・拒否 ${summary.rejected}件`;
    if (summary.pauseReason) text += `（${pauseReasonMessage(summary.pauseReason)}）`;
    return text;
}

export function pauseReasonMessage(reason: string): string {
    switch (reason) {
    case 'peerUnreachable': return '相手端末に接続できず中断しました';
    case 'insufficientStorage': return '空き容量が不足したため中断しました';
    case 'cancelled': return 'キャンセルされました';
    default: return reason;
    }
}

/** The progress line while a run is going, from a `syncTransferProgress` (totals and percentage only when reported). */
export function syncProgressLine(progress: {
    stage: string;
    itemsDone: number;
    itemsTotal?: number;
    bytesDone?: string | number;
    bytesTotal?: string | number;
}): string {
    const counter = progress.itemsTotal !== undefined
        ? `${progress.itemsDone} / ${progress.itemsTotal} 曲`
        : `${progress.itemsDone} 曲`;
    let text = `${stageLabel(progress.stage)} ${counter}`;
    const total = Number(progress.bytesTotal ?? 0);
    if (total > 0) {
        const done = Number(progress.bytesDone ?? 0);
        const percent = Math.min(100, Math.round((done / total) * 100));
        text += ` — ${percent}% (${formatBytes(done)} / ${formatBytes(total)})`;
    }
    return text;
}

function stageLabel(stage: string): string {
    switch (stage) {
    case 'preparing': return '準備中';
    case 'transferring': return '転送中';
    case 'verifying': return '検証中';
    case 'committing': return '反映中';
    default: return '処理中';
    }
}

function formatBytes(value: number): string {
    if (!Number.isFinite(value) || value <= 0) return '0 B';
    const mib = value / 1024 / 1024;
    if (mib >= 1) return `${(Math.round(mib * 10) / 10).toFixed(1)} MB`;
    return `${(Math.round((value / 1024) * 10) / 10).toFixed(1)} KB`;
}

// MARK: - Failure sentences (SyncFailureText.swift)

export type SyncAction = 'pairing' | 'discovery' | 'deviceList' | 'revoke' | 'runSync' | 'cacheLoad' | 'cacheSave';

const FAILURE_LEAD: Record<SyncAction, string> = {
    pairing: 'ペアリングできませんでした',
    discovery: '端末を探せませんでした',
    deviceList: '端末の一覧を取得できませんでした',
    revoke: '解除できませんでした',
    runSync: '同期できませんでした',
    cacheLoad: '保存設定を読み込めませんでした',
    cacheSave: '保存設定を保存できませんでした',
};

/** The actions that talk to another device, so an unreachable dependency means that device is out of reach. */
const INVOLVES_PEER: ReadonlySet<SyncAction> = new Set<SyncAction>(['pairing', 'revoke', 'runSync']);

/** The Japanese sentence for a failed action. The contract failure code picks the sentence; an unknown code stays in brackets. */
export function syncFailureMessage(error: unknown, action: SyncAction): string {
    const lead = FAILURE_LEAD[action];
    if (isCancellation(error)) return '取り消しました。';
    if (!(error instanceof ContractError)) return `${lead}。`;
    const code = error.code;
    if (code === 'dependency_unavailable' && INVOLVES_PEER.has(action)) {
        return '相手の端末につながりませんでした。同じネットワークにいて、相手の UX Music が起動しているか確かめてください。';
    }
    if (code === 'precondition_failed' && action === 'pairing') {
        return '相手の端末を確かめられませんでした。相手の画面で新しい URI を出し直してください。';
    }
    if (code === 'not_found' && action === 'pairing') {
        return 'この URI は使えません。期限切れか、すでに使われています。相手の画面で新しい URI を出し直してください。';
    }
    switch (code) {
    case 'revision_conflict':
        return '設定がほかで変わりました。読み込み直しました。';
    case 'insufficient_storage':
        return '空き容量が足りないため止めました。';
    case 'cancelled':
        return '取り消しました。';
    case 'dependency_unavailable':
        return `${lead}（dependency_unavailable）。少し待ってからもう一度お試しください。`;
    default:
        return `${lead}（${code}）。`;
    }
}

function isCancellation(error: unknown): boolean {
    if (error instanceof ContractError) return error.code === 'cancelled';
    return (error as { name?: string } | null)?.name === 'AbortError';
}
