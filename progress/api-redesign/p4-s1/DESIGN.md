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

## 二台での検証で見つかったこと（2026-11-11）

- `pairPeer` でつないだ相手が `syncPeer` として記録されていなかった。両端で `syncPeer` を足して直した（2500c1a8・68881e84）。
- `runSync` の pull が `invalid_request` になる。原因は二つある。
  1. snapshot の取り込みが `ownerRevision` の `"0"` を拒む（`internal/syncprotocol/snapshot_import.go:111`）。一回の変換で作った album・artist は revision `"0"` のままで、契約の Revision も `0` を許している。
  2. 曲が入っている playlist を取り込めない。sync の payload が playlist の entries を運ばないので、`import.go:285-288` が deferred にし、snapshot 全体が `resync_required` になる。

### 決めたこと

- **snapshot では `ownerRevision` の `0` を許す。** snapshot はある時点の全体の状態で、「連続する revision」の検査は変更（change）に対するものだからである。変換したあと一度も書き換えていない entity は `0` のまま送られる。変更の取り込み（`import.go:86`）では、これまでどおり `0` を拒む。変更は revision を必ず進めるからである。
- **`SyncPlaylistPayload` に `entries`（`PlaylistEntry` の配列、position の順）を足す。**
  - `value.entryCount` と数が一致しなければ `invalid_request` にする。
  - 取り込みは、playlist とその entries を同じ commit で置き換える。entries が指す曲は、同じ snapshot か、受け手のライブラリにあればよい。どちらにもなければ、その playlist だけを deferred にする（snapshot 全体は止めない）。
  - entries は 5000 件（`MaxInlineTrackIds`）までにする。超える playlist は deferred にし、理由を item に残す。
  - 変更（change）の payload も同じ形にする。

### 実装（2026-11-11）

- revision 0：0cf75b0a・5042b4bc。playlist の entries：931ce485・e9d219d2・fe1cbc92。5000 件を超える playlist は snapshot と変更から外す：8819e232・31722041。
- 曲の追加・削除・並べ替えは、どれも playlist の record を保存するので、変更として相手に届く（回帰テスト `TestEntryOnlyEditsEmitPlaylistChanges`）。
- 二台での検証（シナリオ 85）は 4 項目とも合格した：違う pin は拒む・ペア成功・pull で 6 曲が届く・二度目は 0 件。
- 残る制限：5000 件を超える playlist は、相手に届かない。超えたあとの変更も届かない。取り込みで後回しにした playlist も、次の snapshot まで入らない。

## Mac アプリの中で契約の操作の半分以上が呼べなかった（2026-11-11）

- 原因：Swift の手書きの経路表（`UX-Music-Mac/Sources/Bridge/ContractRoutes.swift`）に、bridge の操作 146 件のうち 83 件がなかった。経路がない操作は `ContractError.unsupported` で落ちる。Go 側は、アプリの中でも全部の操作を受け付けていた。
  - 抜けていたもの：ペアリング・端末・同期・キャッシュ・MTP・CD・upload・relay・オフライン再生計画など。前の単位で入れた Mac の QR 表示（T2）も、実際のアプリの中では動いていなかった。
- 直したこと（e512bfd9〜bb03bd92）：83 件を経路表に足した。契約で bridge を持つ操作がすべて経路表にあることを、Swift のテストで確かめる。GUI の検査に `getCache` と `createPairingInvitation` を足した（25 件）。
- 教訓：ハーネスの第 1 層は IPC ソケットを通すので、Swift の経路表は通らない。アプリの中の経路は、第 2 層かこのテストでしか確かめられない。

## 画面と二台での確認で見つけて直したもの（2026-11-11）

- 検証のときの LAN：`UXM_LAN_LOOPBACK_ONLY=1` は `127.0.0.1:0`（OS が選ぶ port）で待ち受け、広告するアドレスも `127.0.0.1` だけにする（7491524a・493dbbf9）。初めは 127.0.0.1:8765 を取れてしまい、同じ Mac で動く本番のアプリの port と重なった。
- 端末の探索：LAN にいる旧版の UX Music は、契約にない role の名前（`LibraryHost` など）を mDNS で広告する。探索の job 全体が `invalid_request` で落ちていた。契約にない role は捨て、端末は候補に残す（33a5a83e）。広告する側の名前（`server/app_sync.go:626`）は、まだ変えていない。
- 取得の件数：`SyncTransferItemResult.imported` は曲の数ではなく、entity（曲・album・playlist・再生記録・削除）の数である。Mac の表示を「件」にした（37b035a5）。
- 中断の表示：送る側が一曲だけ音声を出せないと、その失敗が `peerUnreachable` の中断になっていた。その曲の拒否（`rejections[]`）として記録し、中断にしない（1eaeae7f）。相手との通信そのものの失敗は、これまでどおり中断にする。
- 同期画面の失敗は、日本語の文で出す（9ba3ffc9）。連携のページ（QR・承認）は、まだ英語の説明を出す。
- 最後の検証（0046b0fb）：
  - Go：失敗は既知の 1 件だけ。
  - ハーネス：150 操作のうち pass 113・fail 0、落ちた検査 0。sync と pairing の検査 45 件はすべて合格。
  - Mac：1034 件合格。GUI の検査：25 件合格。iOS と TV はビルドが通った。
- 実機に残るもの：Mac と Mac の LAN でのペアリングと取得。ドロップした曲が相手に届くか（画面での確認では、その曲の音声だけが届かなかった。原因は特定していない）。
