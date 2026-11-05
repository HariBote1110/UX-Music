import { beforeEach, describe, expect, it, vi } from 'vitest';

const mocks = vi.hoisted(() => ({
    listOutputs: vi.fn(),
    getView: vi.fn(() => null as { outputId: string | null } | null),
    setOutput: vi.fn(async () => undefined),
    setAudioOutput: vi.fn(async () => undefined),
    loadNormalizedSettings: vi.fn(),
    isWailsMode: vi.fn(() => true),
}));

vi.mock('../features/playback-session.js', () => ({
    getPlaybackSession: () => ({ listOutputs: mocks.listOutputs, setOutput: mocks.setOutput, getView: mocks.getView }),
}));
vi.mock('../features/playback-manager.js', () => ({ playSong: vi.fn() }));
vi.mock('../features/player.js', () => ({
    setAudioOutput: mocks.setAudioOutput,
    setVisualizerTarget: vi.fn(),
}));
vi.mock('../core/bridge.js', () => ({
    getWailsApp: vi.fn(() => ({})),
    isWailsMode: mocks.isWailsMode,
    musicApi: { saveSettings: vi.fn() },
}));
vi.mock('../core/settings-helpers.js', () => ({ loadNormalizedSettings: mocks.loadNormalizedSettings }));

const output = (overrides: Record<string, unknown>) => ({
    outputId: 'out_1', targetDeviceId: 'dev_host', displayName: 'Speakers', kind: 'hostAudio',
    isDefault: false, availability: 'available', capabilities: [], ...overrides,
});

beforeEach(async () => {
    vi.clearAllMocks();
    document.body.innerHTML = '<div id="device-popup" class="active"></div>';
    const { elements } = await import('../core/state.js');
    elements.devicePopup = document.getElementById('device-popup') as HTMLElement;
    mocks.loadNormalizedSettings.mockResolvedValue({});
});

describe('出力デバイス一覧は契約の listOutputs から出す', () => {
    it('Go が返した順に、利用可能な出力だけを並べ、既定には印を付ける', async () => {
        mocks.listOutputs.mockResolvedValue([
            output({ outputId: 'out_a', displayName: 'Speakers', isDefault: true }),
            output({ outputId: 'out_b', displayName: 'USB DAC' }),
            output({ outputId: 'out_c', displayName: 'Offline', availability: 'unavailable' }),
        ]);
        const { updateAudioDevices } = await import('./ui-manager.js');

        await updateAudioDevices();

        const items = [...document.querySelectorAll('.device-popup-item')] as HTMLElement[];
        expect(items.map((i) => i.textContent)).toEqual(['Speakers ★', 'USB DAC']);
        expect(items.map((i) => i.dataset.deviceId)).toEqual(['out_a', 'out_b']);
    });

    it('session が claim している outputId を選択中にし、保存済み設定は見ない', async () => {
        mocks.listOutputs.mockResolvedValue([output({ outputId: 'out_a', isDefault: true }), output({ outputId: 'out_b', displayName: 'USB DAC' })]);
        const { updateAudioDevices } = await import('./ui-manager.js');

        mocks.loadNormalizedSettings.mockResolvedValue({ audioOutputId: 'out_a' });
        mocks.getView.mockReturnValue({ outputId: 'out_b' });
        await updateAudioDevices();
        expect([...document.querySelectorAll('.device-popup-item.active')].map((i) => (i as HTMLElement).dataset.deviceId)).toEqual(['out_b']);
    });

    it('outputId が null（未 claim）なら選択中の印を付けない（保存済み設定や既定からの推測をしない）', async () => {
        mocks.listOutputs.mockResolvedValue([output({ outputId: 'out_a', isDefault: true }), output({ outputId: 'out_b', displayName: 'USB DAC' })]);
        mocks.loadNormalizedSettings.mockResolvedValue({ audioOutputId: 'out_b' });
        mocks.getView.mockReturnValue({ outputId: null });
        const { updateAudioDevices } = await import('./ui-manager.js');

        await updateAudioDevices();

        expect(document.querySelectorAll('.device-popup-item.active')).toHaveLength(0);
    });

    it('選択すると outputId をそのまま player.setAudioOutput へ渡す', async () => {
        mocks.listOutputs.mockResolvedValue([output({ outputId: 'out_b', displayName: 'USB DAC' })]);
        const { updateAudioDevices } = await import('./ui-manager.js');
        await updateAudioDevices();

        (document.querySelector('.device-popup-item') as HTMLElement).click();
        await Promise.resolve();

        expect(mocks.setAudioOutput).toHaveBeenCalledWith('out_b');
    });
});

describe('player.setAudioOutput', () => {
    it('Wails では setPlaybackOutput（session）へ送り、旧 AudioSetDevice は呼ばない', async () => {
        vi.resetModules();
        vi.doUnmock('../features/player.js');
        vi.doMock('../features/playback-session.js', () => ({ getPlaybackSession: () => ({ setOutput: mocks.setOutput, getView: () => null, refresh: async () => undefined }) }));
        const AudioSetDevice = vi.fn();
        (window as unknown as { go: unknown }).go = { server: { App: { AudioSetDevice } } };
        const { initPlayer, setAudioOutput } = await vi.importActual<typeof import('../features/player.js')>('../features/player.js');
        document.body.innerHTML = `
            <button id="play-pause-btn"></button><input id="progress-bar" /><input id="volume-slider" value="1" />
            <button id="volume-icon-btn"></button><button id="shuffle-btn"></button><button id="loop-btn"></button>
            <span id="current-time"></span><span id="total-duration"></span>
        `;
        const { initElements } = await import('../core/state.js');
        initElements();
        await initPlayer(null, { onNextSong: () => {}, onPrevSong: () => {} });

        await setAudioOutput('out_b');

        expect(mocks.setOutput).toHaveBeenCalledWith('out_b');
        expect(AudioSetDevice).not.toHaveBeenCalled();
        delete (window as unknown as { go?: unknown }).go;
    });
});
