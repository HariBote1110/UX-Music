# UX Music API 再設計 — 確定方針（SSoT）

作成日: 2026-11-02。ブランチ: `feature/native-mac-bridge`（`main` 統合済み、`0b23daf2`）。

この文書が API 再設計の**唯一の正**である。詳細の根拠は同じフォルダの 3 文書にあり、本書と食い違う場合は本書を優先する。

| 文書 | 内容 |
|---|---|
| [inventory.md](inventory.md) | 現行 API の全数棚卸し（LAN 25 ルート、tvOS 3、App 公開メソッド 155、C ABI 14、イベント 44、名前付き DTO 82）。Sol（GPT-6.1 Sol high）作成 |
| [astra-proposal.md](astra-proposal.md) | 目標設計の原案（GPT-6 Astra high）。操作カタログ §4、エラー表 §7.1 などの詳細はここを参照 |
| [sol-review.md](sol-review.md) | 原案への反証レビュー（GPT-6.1 Sol xhigh）。引用 219 箇所の検証、306 項目中 70 項目の未対応、分割案 |

## 1. ユーザー決定事項（2026-11-02）

既存の決定（互換不要・単一バイナリ GUI/`--serve`・Go がロジックを所有・`deviceAuthTokens`＋Bearer・QR → `POST /v1/pairing/redeem`・YouTube は公式再生のみ・旧名称 `/wear` 等を復活させない）に加えて、今回次を決めた。

| 論点 | 決定 |
|---|---|
| 範囲 | LAN HTTP API とプロセス内 API（native bridge・Wails）の**両方**を、一つの契約で作り直す |
| 土台 | `main` と `feature/native-mac-bridge` を先に統合し、その上で作業する（統合済み） |
| Wails renderer | 新 API へ**移行する**（旧 API を残さない） |
| LAN の TLS | **必須**。自己署名証明書の SPKI fingerprint を QR で渡して固定する |
| オフライン | PC 不在の iPhone・Watch・TV は、**Go が事前に作ったキューの再生まで**（再生・曲送り・シャッフル/ループ切替・キュー内選択）。新規キュー作成と並べ替えは再接続後 |
| 既定権限 | ペアリングした端末には**すべて許可**（ライブラリ編集・YouTube 追加・プレイリスト編集を含む）。scope の仕組み自体は残し、PC 側で個別に絞れるようにする。`local`（設定・ファイル・MTP・終了）と `devices.manage` は端末へ渡さない |
| トークン期限 | **365 日＋自動更新**。失効は PC 側から即時 |

暫定（ユーザー未確認、原案の推奨に従う）: relay は 1 台を主な受信先とする同伴再生で、部屋間の厳密同期は約束しない。

### 1.1 契約確定案の簡素化（2026-11-02 ユーザー決定）

[contract-decisions.md](contract-decisions.md)（Astra による確定案）は網羅的だが、個人の LAN 内アプリには重い仕組みを含んでいた。次の 4 点を採用し、同文書の該当箇所を**この節で上書き**する。いずれも後から任意項目として足せ、公開契約を壊さない。

