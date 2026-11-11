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
    - 改めた（2026-11-11、`p4-s1/DESIGN.md`）：Windows の Wails 版も旧 sync を使っているので、Mac を移した時点では、呼ばれていないものだけを消す。

- T3・T4（2c708756・378c177c）：iOS と TV は、pin を照合する `LANPinningDelegate` を共有し、LAN の通信をすべてそこに通す。QR v2 を読む。pin のない保存データは「再ペアリングが必要」にする。
  - iOS から TV の受信側（8766）へは平文のまま。これは TV の listener の単位で扱う。

## T6：コード方式のペアリング（2026-11-11）

- QR を読めない端末（TV）と、iPhone のコード入力では、`contract-decisions.md:210` に従う。両方の画面に確認用の語句を出し、ユーザーが一致を確かめてから pin を保存する。
- `verificationPhrase` は、いまは仮の値 `"UX Music"` になっている。次の導き方に決める。
  - SPKI pin を base64url から戻した 32 バイト（＝SPKI の SHA-256）の、先頭 6 バイトを big-endian の整数にする。
  - それを 10^12 で割った余りを 12 桁の 10 進数にし、0 で埋めて 4 桁ずつ空白で区切る（例：`0123 4567 8901`）。
  - Go と Swift が同じ式で計算する。人が見比べられる長さで、約 40 bit ある。
- 相手端末の流れ：
  1. 接続先に TLS でつなぎ、pin は照合しない。示された証明書の pin だけを取り出す。このとき secret も token も送らない。
  2. その pin から語句を計算して表示する。ユーザーが Mac の画面の語句と同じだと確かめる。
  3. 確かめたら pin を固定した session に切り替え、そこで初めて secret を送って redeem する。
  4. 一致しない、または取り消されたら、何も保存しない。
- Mac のペアリング画面は、コード方式ではコードと語句を出す。
- 実装（Go・Mac：ed2c9e2d〜125f4d54、iOS・TV：4431a963〜e1d0933c）。固定した pin `-zYmW…BwU` の語句は、Go と Swift のどちらでも `2099 9012 1830` になる。

## T7：コード方式は session の流れにそろえる（2026-11-11）

- 問題：`startPairingSession` は `invitationId` を必須にしているが、TV がそれを知る手段がない。iPhone のコード入力も、長い `<invitationId>.<secret>` を前提にしている。
- 決めたこと：`PairingSessionStart.invitationId` を省略可にする。
  - 省略したときは、まだ有効なコード方式の invitation が一つだけならそれに結びつける。
  - 一つもなければ `not_found`、二つ以上あれば `resource_busy` を返す。
  - コード（5 回まで・2 分）と、Mac での承認が要ることは変えない。
- 端末（iPhone のコード入力・TV）の流れ：
  1. pin を受け取って語句を出し、ユーザーが一致を確かめる。
  2. pin を固定した session で `startPairingSession` を呼ぶ（candidate と nonce を渡し、invitationId は省く）。
  3. Mac に出ているコードを入力させ、`confirmPairingSession` を呼ぶ。
  4. `resource_busy`（承認待ち）のあいだは「Mac で承認してください」と出し、2 秒ごとに試し直す。期限が切れたら打ち切る。
- Mac の流れ：
  1. コード方式の画面に、承認を待っている session を出す（端末名）。「承認」「拒否」で `approvePairingSession`・`rejectPairingSession` を呼ぶ。
  2. 一覧は `listPairingSessions` を数秒ごとに読む。
- `contract-decisions.md:210` の「code は local UI の承認済み invitation にだけ表示」は、ローカルの UI で作ったこと自体を承認とみなす。公開の start の応答には code を含めない。

## ユーザーに残るもの

- 実機（iPhone・TV）で QR からペアリングして、再生できること。
