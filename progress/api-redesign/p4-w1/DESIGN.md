# P4-W1：Windows 版（Wails）の同期画面を契約へ移す（2026-11-12）

## わかったこと

- 同期画面の処理は `src/renderer/js/utils/init-settings.ts` にまとまっている。旧の App method は `src/renderer/js/core/bridge.ts` の包み（`discoverSyncDevices`・`listSyncDevices`・`startSyncPairing`・`confirmSyncPairing`・`pullSyncLibraryAssets`・`pushSyncLibraryAssets`・`downloadSyncTrack`）からだけ呼ばれる。
- renderer には契約を呼ぶ仕組みがすでにある。`src/renderer/js/core/api/contract.ts` の `getContractClient().invoke(operationId, request)` と、`events.ts` の `createEventClient`（`jobs` の topic を購読）。job の待ち方は `features/normalize-controller.ts` が手本になる。
- 使う九つの操作（`discoverDevices`・`pairPeer`・`runSync`・`getCache`・`setCachePolicy`・`revokeDevice`・`listDevices`・`getNetworkStatus`・`createPairingInvitation`）は、どれも `x-transports` に `wails` を持つ。
- 携帯とのペアリングの QR は旧の `GetPairingQRDataURL`・`GetPairingURL` を使い、旧形式の URI（pin なし）を出している。iOS と TV は v2 の URI とコード方式の session に移っているので、Windows とはいまペアリングできない。
- `ux-sync-auto-result` は聞く側だけで、出す側がない。
- 再生中に遠くの曲を落とす経路（`DownloadSyncTrack`・`sync-track-download`）は Go の中だけで使われ、renderer からは呼ばれていない。

## 決めたこと

- Mac（`p4-s1/DESIGN.md`）と同じ形にする。
  - ペアリング：相手の pairing URI を貼り付け、`hosts` を順に `pairPeer` で試す。旧の IP と 6 桁のコードの入力はなくす。
  - 探索：`discoverDevices` の候補と、`listDevices` で role に `syncPeer` を持つ端末を並べる。未ペアには URI を貼るよう案内する。
  - 同期：「取得」「送信」「両方」の三つの `runSync`。進み具合は `jobs.progress`、結果は `listJobItems` の `imported`・`deferred`・`rejected` と `pauseReason`。件数は「件」で出す。
  - 音質：`original` は `{format: "flac"}`、`mp3_320` は `{format: "mp3", bitrateKbps: 320}`。
  - 保存の設定：`getCache`・`setCachePolicy`。`mirror`↔`manual`、`selective`↔`lru`、GB↔byte。
  - 解除：`revokeDevice`。
  - 失敗は日本語の文で出す。
- 携帯とのペアリングの欄は `createPairingInvitation` に移す。
  - QR 方式：v2 の `pairingUri` を QR にし、「URI をコピー」を付ける。
  - コード方式：コードと確認の語句を出し、承認を待つ session を `listPairingSessions` で数秒ごとに読み、「承認」「拒否」を付ける（Mac の T7 と同じ）。
  - QR の画像は、renderer に QR の部品があればそれを使う。なければ、文字列を受けて画像の data URL を返すだけの Go の binding を一つ足す（状態を持たない表示の補助なので、契約の外に置いてよい）。
- `ux-sync-auto-result` の聞く側は消す。
- 旧 sync の Go は、renderer から呼ばれなくなったあとで消す。iOS・TV・Mac が使う経路と、契約の path と重なる経路は残す。再生中に遠くの曲を落とす経路は、契約の世界で届くかを調べてから決める。

## 単位

| 単位 | 内容 | 担当範囲 |
|---|---|---|
| W1a | 同期画面を契約へ移す。旧の包みと型宣言を外す。 | `src/renderer/**`（携帯とのペアリングの欄を除く） |
| W1b | 携帯とのペアリングの欄を契約へ移す（QR v2・URI のコピー・コード方式と承認）。 | `src/renderer/**`、QR の binding が要れば `server/` の一ファイル |
| W2 | 呼ばれなくなった旧 sync と旧 QR の Go を消す。 | `server/app_sync*.go`・`app_pairing.go`・`app_remote.go` の旧部分、`internal/uxsync`、Wails の生成物 |

- 同じファイル（`init-settings.ts`・`app_remote.go`）に触るので、W1a → W1b → W2 の順に一つずつ進める。
- 確認：renderer の `typecheck`・`lint`・`test`、Go のテスト、ハーネス。Windows の実機での確認はユーザーに残る。
