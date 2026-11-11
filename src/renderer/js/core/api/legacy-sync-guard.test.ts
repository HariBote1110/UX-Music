import { readdirSync, readFileSync, statSync } from 'node:fs';
import { join, relative, resolve } from 'node:path';
import { describe, expect, it } from 'vitest';

/**
 * Windows 版の同期画面と携帯とのペアリングの欄は契約（contract）の操作へ移した。旧 Wails の sync メソッド・
 * 旧イベント名・旧 QR の binding が renderer に戻ってこないことを確かめる。テストファイルと生成物は対象外。
 */
const FORBIDDEN = [
    'DiscoverSyncDevices',
    'ListSyncDevices',
    'StartSyncPairing',
    'ConfirmSyncPairing',
    'PullSyncLibraryAssets',
    'PushSyncLibraryAssets',
    'DownloadSyncTrack',
    'ux-sync-transfer-progress',
    'ux-sync-auto-result',
    'GetPairingQRDataURL',
    'GetPairingURL',
];

// vitest runs from src/renderer (npm run test there), so the renderer root is the working directory.
const RENDERER_ROOT = resolve(process.cwd());
const JS_ROOT = join(RENDERER_ROOT, 'js');

function sourceFiles(dir: string): string[] {
    return readdirSync(dir).flatMap((name) => {
        const path = join(dir, name);
        if (statSync(path).isDirectory()) return name === 'wailsjs' ? [] : sourceFiles(path);
        return /\.(ts|js)$/.test(name) && !/\.test\.(ts|js)$/.test(name) ? [path] : [];
    });
}

describe('旧 UX Sync の Wails binding は生成物にも残らない', () => {
    const bindingFiles = [
        join(RENDERER_ROOT, 'wailsjs', 'go', 'server', 'App.js'),
        join(RENDERER_ROOT, 'wailsjs', 'go', 'server', 'App.d.ts'),
    ];

    it('ListSyncDevices の binding を生成していない', () => {
        const hits = bindingFiles
            .filter((file) => readFileSync(file, 'utf8').includes('ListSyncDevices'))
            .map((file) => relative(RENDERER_ROOT, file));
        expect(hits).toEqual([]);
    });
});

describe('旧 UX Sync の Wails メソッドとイベントは renderer に残らない', () => {
    const files = [
        ...sourceFiles(JS_ROOT),
        join(RENDERER_ROOT, 'global.d.ts'),
        join(RENDERER_ROOT, 'index.html'),
    ];

    it('対象のファイルを読めている', () => {
        expect(files.length).toBeGreaterThan(10);
    });

    for (const name of FORBIDDEN) {
        it(`${name} を参照していない`, () => {
            const hits = files
                .filter((file) => readFileSync(file, 'utf8').includes(name))
                .map((file) => relative(RENDERER_ROOT, file));
            expect(hits).toEqual([]);
        });
    }
});