| 簡素化 | 上書きされる箇所 | 内容 |
|---|---|---|
| 署名をやめる | C02 の plan `signature`、C05 の `Provenance` と Ed25519、C01 の `ForwardedEngineReportBatch.originSignature` | ペア済み端末は TLS pin＋端末トークンで信頼する。`ownerDeviceId` / `originDeviceId` / `ownerRevision` / `originSequence` は記録し、owner だけが entity を書けるという権限検査は送信端末の identity で行う。中継は sync peer 同士で可とし、provenance は署名なしで記録する。plan の完全性は `manifestHash` と asset の sha256 で確かめる |
| TV はホスト経由のみ | C01 の `ReceiverControlGrant` / `createReceiverControlGrant`、TV の offlineExecuting 状態、TV 向け OfflinePlaybackPlan | TV は executor 専用。ほかの端末は常にホストの session を操作し、ホストが TV へ directive を送る。TV 本体の入力はホストへ転送する。ホスト不在時の TV は「接続なし」を表示し、キャッシュ済みの再生中の曲を最後まで鳴らすだけにする（TV はもともと現在の曲＋2 曲の先読みしか持たない: `UX-Music-TV/TVPrefetchPlanner.swift:3-11`）。オフライン plan と reconcile は iPhone と Watch だけが対象 |
| ペアリングを単純に | C04 の `awaitingApproval` / `pollToken` / `PairingRedemption.pendingApproval` / candidate の公開鍵による所持証明 / `approvePairingInvitation` / `rejectPairingInvitation` | ホスト（GUI か CLI）が作った invitation の QR かコードを端末が入力した時点で完了する。表示したことが承認であり、コードは公開 start の応答に含めない（現行の穴: `server/app_pairing.go:126`）。一回限り、QR は 5 分・コードは 2 分の期限、invitation あたり 5 回までの試行、送信元 IP ごとの rate limit、`replacementToken` を端末側で先に生成すること、secret の消費と登録を一括 commit すること、は残す。invitation の取消（local）は残す |
| キュー作成を単純に | C08 の `Selection` / `SelectionPageWrite` / `commitSelection`、replaceQueue の Job 化、C03 の directive の永続 outbox | `QueueReplace.source` は `CollectionRef{kind: album/playlist/recommendation/libraryQuery}` か、曲 ID の直接指定（最大 5000 件、`limits.maxInlineTrackIds` で広告）。replaceQueue は同期の command（5 秒）に戻す。並べ替え系（`setAlbumTrackOrder` など）も ID 配列を直接受ける。未 ack の directive は接続中の再送と session snapshot からの回復だけを保証し、ホスト再起動をまたがない（再起動後の session は interrupted で、明示的に再開する） |

この 4 点以外の contract-decisions.md の決定（イベント・保存項目の台帳、iPhone/Watch の offline plan と reconcile、Sync の owner 単一書込みと連続範囲 ack、MediaLease、Job、call class、session と engine の lifecycle、Settings の配置、cursor の検証）はそのまま採用する。

## 2. 採用する技術方針

原案（astra-proposal）を基本とし、レビュー（sol-review）の修正を取り込む。

### 2.1 骨格
- **契約の唯一の編集元は `api/openapi.yaml`（OpenAPI 3.0.3）**。Go は oapi-codegen、Swift は swift-openapi-generator（DTO のみ使う target と HTTP client target を分ける）、TS は openapi-typescript。**版と対応範囲は Phase 0 の実験で確定する**（現時点では未検証）。
- 拡張は `x-transports` / `x-scopes` / `x-capabilities` / `x-call-class` などの宣言的メタデータに限る。小さな `tools/apigen` は registry と bridge/Wails の wrapper 生成だけを担い、汎用スキーマコンパイラにしない。
- **明示的な operation registry** を作り、LAN・native bridge・Wails の三者がそこから同じ operationId を呼ぶ。reflection による App メソッドの全公開と、Wails の App 全体 bind は廃止する。Wails の bind は `Invoke` / `Subscribe` / `Unsubscribe` / `CancelRequest` だけにする。
- **`server/` の物理的な分解は初回の切替条件に含めない**。新しい transport は registry → Go application facade → 既存の Go 実装、という順に呼ぶ。DTO への変換は共通の境界一箇所に置く。package の移動は契約を変えずに後からできる。

