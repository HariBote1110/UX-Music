import { describe, expect, it } from 'vitest';
import {
    describeLANServerStatus,
    formatSyncFreeSpaceSafetyStatus,
    normaliseSyncCachePolicy,
    normaliseSyncMinFreeSpaceGB,
    normaliseSyncPreferredFormat,
    syncCachePolicyOptions,
    syncPreferredFormatOptions,
} from './ux-sync-settings.js';

describe('normaliseSyncMinFreeSpaceGB', () => {
    it('keeps a positive GB threshold with one decimal place', () => {
        expect(normaliseSyncMinFreeSpaceGB('5.04')).toBe(5);
        expect(normaliseSyncMinFreeSpaceGB(5.06)).toBe(5.1);
    });

    it('treats empty or negative values as disabled', () => {
        expect(normaliseSyncMinFreeSpaceGB('')).toBe(0);
        expect(normaliseSyncMinFreeSpaceGB(-1)).toBe(0);
    });

    // 異常系: 数値化できない値や非有限値はしきい値無効として扱う
    it('treats unparsable, non-finite, and nullish thresholds as disabled', () => {
        expect(normaliseSyncMinFreeSpaceGB('abc')).toBe(0);
        expect(normaliseSyncMinFreeSpaceGB(Number.NaN)).toBe(0);
        expect(normaliseSyncMinFreeSpaceGB(Number.POSITIVE_INFINITY)).toBe(0);
        expect(normaliseSyncMinFreeSpaceGB(Number.NEGATIVE_INFINITY)).toBe(0);
        expect(normaliseSyncMinFreeSpaceGB(null)).toBe(0);
        expect(normaliseSyncMinFreeSpaceGB(undefined)).toBe(0);
        expect(normaliseSyncMinFreeSpaceGB({})).toBe(0);
        expect(normaliseSyncMinFreeSpaceGB(['5'])).toBe(5);
    });

    it('clamps oversized thresholds to 1024 GB', () => {
        expect(normaliseSyncMinFreeSpaceGB(99999)).toBe(1024);
        expect(normaliseSyncMinFreeSpaceGB('4096')).toBe(1024);
        expect(normaliseSyncMinFreeSpaceGB(1024.4)).toBe(1024);
    });
});

describe('formatSyncFreeSpaceSafetyStatus', () => {
    it('explains whether the free space safety stop is enabled', () => {
        expect(formatSyncFreeSpaceSafetyStatus(5)).toBe('空き容量が 5 GB 未満の場合は同期を停止します。');
        expect(formatSyncFreeSpaceSafetyStatus(0)).toBe('空き容量による同期停止は無効です。');
    });
});

describe('normaliseSyncCachePolicy', () => {
    it('keeps selective and defaults unknown values to mirror', () => {
        expect(normaliseSyncCachePolicy('selective')).toBe('selective');
        expect(normaliseSyncCachePolicy('mirror')).toBe('mirror');
        expect(normaliseSyncCachePolicy('')).toBe('mirror');
        expect(normaliseSyncCachePolicy('future')).toBe('mirror');
    });
});

describe('syncCachePolicyOptions', () => {
    it('offers mirror and selective cache policies for the storage tab', () => {
        expect(syncCachePolicyOptions()).toEqual([
            { value: 'mirror', label: '全曲ミラー' },
            { value: 'selective', label: '最近再生＋キュー先読み' },
        ]);
    });
});

describe('normaliseSyncPreferredFormat', () => {
    it('keeps mp3_320 and defaults unknown values to original', () => {
        expect(normaliseSyncPreferredFormat('mp3_320')).toBe('mp3_320');
        expect(normaliseSyncPreferredFormat('original')).toBe('original');
        expect(normaliseSyncPreferredFormat('')).toBe('original');
        expect(normaliseSyncPreferredFormat('future')).toBe('original');
    });
});

describe('syncPreferredFormatOptions', () => {
    it('offers original and MP3 320kbps for the storage tab', () => {
        expect(syncPreferredFormatOptions()).toEqual([
            { value: 'original', label: '原本' },
            { value: 'mp3_320', label: 'MP3 320kbps' },
        ]);
    });
});

describe('describeLANServerStatus', () => {
    it('returns nothing when the status could not be fetched', () => {
        expect(describeLANServerStatus(null)).toEqual({ kind: 'none', addressText: '', message: '', detail: '' });
        expect(describeLANServerStatus(undefined)).toEqual({ kind: 'none', addressText: '', message: '', detail: '' });
    });

    it('is quiet when listening on the preferred port without hopping', () => {
        const result = describeLANServerStatus({
            listening: true,
            port: 8765,
            preferredPort: 8765,
            hopped: false,
            error: '',
            address: '192.168.1.182:8765',
        });
        expect(result.kind).toBe('quiet');
        expect(result.addressText).toBe('192.168.1.182:8765');
        expect(result.message).toBe('');
    });

    it('shows a subtle info note with the actual port when the server hopped', () => {
        const result = describeLANServerStatus({
            listening: true,
            port: 8766,
            preferredPort: 8765,
            hopped: true,
            error: '',
            address: '192.168.1.182:8766',
        });
        expect(result.kind).toBe('info');
        expect(result.addressText).toBe('192.168.1.182:8766');
        expect(result.message).toBe('ポート 8765 は他のアプリが使用中のため、8766 で待ち受けています。ペア済みの端末は自動で再接続します。');
    });

    it('shows a clear warning with the raw error when the server could not bind any port', () => {
        const result = describeLANServerStatus({
            listening: false,
            port: 0,
            preferredPort: 8765,
            hopped: false,
            error: 'listen tcp :8765: bind: address already in use',
            address: '',
        });
        expect(result.kind).toBe('error');
        expect(result.message).toBe('LAN サーバーを起動できませんでした（ポート 8765〜8774 がすべて使用中）。iPhone・Apple Watch・TV から接続できません。ポートを使っている他のアプリを終了し、UX Music を再起動してください。');
        expect(result.detail).toBe('listen tcp :8765: bind: address already in use');
    });
});
