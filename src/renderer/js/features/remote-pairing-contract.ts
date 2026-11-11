// Pure logic for the Windows 携帯とのペアリング panel (the contract calls are in remote-pairing-service.ts).
// It mirrors the Mac 連携 page's helpers (UX-Music-Mac/Sources/Core/Sync/PairingFlow.swift and SyncStore), so the two
// platforms read the pairing contract the same way.

import { ContractError } from '../core/api/contract.js';

export type PairingMode = 'qr' | 'code';

/** How often the code-mode list is read while the code mode is showing. */
export const PAIRING_POLL_INTERVAL_MS = 3000;

/** A re-issue never waits less than this, so an already-expired invitation cannot loop. */
const MIN_REFRESH_DELAY_MS = 1000;

export const CODE_PAIRING_INSTRUCTION = '相手の画面に同じ確認コードが出ていることを確かめてください';
export const APPROVED_MESSAGE = '承認済み — 相手の端末でコードを入力してください';

export function invitationRequest(mode: PairingMode): { body: { mode: PairingMode } } {
    return { body: { mode } };
}

// MARK: - Sessions (PairingFlow.swift PairingSessionBoard)

/** A session as the list needs it: the id, the contract state and the candidate's name. */
export interface PairingSessionSnapshot {
    sessionId: string;
    state: string;
    candidateName: string;
}

export interface PairingSessionRow {
    id: string;
    deviceName: string;
    phase: 'awaitingApproval' | 'approved';
}

/** The contract `PairingSession`, reduced to what the list shows. */
export function pairingSessionSnapshot(session: {
    sessionId: string;
    state: string;
    candidate?: { displayName?: string };
}): PairingSessionSnapshot {
    return {
        sessionId: session.sessionId,
        state: session.state,
        candidateName: session.candidate?.displayName?.trim() || '名前のない端末',
    };
}

/**
 * The rows for one read: the sessions waiting for approval first, then the sessions approved on this Mac. The list
 * only returns sessions still awaiting approval, so the approved ones are remembered by the caller and passed in.
 * A session that is both waiting and remembered is shown once, as waiting.
 */
export function pairingSessionRows(
    waiting: readonly PairingSessionSnapshot[],
    approved: readonly PairingSessionRow[],
): PairingSessionRow[] {
    const awaiting = waiting
        .filter(session => session.state === 'awaitingCode')
        .map(session => ({ id: session.sessionId, deviceName: session.candidateName, phase: 'awaitingApproval' as const }));
    const seen = new Set(awaiting.map(row => row.id));
    const remembered = approved.filter(row => !seen.has(row.id));
    return [...awaiting, ...remembered];
}

export function sessionRowMessage(row: PairingSessionRow): string {
    return row.phase === 'approved' ? APPROVED_MESSAGE : `${row.deviceName} からのペアリング要求`;
}

// MARK: - Expiry

/** `有効期限 HH:mm まで`, or the prompt to re-issue once the time has passed. */
export function pairingExpiryText(expiresAt: string, nowMs: number): string {
    const expiry = new Date(expiresAt);
    if (expiry.getTime() <= nowMs) return '有効期限が切れました。「更新」を押してください';
    const hours = String(expiry.getHours()).padStart(2, '0');
    const minutes = String(expiry.getMinutes()).padStart(2, '0');
    return `有効期限 ${hours}:${minutes} まで`;
}

/** The wait before an invitation is issued again: until it expires, and at least a second. */
export function invitationRefreshDelayMs(expiresAt: string, nowMs: number): number {
    return Math.max(MIN_REFRESH_DELAY_MS, new Date(expiresAt).getTime() - nowMs);
}

// MARK: - Failure sentences (SyncFailureText.swift pattern)

export type PairingAction = 'createInvitation' | 'listSessions' | 'approve' | 'reject' | 'qr';

const PAIRING_FAILURE_LEAD: Record<PairingAction, string> = {
    createInvitation: 'ペアリング用の情報を作れませんでした',
    listSessions: '承認待ちの一覧を取得できませんでした',
    approve: '承認できませんでした',
    reject: '拒否できませんでした',
    qr: 'QR の生成に失敗しました',
};

/** The Japanese sentence for a failed pairing action. The contract failure code picks the sentence. */
export function pairingFailureMessage(error: unknown, action: PairingAction): string {
    const lead = PAIRING_FAILURE_LEAD[action];
    if (!(error instanceof ContractError)) return `${lead}。`;
    switch (error.code) {
    case 'not_found':
        if (action === 'approve' || action === 'reject') {
            return 'この確認は期限切れか、すでに処理されています。一覧を更新してください。';
        }
        return `${lead}（not_found）。`;
    case 'resource_busy':
        return `${lead}。別の処理が進んでいます。少し待ってからお試しください。`;
    case 'dependency_unavailable':
        return `${lead}。LAN サーバーが起動しているか確かめ、少し待ってからもう一度お試しください。`;
    case 'capability_unavailable':
        return `${lead}。この画面は UX Music 本体につながっていません。`;
    default:
        return `${lead}（${error.code}）。`;
    }
}

export function copyResultMessage(copied: boolean): string {
    return copied ? 'URI をコピーしました。' : 'URI をコピーできませんでした。';
}
