/* eslint-disable @typescript-eslint/no-explicit-any -- the contract doubles carry loosely typed request and response shapes */
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ContractError, type ContractClient } from '../core/api/contract.js';
import {
    createRemotePairingPanel,
    createRemotePairingService,
    type RemotePairingPanel,
    type RemotePairingState,
} from './remote-pairing-service.js';

const PAIRING_URI = 'uxmusic://pair?v=2&hosts=192.168.0.10&port=8765&invitation=inv_1&secret=sec_1&spki=' + 'a'.repeat(43);

type Reply = (operation: string, request: any) => unknown;

function fakeClient(reply: Reply) {
    const calls: Array<{ operation: string; request: any }> = [];
    const client = {
        async invoke(operation: string, request: any) {
            calls.push({ operation, request });
            const value = reply(operation, request);
            if (value instanceof Error) throw value;
            return value;
        },
        async cancel() {
            return true;
        },
    } as unknown as ContractClient;
    return { client, calls };
}

function invitation(overrides: Record<string, unknown> = {}) {
    return {
        invitationId: 'inv_1',
        revision: '1',
        mode: 'qr',
        state: 'awaitingCandidate',
        grantedScopes: [],
        issuerDeviceId: 'dev_host',
        expiresAt: new Date(Date.now() + 300_000).toISOString(),
        verificationPhrase: '2099 9012 1830',
        spkiFingerprint: 'a'.repeat(43),
        maxAttempts: 5,
        ttlSeconds: 300,
        pairingUri: PAIRING_URI,
        ...overrides,
    };
}

function sessionPage(items: unknown[]) {
    return { items, revision: '1', snapshotCursor: 'c', eventWatermark: '1' };
}

function waitingSession(id: string, name: string) {
    return { sessionId: id, state: 'awaitingCode', expiresAt: new Date(Date.now() + 120_000).toISOString(), candidate: { deviceId: 'dev_' + id, displayName: name, roles: ['syncPeer'] } };
}

interface Harness {
    panel: RemotePairingPanel;
    calls: Array<{ operation: string; request: any }>;
    encoded: string[];
    copied: string[];
    states: RemotePairingState[];
    setActive(active: boolean): void;
}

function harness(reply: Reply, options: { encodeFails?: boolean; copyFails?: boolean } = {}): Harness {
    const { client, calls } = fakeClient(reply);
    const encoded: string[] = [];
    const copied: string[] = [];
    const states: RemotePairingState[] = [];
    let active = true;
    const service = createRemotePairingService({
        client,
        encodeQRCode: async (text: string) => {
            encoded.push(text);
            if (options.encodeFails) throw new Error('encoder down');
            return `data:image/png;base64,${text.length}`;
        },
    });
    const panel = createRemotePairingPanel({
        service,
        isActive: () => active,
        onChange: state => states.push(state),
        copyText: async (text: string) => {
            if (options.copyFails) throw new Error('clipboard denied');
            copied.push(text);
        },
    });
    return { panel, calls, encoded, copied, states, setActive: value => { active = value; } };
}

function countOf(calls: Array<{ operation: string }>, operation: string): number {
    return calls.filter(call => call.operation === operation).length;
}

beforeEach(() => {
    vi.useFakeTimers({ now: new Date('2026-11-12T10:00:00Z') });
});

afterEach(() => {
    vi.useRealTimers();
});

