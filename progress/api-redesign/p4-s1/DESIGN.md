# P4-S1：Mac の同期画面を契約へ移す（2026-11-11）

## わかったこと

- Mac の同期画面（`UXSyncSheet`・`SyncStore`）は、招待とコード方式の session だけ契約を使っている。探索・ペアリング・取得・送信・保存の設定は、まだ旧 channel を名前で呼んでいる。
- 旧と契約は一対一に対応しない。
  - 旧の「IP と 6 桁のコード」でのペアリングに当たる操作がない。`pairPeer` は `address`・`spkiFingerprint`・`invitationId`・`secret` の四つを必須にしている。
  - 探索の結果（`DeviceCandidate`）には address も pin もない。探索だけでは `pairPeer` を呼べない。
  - 1 曲だけの取得・送信がない。`runSync` は全体だけを扱う。
- Windows の Wails 版も、同じ旧 sync を呼んでいる。旧 sync を消すと、Windows の同期が止まる。
- `normaliseSyncBaseURL` は、外から来るペアリング要求（`server/app_pairing.go:114,175`）でも使われている。
- 呼ばれていないもの：`startSyncAutoLoop`・`AutoSyncPairedDevices`・`refreshLibraryAfterSync`・`RefreshSyncRemoteCatalog`・`PrefetchSyncTracks`・`internal/uxsync` の `PairingCode` と `NewPairingSession`。自動同期の通知（`ux-sync-auto-result`）は、実際には一度も出ていない。

## 決めたこと

- **ペアリングは pairing URI を使う。** 相手の Mac が QR 方式で出す `pairingUri`（`uxmusic://pair?v=2&…`）を貼り付けると、そこから `hosts`・`port`・`invitation`・`secret`・`spki` を取り出して `pairPeer` を呼ぶ。
  - `hosts` は順に試し、最初に成功したものを使う。
  - Mac のペアリング画面には「URI をコピー」を足す。
  - 旧の IP と 6 桁のコードの入力はなくす。
- **探索は見るだけにする。** `discoverDevices` の候補と `listDevices`（role に `syncPeer` を含むもの）を並べる。未ペアの端末には「相手の画面のペアリング URI を貼り付けてください」と出す。
- **同期は `runSync` にする。** 「取得」（pull）・「送信」（push）・「両方」（both）の三つにし、1 曲だけの取得・送信のボタンはなくす。
  - 進み具合は `jobs.progress`（`SyncTransferProgress`）で見る。終わったら `listJobItems` の `SyncTransferItemResult` を数え、`imported`・`deferred`・`rejected` を出す。
  - 転送の音質：`original` は `{format: "flac"}`、`mp3_320` は `{format: "mp3", bitrateKbps: 320}` にする。Go の `pushEncoding`（`internal/syncrunner/transcode.go`）は、mp3・aac 以外を原本のまま送るからである。既定の方針も `flac` を使っている。
- **保存の設定は `getCache`・`setCachePolicy` にする。** 一回の変換（`internal/migration/settings.go:115-117`）と同じ対応にする。
  - `mirror` は `manual`、`selective` は `lru`。
  - GB は byte に直す。
  - `preferredProfile` は `original`・`mp3_320` をそのまま使う。
- **端末の解除** は `revokeDevice` で行う。新しく足す。
- **旧 sync の Go はまだ消さない。** Windows の Wails 版が使っているからである。消すのは、呼ばれていないもの（上の一覧）と、Mac の `CoreClient` から旧の名前を外すことだけにする。
  - `normaliseSyncBaseURL` の http 受理も、外から来る要求と Wails のために残す。
  - 旧 sync をまとめて消すのは、Wails の同期画面を契約へ移すとき（別の単位）にする。
  - これで `p4-t1/DESIGN.md` の「移したあとでまとめて消す」を改める。
- 再生中に遠くの曲を落とす経路（`DownloadSyncTrack`・`sync-track-download`）は、キューの再生で使っているので、この単位では触らない。

## 単位

| 単位 | 内容 | 担当範囲 |
|---|---|---|
| S1（Mac） | 同期画面と `SyncStore` を契約へ移す。URI をコピーするボタン、`jobs.progress` を読む部品、旧の名前を外したことを確かめるテスト。 | `UX-Music-Mac/**` |
| S2（ハーネス） | `--serve` を二つ立てる。A が招待を作り、B が `pairPeer` と `runSync`（pull）を呼ぶ。曲が B に届くことを確かめる。 | `tools/e2everify/**` |
| S3（Go） | 呼ばれていない旧 sync を消す。 | `server/app_sync*.go`、`internal/uxsync/pairing*.go` |

- S1 と S2 は並べて進める。S3 は S1 のあとに進める。
