// Windows 携帯とのペアリング panel: calls the contract pairing operations (createPairingInvitation,
// listPairingSessions, approvePairingSession, rejectPairingSession) and keeps the panel's state. The mapping lives in
// remote-pairing-contract.ts; the DOM is wired by init-settings.ts, which renders each state the panel reports.

import type { components } from '../../../../api/generated/ts/schema.js';
import type { ContractClient } from '../core/api/contract.js';
import {
    invitationRefreshDelayMs,
    invitationRequest,
    PAIRING_POLL_INTERVAL_MS,
    pairingExpiryText,
    pairingFailureMessage,
    pairingSessionRows,
    pairingSessionSnapshot,
    copyResultMessage,
    type PairingMode,
    type PairingSessionRow,
    type PairingSessionSnapshot,
} from './remote-pairing-contract.js';

type Schemas = components['schemas'];
export type PairingInvitation = Schemas['PairingInvitation'];
export type PairingSession = Schemas['PairingSession'];

const LIST_PAGE_LIMIT = 200;
const NO_LAN_QR_MESSAGE = 'LAN サーバーが起動していないため QR を作れません。';

export interface RemotePairingService {
    createInvitation(mode: PairingMode): Promise<PairingInvitation>;
    listSessions(): Promise<PairingSession[]>;
    approve(sessionId: string): Promise<PairingSession>;
    reject(sessionId: string): Promise<PairingSession>;
    /** The QR image (a PNG data URL) for a pairing URI. Served by Go, not by the contract. */
    qrDataURL(uri: string): Promise<string>;
}

export interface RemotePairingServiceDeps {
    client: ContractClient;
    encodeQRCode: (text: string) => Promise<string>;
}

export function createRemotePairingService({ client, encodeQRCode }: RemotePairingServiceDeps): RemotePairingService {
    async function listSessions(): Promise<PairingSession[]> {
        const sessions: PairingSession[] = [];
        let cursor: string | undefined;
        do {
            const page = await client.invoke('listPairingSessions', {
                query: { limit: LIST_PAGE_LIMIT, ...(cursor ? { cursor } : {}) },
            });
            sessions.push(...page.items);
            cursor = page.nextCursor;
        } while (cursor);
        return sessions;
    }

    return {
        createInvitation: async mode => client.invoke('createPairingInvitation', invitationRequest(mode)),
        listSessions,
        approve: async sessionId => client.invoke('approvePairingSession', { path: { id: sessionId } }),
        reject: async sessionId => client.invoke('rejectPairingSession', { path: { id: sessionId } }),
        qrDataURL: uri => encodeQRCode(uri),
    };
}

export interface RemotePairingState {
    mode: PairingMode;
    /** QR mode: the PNG data URL, empty until it is drawn. */
    qrImage: string;
    qrExpiry: string;
    pairingUri: string;
    /** Both modes: the phrase both screens must show before the pairing is trusted (the Mac shows it for QR too). */
    code: string;
    verificationPhrase: string;
    codeExpiry: string;
    sessionRows: PairingSessionRow[];
    /** A failure to issue the invitation or draw the QR. */
    error: string;
    /** A failure to read, approve or reject a code session. */
    sessionError: string;
    /** The result of 「URI をコピー」. */
    notice: string;
}

export interface RemotePairingPanelDeps {
    service: RemotePairingService;
    /** False once the pairing panel is hidden; polling and re-issuing stop then. */
    isActive: () => boolean;
    onChange: (state: RemotePairingState) => void;
    copyText: (text: string) => Promise<void>;
}

export interface RemotePairingPanel {
    /** Shows the panel: issues an invitation in the current mode. */
    open(): Promise<void>;
    selectMode(mode: PairingMode): Promise<void>;
    /** 「更新」: issues a fresh invitation in the current mode. */
    refresh(): Promise<void>;
    copyPairingUri(): Promise<void>;
    approve(sessionId: string): Promise<void>;
    reject(sessionId: string): Promise<void>;
    /** Stops the expiry timer and the code-session polling. */
    close(): void;
    getState(): RemotePairingState;
}

function initialState(): RemotePairingState {
    return {
        mode: 'qr',
        qrImage: '',
        qrExpiry: '',
        pairingUri: '',
        code: '',
        verificationPhrase: '',
        codeExpiry: '',
        sessionRows: [],
        error: '',
        sessionError: '',
        notice: '',
    };
}

