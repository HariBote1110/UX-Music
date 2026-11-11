import { describe, expect, it } from 'vitest';
import { ContractError } from '../core/api/contract.js';
import {
    APPROVED_MESSAGE,
    CODE_PAIRING_INSTRUCTION,
    copyResultMessage,
    invitationRefreshDelayMs,
    invitationRequest,
    PAIRING_POLL_INTERVAL_MS,
    pairingExpiryText,
    pairingFailureMessage,
    pairingSessionRows,
    pairingSessionSnapshot,
    sessionRowMessage,
} from './remote-pairing-contract.js';

describe('リモート連携の操作の形', () => {
    it('QR 方式の招待は mode qr の body で作る', () => {
        expect(invitationRequest('qr')).toEqual({ body: { mode: 'qr' } });
    });

    it('コード方式の招待は mode code の body で作る', () => {
        expect(invitationRequest('code')).toEqual({ body: { mode: 'code' } });
    });

    it('承認待ちの一覧は 3 秒ごとに読む', () => {
        expect(PAIRING_POLL_INTERVAL_MS).toBe(3000);
    });

    it('確認コードの案内は相手の画面と見比べるよう促す', () => {
        expect(CODE_PAIRING_INSTRUCTION).toBe('相手の画面に同じ確認コードが出ていることを確かめてください');
    });
});

describe('承認待ちの一覧', () => {
    it('contract の session から、状態と端末名だけを取り出す', () => {
        const session = {
            sessionId: 's_9',
            state: 'awaitingCode' as const,
            expiresAt: '2026-11-12T10:02:00Z',
            candidate: { deviceId: 'dev_1', displayName: '携帯', roles: ['syncPeer' as const] },
        };
        expect(pairingSessionSnapshot(session)).toEqual({ sessionId: 's_9', state: 'awaitingCode', candidateName: '携帯' });
    });

    it('端末名がない session は、名前のない端末として扱う', () => {
        const snapshot = pairingSessionSnapshot({ sessionId: 's_8', state: 'awaitingCode', expiresAt: '2026-11-12T10:02:00Z' });
        expect(snapshot.candidateName).toBe('名前のない端末');
    });

    it('承認待ちの session は端末名つきの行にし、メッセージを出す', () => {
        const rows = pairingSessionRows([{ sessionId: 's_1', state: 'awaitingCode', candidateName: 'iPhone' }], []);
        expect(rows).toEqual([{ id: 's_1', deviceName: 'iPhone', phase: 'awaitingApproval' }]);
        expect(sessionRowMessage(rows[0])).toBe('iPhone からのペアリング要求');
    });

    it('このアプリで承認した行は、一覧から消えたあとも承認済みとして残す', () => {
        const approved = [{ id: 's_2', deviceName: 'Pixel', phase: 'approved' as const }];
        const rows = pairingSessionRows([{ sessionId: 's_1', state: 'awaitingCode', candidateName: 'iPhone' }], approved);
        expect(rows.map(row => row.id)).toEqual(['s_1', 's_2']);
        expect(sessionRowMessage(rows[1])).toBe(APPROVED_MESSAGE);
    });

    it('同じ session を二重に出さず、承認待ちを優先する', () => {
        const approved = [{ id: 's_1', deviceName: 'iPhone', phase: 'approved' as const }];
        const rows = pairingSessionRows([{ sessionId: 's_1', state: 'awaitingCode', candidateName: 'iPhone' }], approved);
        expect(rows).toEqual([{ id: 's_1', deviceName: 'iPhone', phase: 'awaitingApproval' }]);
    });
});

describe('有効期限', () => {
    const now = new Date(2026, 10, 12, 14, 0, 0).getTime();

    it('期限は時刻（時:分）で出す', () => {
        const expiresAt = new Date(2026, 10, 12, 14, 5, 9).toISOString();
        expect(pairingExpiryText(expiresAt, now)).toBe('有効期限 14:05 まで');
    });

    it('期限が切れていれば、更新を促す', () => {
        const expiresAt = new Date(2026, 10, 12, 13, 59, 0).toISOString();
        expect(pairingExpiryText(expiresAt, now)).toBe('有効期限が切れました。「更新」を押してください');
    });

    it('再発行までの待ち時間は期限までの時間にし、近すぎても 1 秒は空ける', () => {
        const expiresAt = new Date(now + 60_000).toISOString();
        expect(invitationRefreshDelayMs(expiresAt, now)).toBe(60_000);
        const past = new Date(now - 5_000).toISOString();
        expect(invitationRefreshDelayMs(past, now)).toBe(1000);
    });
});

describe('失敗の文', () => {
    it('招待の作成が依存先に届かないときは、LAN の確認を促す', () => {
        const error = new ContractError({ code: 'dependency_unavailable', message: 'x', retryable: true });
        expect(pairingFailureMessage(error, 'createInvitation')).toBe(
            'ペアリング用の情報を作れませんでした。LAN サーバーが起動しているか確かめ、少し待ってからもう一度お試しください。',
        );
    });

    it('承認で session が見つからなければ、一覧を更新するよう案内する', () => {
        const error = new ContractError({ code: 'not_found', message: 'x', retryable: false });
        expect(pairingFailureMessage(error, 'approve')).toBe(
            'この確認は期限切れか、すでに処理されています。一覧を更新してください。',
        );
    });

    it('別の処理が進んでいるときは、待つよう促す', () => {
        const error = new ContractError({ code: 'resource_busy', message: 'x', retryable: true });
        expect(pairingFailureMessage(error, 'reject')).toBe('拒否できませんでした。別の処理が進んでいます。少し待ってからお試しください。');
    });

    it('本体につながらない画面では、その旨を出す', () => {
        const error = new ContractError({ code: 'capability_unavailable', message: 'x', retryable: false });
        expect(pairingFailureMessage(error, 'listSessions')).toBe(
            '承認待ちの一覧を取得できませんでした。この画面は UX Music 本体につながっていません。',
        );
    });

    it('知らない失敗コードは、括弧で残す', () => {
        const error = new ContractError({ code: 'internal_error', message: 'x', retryable: false });
        expect(pairingFailureMessage(error, 'listSessions')).toBe('承認待ちの一覧を取得できませんでした（internal_error）。');
    });

    it('契約の失敗でないときは、操作ごとの一般の文を出す', () => {
        expect(pairingFailureMessage(new Error('boom'), 'qr')).toBe('QR の生成に失敗しました。');
    });

    it('コピーの結果を日本語で出す', () => {
        expect(copyResultMessage(true)).toBe('URI をコピーしました。');
        expect(copyResultMessage(false)).toBe('URI をコピーできませんでした。');
    });
});
