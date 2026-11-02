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
- `TestLicenceListContainsAllLinkedModules` が失敗する（go-taglib・wazero が `src/renderer/index.html` のライセンス一覧にない）。統合前の native ブランチから存在する問題で、Phase 1 までに直す。
