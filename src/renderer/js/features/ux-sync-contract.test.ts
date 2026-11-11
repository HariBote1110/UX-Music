import { describe, expect, it } from 'vitest';
import { ContractError } from '../core/api/contract.js';
import {
    cacheFormFromPolicy,
    cachePolicyFromForm,
    encodingFor,
    INVALID_PAIRING_URI_MESSAGE,
    mergeSyncPeers,
    pairingAddresses,
    parsePeerPairingUri,
    pauseReasonMessage,
    summariseSyncResults,
    syncFailureMessage,
    syncProgressLine,
    syncRunSummaryText,
} from './ux-sync-contract.js';

const PIN = 'a'.repeat(43);
const VALID_URI = `uxmusic://pair?v=2&hosts=192.168.0.10,fd00::1&port=8765&invitation=inv_1&secret=sec_1&spki=${PIN}`;

describe('parsePeerPairingUri', () => {
    it('相手の hosts を順番どおりに、port・invitation・secret・spki と一緒に取り出す', () => {
        expect(parsePeerPairingUri(VALID_URI)).toEqual({
            hosts: ['192.168.0.10', 'fd00::1'],
            port: 8765,
            invitationId: 'inv_1',
            secret: 'sec_1',
            spkiFingerprint: PIN,
        });
    });

    it('前後の空白と、hosts の空の要素を取り除く', () => {
        const text = `  uxmusic://pair?v=2&hosts=%20192.168.0.10%20,,&port=8765&invitation=inv_1&secret=sec_1&spki=${PIN}  `;
        expect(parsePeerPairingUri(text)?.hosts).toEqual(['192.168.0.10']);
    });

    it('v=2 でない URI（旧形式の host= を含む）は受け付けない', () => {
        expect(parsePeerPairingUri(`uxmusic://pair?host=192.168.0.10&port=8765&invitation=inv_1&secret=sec_1&spki=${PIN}`)).toBeNull();
        expect(parsePeerPairingUri(`uxmusic://pair?v=1&hosts=192.168.0.10&port=8765&invitation=inv_1&secret=sec_1&spki=${PIN}`)).toBeNull();
    });

    it('hosts が無い、または空なら null', () => {
        expect(parsePeerPairingUri(`uxmusic://pair?v=2&port=8765&invitation=inv_1&secret=sec_1&spki=${PIN}`)).toBeNull();
        expect(parsePeerPairingUri(`uxmusic://pair?v=2&hosts=,&port=8765&invitation=inv_1&secret=sec_1&spki=${PIN}`)).toBeNull();
    });

    it('port が無い・数字でない・範囲外なら null', () => {
        const base = `uxmusic://pair?v=2&hosts=192.168.0.10&invitation=inv_1&secret=sec_1&spki=${PIN}`;
        expect(parsePeerPairingUri(base)).toBeNull();
        expect(parsePeerPairingUri(`${base}&port=abc`)).toBeNull();
        expect(parsePeerPairingUri(`${base}&port=0`)).toBeNull();
        expect(parsePeerPairingUri(`${base}&port=65536`)).toBeNull();
    });

    it('invitation・secret が無ければ null', () => {
        expect(parsePeerPairingUri(`uxmusic://pair?v=2&hosts=192.168.0.10&port=8765&secret=sec_1&spki=${PIN}`)).toBeNull();
        expect(parsePeerPairingUri(`uxmusic://pair?v=2&hosts=192.168.0.10&port=8765&invitation=inv_1&spki=${PIN}`)).toBeNull();
    });

    it('spki が 43 文字の base64url でなければ null', () => {
        expect(parsePeerPairingUri('uxmusic://pair?v=2&hosts=192.168.0.10&port=8765&invitation=inv_1&secret=sec_1&spki=short')).toBeNull();
        expect(parsePeerPairingUri(`uxmusic://pair?v=2&hosts=192.168.0.10&port=8765&invitation=inv_1&secret=sec_1&spki=${'+'.repeat(43)}`)).toBeNull();
    });

    it('scheme が uxmusic でない、host が pair でない、文字列でないものは null', () => {
        expect(parsePeerPairingUri(VALID_URI.replace('uxmusic://', 'https://'))).toBeNull();
        expect(parsePeerPairingUri(VALID_URI.replace('://pair', '://other'))).toBeNull();
        expect(parsePeerPairingUri('これはURIではありません')).toBeNull();
        expect(parsePeerPairingUri('')).toBeNull();
    });
});

describe('pairingAddresses', () => {
    it('各 host を host:port にし、IPv6 は角括弧で囲む', () => {
        const uri = parsePeerPairingUri(VALID_URI);
        expect(uri).not.toBeNull();
        expect(pairingAddresses(uri!)).toEqual(['192.168.0.10:8765', '[fd00::1]:8765']);
    });
});

