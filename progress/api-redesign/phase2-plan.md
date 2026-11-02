# Phase 2 再生の縦切り — 作業単位（2026-11-03）

SSoT は [README.md](README.md)（§1.1 の簡素化が contract-decisions.md を上書きする）。この計画の対象は C01（TV はホスト経由のみ）・C02（iPhone/Watch の offline plan と reconcile）・C03（directive。ホスト再起動はまたがない）・C08（曲 ID の直接指定、最大 5000 件）・C09（MediaLease と Range）・C11（session・engine・target）・C12 の outputs である。

完了条件（README §3）: listTracks → session → queue → directive → report → media → event を三 transport と offline plan で通す。二重 next・古い report・target の切断・ホスト再起動・offline → online のどれでも、状態と履歴が一致する。Swift/TS の executor は Phase 4 で移行するので、Phase 2 では Go の fake engine で三 transport を検証する。

## 設計判断

- **権威は `internal/playback` の一つの core**。session・queue・directive・engine attach・target claim・report・observation を一つの package が持ち、repository に 1 要求 1 commit で確定する。facade は薄い adapter に留める。
- **ホストの音声出力も engine の一つとして扱う**。`server/` 内の host executor は directive を受けて `pkg/audio.Player` を操作し、EngineReport を返す。core から見ると TV や iPhone と同じ receiver であり、ホストの音声だけを特別扱いする経路は作らない。旧 `pkg/playqueue` と renderer の next 判断は Phase 5 で削除する。
- **next は Go が決める**。shuffle の順序は queue の置換時と shuffle 切替時に Go が固定する。shuffle を切り替えても現在の entry は維持する。repeat の off・all・one と曲末の処理も core が決める。次の曲は prepare directive で先読みさせる。
- **再生できない entry**（YouTube など、target が受けられない媒体）は next の際に飛ばし、observation は作らない。YouTube の公式再生は Phase 3 で扱う。
- **gain は Go が決める**。policy の `analysed` が有効なら、保存済みのラウドネスから gain を計算し、directive の processing に載せる。
- **ホスト再起動**: 開いている session は `interrupted` にし、`authorityEpoch` を 1 増やして bootEpoch を更新する。未 ack の directive は破棄する（§1.1）。自動では再開しない。
- **MediaLease はメモリに置く**。5 分の短期 lease なので、ホストが再起動したら端末は resolve し直す。rendition は元ファイルそのままとし、事前の変換はしない（§2.3）。
- **保存値はすべて契約の schema にする**。不足している x-internal schema は P2-00 で追加する。

## 単位とファイル所有

| 単位 | ラウンド | 所有 | 内容 |
|---|---|---|---|
| P2-00 契約追補 | 0 | `api/**`, `tools/**`（再生成）, `internal/storage` | 再生・媒体・offline の x-internal 保存 schema と collection |
| P2-01 再生 core | 1 | `internal/playback/**`, `internal/application/**`（Phase 2 の route と port） | session・queue・command・directive・ack・engine・claim・outputs・observation・history・再起動の fencing |
| P2-02 媒体 | 1 | `internal/media/**` | resolveMedia・lease（renew・失効）・readMedia/inspectMedia の Range/ETag/If-Range・apihttp の ByteSource/LeaseVerifier adapter |
| P2-03 offline | 2 | `internal/offline/**` | plan Job（manifest・transition のページ）・ack/activate/retire・reconcile（collecting → finalising → completed） |
| P2-04 host executor | 2 | `server/**` | hostAudio engine、APIRuntime への playback/media の組み込み、outputs の port |
| P2-05 統合と受入 | 3 | `server/**`（offline の組み込み）, `internal/contracttest/**` | 三 transport と fake engine で完了条件のシナリオを検証 |

受入テスト名（contract-decisions §3 による）: `TestDirectiveRecovery`, `TestSessionTargetLifecycle`, `TestLargeQueueSelection`（簡素化後の範囲）, `TestLeaseRangeResume`, `TestOfflineReconcileDurability`, `TestOfflinePlanOnly`, `TestOutputReadModelIsolation`。