describe('QR の招待', () => {
    it('QR 方式で招待を作り、返った URI を QR の画像にする', async () => {
        const h = harness((operation) => (operation === 'createPairingInvitation' ? invitation() : undefined));
        await h.panel.open();
        expect(h.calls[0]).toEqual({ operation: 'createPairingInvitation', request: { body: { mode: 'qr' } } });
        expect(h.encoded).toEqual([PAIRING_URI]);
        const state = h.panel.getState();
        expect(state.qrImage).toBe(`data:image/png;base64,${PAIRING_URI.length}`);
        expect(state.qrExpiry).toMatch(/^有効期限 \d{2}:\d{2} まで$/);
        expect(state.verificationPhrase).toBe('2099 9012 1830');
        expect(state.error).toBe('');
    });

    it('LAN が止まっていて URI がなければ、QR を作れないと出す', async () => {
        const h = harness((operation) => (operation === 'createPairingInvitation' ? invitation({ pairingUri: undefined }) : undefined));
        await h.panel.open();
        expect(h.encoded).toEqual([]);
        expect(h.panel.getState().qrImage).toBe('');
        expect(h.panel.getState().error).toBe('LAN サーバーが起動していないため QR を作れません。');
    });

    it('QR の画像づくりに失敗したら、その旨を出す', async () => {
        const h = harness((operation) => (operation === 'createPairingInvitation' ? invitation() : undefined), { encodeFails: true });
        await h.panel.open();
        expect(h.panel.getState().qrImage).toBe('');
        expect(h.panel.getState().error).toBe('QR の生成に失敗しました。');
    });

    it('期限が来たら、同じ方式で招待を作り直す', async () => {
        const h = harness((operation) => (operation === 'createPairingInvitation' ? invitation() : undefined));
        await h.panel.open();
        expect(countOf(h.calls, 'createPairingInvitation')).toBe(1);
        await vi.advanceTimersByTimeAsync(300_000);
        expect(countOf(h.calls, 'createPairingInvitation')).toBe(2);
        expect(h.calls[1].request).toEqual({ body: { mode: 'qr' } });
    });

    it('更新は、いまの方式で招待を作り直す', async () => {
        const h = harness((operation) => (operation === 'createPairingInvitation' ? invitation() : undefined));
        await h.panel.open();
        await h.panel.refresh();
        expect(countOf(h.calls, 'createPairingInvitation')).toBe(2);
        expect(h.calls[1].request).toEqual({ body: { mode: 'qr' } });
    });
});

