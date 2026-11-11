export function normaliseSyncMinFreeSpaceGB(raw: unknown): number {
    const value = typeof raw === 'number' ? raw : Number(raw);
    if (!Number.isFinite(value) || value <= 0) {
        return 0;
    }
    return Math.min(1024, Math.round(value * 10) / 10);
}

export function formatSyncFreeSpaceSafetyStatus(minFreeSpaceGB: number): string {
    const value = normaliseSyncMinFreeSpaceGB(minFreeSpaceGB);
    return value > 0
        ? `空き容量が ${value} GB 未満の場合は同期を停止します。`
        : '空き容量による同期停止は無効です。';
}

export function normaliseSyncCachePolicy(raw: unknown): 'mirror' | 'selective' {
    return raw === 'selective' ? 'selective' : 'mirror';
}

export function normaliseSyncPreferredFormat(raw: unknown): 'original' | 'mp3_320' {
    return raw === 'mp3_320' ? 'mp3_320' : 'original';
}

export function syncCachePolicyOptions(): Array<{ value: 'mirror' | 'selective'; label: string }> {
    return [
        { value: 'mirror', label: '全曲ミラー' },
        { value: 'selective', label: '最近再生＋キュー先読み' },
    ];
}

export function syncPreferredFormatOptions(): Array<{ value: 'original' | 'mp3_320'; label: string }> {
    return [
        { value: 'original', label: '原本' },
        { value: 'mp3_320', label: 'MP3 320kbps' },
    ];
}

export function syncTransferEncodingOptions(): Array<{ value: string; label: string }> {
    return [
        { value: 'original', label: '原本のまま' },
        { value: 'mp3_320', label: 'MP3 320kbps' },
    ];
}

export interface LANServerStatus {
    listening: boolean;
    port: number;
    preferredPort: number;
    hopped: boolean;
    error: string;
    address: string;
}

/**
 * LAN サーバーの待ち受け状態を、設定画面に表示するためのビューモデルへ変換する。
 * `kind` によって呼び出し側は表示すべき要素と ARIA ロールを切り替える:
 *   - 'quiet': 通常どおり待ち受け中（ポートホップなし）。警告なしでアドレスのみ表示。
 *   - 'info' : 待ち受け中だが既定ポートが使用中でホップした。role="status" の控えめな注記を添える。
 *   - 'error': どのポートでも待ち受けできなかった。role="alert" の警告バナーを表示する。
 *   - 'none' : 状態を取得できなかった（ブラウザ開発モードでバインド未注入など）。何も表示しない。
 */
export function describeLANServerStatus(status: LANServerStatus | null | undefined): {
    kind: 'none' | 'quiet' | 'info' | 'error';
    addressText: string;
    message: string;
    detail: string;
} {
    if (!status) {
        return { kind: 'none', addressText: '', message: '', detail: '' };
    }
    if (!status.listening) {
        return {
            kind: 'error',
            addressText: '',
            message: `LAN サーバーを起動できませんでした（ポート ${status.preferredPort}〜${status.preferredPort + 9} がすべて使用中）。iPhone・Apple Watch・TV から接続できません。ポートを使っている他のアプリを終了し、UX Music を再起動してください。`,
            detail: status.error ?? '',
        };
    }
    if (status.hopped) {
        return {
            kind: 'info',
            addressText: status.address ?? '',
            message: `ポート ${status.preferredPort} は他のアプリが使用中のため、${status.port} で待ち受けています。ペア済みの端末は自動で再接続します。`,
            detail: '',
        };
    }
    return { kind: 'quiet', addressText: status.address ?? '', message: '', detail: '' };
}