export function createRemotePairingPanel({ service, isActive, onChange, copyText }: RemotePairingPanelDeps): RemotePairingPanel {
    let state = initialState();
    /** Bumped by every issue and by close, so a late answer for an earlier invitation is dropped. */
    let generation = 0;
    let expiryTimer: ReturnType<typeof setTimeout> | null = null;
    let pollTimer: ReturnType<typeof setInterval> | null = null;
    /** Bumped when polling stops, so a read that was in flight for an earlier start is dropped. */
    let pollEpoch = 0;
    let pollingEpoch: number | null = null;
    let waiting: PairingSessionSnapshot[] = [];
    let approved: PairingSessionRow[] = [];

    function publish(patch: Partial<RemotePairingState>): void {
        state = { ...state, ...patch };
        onChange(state);
    }

    /** Publishes the session rows derived from the latest read, with any session-list fields changed alongside. */
    function publishRows(patch: Partial<RemotePairingState> = {}): void {
        publish({ ...patch, sessionRows: pairingSessionRows(waiting, approved) });
    }

    function stopExpiry(): void {
        if (expiryTimer !== null) clearTimeout(expiryTimer);
        expiryTimer = null;
    }

    function stopPolling(): void {
        if (pollTimer !== null) clearInterval(pollTimer);
        pollTimer = null;
        pollEpoch += 1;
    }

    function scheduleExpiry(mode: PairingMode, expiresAt: string): void {
        stopExpiry();
        expiryTimer = setTimeout(() => {
            expiryTimer = null;
            if (!isActive()) return;
            void issue(mode);
        }, invitationRefreshDelayMs(expiresAt, Date.now()));
    }

    async function showQR(invitation: PairingInvitation, token: number): Promise<void> {
        const uri = invitation.pairingUri ?? '';
        publish({
            mode: 'qr',
            code: '',
            verificationPhrase: invitation.verificationPhrase,
            codeExpiry: '',
            pairingUri: uri,
            qrExpiry: pairingExpiryText(invitation.expiresAt, Date.now()),
            qrImage: '',
            error: uri ? '' : NO_LAN_QR_MESSAGE,
        });
        if (!uri) return;
        try {
            const image = await service.qrDataURL(uri);
            if (token !== generation) return;
            publish({ qrImage: image });
        } catch (error) {
            if (token !== generation) return;
            publish({ error: pairingFailureMessage(error, 'qr') });
        }
    }

    function showCode(invitation: PairingInvitation): void {
        publish({
            mode: 'code',
            qrImage: '',
            qrExpiry: '',
            pairingUri: '',
            code: invitation.code ?? '',
            verificationPhrase: invitation.verificationPhrase,
            codeExpiry: pairingExpiryText(invitation.expiresAt, Date.now()),
            error: '',
        });
    }

    async function issue(mode: PairingMode): Promise<void> {
        const token = ++generation;
        stopExpiry();
        try {
            const invitation = await service.createInvitation(mode);
            if (token !== generation) return;
            if (mode === 'qr') await showQR(invitation, token);
            else showCode(invitation);
            if (token !== generation) return;
            scheduleExpiry(mode, invitation.expiresAt);
        } catch (error) {
            if (token !== generation) return;
            publish({
                error: pairingFailureMessage(error, 'createInvitation'),
                qrImage: '',
                qrExpiry: '',
                pairingUri: '',
                code: '',
                verificationPhrase: '',
                codeExpiry: '',
            });
        }
    }

    /** One read of the sessions. Ignored when polling was stopped after it began. */
    async function pollOnce(): Promise<void> {
        const epoch = pollEpoch;
        if (pollingEpoch === epoch) return;
        pollingEpoch = epoch;
        try {
            const sessions = await service.listSessions();
            if (epoch !== pollEpoch) return;
            waiting = sessions.map(pairingSessionSnapshot);
            publishRows({ sessionError: '' });
        } catch (error) {
            if (epoch !== pollEpoch) return;
            publish({ sessionError: pairingFailureMessage(error, 'listSessions') });
        } finally {
            if (pollingEpoch === epoch) pollingEpoch = null;
        }
    }

    async function startPolling(): Promise<void> {
        stopPolling();
        const epoch = pollEpoch;
        await pollOnce();
        if (epoch !== pollEpoch) return;
        pollTimer = setInterval(() => {
            if (!isActive()) {
                stopPolling();
                return;
            }
            void pollOnce();
        }, PAIRING_POLL_INTERVAL_MS);
    }

    async function enter(mode: PairingMode): Promise<void> {
        stopPolling();
        publish({ notice: '', sessionError: '' });
        await issue(mode);
        if (mode === 'code') await startPolling();
    }

    return {
        open: () => enter(state.mode),
        selectMode: mode => enter(mode),
        refresh: () => issue(state.mode),
        async copyPairingUri() {
            const uri = state.pairingUri;
            if (!uri) return;
            try {
                await copyText(uri);
                publish({ notice: copyResultMessage(true) });
            } catch {
                publish({ notice: copyResultMessage(false) });
            }
        },
        async approve(sessionId) {
            try {
                const session = await service.approve(sessionId);
                const known = waiting.find(row => row.sessionId === sessionId);
                waiting = waiting.filter(row => row.sessionId !== sessionId);
                if (!approved.some(row => row.id === sessionId)) {
                    const name = known?.candidateName ?? pairingSessionSnapshot(session).candidateName;
                    approved = [...approved, { id: sessionId, deviceName: name, phase: 'approved' }];
                }
                publishRows({ sessionError: '' });
            } catch (error) {
                publish({ sessionError: pairingFailureMessage(error, 'approve') });
            }
        },
        async reject(sessionId) {
            try {
                await service.reject(sessionId);
                waiting = waiting.filter(row => row.sessionId !== sessionId);
                publishRows({ sessionError: '' });
            } catch (error) {
                publish({ sessionError: pairingFailureMessage(error, 'reject') });
            }
        },
        close() {
            generation += 1;
            stopExpiry();
            stopPolling();
        },
        getState: () => state,
    };
}
