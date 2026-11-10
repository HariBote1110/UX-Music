# P4-T1：LAN の TLS 化（2026-11-10）

## わかったこと

- LAN の listener（`server/app_remote.go:132-175` の `StartLANServer`、8765〜8774）は平文の HTTP で `srv.Serve` している。旧の route と新契約の `/v1` を同じ listener で配っている。
- TLS の部品はできているが、listener につながっていない。
  - 証明書と鍵は `internal/pairingservice/tls.go`（ECDSA P-256、自己署名、10 年）。証明書は `storage.TlsIdentity`、鍵は `<data>/secrets`。
  - pin は SPKI の SHA-256 を padding なし base64url にしたもの。`getNetworkStatus` と `createPairingInvitation` が返す。
  - `getNetworkStatus` は `tlsRequired: true` を返すが、実際は平文で、食い違っている。
- 期限切れのときは新しい鍵を作るので、pin が変わる。C04（`contract-decisions.md:218`）の「同じ key の更新は pin 維持」と合わない。
- 本番で使われていない identity の実装が `internal/apihttp/tls.go` にもう一つある。
- QR は `uxmusic://pair?host=&hosts=&port=&secret=` で、pin を持たない。iOS の parser は `invitation=` か `<id>.<secret>` を期待していて、噛み合っていない。
- クライアント（iOS・tvOS・Mac の同期設定）は `http://` 固定で、pin の保存も検証もない。Watch は iPhone 経由なので、LAN には直接つながない。
- 新契約の peer クライアント（`deviceservice`・`syncrunner`・`mediadownloads`）と検証ハーネスは、すでに https と pin を前提にしている。
- 平文を前提にした Go の呼び出し元：
  - handoff の probe（`server/app_handoff.go`、`http://127.0.0.1:<port>`）
  - 旧 sync（`server/app_sync.go:483-492`）
  - mDNS の発見側（`internal/uxsync/mdns.go`）
- tvOS の受信側（`TVRemoteControlServer.swift`、8766、平文 TCP）は別の listener で、この単位の対象ではない。

## 決めたこと

- **LAN は TLS だけにする。** 平文の listener は残さない（README の「LAN は TLS 必須」と C04 のとおり）。このブランチは未公開なので、移行期間の平文併用は作らない。
- 証明書の検証を全部止める方法（`InsecureSkipVerify`）は、どこにも使わない（`contract-decisions.md:487`）。
- identity は起動時に必ず用意する。listener を立てる前に `TLSIdentity` を呼ぶ。失敗したら LAN を立てず、原因を log に出す（IPC はそのまま動かす）。
- 期限が近づいた（または切れた）ときは、同じ鍵で証明書だけ作り直し、pin を保つ。鍵が読めないときだけ新しい鍵にする。これを issue として記録し、再ペアが要ることを示す。
- 同じマシンの handoff は LAN を通さず、IPC ソケット（`<data>/ipc/api.sock`、同一 UID）を使う。pin の問題がなくなり、LAN を止めた状態（`UXM_NETWORK_ISOLATED`）でも動く。
- QR の payload：`uxmusic://pair?v=2&hosts=<a,b>&port=<p>&invitation=<id>&secret=<s>&spki=<pin>`。
  - 旧の `host=` は読む側の互換のためだけに残す。
  - 生成は Go の一か所にまとめ、新契約の `createPairingInvitation` の結果から作る。
- Apple のクライアントは、pin を検証する `URLSessionDelegate` を一つ作り、LAN の通信をすべてそれに通す。
  - 保存する host には `spkiFingerprint` を持たせ、scheme は `https` に固定する。
  - pin がない古い保存データは「再ペアが必要」と表示する。
- mDNS の値だけで pin を更新しない（C04）。

## 単位

| 単位 | 内容 | 担当範囲 |
|---|---|---|
| T1-a（Go） | listener を `apiRuntime.TLSConfig` で TLS 化する。identity を起動時に用意する。pin を保つ更新にする。log を `[LAN] HTTPS server listening on :<port>` にし、ハーネスの正規表現も合わせる。受入：ハーネスの LAN 群（pairing・lan-parity・sync.lan-peer・platform.lan-upload-pair）が通る。平文で dial すると失敗する。 | `server/app_remote.go`、`internal/pairingservice/tls.go`、`tools/e2everify/scenarios/lan_helpers.go` |
| T1-b（Go） | handoff を IPC へ移す。 | `server/app_handoff*.go` |
| T1-c（Go） | 旧 sync と mDNS の発見側の http 呼び出しを調べる。新契約の経路（`syncrunner`）で置き換わるものは消す方針で一覧にし、必要なら https と pin に直す。 | 調査のあとに決める |
| T2（Go＋Mac） | v2 の QR payload を作り、Mac のペアリング画面に出す。 | `server/app_remote.go` の QR、Mac のペアリング表示 |
| T3（iOS） | pin を検証する session、保存 host の pin、QR v2 の parser、再ペアの表示。 | `UX-Music-Mobile/UX-Music-Mobile/**` |
| T4（tvOS） | T3 と同じ部品を TV の対 host 通信に使う。 | `UX-Music-Mobile/UX-Music-TV/**` |
| T5 | 本番で使われていない `internal/apihttp/tls.go` の identity を消す。 | `internal/apihttp/tls.go` とそのテスト |

- 進め方：T1-a → T1-b → T1-c → T2 → T3・T4 → T5。
- T3・T4 の確認はシミュレータで行う。実機でのペアリングはユーザーに残る。

## 実装で決めたこと（2026-11-11）

- 「`InsecureSkipVerify` を使わない」の意味は、証明書の検証を丸ごと止めないこと（`contract-decisions.md` の TLS spike の行「証明書検証全disableは不採用」）。自己署名証明書を pin で確かめるときは、Go の標準の検証を止めて `VerifyConnection` で SPKI pin を照合するほかない。peer クライアント（`deviceservice`・`syncrunner`・`mediadownloads`）のこの組み合わせは許す。pin の照合を伴わない使い方は許さない。
- LAN に登録していない操作（`x-transports` に `lan` がないもの。例：`listDevices`）を LAN から呼んだときは、`not_found`（404）の FailureResponse を返す。LAN から見れば、その操作は存在しないからである。apihttp の未登録 path の扱いと揃えた（`server/lan_routing.go`）。
- handoff は IPC を使う（`server/app_handoff.go`）。引き継いでよいかの判定は、instance lock の持ち主（`serve`・`headless`）で行う。契約の identity は process の mode を返さないからである。Startup で行う IPC の probe は、lock を経由した引き継ぎの念のための確認として残す。

- T1-c（268dca12・d716196c）：旧 sync と mDNS の候補 URL は https だけになった。
  - 旧 sync の端末記録には pin がないので、pin を照合する client は作っていない。システムのルート証明書で検証するので、自己署名の peer には失敗する（安全な側に倒れる）。
  - 旧 sync（`StartSyncPairing`・`DiscoverSyncDevices`・`Pull/PushSyncLibraryAssets` など）は、Mac の `CoreClient.swift` がまだ名前で呼んでいる。Mac の同期画面を契約の `pairPeer`・`discoverDevices`・`runSync` に移すまで、Mac から LAN への同期は動かない。移したあとで、旧 sync・`normaliseSyncBaseURL` の http 受理・呼ばれていない `startSyncAutoLoop` をまとめて消す。

## ユーザーに残るもの

- 実機（iPhone・TV）で QR からペアリングして、再生できること。
