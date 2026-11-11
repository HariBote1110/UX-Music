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

## W2 の範囲（2026-11-12 の調査のあと）

- 契約と同じ method と path を持つ旧の route（`GET /v1/identity`・`POST /v1/pairing/redeem`）は、契約が先に受けるので、旧の handler には残りの method しか届かない。旧の handler と、旧 QR のための redeem の secret は消す。
- 契約にない旧の route（`/v1/pairing/start`・`/v1/pairing/confirm`・`/v1/sync/discover`・`/v1/sync/library/snapshot`・`/v1/sync/library/import`・`/v1/sync/assets/`）は、どの端末からも呼ばれていない。消す。
- mDNS の広告は、契約の探索が同じ service type を読むので残す。広告する role は、契約の `getIdentity` が返す role と同じにする（`LibraryHost` などをやめる）。旧の探索（`DiscoverMDNS` と dns-sd の代わりの実装）は消す。
- 遠くの曲の一覧（`sync-remote-catalog` の store）は、書く処理がもうない。読むだけの処理と、それに頼るキューの取得（`DownloadSyncTrack`）は W2b で消す。曲を相手から落とすのは契約の `downloadTracks` が受け持つ。
- 再生記録をすぐ相手に送る経路（`flushSyncPlayEventsToReachablePeers` と `/v1/sync/library/events`）は、この単位では残す。再生回数の扱いをユーザーに確かめている途中だからである。契約でつないだ相手は旧の端末記録を持たないので、この経路は実際には何も送らない。`runSync` は再生記録も運ぶ。
- CLI の `--sync-reset-test-data` は旧のデータを消すためだけにあるので、消す。

| 単位 | 内容 |
|---|---|
| W2a | 旧のペアリング・探索・転送・旧 QR・CLI の一つの動詞を消し、mDNS の role を直し、Wails の生成物を作り直す。 |
| W2b | 遠くの曲の一覧とキューの取得を消す。 |

## 実装と検証（2026-11-12）

- W1a（3b23fd27〜0a174d3d）：同期画面を契約へ移した。`parsePeerPairingUri` は Mac と同じく `v=2` だけを受け付ける（旧の `host=` 形式は pin を持たないため）。
- W1b（3c44241e〜6c83490e）：携帯とのペアリングの欄を契約へ移した。renderer に QR の部品がなかったので、Go に `EncodeQRCodeDataURL` を足した。LAN の状態の表示は `GetLANServerStatus` のまま残す。`getNetworkStatus` は待ち受け中かどうかと失敗の理由を返さないからである。
- W2a（f55e728d〜21eccd18）・W2b（89c6d6dc〜e49bb9f3）：旧 sync の Go を消した。mDNS で広告する role は、契約の identity と同じ `LocalIdentityRoles()`（いまは `host`）から取る。Wails の生成物を作り直した。`models.ts` の `class string` は、MTP の匿名 struct から生成器が作る。手で外している。
- 最後の検証：
  - Go：失敗は既知の 1 件だけ。
  - renderer：typecheck のエラー 0、テスト 515 件合格。
  - ハーネス：pass 113・fail 0、sync と pairing の検査 45 件はすべて合格。
  - Mac：1034 件合格。
- この Mac からは Windows 向けのビルドができない。cgo の USB・音声と、`instancelock` の `Flock` が Unix 専用だからである。どちらも今回は触っていない。
- 残るもの：
  - 再生記録をすぐ相手へ送る経路（`/v1/sync/library/events`）。
  - Mac の Swift に、もう届かない `sync-track-download` の解析と `syncSource*` の欄が残っている。
  - Windows の実機での確認：画面の見た目、ペアリング、取得。

- 同じファイル（`init-settings.ts`・`app_remote.go`）に触るので、W1a → W1b → W2 の順に一つずつ進める。
- 確認：renderer の `typecheck`・`lint`・`test`、Go のテスト、ハーネス。Windows の実機での確認はユーザーに残る。