### 2.2 意味の確定（後から変えると二度目の破壊になるもの）
- **ID**: wire 上は opaque string。既存のローカル曲 UUID と `dev_` DeviceId はそのまま使う。Album・Artist・Playlist・QueueEntry には永続 ID を新設する。全 ID を UUID v4 で振り直すことはしない。Revision・Sequence・ByteSize は decimal string、Cursor は opaque string とし、型を分ける。
- **Track に統一**し、`song` / `remoteSong` / `syncedTrack` を別 resource にしない。在り処は `TrackAvailability` で返し、UI にパスの形から判断させない。
- **エラー**: 失敗はすべて `FailureResponse{ApiError}` で返し、code の表は原案 §7.1 に従う。HTTP 200 の `ok:false`、平文のエラー、空配列による失敗の握り潰しは廃止する。
- **能力**: `getCapabilities` が operation ごとに `available` と `unavailableReason` を返す。ヘッドレスでは 409 `capability_unavailable` を返す。
- **再生の権威は Go**: session に `authorityDeviceId` / `targetDeviceId` / `engineInstanceId` / `authorityEpoch` を持たせる。Swift/TS は `PlaybackDirective` を実行して `EngineReport` を返すだけで、次の曲を自分で決めない。
- **オフライン**: Go が `OfflinePlaybackPlan`（`planId` / `planRevision` / `executionEpoch` / 遷移表）を配布し、Swift の汎用 executor がそれを実行する。再接続時は report の受理 → 権威の確定 → 新しい directive、の順に reconcile する。TV の receiver は、ホストがオンラインなら操作をホストの Go へ転送し、オフラインなら plan の範囲だけを処理する。
- **イベント**: 共通の `EventEnvelope` を LAN では SSE、bridge と Wails では callback で届ける。UI の無効化・進捗のレーンと、実行 directive のレーンは分ける。未 ack の directive は session snapshot から復元できるようにする。
- **長時間処理**: 共通の `Job` lifecycle に、操作ごとの型付き input/result を組み合わせる（CD の artworkWarning、metadata の libraryOnly なども保存する）。既存の runner は adapter で包む。
- **メディア**: `resolveMedia` で形式を合意し、不変 rendition を Range/ETag 付きで配る。`MediaLease`（5 分、更新可能）を使い、長期トークンを URL に載せない。TLS 下での標準は「固定した URLSession でダウンロードしてからローカルで再生」とし、AVPlayer の特殊 loader は後回しにする。Watch では resource loader を前提にしない。
- **Sync**: owner による単一書込み。owner・origin・中継 peer の三者を検証する。snapshot は checkpoint で固定し、delta・連続範囲の ack・tombstone の意味を初回で決める。
- **保存**: repository interface と atomic commit の意味（entity・change log・dedup receipt を一括で確定）を先に決める。中身を JSON の commit document にするか限定的な SQLite にするかは、Phase 1 で測定してから選ぶ。現行の `os.WriteFile` を個別に呼ぶ方式は残さない。
- **認証**: pairing はホストが開始して承認する invitation 方式とし、local の approve/reject と headless の CLI を用意する。トークンは 365 日、期限 30 日前から自動 rotation、失効は即時。

### 2.2a Phase 0 の結果による確定（2026-11-02）
判定の全体は [api_redesign_research/notes/phase0-verdict.md](../../api_redesign_research/notes/phase0-verdict.md)。
- 生成器: oapi-codegen v2.8.0、openapi-typescript 7.13.0、swift-openapi-generator 1.14.1（runtime 1.13.1、urlsession 1.3.2）。同じ OpenAPI 3.0.3 文書で、3 言語・4 OS の生成が通る。
- patch は **Set/Clear action 方式**（値の型ごとの `Set*` ＋共通の `ClearValue`、省略なら変更なし）。nullable 方式は Swift の生成型で null が失われるため採らない。
- 生成型は入力を検証しないため、Go の HTTP と registry の入口に OpenAPI による検証層を必ず置く。クライアントは tolerant reader とする（未知 field は無視、未知の kind や enum は検出して再取得）。
- TLS は ECDSA P-256 の自己署名、pin は SPKI SHA-256 の padding なし base64url。TLS 1.3＋h2/http1.1。Apple では pin した URLSession でダウンロードしてから再生する。AVPlayer への直接指定は不可と確認した。
- C ABI は非同期 invoke＋cancel＋soft timeout の shutdown barrier、時計は seqlock。
- 保存方式は **SQLite（modernc.org/sqlite、cgo 不要）** に決めた（Phase 1 P1-03 の測定）。JSON commit document は 10 万曲の commit p95 が 994 ms・追加 heap が 2.2 GiB で閾値を外れたため不採用。計測と引継ぎは [p1-03/](p1-03/BENCHMARK.md)。collection の配置は `internal/storage` で固定した。
- **Phase 1 完了（2026-11-03）**。成功応答は全 transport で `<OperationId>Response` envelope（`apiMajor`・`requestId`・`operation`・`result`・`snapshotCursor`・`eventWatermark`）に統一した。bridge/Wails の completion の `result` も同じ envelope である。envelope は apicore の一箇所で組み、watermark は handler の前、snapshotCursor は後に読む。組み込みと残りは [p1-10/INTEGRATION.md](p1-10/INTEGRATION.md)。
- **Phase 2 完了（2026-11-03）**。権威は `internal/playback` の一つの core に置き、next・shuffle・repeat・gain（`playback.NormalisationGainDb`）は Go が決める。媒体は `internal/media`（content-addressed asset、5 分の lease、Range）、offline は `internal/offline`（iPhone/Watch のみ、manifestHash と遷移表、三段階の reconcile）で扱う。完了条件のシナリオ（二重 next・古い report・target の切断・ホスト再起動・offline → online）は contracttest が LAN・IPC・bridge・Wails と Go の fake engine で検証する。ホストの音声 executor は製品では無効（HostPlayer=nil）で、旧 renderer から SetOnFinished を移す Phase 4/5 で有効にする。引継ぎは [p2-05/INTEGRATION.md](p2-05/INTEGRATION.md)。
- **Phase 3 完了（2026-11-04）**。旧機能すべてに型付き fixture か明示的な削除が対応した（strict ledger の GAP 0、143 operation をすべて呼出し）。新しい runtime は製品で組み立てているが、LAN・IPC・Wails・native の新経路はまだ配信していない。配信とクライアント移行は Phase 4 で行う。計画は [phase3-plan.md](phase3-plan.md)・[phase4-plan.md](phase4-plan.md)。

