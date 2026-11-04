import { beforeAll, afterEach, describe, expect, it, vi } from 'vitest';

beforeAll(() => {
    (window as unknown as { electronAPI: unknown }).electronAPI = {
        CHANNELS: { SEND: {}, ON: {}, INVOKE: {} },
        send: () => {},
        invoke: () => Promise.resolve(null),
        on: () => {},
        removeListener: () => {},
        removeAllListeners: () => {},
    };
});

afterEach(() => {
    delete (window as unknown as { go?: unknown }).go;
});

describe('reportEmbedPlaybackState', () => {
    it('reports the embed player state to Go through the embed session (reportEmbedEngine), not the legacy binding', async () => {
        const ReportEmbedPlaybackState = vi.fn().mockResolvedValue(undefined);
        (window as unknown as { go: unknown }).go = { server: { App: { ReportEmbedPlaybackState } } };
        const report = vi.fn(async () => true);

        const { reportEmbedPlaybackState } = await import('./player.js');
        const { setActiveEmbed } = await import('./embed-session.js');
        setActiveEmbed({ report } as never);
        reportEmbedPlaybackState(42.5, 210, true);
        reportEmbedPlaybackState(43, 210, false);
        setActiveEmbed(null);

        expect(report).toHaveBeenNthCalledWith(1, 'position', { positionSeconds: 42.5 });
        expect(report).toHaveBeenNthCalledWith(2, 'paused', { positionSeconds: 43 });
        expect(ReportEmbedPlaybackState).not.toHaveBeenCalled();
    });

    it('does nothing when no embed session is active', async () => {
        vi.resetModules();
        delete (window as unknown as { go?: unknown }).go;

        const { reportEmbedPlaybackState } = await import('./player.js');
        expect(() => reportEmbedPlaybackState(1, 2, true)).not.toThrow();
    });
});