describe('encodingFor', () => {
    it('原本は flac、MP3 320kbps は mp3 の 320kbps にする', () => {
        expect(encodingFor('original')).toEqual({ format: 'flac' });
        expect(encodingFor('mp3_320')).toEqual({ format: 'mp3', bitrateKbps: 320 });
    });
});

describe('cachePolicyFromForm', () => {
    it('ミラーは manual、選択同期は lru にし、GB を十進のバイト数の文字列にする', () => {
        expect(cachePolicyFromForm({ cachePolicy: 'mirror', minFreeSpaceGB: 5, preferredFormat: 'original' })).toEqual({
            minimumFreeBytes: '5000000000', evictionPolicy: 'manual', preferredProfile: 'original',
        });
        expect(cachePolicyFromForm({ cachePolicy: 'selective', minFreeSpaceGB: 1.26, preferredFormat: 'mp3_320' })).toEqual({
            minimumFreeBytes: '1300000000', evictionPolicy: 'lru', preferredProfile: 'mp3_320',
        });
    });

    it('空き容量は 0.1 GB に丸め、負や不正な値は 0、上限は 1024 GB にする', () => {
        expect(cachePolicyFromForm({ cachePolicy: 'mirror', minFreeSpaceGB: -3, preferredFormat: 'original' }).minimumFreeBytes).toBe('0');
        expect(cachePolicyFromForm({ cachePolicy: 'mirror', minFreeSpaceGB: Number.NaN, preferredFormat: 'original' }).minimumFreeBytes).toBe('0');
        expect(cachePolicyFromForm({ cachePolicy: 'mirror', minFreeSpaceGB: 5000, preferredFormat: 'original' }).minimumFreeBytes).toBe('1024000000000');
    });
});

describe('cacheFormFromPolicy', () => {
    it('manual はミラー、lru と leastPlayed は選択同期として読む', () => {
        expect(cacheFormFromPolicy({ minimumFreeBytes: '1300000000', evictionPolicy: 'manual', preferredProfile: 'original' }).cachePolicy).toBe('mirror');
        expect(cacheFormFromPolicy({ minimumFreeBytes: '1300000000', evictionPolicy: 'lru', preferredProfile: 'original' }).cachePolicy).toBe('selective');
        expect(cacheFormFromPolicy({ minimumFreeBytes: '1300000000', evictionPolicy: 'leastPlayed', preferredProfile: 'original' }).cachePolicy).toBe('selective');
    });

    it('バイト数を GB に戻し、読めない文字列は 0 GB、音質は mp3_320 以外を original にする', () => {
        expect(cacheFormFromPolicy({ minimumFreeBytes: '1300000000', evictionPolicy: 'lru', preferredProfile: 'mp3_320' })).toEqual({
            cachePolicy: 'selective', minFreeSpaceGB: 1.3, preferredFormat: 'mp3_320',
        });
        expect(cacheFormFromPolicy({ minimumFreeBytes: 'abc', evictionPolicy: 'manual', preferredProfile: 'aac_128' })).toEqual({
            cachePolicy: 'mirror', minFreeSpaceGB: 0, preferredFormat: 'original',
        });
    });

    it('GB から作ったフォームは、もう一度読むと同じ値に戻る', () => {
        const form = { cachePolicy: 'selective' as const, minFreeSpaceGB: 2.5, preferredFormat: 'mp3_320' as const };
        const back = cacheFormFromPolicy({ ...cachePolicyFromForm(form), preferredProfile: 'mp3_320' });
        expect(back).toEqual(form);
    });
});

describe('mergeSyncPeers', () => {
    it('syncPeer の役割を持つ端末は接続中かどうかを付けて先頭に並べ、候補のうち未ペアのものを後ろに足す', () => {
        const rows = mergeSyncPeers(
            [
                { deviceId: 'dev_new', displayName: '新しい端末', roles: ['syncPeer'] },
                { deviceId: 'dev_paired', displayName: '候補側の名前', roles: [] },
            ],
            [
                { deviceId: 'dev_paired', displayName: 'ペア済み', roles: ['syncPeer'], revokedAt: undefined },
                { deviceId: 'dev_host', displayName: 'ホスト', roles: ['host'] },
            ],
            new Set(['dev_paired']),
        );
        expect(rows).toEqual([
            { deviceId: 'dev_paired', displayName: 'ペア済み', isPaired: true, isOnline: true },
            { deviceId: 'dev_new', displayName: '新しい端末', isPaired: false, isOnline: false },
        ]);
    });

    it('解除済みの端末は一覧に出さず、表示名が空なら端末 ID を使う', () => {
        const rows = mergeSyncPeers(
            [],
            [
                { deviceId: 'dev_revoked', displayName: 'x', roles: ['syncPeer'], revokedAt: '2026-11-01T00:00:00Z' },
                { deviceId: 'dev_blank', displayName: '', roles: ['syncPeer'] },
            ],
        );
        expect(rows).toEqual([{ deviceId: 'dev_blank', displayName: 'dev_blank', isPaired: true, isOnline: false }]);
    });
});

