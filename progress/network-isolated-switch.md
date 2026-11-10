# ネットワーク隔離スイッチ（UXM_NETWORK_ISOLATED）

## Decision

- 環境変数 `UXM_NETWORK_ISOLATED=1` のときだけ有効（`0` や `true` は無効）。`--serve` と GUI の両起動経路で効く。
- 隔離中は次をすべて行わない。
  - LAN リスナーの待受（`StartLANServer` は bind せず、status は bind 失敗と同じ経路で `network isolated` を記録する）。
  - mDNS の広告（`startSyncMDNS`）と探索（`discoverDevices` が使う Discoverer シーム）。
  - ピアへの送受信（ペアリング・同期 runner・メディア取得のピアシームを不活性実装へ置換し、`dependency_unavailable` を返す）。
- ローカル IPC（`startLocalIPC`）と既存のローカル操作は従来どおり動く。
- 起動時ログは `[Serve] network isolated: LAN, mDNS and sync are disabled`。GUI 経路は同じ文言を `[LAN]` 接頭辞で出す。
- 隔離中は GUI の handoff 探査（LAN ポートへの probe と常駐インスタンスへの shutdown）も行わない。検証用コピーが常駐ホストに触れないようにするため。

ガードの配置は `server/network_isolated.go`（`networkIsolated`、`applyNetworkIsolation`、不活性ピア実装）と、既存の呼び出し点 4 か所（`StartLANServer`、`startSyncMDNS`、`startSyncAutoLoop`、`NewAPIRuntime`）。`internal/` は変更していない。

## Alternatives considered

- LAN の bind だけを止める案は不採用。mDNS 探索と、15 分周期の `runAuto`（`internal/phase3adapters/schedules.go:29`）によるピア接続が残るため。
- スケジューラ自体を止める案は不採用。`composition.Start` は `expireUploads` など端末内だけの処理も含むため。代わりにピアへ届くシームだけを差し替えた。
- `internal/` に分岐を入れる案は不採用。作業指示で禁止された範囲に当たるため、既存の Phase3 Options のフィールド差し替えで済ませた。
- 新しいエラーコードを作る案は不採用。既存の `dependency_unavailable` を再利用した。

## Constraints

- 隔離は「このプロセスのネットワーク入口」を塞ぐもの。MusicBrainz・VocaDB（`internal/discservice`）、公式 YouTube（`internal/officialyoutube`）、YouTube loudness（`internal/youtube`）への外部取得は対象外で、隔離しても動く。
- `startSyncAutoLoop` は呼び出し元がない（P4-B4 で起動を外した後の残骸）。ガードは防御的なもの。
- `getNetworkStatus` は隔離とは別件で、headless では `Network` 依存が未配線のため 503 相当の `dependency_unavailable` を返す。詳細は `progress/api-redesign/p4-v1/REPORT-d.md`。