### 2.3 後回しにしてよいもの（同じ契約のまま）
`server/` の分割・全廃、SQLite への内部移行、rendition の事前生成、Sync scheduler と compaction の高度化、再開可能な Job の拡大、AVPlayer の custom loader、multiroom。

## 3. 進め方

| Phase | 内容 | 完了条件（抜粋） |
|---|---|---|
| **0 契約の穴埋め＋spike** | sol-review の 70 項目（イベント 50・保存項目 20 ほか）すべての扱いを決める。生成器・TLS・媒体経路・C ABI を小さな fixture で実験する | 306 項目の扱いがすべて決まっている。omitted/null/union/error の fixture が Go/Swift/TS で往復できる。macOS/iOS/watchOS/tvOS で型が compile できる。TV の pin＋relay、Watch の download-first、C の layout/取消の実験証拠がある |
| **1 共通境界と保存** | OpenAPI・registry・facade・principal・error・capability・Job/event の基本形。repository を atomic commit に変える | 三 transport の operation 集合が一致する。local 操作が LAN に出ない。crash 前後で commit が一貫している |
| **2 再生の縦切り** | listTracks → session → queue → directive → report → media → event を三 transport と offline plan で通す | 二重 next・古い report・target の切断・ホスト再起動・offline → online で状態と履歴が一致する |
| **3 全機能の契約化** | lyrics/playlist/metadata/settings、Job（scan/normalise/MTP/CD）、pairing/TLS、Sync | 旧機能すべてに型付き fixture か明示的な削除が対応している |
| **4 全クライアント移行** | Mac・iOS・Watch・TV・Wails・desktop peer・CLI | 選曲・next・gain・prefetch の判断が Swift/TS に残っていない |
| **5 一括切替と削除** | 旧 router・reflection・旧 DTO・非公式 YouTube 経路を削除し、データ変換を有効化する | 旧 route/method/event の使用がゼロ。複製データで移行リハーサル済み。実機確認済み |
| **6 内部改善** | §2.3 | 公開契約の破壊的 diff がゼロ |

作業の割り振り（既定）: 契約・Go の実装は Codex（GPT-6.1 Sol）、Swift・TS の UI 側は Claude サブエージェント、設計判断とレビューは親が担う。並列化はファイル所有で分け、生成物は契約担当だけが変更する。

## 4. 既知の別件
- ~~`TestLicenceListContainsAllLinkedModules` の失敗~~ → P1-10 で解消済み。