describe('summariseSyncResults', () => {
    it('項目ごとの件数を合計し、最初の中断理由を取る', () => {
        expect(summariseSyncResults([
            { imported: 2, deferred: 1, rejected: 0 },
            { imported: 3, deferred: 0, rejected: 1, pauseReason: 'insufficientStorage' },
            { imported: 0, deferred: 0, rejected: 0, pauseReason: 'peerUnreachable' },
        ])).toEqual({ imported: 5, deferred: 1, rejected: 1, pauseReason: 'insufficientStorage' });
    });

    it('件数の表示は「取り込み・保留・拒否」を並べ、中断理由があれば括弧で添える', () => {
        expect(syncRunSummaryText({ imported: 4, deferred: 1, rejected: 0 })).toBe('取り込み 4件・保留 1件・拒否 0件');
        expect(syncRunSummaryText({ imported: 0, deferred: 0, rejected: 0, pauseReason: 'peerUnreachable' })).toBe(
            '取り込み 0件・保留 0件・拒否 0件（相手端末に接続できず中断しました）',
        );
    });

    it('既知の中断理由は日本語にし、未知の理由はそのまま出す', () => {
        expect(pauseReasonMessage('insufficientStorage')).toBe('空き容量が不足したため中断しました');
        expect(pauseReasonMessage('cancelled')).toBe('キャンセルされました');
        expect(pauseReasonMessage('somethingNew')).toBe('somethingNew');
    });
});

describe('syncProgressLine', () => {
    it('段階名・件数・バイト数の割合を一行にする', () => {
        expect(syncProgressLine({ stage: 'transferring', itemsDone: 2, itemsTotal: 5, bytesDone: '1572864', bytesTotal: '3145728' }))
            .toBe('転送中 2 / 5 曲 — 50% (1.5 MB / 3.0 MB)');
    });

    it('総数や総バイト数が無ければ、それらを出さない', () => {
        expect(syncProgressLine({ stage: 'preparing', itemsDone: 1 })).toBe('準備中 1 曲');
    });
});

describe('syncFailureMessage', () => {
    const failure = (code: string) => new ContractError({ code, message: 'english', retryable: false });

    it('取り消しは「取り消しました。」にする', () => {
        expect(syncFailureMessage(failure('cancelled'), 'runSync')).toBe('取り消しました。');
    });

    it('契約の失敗でない例外は、操作ごとの日本語の文にする', () => {
        expect(syncFailureMessage(new Error('boom'), 'runSync')).toBe('同期できませんでした。');
        expect(syncFailureMessage(new Error('boom'), 'discovery')).toBe('端末を探せませんでした。');
        expect(syncFailureMessage(new Error('boom'), 'cacheSave')).toBe('保存設定を保存できませんでした。');
    });

    it('相手に届かない失敗は、相手の端末に関係する操作で案内する', () => {
        expect(syncFailureMessage(failure('dependency_unavailable'), 'runSync')).toBe(
            '相手の端末につながりませんでした。同じネットワークにいて、相手の UX Music が起動しているか確かめてください。',
        );
        expect(syncFailureMessage(failure('dependency_unavailable'), 'discovery')).toBe(
            '端末を探せませんでした（dependency_unavailable）。少し待ってからもう一度お試しください。',
        );
    });

    it('ペアリングの失敗は、URI の期限切れや使用済みを案内する', () => {
        expect(syncFailureMessage(failure('not_found'), 'pairing')).toBe(
            'この URI は使えません。期限切れか、すでに使われています。相手の画面で新しい URI を出し直してください。',
        );
        expect(syncFailureMessage(failure('precondition_failed'), 'pairing')).toBe(
            '相手の端末を確かめられませんでした。相手の画面で新しい URI を出し直してください。',
        );
    });

    it('その他の失敗は、操作の文と未知のコードを括弧で添える', () => {
        expect(syncFailureMessage(failure('revision_conflict'), 'cacheSave')).toBe('設定がほかで変わりました。読み込み直しました。');
        expect(syncFailureMessage(failure('insufficient_storage'), 'runSync')).toBe('空き容量が足りないため止めました。');
        expect(syncFailureMessage(failure('internal_error'), 'revoke')).toBe('解除できませんでした（internal_error）。');
    });

    it('URI の形式が正しくないときの案内文を持つ', () => {
        expect(INVALID_PAIRING_URI_MESSAGE).toBe('URI の形式が正しくありません。相手の画面の「URI をコピー」で得た文字列を貼り付けてください。');
    });
});