describe('コード方式の招待と承認待ちの一覧', () => {
    /** Built per call, so its expiry is measured from the fake clock of the test that uses it. */
    const codeInvitation = () => invitation({ mode: 'code', code: '123456', pairingUri: undefined, ttlSeconds: 120, expiresAt: new Date(Date.now() + 120_000).toISOString() });

    it('コード方式で招待を作り、コードと確認の語句を出し、一覧を読む', async () => {
        const h = harness((operation) => {
            if (operation === 'createPairingInvitation') return codeInvitation();
            if (operation === 'listPairingSessions') return sessionPage([]);
            return undefined;
        });
        await h.panel.selectMode('code');
        expect(h.calls[0]).toEqual({ operation: 'createPairingInvitation', request: { body: { mode: 'code' } } });
        const state = h.panel.getState();
        expect(state.mode).toBe('code');
        expect(state.code).toBe('123456');
        expect(state.verificationPhrase).toBe('2099 9012 1830');
        expect(state.qrImage).toBe('');
        expect(countOf(h.calls, 'listPairingSessions')).toBe(1);
    });

    it('コード方式の間は 3 秒ごとに一覧を読み、QR に戻すと読むのを止める', async () => {
        const h = harness((operation) => {
            if (operation === 'createPairingInvitation') return codeInvitation();
            if (operation === 'listPairingSessions') return sessionPage([]);
            return undefined;
        });
        await h.panel.selectMode('code');
        expect(countOf(h.calls, 'listPairingSessions')).toBe(1);
        await vi.advanceTimersByTimeAsync(2999);
        expect(countOf(h.calls, 'listPairingSessions')).toBe(1);
        await vi.advanceTimersByTimeAsync(1);
        expect(countOf(h.calls, 'listPairingSessions')).toBe(2);
        await vi.advanceTimersByTimeAsync(6000);
        expect(countOf(h.calls, 'listPairingSessions')).toBe(4);
        await h.panel.selectMode('qr');
        const before = countOf(h.calls, 'listPairingSessions');
        await vi.advanceTimersByTimeAsync(9000);
        expect(countOf(h.calls, 'listPairingSessions')).toBe(before);
    });

    it('パネルが隠れたら、次の読み取りで止まり、再び開くまで読まない', async () => {
        const h = harness((operation) => {
            if (operation === 'createPairingInvitation') return codeInvitation();
            if (operation === 'listPairingSessions') return sessionPage([]);
            return undefined;
        });
        await h.panel.selectMode('code');
        h.setActive(false);
        await vi.advanceTimersByTimeAsync(3000);
        expect(countOf(h.calls, 'listPairingSessions')).toBe(1);
        h.setActive(true);
        await vi.advanceTimersByTimeAsync(9000);
        expect(countOf(h.calls, 'listPairingSessions')).toBe(1);
    });

    it('承認待ちの端末を行にし、承認すると承認済みの行に変え、一覧から消えても残す', async () => {
        let waiting = [waitingSession('s_1', 'iPhone')];
        const h = harness((operation) => {
            if (operation === 'createPairingInvitation') return codeInvitation();
            if (operation === 'listPairingSessions') return sessionPage(waiting);
            if (operation === 'approvePairingSession') return { sessionId: 's_1', state: 'approved', expiresAt: new Date(Date.now() + 120_000).toISOString() };
            return undefined;
        });
        await h.panel.selectMode('code');
        expect(h.panel.getState().sessionRows).toEqual([{ id: 's_1', deviceName: 'iPhone', phase: 'awaitingApproval' }]);

        await h.panel.approve('s_1');
        expect(h.calls.find(call => call.operation === 'approvePairingSession')).toEqual({ operation: 'approvePairingSession', request: { path: { id: 's_1' } } });
        expect(h.panel.getState().sessionRows).toEqual([{ id: 's_1', deviceName: 'iPhone', phase: 'approved' }]);

        waiting = [];
        await vi.advanceTimersByTimeAsync(3000);
        expect(h.panel.getState().sessionRows).toEqual([{ id: 's_1', deviceName: 'iPhone', phase: 'approved' }]);
    });

    it('拒否すると行が消え、rejectPairingSession を呼ぶ', async () => {
        const h = harness((operation) => {
            if (operation === 'createPairingInvitation') return codeInvitation();
            if (operation === 'listPairingSessions') return sessionPage([waitingSession('s_2', 'Pixel')]);
            if (operation === 'rejectPairingSession') return { sessionId: 's_2', state: 'cancelled', expiresAt: new Date(Date.now() + 120_000).toISOString() };
            return undefined;
        });
        await h.panel.selectMode('code');
        await h.panel.reject('s_2');
        expect(h.calls.find(call => call.operation === 'rejectPairingSession')).toEqual({ operation: 'rejectPairingSession', request: { path: { id: 's_2' } } });
        expect(h.panel.getState().sessionRows).toEqual([]);
    });

    it('承認に失敗したら、行は残し、日本語で理由を出す', async () => {
        const h = harness((operation) => {
            if (operation === 'createPairingInvitation') return codeInvitation();
            if (operation === 'listPairingSessions') return sessionPage([waitingSession('s_3', 'iPad')]);
            if (operation === 'approvePairingSession') return new ContractError({ code: 'not_found', message: 'gone', retryable: false });
            return undefined;
        });
        await h.panel.selectMode('code');
        await h.panel.approve('s_3');
        expect(h.panel.getState().sessionError).toBe('この確認は期限切れか、すでに処理されています。一覧を更新してください。');
        expect(h.panel.getState().sessionRows).toEqual([{ id: 's_3', deviceName: 'iPad', phase: 'awaitingApproval' }]);
    });

    it('一覧の読み取りに失敗したら、その旨を出す', async () => {
        const h = harness((operation) => {
            if (operation === 'createPairingInvitation') return codeInvitation();
            if (operation === 'listPairingSessions') return new Error('offline');
            return undefined;
        });
        await h.panel.selectMode('code');
        expect(h.panel.getState().sessionError).toBe('承認待ちの一覧を取得できませんでした。');
    });
});

describe('URI のコピー', () => {
    it('URI をコピーし、成功を出す', async () => {
        const h = harness((operation) => (operation === 'createPairingInvitation' ? invitation() : undefined));
        await h.panel.open();
        await h.panel.copyPairingUri();
        expect(h.copied).toEqual([PAIRING_URI]);
        expect(h.panel.getState().notice).toBe('URI をコピーしました。');
    });

    it('コピーできなければ、失敗を出す', async () => {
        const h = harness((operation) => (operation === 'createPairingInvitation' ? invitation() : undefined), { copyFails: true });
        await h.panel.open();
        await h.panel.copyPairingUri();
        expect(h.panel.getState().notice).toBe('URI をコピーできませんでした。');
    });
});
