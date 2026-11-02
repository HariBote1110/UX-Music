# UX Music API 全面再設計案

作成日: 2026-11-02。対象: `feature/native-mac-bridge` の統合済み作業ツリー。コードを根拠とする設計提案であり、実装済み仕様ではない。既存ドキュメントの記述を現状の証拠として用いていない。今回の成果物はこの文書だけであり、ソース変更、生成、ビルド、実機試験、外部ネットワークによるツール調査は実施していない。

**採用する設計:** Go の application services がすべての業務判断を所有し、LAN HTTP・native bridge・Wails は同じ型付き操作を呼ぶ。契約の唯一の編集元は **OpenAPI 3.0.3**。単一バイナリの GUI / `--serve` を維持する。未公開の現行 API は一括置換し、互換経路・旧名称・移行 shim を残さない。バイナリ転送とリアルタイム音声だけは JSON RPC に載せず、共通の media descriptor と専用 byte transport を使う。

## 1. 現状診断

以下の「問題」はコードから確認した構造であり、計測していない速度低下、データ消失、攻撃成功を断定するものではない。

| 現状の根拠 | 診断と設計への帰結 |
|---|---|
| `server/app_remote.go:173-198`、`internal/nativebridge/dispatcher.go:27-48`、`cmd/uxcore/main.go:228`、`server/app_native_adapter.go:8` | LAN は手書きルート、bridge は lifecycle 3 メソッド以外の App exported method を reflection 公開する。意図しない公開の防止と transport 間の同一性を、明示的 operation registry に置き換える。 |
| `server/app_remote.go:256-290`、`server/native_ui_api.go:11-32`、`server/app_sync_assets.go:136-154` | LAN の曲、native の統合曲、Sync 曲がそれぞれ map を加工し、`artworkId` / `syncArtwork` / `syncAvailability` などを別々に構築する。ひとつの `Track` と `TrackAvailability` を使う。 |
| `server/app_queue.go:141-170`、`server/app_remote_queue.go:10-46`、`UX-Music-Mobile/UX-Music-Mobile/Models/Song.swift:12-46` | キューの `active` と `available`、パスの有無、`albumartist`、`type` の別名変換など、同概念の形が揃っていない。wire name は lowerCamelCase、ID と状態語彙を固定する。 |
| `server/app_remote.go:547-605,612-639`、`src/renderer/js/features/playback-manager.ts:295-398,446-479,554-655` | Go キューの有効状態により renderer に next/prev・再生を委譲する。TS にシャッフル、再生経路、解析待ちが残る。Go の Playback service だけが遷移を決める。 |
| `server/app_queue.go:193-215,223-229`、`src/renderer/js/features/playback-gain.ts:39-85`、`UX-Music-Mobile/UX-Music-TV/TVPrefetchPlanner.swift:11-14`、`UX-Music-Mobile/UX-Music-TV/TVPlaylistQueueBuilder.swift:16-23`、`UX-Music-Mobile/UX-Music-Mobile/Models/Song.swift:96-108` | gain、先読み、playlist 解決、再生可能性を複数言語が判断する。Go が `PlaybackPlan` / `TransferPlan` / `availableActions` を返し、UI はその結果を描画する。 |
| `server/app_apierror.go:37-92`、`server/app_sync_assets.go:113-121,247-263`、`server/app_remote.go:645-649`、`internal/nativebridge/envelope.go:5-21`、`internal/nativebridge/dispatcher.go:90-103` | JSON error、plain text HTTP error、HTTP 200 の `ok:false`、bridge の汎用 `method_error` が混在する。ドメイン error code と共通 envelope を採用する。 |
| `server/app_remote.go:247-253`、`server/app_remote_lyrics_playlists.go:53-65`、`server/song_lyrics.go:55-63` | 読取失敗が空のライブラリになり、曲なしと歌詞なしも同じ形になる場合がある。空・不存在・障害を区別する。 |
| `server/app_apierror.go:97-146,159-178` | 認証は端末 token 一致までで操作別 scope 判定がない。media は長期 token の query 渡しを許す。共通 principal / scope 判定と限定 media lease が必要。 |
| `server/app_pairing.go:92-130,148-191`、`server/app_apierror.go:119-123` | 公開 pairing start が code を返し、その session/code の confirm で token を発行する。別途ホスト承認を必須とする状態遷移がこの経路にはない。新 flow はホスト開始の承認済み invitation を必須とする。 |
| `UX-Music-Mobile/UX-Music-TV/TVRemoteControlServer.swift:34-53` | TV receiver は TCP で listen し、独自 control token を mDNS TXT に入れる。発見と信頼確立を分離し、TV も同じ pairing 契約へ移す。 |
| `server/app_remote.go:135-150`、`server/app_apierror.go:137-146` | LAN は `Serve(listener)` で平文 HTTP を提供し Bearer を受け取る。LAN TLS と端末 pinning を採用する。 |
| `internal/store/store.go:23-55,77-109`、`server/app_settings.go:19-43`、`server/app_apierror.go:164-175` | Store の単一 mutex 内に JSON decode/encode とディスク I/O があり、cache の map をそのまま返す。認証もこの Store を読む。これは制御 API の競合・所有権リスクであり、immutable read model と transaction repository に分ける。 |
| `pkg/audio/player.go:1492-1536`、`cmd/uxcore/main.go:416-447`、`server/app_remote.go:458-503` | 音声 snapshot は既に atomic 読取であり「全部 mutex 待ち」ではない。一方 LAN state は音声、queue、media mutex、relay、embed を別々に読むため、全体の同世代性は保証されない。既存の高速経路を維持しつつ session revision を統合する。 |
| `server/app_remote_relay.go:213-239` | 任意の 4096 byte 読取単位を配布し、遅い subscriber はその chunk を無通知で失う。ADTS frame 境界を保ち、遅延限界を超えた receiver は明示的に再接続する。 |
| `UX-Music-Mac/Sources/Bridge/UXCore.swift:90-120`、`cmd/uxcore/main.go:332-362` | Swift cancellation は continuation を消すだけで Go 処理は継続し、async 呼出しごとに goroutine を起動する。request cancellation、実行枠上限、永続 job の区別を導入する。 |
| `server/app_sync.go:31-38,494-532`、`server/app_sync_assets.go:46-51,113-154` | `/sync/library/events` は再生履歴 POST でありライブラリ変更の pull feed ではない。snapshot は全件かつ整合 checkpoint を持たない。永続変更ログと snapshot watermark を新設する。 |
| `server/app_remote.go:368-391`、`server/app_remote_stream.go:26-42` | file endpoint が完成 m4a、original、非 seekable ADTS を提供し、変換失敗時に original へ暗黙 fallback する。表現選択と生成を分離し、応答 format を保証する。 |
| `server/app_youtube.go:107-136,288-300`、`server/app_queue.go:208-215` | 非公式 download / direct stream 分岐が残る。公式再生のみという決定に従って削除する。 |
| `server/app_normalize.go:143-183`、`server/app_cdrip.go:68-110,172-185` | 正規化は開始 void＋名前別イベント、CD は完了まで戻らず別イベントも出す。長時間処理の受理・取消・結果を `Job` に統一する。 |
| `pkg/normalize/normalizer.go:124-165`、`pkg/normalize/types.go:3-7`、`pkg/audio/loudness_meter.go:102-132` | ファイル解析は volumedetect の mean_volume / max_volume、live meter はゲート付き integrated loudness を扱う。単一の loudness 数値を同じ単位として扱わず、metric と algorithmVersion を明示する。既存値をそのまま LUFS / true peak と再命名しない。 |

## 2. 目標アーキテクチャ

### 2.1 層と依存方向

`transport → application → domain` とし、application が repository / platform port を呼ぶ。domain は HTTP、Wails、cgo、Swift、JSON の存在を知らない。生成 DTO は API boundary の共通契約であり DB row ではない。DTO と domain の対応は `application/contract` に一度だけ置き、各 transport が Track を再構築することを禁止する。「一つのモデル」は全層を同一 struct にする意味ではなく、identity、意味、wire DTO を transport 間で一致させる意味である。

```text
api/openapi.yaml                     # 唯一の手編集契約、extensions もここ
api/fixtures/                        # 将来の共有 golden、今回は作らない
internal/api/gen/                     # Go DTO、HTTP interface、operation registry
internal/domain/{library,playback,devices,lyrics,playlists,youtube,sync,identity,settings,media,jobs}
internal/application/                # use case、認可、transaction、idempotency
internal/application/contract/       # domain と共通 DTO の唯一の変換
internal/ports/                      # repository、audio、embed、filesystem、clock
internal/adapters/{persistence,audio,embed,discovery,filesystem,mtp,cdrip}
internal/transports/{lan,native,wails,local}
internal/bootstrap/                  # GUI / headless の依存注入と lifecycle
clients/swift/UXMusicAPI/             # Apple 4 OS 共通生成 DTO と transport
clients/typescript/                  # renderer の生成型と SDK
tools/apigen/                        # 小さな extension/bridge wrapper generator
cmd/uxcore/                          # C ABI と lifecycle のみ
server/                             # 移行完了時は廃止、業務実装を残さない
```

`pkg/audio`、`pkg/mtp`、`pkg/cdrip` 等の既存実装は adapter 内から利用し、全面書換えを条件にしない。`normalize` 等の既存ファイル名・外部 API 名は保持可能だが、新しい公開操作は `normalise` とする。App 全体の binding と reflection dispatcher は撤去する。Wails に bind する façade は `Invoke` / `Subscribe` / `Unsubscribe` / `CancelRequest` だけとし、TS は生成された `listTracks(...)` 等を通す。native も同じ operationId を使い、位置引数配列を廃止する。

### 2.2 所有権

| service | 唯一の責務・所有状態 |
|---|---|
| Library | Track / Album / Artist の ID、索引、検索・ソート・grouping、metadata 編集、tag 書戻し計画、曲順、availability projection。scanner は候補を返すだけ。 |
| Playback | session、queue entry、shuffle seed、repeat、next/previous、skip score、gain policy、再生経路、先読み、再生履歴確定。明示 command と engine report だけが入力。 |
| Devices / Output | device discovery、接続状態、出力選択、mute、TV/phone receiver、sidecar 表示先、OS media controls adapter。 |
| Lyrics | track ごとの原文・訳・timed cue、LRC parse/merge/import/export。行 highlight とスクロールだけ UI。 |
| Playlists | 安定 ID、entry ID、名前、並び順、追加・削除、album 展開、situation / analysed queue の選曲。 |
| YouTube | URL 正規化、公式情報取得、playlist link import、公式 embed session、caption 選択、engine directive。独自 audio URL を返さない。 |
| Sync | peer catalog、変更適用、所有者と provenance、download-first scheduler、cache quota/pinning、transfer plan、再試行・ack。 |
| Identity / Pairing | device identity、invitation、deviceAuthTokens、scope、rotation/revocation、証明書 pin。 |
| Settings | 型付き設定、妥当性、revision、機密情報の分離。OS/UI 固有の表示設定は namespaced DTO。 |
| Media | immutable asset、rendition、Range 配信、artwork variant、lease、transcode cache、relay session。 |
| Jobs | scan / normalise / tag reload・write / CD rip / MTP / import / transfer の共通 lifecycle、resource lease、進捗、item result。内容の判断は各 service に委譲。 |

永続データは **SQLite の transaction repository** に移す。Track 更新と change log/outbox を同一 transaction に入れる必要が理由であり、単に JSON を速くするためではない。single writer、WAL、短い transaction、read-only projection を採用し、DB transaction 内でネットワーク・ffmpeg・CD・MTP を待たない。ファイル書換えは staging＋検証＋rename＋recovery journal とし、DB と filesystem が一括 atomic だとは扱わない。秘密情報 `deviceAuthTokens` は settings の専用 private record として保持し、public `Settings` には含めない。

Playback は session ごとに command を直列化し、制御用 snapshot を immutable publish する。音声 callback は queue actor、DB、JSON、UI callback を呼ばず、bounded ring と atomic clock を使う。transport serialization は lock 外。GUI の消滅は engine capability の消滅であり、Playback の所有者変更ではない。

### 2.3 capability と端末実行

`Identity` は公開可能な deviceId / protocolMajor / certificate fingerprint / role のみ。認証後の `Capabilities` は `{revision, mode, operations, engines, mediaFormats, limits}`。各 operation は `available` と `unavailableReason`（`headless`, `platformUnsupported`, `permissionDenied`, `deviceAbsent`, `dependencyMissing`）を持つ。scope の許可と能力の有無は別であり、能力広告は認可を代替しない。runtime で機器が抜けるので、呼出時にも同じ service guard が `capability_unavailable` を返す。

headless は library / pairing / sync / media file / artwork / lyrics / ffmpeg job を持つが、local Core Audio、MTP、CD、OS media control、公式 embed＋tap は持たない。既存の 409 を一律に 200 にするのではなく、409 の理由を共通化し、事前に UI を正しく構成する。headless でも接続中の TV/phone を target にした session と file 配信は利用できる。

Swift/TS の音声・WebView・WatchConnectivity は **実行 adapter** とする。Go が `PlaybackDirective{sessionId,generation,sequence,action,media,processing}` を発行し、adapter は実行結果を `EngineReport` で返す。終了 report が直接「次曲」を選ばない。古い generation の report は無視し、重複 sequence は ack だけ返す。OS の音声 route、権限 prompt、background lifecycle、layout は platform adapter / UI の責務である。

**watchOS オフラインの決定:** Go c-archive が全 Apple OS で動くとは仮定しない。Go が接続中に `OfflinePlaybackPlan` を生成し、ダウンロード済み entry の通常順・shuffle 順、repeat 別 next/previous、gain、完了時の action を表として配布する。Swift は表の遷移を実行する汎用 executor とし、選曲規則を再実装しない。pause/seek/音量・用意済み queue 内の選択はオフラインでも可能。新規 queue 組立・任意並替え・選曲ルール変更は再接続を要する。この制約は第10節の製品判断として明記する。Go を watchOS へ移植する前提や、Swift に別の domain engine を置く案は採らない。

## 3. Schema SSoT とコード生成

### 3.1 採用: OpenAPI 3.0.3

OpenAPI document の `components/schemas` に共有 DTO / event / envelope / error / engine directive を定義し、`paths` の operationId と `x-transports`, `x-scopes`, `x-capabilities`, `x-call-class` を registry の入力とする。local 専用操作も `paths` に記述するが `x-transports` に LAN を持たず、LAN router を生成するとき除外する。これらは外部公開ルートではなく、契約内の operation 名付け規則である。

3.0.3 を選ぶ理由は、HTTP の media semantics を直接記述でき、Go / Swift / TS の既存生成器で扱える範囲を小さく固定できるため。JSON Schema 最新機能はこの API に不要で、3.1 対応を名乗る各生成器間の差を単独開発者が吸収するより、明確な subset を使う。将来 3.1 に上げる場合も唯一の source はこのファイルのまま。

| 役割 | 具体的な候補 baseline | 採用時に必ず確認すること |
|---|---|---|
| Go DTO / HTTP interface | `oapi-codegen` **v2.4.1**、`std-http-server` / strict interface | 3.0.3 の nullable、named oneOf、追加 field、validation middleware の組合せ。生成後に hand edit しない。 |
| Swift DTO / HTTP client | Apple `swift-openapi-generator` **1.7.0**、`swift-openapi-runtime` **1.7.0**、`swift-openapi-urlsession` **1.0.0** | package の実際の互換制約と最低 OS、watchOS build、Sendable / Swift concurrency、Codable oneOf、stream cancellation、URLSession の pinning hook。 |
| TypeScript | `openapi-typescript` **7.6.1**、fetch transport は薄い自前実装 | discriminated union、optional / nullable、Blob / stream、compile-time request/result 対応。 |
| bridge / Wails adapter | repository 内 `tools/apigen`、上記 pinned Go parser を再利用 | named schema の参照と operation registry だけ生成。汎用 schema compiler を自作しない。 |

上記は既知の版を起点にした **検証候補** であり、2026-11-02 時点の最新版・相互動作確認済み版との主張ではない。この調査ではネットワークも生成実験も使っていない。Phase 0 で取得・ライセンス・依存関係・最低 OS を検証し、通った exact version と checksum を固定する。契約の選択と、未検証の package matrix を混同しない。

### 3.2 型の制限と envelope

- 全公開 object を named schema とする。自由な `map[string]any`、Swift `Any`、TS `any` を契約に置かない。辞書は `additionalProperties: <named schema>` のみ。無制限の `extensions` は作らない。
- `TrackSource`、`PlaybackCommand`、`EventPayload` は discriminator `kind` 付き named oneOf。曖昧な複数 optional payload は使わない。response の未知 event kind は transport が raw body を捨てて再取得できるよう、typed decode 前に discriminator を読む。
- `null` は「明示的に解除」、省略は「変更なし」。patch DTO を専用定義し、Go pointer だけでは両者を表せない箇所は生成 nullable wrapper を使用する。collection は空配列、optional scalar の不明は null。NaN / infinity は禁止。
- `TrackId` 等は opaque string。revision / sequence / cursor / byteSize は JSON の decimal string（JS の整数精度制約を避ける）。position / duration は有限の `number`、単位は field 名の `Seconds` / `Milliseconds` で固定。日時は UTC RFC3339、表示名は Unicode 原文。
- requestId は UUID、単なる相関 ID。再試行の重複排除は別の `idempotencyKey`。queue の楽曲指定は TrackId、queue 中の同じ曲を区別する指定は QueueEntryId。

`CallRequest` は `{apiMajor,requestId,operation,payload,deadlineAt?}`。`payload` は operation ごとの named schema を参照する。`CallResponse` は `SuccessResponse{apiMajor,requestId,operation,result}` または `FailureResponse{apiMajor,requestId,error}` の排他的 union。HTTP の JSON 成功応答も同じ具体化済み success schema を返す。HTTP の status/header を envelope に二重記載しない。`ListTracksResponse` 等を OpenAPI 上に明記し、Go/Swift/TS が同じ具体型を生成する。標準生成器が全 operation の bridge wrapper を自動生成するとは主張しない。小さな `apigen` がその部分だけ生成し、schema source を増やさない。

call class は `query`（既定 deadline 5秒）、`command`（受理まで5秒）、`jobSubmission`（受理まで5秒）、`subscription`、`byteStream`、`clockRead` に固定する。外部検索等で5秒以内に終わらない処理は deadline を隠して延長せず Job 化する。native/Wails の query も UI thread からは非同期で呼び、同期 ABI は clock/FFT と lifecycle 状態照会だけにする。通常 JSON body は1 MiB、batch は200 item、operation 実行枠は bounded とし満杯は rate_limited。deadline/cancel は context へ伝播する。UI の await 取消が永続 Job を取り消すとは解釈しない。

Swift は生成 `Components.Schemas` を Mac bridge、iOS、watchOS、tvOS で共用する。Mac bridge で生成 HTTP client を無理に使わず、同じ Codable DTO と生成 operation wrapper を使う。watchOS は軽量な DTO target と URLSession transport を分離し、常設 socket を必要としない。media body は generated JSON 型に base64 化せず descriptor と stream を渡す。

SSE は OpenAPI の `text/event-stream` と `x-event-schema: EventEnvelope` で記述し、framing / incremental decode は小さな transport adapter が担当する。HTTP generator が SSE callback や C ABI を自動で完成させるとは仮定しない。GET の path/query/header と bridge の request object の対応も registry から生成する。高速 C snapshot は schema の `x-c-type` で integer width / layout を指定し、JSON の decimal string revision と C の uint64 の変換を一箇所に固定する。ABI layout / sizeof / version を生成 golden と照合する。

### 3.3 却下した選択肢

| 選択肢 | 却下理由 |
|---|---|
| OpenAPI 3.1 を初手にする | nullable / union / validator 対応の横断検証が増える。必要な契約は 3.0.3 subset で表せる。 |
| TypeSpec → OpenAPI | 定義言語、compiler、emitter の追加を単独開発で負担する利益が現在は小さい。 |
| protobuf / Connect | RPC には適するが Range・ETag・image・音声 GET は別契約が要り、Swift の JSON/HTTP と C ABI を含めた道具が増える。 |
| Go types first | Go の型変更が誤って公開契約変更になりやすく、Swift の null / union と HTTP header の契約を別に補う必要がある。 |
| JSON Schema only | DTO は定義できるが operation、status、scope、media header を別仕様化する必要がある。 |
| OpenAPI Generator 一種類で全言語 | generator ごとの runtime と Swift 出力を一括で背負うより Apple の Swift 生成器を優先する。 |

## 4. Resource model と操作カタログ

### 4.1 ID と基本 DTO

`Track` を wire の統一語とし `song` / `remoteSong` / `syncedTrack` を別 resource にしない。TrackId / AlbumId / ArtistId / PlaylistId / DeviceId / QueueEntryId / JobId は生成時 UUID v4、永続化し metadata・パス変更で変えない。独立登録された同じ音源を hash だけで同一 Track に潰さない。Sync 複製は元 TrackId を保持し、`originDeviceId` と `ownerDeviceId` を持つ。既存 ID の変換表は一回限りのデータ移行に使い、API の alias lookup として残さない。

`Track{ id,revision,title,artists,albumId?,source,artworkId?,durationSeconds?,availability,loudness?,statistics,availableActions }`。`TrackSource` は `file` または `youtube{videoId,canonicalUrl}`。YouTube videoId は外部キーであり TrackId ではない。同じ動画を重複登録するかの判断は Go で行う。`TrackAvailability` は `local`, `remote`, `downloading`, `unavailable`, `officialPlayerRequired` と、所在 device / asset / download job を返す。UI に path の形から判定させない。

`AssetId` は original の内容 SHA-256、`RenditionId` は source hash＋encoding profile＋encoder version による識別子。`ArtworkId` も画像内容 hash とし、サイズ variant は別 rendition。metadata grouping で作る album/artist の ID を表示名や `albumKey` にしない。ID の分割・統合は明示 migration で行う。物理パスは `LocalFileGrant` を持つ local operation のみ。playlist 欠損参照は `UnavailablePlaylistEntry` として表示し、LAN に `pathsNotInLibrary` を露出しない。

### 4.2 表の規約

新契約も `/v1` を使う。未公開 API の破壊的置換であり、既存 `/v1/remote` と `/v1/sync/library` を並行提供しない。固定条件の `POST /v1/pairing/redeem` は維持する。表の path は `/v1` を省略。`L/B/W` は LAN / bridge / Wails、`—` は提供しない。`G` は GUI engine capability が必要。`local` は in-process 又は認証済み local IPC 専用であり LAN token scope では取得できない。

scope は `public`, `library.read`, `library.write`, `playback.read`, `playback.control`, `media.read`, `history.append`, `sync.read`, `sync.write`, `receiver.report`, `devices.manage`, `local`。表で `+` は AND、`/` は操作に対応した順序。local principal にも operation allowlist を適用する。共通 `PageRequest{cursor?,limit,filter?,sort?}` は max 200、デフォルト 100。各具体 query で filter / sort の enum を定める。表の `Page<T>` は schema 上では具体名に展開する。

| resource | HTTP 操作 → operationId | L/B/W | scope | request → result |
|---|---|---|---|---|
| identity | GET `/identity` → `getIdentity` | ✓/✓/✓ | public | Empty → Identity |
| capability | GET `/capabilities` → `getCapabilities` | ✓/✓/✓ | 認証済み | Empty → Capabilities |
| network status | GET `/local/network-status` → `getNetworkStatus` | —/✓/✓ | local | Empty → NetworkStatus（候補 address、実 port、8765 からの移動理由） |
| pairing invitation | POST `/local/pairing-invitations` → `createPairingInvitation` | —/✓/✓ | local | PairingInvitationCreate → PairingInvitation（URI、期限、scope） |
| pairing redemption | POST `/pairing/redeem` → `redeemPairingInvitation` | ✓/—/— | public＋secret＋pin | PairingRedeem → DeviceCredential |
| code pairing | POST `/pairing/sessions`、POST `/pairing/sessions/{id}/confirm` → `startPairingSession`, `confirmPairingSession` | ✓/✓/✓ | public＋ホスト承認 | PairingStart / PairingConfirm → PairingSession / DeviceCredential |
| paired devices | GET `/devices`、PATCH/DELETE `/devices/{id}` → `listDevices`, `updateDevice`, `revokeDevice` | ✓/✓/✓ | devices.manage（一覧の管理情報） | DeviceQuery / DevicePatch / DeviceIdRequest → DevicePage / Device / MutationReceipt |
| discovery | POST `/discoveries` → `discoverDevices` | ✓/✓/✓ | devices.manage | DiscoveryRequest → DiscoveryResult（到達候補、roles） |
| own credential | POST `/credentials/rotate` → `rotateCredential` | ✓/—/— | 認証済み本人 | CredentialRotate → DeviceCredential |
| local peer setup | POST `/local/peer-pairings` → `pairPeer` | —/✓/✓ | local | PeerPairingRequest → Job（PIN 確認を含む peer-side client flow） |
| library tracks | GET `/tracks`、GET `/tracks/{id}` → `listTracks`, `getTrack` | ✓/✓/✓ | library.read | TrackQuery / TrackIdRequest → TrackPage / Track |
| collections | GET `/albums`、GET `/albums/{id}`、GET `/artists`、GET `/artists/{id}` → `listAlbums`, `getAlbum`, `listArtists`, `getArtist` | ✓/✓/✓ | library.read | AlbumQuery / AlbumIdRequest / ArtistQuery / ArtistIdRequest → AlbumPage / Album / ArtistPage / Artist |
| album ordering | PUT `/albums/{id}/track-order` → `setAlbumTrackOrder` | ✓/✓/✓ | library.write | AlbumTrackOrderSet → Album |
| metadata inspector | POST `/track-metadata/query` → `getTrackMetadata` | —/✓/✓ | local | TrackMetadataQuery → TrackMetadataSnapshot（mixed、tag mismatch、writable、file info） |
| metadata update | POST `/track-metadata/updates` → `updateTrackMetadata` | ✓/✓/✓ | library.write | TrackMetadataUpdate（revision、typed patch、artwork ref、writeTags）→ Job |
| tag reload | POST `/track-metadata/reloads` → `reloadTrackTags` | —/✓/✓ | local | TrackSelection → Job |
| delete tracks | POST `/track-deletions` → `deleteTracks` | ✓/✓/✓ | library.write | TrackDeletion（removeMembership / trashLocalFile）→ Job。trashLocalFile は local のみ |
| library roots | GET/PUT `/local/library-roots` → `getLibraryRoots`, `setLibraryRoots` | —/✓/✓ | local | Empty / LibraryRootsSet（grant）→ LibraryRoots |
| scan | POST `/local/scans` → `scanLibrary` | —/✓/✓ | local | ScanRequest（roots / grants）→ Job |
| lyrics | GET/PUT `/tracks/{id}/lyrics` → `getLyrics`, `putLyrics` | ✓/✓/✓ | library.read / library.write | TrackIdRequest / LyricsUpdate → LyricsDocument（原文、訳、cue、format、availability） |
| lyrics import/export | POST `/lyrics/imports`、GET `/tracks/{id}/lyrics/export` → `importLyrics`, `exportLyrics` | ✓/✓/✓ | library.write / library.read | LyricsImport（upload/grant、track mapping）/ LyricsExportQuery → Job / TextAssetDescriptor |
| artwork association | PUT `/albums/{id}/artwork` → `setAlbumArtwork` | ✓/✓/✓ | library.write | ArtworkAssignment（assetId / clear）→ Job |
| playlists | GET/POST `/playlists`、GET/PATCH/DELETE `/playlists/{id}` → `listPlaylists`, `createPlaylist`, `getPlaylist`, `updatePlaylist`, `deletePlaylist` | ✓/✓/✓ | library.read / library.write | PlaylistQuery / PlaylistCreate / PlaylistIdRequest / PlaylistPatch / PlaylistDelete → PlaylistPage / Playlist / Playlist / Playlist / MutationReceipt |
| playlist entries | POST `/playlists/{id}/entries`、PUT `/playlists/{id}/entry-order`、DELETE `/playlists/{id}/entries/{entryId}` → `addPlaylistEntries`, `setPlaylistEntryOrder`, `removePlaylistEntry` | ✓/✓/✓ | library.write | PlaylistEntriesAdd（trackIds 又は collectionRef）/ PlaylistEntryOrder / PlaylistEntryDelete → Playlist |
| situation / analysed playlists | GET `/playlist-recommendations` → `listPlaylistRecommendations` | ✓/✓/✓ | library.read | PlaylistRecommendationQuery → PlaylistRecommendationPage（recent、mostPlayed、random、analysed。selectionVersion 付き） |
| collection preference | GET/PUT `/collection-preferences` → `getCollectionPreferences`, `setCollectionPreferences` | ✓/✓/✓ | playback.read / playback.control | CollectionPreferenceQuery / CollectionPreferenceSet → CollectionPreferencePage |
| playback session | POST `/playback-sessions`、GET `/playback-sessions/{id}`、GET `/playback-sessions` → `createPlaybackSession`, `getPlaybackSession`, `listPlaybackSessions` | ✓/✓/✓ | playback.control / playback.read | PlaybackSessionCreate（targetDeviceId）/ SessionIdRequest / SessionQuery → PlaybackSession / PlaybackSession / PlaybackSessionPage |
| playback command | POST `/playback-sessions/{id}/commands` → `commandPlayback` | ✓/✓/✓ | playback.control | PlaybackCommand（play/pause/stop/toggle/seek/next/previous/jump/setVolume）→ CommandReceipt |
| queue | GET/PUT `/playback-sessions/{id}/queue`、PATCH `/playback-sessions/{id}/queue-policy` → `getQueue`, `replaceQueue`, `setQueuePolicy` | ✓/✓/✓ | playback.read / playback.control | SessionIdRequest / QueueReplace（trackIds 又は collectionRef、startEntry、shuffle preference）/ QueuePolicyPatch（shuffle、repeat、analysed）→ Queue / Queue / Queue |
| queue editing | POST `/playback-sessions/{id}/queue-edits` → `editQueue` | ✓/✓/✓ | playback.control | QueueEdit（insert/remove/move、entryId、expectedRevision）→ Queue |
| execution report | POST `/playback-sessions/{id}/reports` → `reportPlaybackEngine` | ✓/✓/✓ | receiver.report（本人 target 限定） | EngineReportBatch（started/position/ended/error/route）→ ReportAck |
| output devices | GET `/outputs`、PUT `/playback-sessions/{id}/output` → `listOutputs`, `setPlaybackOutput` | ✓/✓/✓ | playback.read / playback.control | OutputQuery / PlaybackOutputSet → OutputPage / PlaybackSession。local device 実行は G |
| processing | PUT `/playback-sessions/{id}/processing` → `setPlaybackProcessing` | ✓/✓/✓ | playback.control | PlaybackProcessingSet（equaliser、normalisation、liveCorrection、targetLufs）→ PlaybackProcessing。G 又は receiver capability |
| sidecar | GET/PUT `/sidecar-assignment` → `getSidecarAssignment`, `setSidecarAssignment` | ✓/✓/✓ | playback.read / devices.manage | Empty / SidecarAssignmentSet → SidecarAssignment |
| play history | GET `/play-history`、POST `/play-observations` → `listPlayHistory`, `appendPlayObservations` | ✓/✓/✓ | library.read / history.append | PlayHistoryQuery / PlayObservationBatch → PlayHistoryPage / ObservationAck |
| YouTube resolution | POST `/youtube/resolutions` → `resolveYouTube` | ✓/✓/✓ | library.read | YouTubeResolve（URL、caption preference）→ YouTubeInfo |
| YouTube registration | POST `/youtube/registrations`、POST `/youtube/playlist-imports` → `registerYouTube`, `importYouTubePlaylist` | ✓/✓/✓ | library.write | YouTubeRegistration / YouTubePlaylistImport → Track / Job（追加・既存・skip 理由） |
| official embed | POST `/local/embed-sessions`、POST `/local/embed-sessions/{id}/reports`、DELETE `/local/embed-sessions/{id}` → `beginEmbedSession`, `reportEmbedEngine`, `endEmbedSession` | —/✓/✓ | local＋G | EmbedSessionCreate / EmbedEngineReport / EmbedSessionIdRequest → EmbedSessionDescriptor / ReportAck / MutationReceipt |
| media negotiation | POST `/media-resolutions` → `resolveMedia` | ✓/✓/✓ | media.read | MediaResolve（track/asset、acceptedProfiles、purpose）→ MediaResolution（ready / preparing＋job / unavailable） |
| immutable bytes | GET/HEAD `/assets/{id}/renditions/{renditionId}` → `readMedia` | ✓/byte adapter/byte adapter | media.read 又は resource lease | MediaRead（Range 等）→ byte body。音声、artwork、lyrics export 共通 |
| uploads | POST `/uploads`、PUT `/uploads/{id}/content`、POST `/uploads/{id}/commit`、DELETE `/uploads/{id}` → `createUpload`, `writeUpload`, `commitUpload`, `cancelUpload` | ✓/descriptor/descriptor | library.write 又は sync.write | UploadCreate / UploadBytes / UploadCommit / UploadIdRequest → Upload / UploadOffset / Asset / MutationReceipt |
| local file ingestion | POST `/local/file-imports` → `importLocalFiles` | —/✓/✓ | local | LocalFileImport（grant、用途）→ Job。byte を JSON に載せない |
| relay session | POST/GET `/relays`、DELETE `/relays/{id}` → `createRelay`, `listRelays`, `stopRelay` | ✓/✓/✓ | playback.control / playback.read | RelayCreate（sessionId、source）/ RelayQuery / RelayIdRequest → Relay / RelayPage / MutationReceipt。source は G |
| relay bytes | GET `/relays/{id}/stream` → `readRelay` | ✓/byte adapter/byte adapter | media.read | RelayRead → audio/aac stream |
| loudness | GET `/loudness` → `listLoudness` | ✓/✓/✓ | library.read | LoudnessQuery（trackIds/page）→ LoudnessPage |
| normalise jobs | POST `/local/loudness-analyses`、POST `/local/normalisations` → `analyseLoudness`, `normaliseAudio` | —/✓/✓ | local | LoudnessAnalysisCreate / NormalisationCreate（selection、output grant、profile）→ Job |
| dependency status | GET `/local/dependencies` → `getDependencies` | —/✓/✓ | local | Empty → DependencyStatus（ffmpeg 等） |
| MTP lifecycle | GET `/local/mtp-devices`、POST/DELETE `/local/mtp-sessions`、POST `/local/mtp-sessions/{id}/eject` → `listMtpDevices`, `openMtpSession`, `closeMtpSession`, `ejectMtpDevice` | —/✓/✓ | local＋G | MtpQuery / MtpSessionCreate / MtpSessionIdRequest / MtpSessionIdRequest → MtpDevicePage / MtpSession / MutationReceipt / MutationReceipt |
| MTP browsing | GET `/local/mtp-sessions/{id}/storages`、GET `/local/mtp-sessions/{id}/entries` → `listMtpStorages`, `listMtpEntries` | —/✓/✓ | local＋G | MtpSessionIdRequest / MtpEntryQuery → MtpStoragePage / MtpEntryPage |
| MTP mutations | POST `/local/mtp-sessions/{id}/directories`、DELETE `/local/mtp-sessions/{id}/entries/{entryId}` → `createMtpDirectory`, `deleteMtpEntry` | —/✓/✓ | local＋G | MtpDirectoryCreate / MtpEntryDelete → MtpEntry / Job |
| MTP planning / transfer | POST `/local/mtp-transfer-plans`、POST `/local/mtp-transfers` → `planMtpTransfer`, `transferMtpFiles` | —/✓/✓ | local＋G | MtpTransferPlanCreate / MtpTransferCreate → MtpTransferPlan（未転送一覧と理由）/ Job。両方向・階層維持・重複 policy |
| CD inspection | GET `/local/discs`、POST `/local/disc-metadata/searches`、POST `/local/disc-metadata/selections` → `listDiscs`, `searchDiscMetadata`, `selectDiscMetadata` | —/✓/✓ | local＋G | Empty / DiscMetadataSearch（TOC/text、MusicBrainz/VocaDB）/ DiscMetadataSelect → DiscPage / DiscReleasePage / DiscMetadata |
| CD rip/eject | POST `/local/disc-rips`、POST `/local/discs/{id}/eject` → `ripDisc`, `ejectDisc` | —/✓/✓ | local＋G | DiscRipCreate（tracks、metadata、mode、output）/ DiscIdRequest → Job / MutationReceipt |
| sync snapshot | POST `/sync/snapshots`、GET `/sync/snapshots/{id}` → `createSyncSnapshot`, `readSyncSnapshot` | ✓/✓/✓ | sync.read | SyncSnapshotCreate / SyncSnapshotPageQuery → SyncSnapshot / SyncSnapshotPage |
| sync changes | GET `/sync/changes`、POST `/sync/acks` → `listSyncChanges`, `ackSyncChanges` | ✓/✓/✓ | sync.read / sync.write | SyncChangeQuery / SyncAck → SyncChangePage / MutationReceipt |
| sync import | POST `/sync/imports` → `importSyncChanges` | ✓/✓/✓ | sync.write | SyncImportBatch（entities、asset refs、tombstones、history）→ SyncImportResult（item ack/conflict） |
| sync policy/run | GET/PUT `/sync/policy`、POST `/sync/runs` → `getSyncPolicy`, `setSyncPolicy`, `runSync` | —/✓/✓ | local | Empty / SyncPolicySet / SyncRunCreate（peerIds、push/pull/both、catalogOnly、encoding）→ SyncPolicy / SyncPolicy / Job |
| track download/prefetch | POST `/downloads`、POST `/prefetch-plans` → `downloadTracks`, `planPrefetch` | ✓/✓/✓ | media.read | DownloadCreate（trackIds、target、pin）/ PrefetchPlanCreate（session）→ Job / TransferPlan |
| cache | GET `/cache`、PATCH `/cache/policy`、POST `/cache/evictions` → `getCache`, `setCachePolicy`, `evictCache` | —/✓/✓ | local | Empty / CachePolicyPatch / CacheEviction → CacheState / CacheState / Job |
| offline plan | POST `/offline-playback-plans` → `createOfflinePlaybackPlan` | ✓/✓/✓ | library.read+media.read | OfflinePlaybackPlanCreate（target profile、collection、downloaded assets）→ OfflinePlaybackPlan |
| jobs | GET `/jobs`、GET `/jobs/{id}`、POST `/jobs/{id}/cancel` → `listJobs`, `getJob`, `cancelJob` | ✓/✓/✓ | 元操作の scope＋owner | JobQuery / JobIdRequest / JobCancel → JobPage / Job / Job |
| settings | GET/PATCH `/local/settings` → `getSettings`, `updateSettings` | —/✓/✓ | local | Empty / SettingsPatch（expectedRevision）→ Settings |
| events | GET `/events`、GET `/event-batches` → `subscribeEvents`, `readEventBatch` | ✓/✓/✓ | topic の scope | EventSubscription / EventBatchQuery → Event stream / EventBatch |
| diagnostics | GET `/local/diagnostics`、GET `/local/visualisation` → `getDiagnostics`, `getVisualisation` | —/✓/✓ | local | DiagnosticQuery / VisualisationQuery → DiagnosticSnapshot（CPU/memory/RMS）/ VisualisationFrame（FFT）。後者 G |
| platform dialog | POST `/local/file-selections` → `selectLocalFiles` | —/✓/✓ | local＋GUI | FileSelectionRequest（file/files/folder、purpose）→ FileSelection（cancelled / grants） |
| local lifecycle | POST `/local/shutdown` → `shutdownLocalInstance` | local IPC/✓/✓ | local | ShutdownRequest → MutationReceipt。LAN listener には登録しない |

`downloadTracks` の LAN 呼出しは caller 自身への transfer plan/job を作り、任意端末へのファイル書込みを許可しない。host cache を変える操作は local principal 又は host が作った Playback session の scheduler のみ。`receiver.report` は targetDeviceId と token subject を一致させる。TV receiver は同じ identity / pairing / capability / playback session / command / report の subset を 8766 と `_uxmusic-remote._tcp` で提供する。公式 embed 非対応の TV はその能力を広告せず、host relay または file plan を要求する。headless host 経由で TV に音声を出す場合も、音を出すのは receiver adapter である。

### 4.3 操作の意味

CommandReceipt は `{commandId,acceptedRevision,status}`。受理と実際の発音は別で、`playback.started` 又は `playback.failed` で完了を示す。seek/jump/queue edit は expected session/queue revision を必須にし、HTTP は `If-Match`、bridge/Wails は request field から同じ値を渡す。toggle は直列化時点で Go が解決する。再送では同じ idempotencyKey を必須とし、next が二度進まないようにする。

その revision 前提の失敗は全 transport で `precondition_failed` とする。`revision_conflict` は Sync の owner に対する変更提案等、単一 request の前提以外の競合に限定する。HTTP では body の expectedRevision と If-Match が異なれば invalid_request。idempotency record は principal＋operation＋key＋request hash で24時間保持し、同じ key の異なる body は invalid_request。queue の論理更新と receipt を transaction にし、engine side effect は generation/sequence で再実行を抑制する。プロセス停止をまたぐ発音の厳密な exactly-once を保証するとは扱わず、再起動後は interrupted session を提示する。

`PlayObservation` は client observationId / deviceSequence / playbackSessionId / entryId / elapsed / finishReason を持つ。Go が再生回数と skip score を決め、単なる `IncrementPlayCount` は公開しない。offline report も同じ dedup 規則で処理し、device identity を本文で偽装できないようにする。

Job は `queued → running → succeeded | partiallySucceeded | failed | cancelled | interrupted`。取消要求時は `cancelling` を経由し、取消完了と同一視しない。`progress{stage,itemsDone,itemsTotal?,bytesDone,bytesTotal?}` と item error を持つ。scan、normalise、CD、MTP、sync で stage は enum としローカライズ文を制御に使わない。再起動で rip/normalise は interrupted、検証可能な download は offset から再開する。job を作る request の取消と、受理済み job の取消は別操作である。

機能を粗い `Job` 名に隠して削らないため、入力 DTO は次を必須の設計項目とする。`NormalisationCreate` は target metric/value 又は明示 gain、backup、overwrite/separate、出力 grant、相対階層維持を持つ（現行入力の根拠: `pkg/normalize/types.go:12-24`）。`DiscRipCreate` は FLAC/WAV/MP3/AAC/ALAC、bitrate、secure/burst、track 別 metadata、artwork asset を持つ（`pkg/cdrip/types.go:27-33`）。artwork URL/base64 の入力形だけを asset に変え、画像設定機能は維持する。`LoudnessMeasurement` は `metric: integratedLufs | meanDbfs | samplePeakDbfs | truePeakDbtp`、value、algorithmVersion、assetHash を持つ。旧解析値は既存 metric として移し、新 LUFS policy を使う曲は再解析する。

`Settings` は `playback`, `library`, `import`, `appearance`, `platform` の named section に分ける。テーマ、visualiser、UI 密度、hidden outputs、easter eggs、import policy、CD mode、analysed queue 等の利用者設定は保持し、YouTube の download/stream mode と download quality だけを公式再生への統一に伴い廃止する。現行設定の例と所在は `src/renderer/js/ui/settings/settings-keys.ts:10-34`。このファイルだけを全設定の真実とせず、実装 Phase 1 では Go/Swift/TS の読書き箇所から全 key を抽出し、typed field 又は UI-local storage への disposition を必須にする。任意 key を通す escape hatch は作らない。

### 4.4 現行 LAN の全移設先

ルートの根拠は `server/app_remote.go:183-198`、`server/app_pairing.go:85-89`、`server/app_sync.go:88-93`、`server/app_local.go:38-39`。path alias や query variant は機能を保存して resource URI に統合する。

| 現行 | 移設先・意図的な変更 |
|---|---|
| `/v1/identity`, `/v1/pairing/start`, `/confirm`, `/redeem` | identity、承認済み pairing sessions、redeem。start で code を返すだけの信頼確立は廃止。 |
| `/v1/remote/songs` | tracks / albums / artists。local と peer catalog を同じ availability projection で提供。 |
| `/v1/remote/state`, `/queue`, `/command` | playback session / queue / typed commands。title/metadata は Track 参照、sidecar は assignment。 |
| `/v1/remote/play-event` | play-observations。履歴の host 代理 identity をやめ caller provenance を保存。 |
| `/v1/remote/file`, `/file/{id}` の original / bitrate / stream=aac | media-resolutions、immutable rendition GET、live-file rendition profile。profile 外の bitrate と黙った original fallback を廃止。 |
| `/v1/remote/artwork/{id}` と query id | assets の artwork rendition。 |
| `/v1/remote/lyrics` | track lyrics。原文・訳・timed cue を保存。 |
| `/v1/remote/playlists`, `/situation-playlists` | playlists、playlist-recommendations。 |
| `/v1/remote/loudness` | loudness / processing。path ではなく TrackId。 |
| `/v1/remote/youtube/resolve`, `/add` | resolveYouTube / registerYouTube。公式 playback の link だけ追加。 |
| `/v1/remote/relay` | relay session と専用 byte stream。 |
| `/v1/sync/library/snapshot` | checkpoint 固定 snapshot のページ取得。 |
| `/v1/sync/library/events` | 再生履歴は importSyncChanges / appendPlayObservations、ライブラリ差分は新設 listSyncChanges。 |
| `/v1/sync/library/import` | upload→asset commit→importSyncChanges。metadata＋音源＋artwork の一括 multipart を分離。 |
| `/v1/sync/assets/{trackId}/file`, `/artwork` | 共通 asset rendition。Sync 専用 byte provider を撤去。 |
| `/v1/sync/discover` | discoverDevices。 |
| `/v1/local/shutdown` | 認証済み local IPC。同じ単一プロセスを止める機能は保持、LAN 上の loopback 判定だけの入口を撤去。 |
| TV の `/v1/identity`, `/v1/remote/state`, `/v1/remote/command` | TV subset の同一 operation / DTO。volume も commandPlayback。根拠: `UX-Music-Mobile/UX-Music-TV/TVRemoteControlServer.swift:102-168`。 |

### 4.5 現行 App 全公開メソッドの移設台帳

155 exported method（lifecycle を含む）をソース宣言から確認した。native が自動公開する範囲の根拠は第1節。以下でグループ内の全メソッドに移設先を割り当てる。既存の正確な名前は元の綴りを保つ。これは新 API の alias 表ではなく、削除漏れを防ぐ実装作業台帳である。

| 現行メソッドと定義位置 | 新操作 / 内部責務 |
|---|---|
| `Startup`, `Ping` (`server/app.go:129,197`)、`Shutdown` (`server/app_shutdown.go:12`)、`BeforeClose` (`server/app_window_close.go:20`) | bootstrap lifecycle、getIdentity、shutdownLocalInstance、platform close policy。lifecycle を汎用 Invoke に公開しない。 |
| `GetLibrarySongs`, `GetPlaylistSummaries`, `GetArtworkFilePath`, `QueuePlaySongIDs` (`server/native_ui_api.go:11,36,40,86`) | listTracks、listPlaylists、readMedia の local byte adapter、replaceQueue。raw artwork path 返却は廃止。 |
| `LoadLibrary`, `GetUnifiedLibrary`, `RequestInitialLibrary` (`server/app_playlist.go:21,33,71`) | listTracks＋event subscription。イベントを起こすためだけの Load 呼出しは廃止。 |
| `GetLibraryCollections` (`server/library_collections.go:30`)、`DeleteSongs`, `SaveAlbumSongOrder` (`server/app_library.go:13,87`) | listAlbums/listArtists、deleteTracks、setAlbumTrackOrder。 |
| `GetSongMetadata`, `UpdateSongMetadata`, `ReloadSongTagsFromFile` (`server/app_song_metadata.go:189,277,280`) | getTrackMetadata、updateTrackMetadata、reloadTrackTags。 |
| `ScanLibrary`, `SetLibraryPath` (`server/app_scanner.go:19,108`) | scanLibrary、selectLocalFiles＋setLibraryRoots。 |
| `GetLyrics`, `SaveLrcFile`, `HandleLyricsDrop` (`server/app_lyrics.go:8,13,18`)、`GetSongLyrics` (`server/song_lyrics.go:55`) | getLyrics、putLyrics、importLyrics。ファイル名推測の API は削除し TrackId へ統一。 |
| `SelectAndChangeAlbumArtwork` (`server/app_artwork.go:17`) | selectLocalFiles＋importLocalFiles＋setAlbumArtwork。 |
| `LoadPlayCounts`, `IncrementPlayCount`, `SongFinished`, `SongSkipped` (`server/app_playlist.go:76,83,163,185`) | listPlayHistory / Track.statistics、appendPlayObservations、内部 Playback の終了/skip 判定。 |
| `RequestPlaylistsWithArtwork`, `GetPlaylistDetails`, `GetSituationPlaylists`, `CreatePlaylist`, `GetAllPlaylists`, `DeletePlaylist`, `RenamePlaylist`, `AddSongsToPlaylist`, `AddAlbumToPlaylist`, `UpdatePlaylistSongOrder` (`server/app_playlist.go:225,266,292,313,322,327,339,353,374,405`) | listPlaylists、getPlaylist、listPlaylistRecommendations、createPlaylist、listPlaylists、deletePlaylist、updatePlaylist、addPlaylistEntries（track/album）、setPlaylistEntryOrder。 |
| `GetCollectionShufflePreferences`, `SetCollectionShufflePreference` (`server/app_collection_shuffle.go:31,48`) | getCollectionPreferences、setCollectionPreferences。 |
| `QueueSet`, `QueueSetWithShuffle`, `QueueStartCollection` (`server/app_queue.go:363,378,392`) | replaceQueue。 |
| `QueueNext`, `QueuePrev`, `QueueJump`, `QueueSetShuffle`, `QueueSetLoopMode`, `QueueGetState`, `QueueAdvanceFinished` (`server/app_queue.go:417,436,454,471,480,490,503`) | commandPlayback、setQueuePolicy、getQueue、reportPlaybackEngine。終了による advance の直接公開は廃止。 |
| `AudioPlay`, `AudioPause`, `AudioResume`, `AudioStop`, `AudioSeek`, `AudioSetVolume` (`server/app_audio.go:90,109,125,141,208,219`) | createPlaybackSession＋replaceQueue、commandPlayback。任意 path の AudioPlay は廃止し import/grant を通す。 |
| `AudioGetPosition`, `AudioGetDuration`, `AudioIsPlaying`, `AudioIsPaused`, `AudioGetStatus`, `AudioIsLocalMuted` (`server/app_audio.go:289,300,311,322,342,82`) | getPlaybackSession / PlaybackClock。 |
| `AudioListDevices`, `AudioSetDevice`, `AudioGetCurrentDevice`, `StartDeviceWatcher`, `StopDeviceWatcher` (`server/app_audio.go:37,45,53,416,484`) | listOutputs、setPlaybackOutput、session output、bootstrap 所有 watcher。watcher 開閉は公開操作から除去。 |
| `AudioSetNormalisationGain`, `AudioSetEqualizer`, `AudioSetNowPlayingMetadata`, `MarkNextPlaybackRemoteInitiated` (`server/app_audio.go:273,281,365,67`) | setPlaybackProcessing、Go が metadata を OS adapter へ投影、session origin/output policy。次回再生フラグと UI 計算 gain の直接設定は内部化。 |
| `AudioGetFrequencyData`, `AudioDebugOutputRMS` (`server/app_audio.go:333,265`) | getVisualisation / native FFT byte copy、getDiagnostics。 |
| `AudioStartLiveLoudnessCorrection`, `AudioStopLiveLoudnessCorrection`, `AudioLiveLoudnessCorrectionGain` (`server/app_live_loudness.go:33,41,50`) | setPlaybackProcessing、session processing state。 |
| `AudioStartWebViewTap`, `AudioStopWebViewTap` (`server/app_audio.go:169,200`) | relay source / embed adapter 内部 lifecycle。 |
| `GetYouTubeInfo`, `AddYouTubeLink`, `ResolveYouTubeStreamURL`, `GetYouTubeEmbedLoudness` (`server/app_youtube.go:23,94,290,313`) | resolveYouTube、registerYouTube、**direct stream 廃止**、Playback processing policy（値は loudness diagnostics）。 |
| `ImportYouTubePlaylist` (`server/app_youtube_playlist.go:99`)、`GetYouTubeEmbedURL` (`server/embed_host.go:172`) | importYouTubePlaylist、beginEmbedSession の official embed descriptor。 |
| `EmbedSessionBegin`, `EmbedStartAudioTap`, `EmbedSessionEnd`, `EmbedReportEnded`, `EmbedReportError` (`server/app_embed_native.go:164,226,399,409,430`) | beginEmbedSession、内部 tap、endEmbedSession、reportEmbedEngine。 |
| `ReportEmbedPlaybackState` (`server/app_remote_embed_state.go:65`)、`NotifyYouTubePlaybackState` (`server/app_remote_relay_notify.go:43`) | reportEmbedEngine。active/title/thumbnail を UI が権威的に書く方式を廃止。 |
| `EmbedDebugLog`, `GetE2EEmbedVideoID` (`server/app_youtube_embed.go:16,23`) | production API から削除。adapter logger / test fixture injection としてのみ保持。 |
| `NormalizeAnalyze`, `NormalizeApply`, `NormalizeGetFFmpegStatus`, `NormalizeCancelJob`, `NormalizeStartJob` (`server/app_normalize.go:18,26,137,143,149`) | analyseLoudness、normaliseAudio、getDependencies、cancelJob、typed job create。 |
| `GetLoudnessValue`, `GetAllLoudnessData`, `GetLibraryForNormalize`, `SelectFilesForNormalize`, `SelectNormalizeOutputFolder`, `SelectFolderForNormalize` (`server/app_normalize.go:306,322,326,331,344,354`) | listLoudness、listTracks、selectLocalFiles（files/folder/output）＋grant。 |
| `MTPInitialize`, `MTPFetchDeviceInfo`, `MTPFetchStorages`, `MTPWalk`, `GetMTPDevices` (`server/app_mtp.go:19,23,27,31,368`) | openMtpSession、listMtpDevices、listMtpStorages、listMtpEntries。 |
| `MTPUploadFiles`, `MTPDownloadFiles`, `MTPUploadFilesWithStructure`, `MTPGetUntransferredSongs` (`server/app_mtp.go:55,70,128,265`) | planMtpTransfer＋transferMtpFiles。direction / folder policy を型で指定。 |
| `MTPDeleteFile`, `MTPMakeDirectory`, `MTPDispose`, `MTPEject`, `SelectMTPDownloadFolder`, `MTPSelectDownloadFolder` (`server/app_mtp.go:215,225,235,239,219,229`) | deleteMtpEntry、createMtpDirectory、closeMtpSession、ejectMtpDevice、selectLocalFiles。重複 folder selector は統合。 |
| `CDScan`, `CDSearchTOC`, `CDSearchText`, `CDApplyMetadata`, `CDSearchVocaDB`, `CDApplyVocaDBMetadata`, `CDStartRip`, `CDCancelRip`, `CDEject` (`server/app_cdrip.go:13,17,21,25,36,40,51,197,200`) | listDiscs、searchDiscMetadata、selectDiscMetadata、ripDisc、cancelJob、ejectDisc。secure/burst、metadata provider、完了済み track の保持を維持。 |
| `DiscoverSyncDevices`, `StartSyncPairing`, `ConfirmSyncPairing`, `ListSyncDevices` (`server/app_sync.go:111,123,159,206`) | discoverDevices、pairPeer job＋pairing sessions、listDevices。 |
| `PullSyncLibraryAssets`, `PushSyncLibraryAssets`, `PushSyncLibraryAssetsWithOptions` (`server/app_sync_assets.go:301,372,376`) | runSync（direction、limit、encoding）。original / MP3 encoding option も media profile として維持。 |
| `AutoSyncPairedDevices` (`server/app_sync_auto.go:37`)、`RefreshSyncRemoteCatalog`, `DownloadSyncTrack`, `PrefetchSyncTracks` (`server/app_sync_unified.go:15,26,83`) | runSync（auto/catalogOnly）、downloadTracks、planPrefetch。UI の arbitrary baseURL を paired DeviceId に置換。 |
| `GetLANAddress`, `GetLANServerStatus`, `GetPairingURL`, `GetPairingQRDataURL` (`server/app_remote.go:1043,1048,1053,1058`) | getNetworkStatus、createPairingInvitation。QR の画素生成は UI、secret 発行は Go。 |
| `ListPairedRemoteDevices`, `SetSidecarTargetDevice`, `GetSidecarTargetDevice` (`server/app_sidecar.go:142,167,186`) | listDevices、setSidecarAssignment、getSidecarAssignment。 |
| `GetSettings`, `SaveSettings`, `GetArtworksDir`, `GetArtworkAsDataURL` (`server/app_settings.go:14,19,49,55`) | getSettings、updateSettings、media descriptor / byte adapter。directory / base64 API は削除。 |
| `RecordParkUIState`, `ConsumeParkedUIState`, `WindowSetParked`, `ConsumePendingIntent` (`server/app_park.go:108,119,137,259`) | scroll/view は UI 保存、window lifecycle は platform adapter、未処理再生は Go session state。park command replay を公開 API から削除。 |
| `GetPerformanceSnapshot` (`server/app_perf.go:24`) | getDiagnostics。 |

C ABI の全要素 (`cmd/uxcore/uxcore.h:4-23`) も対象とする。start GUI/headless、instance lock holder、shutdown は bootstrap ABI に保持。call/call_async は一つの非同期 `uxm_invoke(request)` と completion callback に統合し cancel を追加。event は第5節の共通 envelope。dialog handler/result は FileSelection port。catalogue は生成 registry/Capabilities に統合。audio snapshot / FFT は高速 ABI を保持し schema から C layout と Swift projection を生成する。`uxm_free` と callback 中の文字列コピー規約は維持し、所有者・有効期間を ABI に明記する。snapshot ABI version は JSON API major と別に検査するが、同じ source schema の field 意味を使う。

### 4.6 意図的に落とす機能・表現

1. 非公式 YouTube download と direct stream URL 解決。公式再生のみという既決事項。既存に保存済みの通常音声ファイルは、由来にかかわらずユーザーの file Track として保持し、削除しない。
2. UI から任意 file path、任意 settings map、任意 now-playing metadata、直接 play-count 加算、次回 remote 再生フラグを操作する API。機能自体は typed use case / service policy / local grant に移す。
3. artwork directory/path/base64、同義 selector、event 発火専用 Load、公開 watcher 開閉、park replay、E2E video ID の production API。画面表示・diagnostics・復帰・試験能力はそれぞれ専用層に保持する。
4. 長期 token の query 渡し、TV mDNS token 配布、無承認 code pairing、LAN の loopback-only shutdown。代替は第7節で定義する。
5. 変換失敗時の無通知 original fallback、profile 外 bitrate の丸め。client に利用不能理由を返して再交渉させる。
6. 切断中の任意 queue 編集 / 新しい recommendation 生成は初期完成範囲から外す。既存 Swift 側の playlist 解決等を別 domain engine として維持する代わりに、配布済み offline plan に範囲を限定する。通常オフライン再生を落とすものではない（第10節）。

## 5. リアルタイムとライブラリ変更 feed

### 5.1 control events

**採用は HTTP SSE＋POST command、bridge callback、Wails event callback**。三者の payload は同じ `EventEnvelope{apiMajor,eventId,topic,kind,subjectId,revision,generation,occurredAt,cursor?,payload}`。WebSocket は採らない。双方向制御のための session state / reconnect / auth protocol を増やす必要がないためである。音声 bytes を SSE に載せない。

LAN は Bearer 付き URLSession / fetch streaming。browser native EventSource の header 制約を理由に token query を使わない。watchOS / background では常時 SSE を前提にせず、foreground の短時間 SSE と `readEventBatch`、必要時の snapshot GET を使う。watch の省電力・OS scheduling は protocol の欠陥として扱わない。

topic は `playback`, `queue`, `library`, `jobs`, `devices`, `capabilities`, `settings`, `sidecar`。raw OS diagnostic / FFT は非永続の別 subscription。position は最大 4 Hz の anchor `{positionSeconds,rate,observedAt,generation}` とし、UI が表示用補間をする。補間で終了・次曲・再生回数を決めない。

event cursor は opaque な `{instanceEpoch,sequence}` の encoding。同一 instance で直近 10,000 件又は 10 分の bounded replay を保持し、SSE `Last-Event-ID` / bridge `afterCursor` を共通処理する。再起動又は retention 超過は `cursor_expired` と再取得すべき resource を返す。全 UI state の永続 event sourcing は行わない。

subscription 作成時に snapshot と watermark を一緒に取得し、その watermark より後を replay して「GET 後 subscription 前」の取りこぼしを防ぐ。topic filter の変更は cursor と組で検証する。device auth/scope によって event を filter し、他端末の secret・local path は流さない。

subscriber ごとに上限 256 event / 1 MiB。position と progress は subject ごと最新値に coalesce できるが、command outcome、queue revision、job terminal event は黙って捨てない。上限超過は `resync_required` を通知して切断する。callback は任意 Go thread から UI を直接操作せず、コピーした payload を bounded queue に入れる。Swift `Task` を無制限に積まない。音声 thread は subscriber の処理を待たない。

### 5.2 Sync change log

Sync は SSE replay とは別に **永続 `LibraryChange` journal** を持つが、同じ Track/Playlist/Lyrics/Asset DTO を参照する。種類は track/album/artist/playlist/lyrics の upsert、tombstone、asset availability、play observation。`changeId`, `originDeviceId`, `originSequence`, `entityRevision` を保持し、一度受け取った origin event の再中継で別 event を作らない。

snapshot 作成は repository read transaction の checkpoint に固定し、ページをめくる途中の更新を混入させない。`snapshotId`, `checkpoint`, `expiresAt`, `nextCursor` を返す。snapshot 全件適用後は checkpoint 以後を pull。cursor は peer / filter / journal epoch に binding し、連番に穴があるとき max sequence だけで ack しない。ack は受信・適用を durable commit した連続範囲と個別拒否理由を持つ。

最低 30 日 journal / tombstone を保持し、active peer の ack を考慮して compaction。期限切れ peer は snapshot を再取得する。削除は library membership の tombstone であり、別端末の original file の物理削除命令ではない。

初期の conflict policy は **entity owner 単一書込み**。Track/Playlist に ownerDeviceId を持たせ、他端末の metadata 変更は owner への typed command とする。owner が不在なら pending intent として保存し、revision conflict はユーザーに差分を提示する。再生履歴は例外として device ごとの append-only event を合流させる。複雑な playlist CRDT、clock の last-write-wins、自動 title/artist matching による不可逆統合は採用しない。owner 変更は初期リリースの自動処理に含めず、喪失時は複製から新規所有 resource を作る明示 recovery とする。

download-first は「選択曲＋次の2曲を優先、completed asset を検証してから file playback」を標準とする。progressive file stream を明示 profile として残すが、Go の plan が選び、途中で stream→cache を UI 判断で勝手に切替えない。media generation / session revision が変わると旧 transfer の優先順位を下げ、current/pinned asset を eviction しない。

## 6. Media: 配信・変換・artwork・relay

### 6.1 file と artwork

`resolveMedia` は accepted profiles を ordered list で受け取る。初期 profile は `original`, `aacLc128M4a`, `aacLc192M4a`, `aacLc256M4a`, `aacLc320M4a`, `mp3Sync320`, `aacLc256AdtsLive`、画像は `jpeg256`, `jpeg1024`, `originalImage`。profile は codec/container/sampleRate/bitrate/channel と loudness processing の適用有無を定義する。supported formats は capability で制限し、原本が不適合なら `406 media_format_unavailable`。AAC を求めた request に FLAC を返さない。MP3 は既存 Sync の320 kbpsを保持する（`server/app_sync_assets.go:202-213`）。`resolveMedia` の `accessMode: bearer | lease` が限定 MediaLease の発行を兼ね、relay も同じ resolver に RelayId を渡す。lease 発行だけの未記載 endpoint は増やさない。

完成 rendition は atomic rename 後に公開。GET/HEAD は `Content-Type`, `Content-Length`, `ETag`（content hash）、`Accept-Ranges: bytes`, `Content-Disposition` を返す。single byte Range / suffix Range を 206、無効範囲を 416＋`Content-Range: bytes */size`、`If-Range` mismatch は 200 全体で返す。複数 Range は初版では無視して 200 全体を返すと明記し、間違った 206 を返さない。HEAD は body なしで GET と同じ metadata。`If-None-Match` は 304。

認証後の完成 immutable media は `Cache-Control: private, max-age=31536000, immutable`。URL が credential lease を含む場合も disk cache key は AssetId＋RenditionId、token を key/log に残さない。失効後の既ダウンロード曲を DRM 的に遠隔消去するものではない。metadata query は `private, no-cache`＋revision ETag、credential/pairing は `no-store`。画像 variant は URL に rendition を含めるので `Vary: Accept` に過剰依存しない。`resolveMedia` で Accept profile と返す MIME の一致を確定する。

transcode は Job と resource-key singleflight、同時実行デフォルト2、bounded queue。未生成なら `preparing{jobId}` を返し、GET を長時間占有しない。disk quota と空き容量を事前・途中に確認し、一時ファイルを掃除する。file tag 変更で content hash が変われば古い rendition は別物として扱う。

upload は offset/length/hash を検証する resumable upload。`Content-Range` と expected offset を一致させ、commit で full hash 検証、Asset 化、entity import の順にする。途中の audio/artwork を library へ出さない。local bridge は grant を渡して同じ import service に入れるため、巨大 JSON/base64 を作らない。

### 6.2 live file / PC 音声 relay

relay は `Relay{id,sourceSessionId,generation,format,state,startedAt}`。source は local playback PCM 又は公式 embed の tap adapter。GUI がなければ createRelay は capability 不足。session を閉じると tap / encoder / subscriptions をまとめて閉じる。headless の通常 file streaming は relay と別の capability である。

初版の relay wire format は **AAC-LC / ADTS、44.1 kHz、stereo、256 kbps、HTTP chunked**。現行の decoder 資産を活かし、WebRTC/HLS の protocol/runtime を追加しない。低遅延多室同期や sample-accurate sync は約束しない。source timestamp と generation は control event で通知し、receiver は buffer 遅延を report する。

server は完全 ADTS frame に再構成して bounded ring に保存する。subscriber が最大2秒分を超えて遅れたら任意 byte を捨てて継続せず接続を終了し、`relay.receiver_lagged` を発行する。receiver は decoder を reset し最新 generation の frame 境界から再接続する。disconnect で最後の subscriber が消えた場合の encoder 停止 grace は5秒。音声 callback と network write を直結しない。

live response は `Cache-Control: no-store`, `Accept-Ranges: none`、Content-Length なし。Range を送った場合は明示 400 `range_not_supported`。seek は playback command により新 generation を作るもので、live byte range を意味しない。配信開始前の失敗は共通 JSON error、header/body 開始後は切断＋control event。media endpoint が途中で JSON を音声 body に混ぜることを禁止する。

`aacLc256AdtsLive` の file playback も同じ frame 契約とするが、relay session の「PC が今鳴らしている音」とは別 resource。任意位置からの開始は media resolution の startPositionSeconds で生成する。client は Range seek 可能と推測しない。

YouTube は公式 embed が実際に再生した音の tap relay に限定する。動画音声の保存・stream URL 取得・ダウンロード job は設けない。caption / loudness metadata は取得できない場合を typed unavailable とし、公式 playback の成立を妨げない。公式情報取得・playlist 列挙・caption の利用可能性と配布条件は実装フェーズで公式提供経路を確認し、非公式 audio extraction を fallback にしない。

### 6.3 ローカル byte transport

LAN と同じ descriptor を使い、Mac は local read handle、Wails は local asset handler が AssetId を解決する。共有 DTO に raw file path を混ぜない。HTTP loopback を必須にして native 再生を遠回りさせない。read handle の実装は Go の asset service と同じ権限・lifetime を適用し、OS decoder に file URL が必要なら local grant の private adapter 内だけで展開する。C ABI の FFT copy と playback clock は唯一の高頻度例外であり、JSON の別 domain model にはしない。

## 7. Errors・versioning・auth

### 7.1 error registry

全 JSON failure は `FailureResponse`。`ApiError{code,message,retryable,details?,resourceId?,requiredCapability?,currentRevision?,retryAfterMilliseconds?}`。details は validation/conflict/capability 等の named union。message は診断用、UI は code で日本語化する。内部 path、stack、token を message に入れない。requestId でログ照合する。

| code | HTTP | 意味 |
|---|---|---|
| `invalid_request` | 400 | parse、field、Range live 等。field errors を含む |
| `unauthenticated` / `credential_expired` | 401 | credential 欠落・失効。`WWW-Authenticate: Bearer` |
| `permission_denied` | 403 | scope/subject 不一致 |
| `not_found` | 404 | resource 不在。lyrics 不在は存在する Track の LyricsDocument.available=false |
| `method_not_allowed` | 405 | Allow header を設定 |
| `media_format_unavailable` | 406 | 合意可能な profile なし |
| `revision_conflict`, `capability_unavailable`, `resource_busy` | 409 | revision、mode/OS、排他資源 |
| `precondition_failed` | 412 | HTTP If-Match が失効。bridge は同じ code |
| `payload_too_large` | 413 | body 制限 |
| `range_unsatisfiable` | 416 | 完成 media の byte range 不正 |
| `cursor_expired` | 410 | replay/snapshot cursor の期限切れ、再取得方法付き |
| `rate_limited` | 429 | Retry-After、同じ情報を error に記載 |
| `internal_error` | 500 | 非公開内部詳細。panic もこの code |
| `dependency_unavailable`, `not_started` | 503 | ffmpeg/外部 service/core 未起動 |
| `deadline_exceeded` | 504 | operation deadline 超過 |
| `insufficient_storage` | 507 | quota / disk 容量不足 |
| `cancelled` | JSON command completion のみ | HTTP client 切断時に非標準499を返す規則は作らない |

`range_not_supported` は 400 の media 専用 code、`resync_required` は event-control code として同じ registry に分類を明記する。失敗を空配列や ok:false の成功 envelope にしない。partial batch は成功 result に各 item の typed error を載せ、全体 validation error と区別する。

### 7.2 version

今回の最終契約を `apiMajor:1`, `contractVersion:1.0.0` として未公開現行 v1 を置換する。今ある bridge `apiVersion:1` と形が一致するという意味ではない。client は handshake で contract fingerprint / supported major を検査し、同時更新前提の開発中は不一致を明示して停止する。初回リリース以降は optional field / 新 operation は minor、意味変更・必須 field・既存 enum の非互換変更は major を上げ `/v2` にする。サポート期間の製品決定は将来の公開時に行い、今回 v1/v2 の二重実装を作らない。DB schema version、C ABI version、protocol major は別で管理する。

### 7.3 pairing / token / TLS

**LAN でも TLS を必須**とする。server が device 証明書を生成し、QR の `uxmusic://pair?...&secret=...&fingerprint=...` で SPKI fingerprint と有効な address 候補を渡す。secret を送る前に pin を検証する。`POST /v1/pairing/redeem` は一回限り、5分、有効 scope と issuerDeviceId に binding し、token 発行・secret 消費・device 登録は一 transaction。QR を表示しただけで長期 token を作らない。

コード pairing はホスト UI/CLI が開始・承認する invitation が前提。未ペア端末は fingerprint と短い確認 phrase を両画面で照合してから confirm する。公開 start 応答に認証を完結できる secret/code を含めない。attempt 上限5回、per invitation / source rate limit、期限2分。headless は同じバイナリのローカル CLI が invitation を作って URI を表示できる。GUI ダイアログをサーバから待つ flow は置かない。

per-device Bearer の設定 key は **`deviceAuthTokens` を維持**し、その値を `{deviceId:{tokenHash,scopes,createdAt,expiresAt,credentialGeneration}}` の private record に変更する。token は CSPRNG 256 bit、平文は発行/rotation 応答時だけ。保存失敗なら token を返さない。API client が保持する対向 credential は private peer store / Keychain に保存し public Settings から除外する。入方向検証 hash と出方向 client secret を同じ欄に混在させない。

初期 token 有効期間は365日、期限30日前から認証済み rotate、logout/unpair は即時 revoke、再ペアは旧 token を失効させる。rotation では client が新しい CSPRNG 256 bit token を private storage に先行保存し、旧 Bearer で `CredentialRotate{replacementToken,expectedGeneration}` を送る。server は新 hash と世代を一 transaction で確定し、response が失われても client は保持済み新 token で認証確認できる。旧 token で別の新 token を繰り返し発行させない。token の世代変更で SSE / relay lease を閉じる。rotation 後の旧 credential grace を通常の dual path として設けない。失効後は再ペア。永続原本やダウンロード済み media の削除とは分ける。

通常 companion の初期 grant は library.read / media.read / playback.read / playback.control / history.append、自端末 engine に限る receiver.report。YouTube追加・playlist編集は library.write をホストが許可した端末のみ。Sync peer は sync.read / sync.write を明示追加し、settings / local filesystem / MTP / shutdown は得ない。`devices.manage` はホスト管理者が明示付与する。bridge/Wails は local principal だが、public settings に secret を返さず file grant を守る。

media bytes も原則 Bearer。AVPlayer / image loader の header 制約には、Bearer で作る `MediaLease{resource,representation,deviceId,expiresAt}` の限定 URL（5分）を使う。長期 device token を URL に入れない。Range 再要求のため lease は TTL 内で複数回使用可、revocation generation を毎回照合する。TLS pin を OS media path で検証できない場合は、pin 検証済み URLSession が download / resource loader を担当する。証明書検証を全域 disable して回避しない。

mDNS は deviceId、role、actualPort、protocolMajor だけを広告する。発見先は信頼済みではなく、identity と pin を照合する。証明書の予告なし変更は再ペア。サーバは8765優先・現行の別 port 選択能力を保持し、TV は8766優先。CORS は同一 origin / 明示 local renderer origin のみ。raw arbitrary baseURL を業務 API で受け取らず、登録済み peer address の更新も identity 確認を通す。

local shutdown は Unix domain socket（macOS）/ named pipe（Windows）又はプロセス内 façade とし、OS user ACL で認証する。同じ単一バイナリへの管理入口であり daemon を新設しない。HTTP loopback が不可避な環境では、起動時に private storage に置くランダム local token を必須とし LAN token では代用しない。

`/wear`、`wearAuthToken`、`syncAuthTokens` は新 router、schema、generated client、設定保存に導入しない。

## 8. テスト戦略

この文書作成では tests を走らせていない。以下は実装時の exit criteria であり、現在の成功報告ではない。

1. **生成の再現性:** pinned tools で生成後 diff がゼロ。schema の operationId 重複、transport exposure、scope、capability、request/result の未定義を lint。reflection を使わず LAN/bridge/Wails registry の集合を比較する。local 専用が LAN router に現れたら失敗。
2. **共通 fixture:** Track（local/remote/YouTube/unavailable）、重複曲 queue entry、null/omitted patch、Unicode、decimal revision、lyrics translation、error、job partial、event unknown kind、MediaResolution を Go/Swift/TS すべて decode→encode。key order 以外を比較する。未知 field を壊さず、既知必須 field の欠落を拒否する。HTTP と bridge envelope の fixture は同じものを使う。
3. **実行 parity:** 同じ fake repository / clock / audio adapter で同一 operation sequence を HTTP、native dispatcher、Wails façade に投入し、result / domain effects / event sequence / error code を比較。Wails/Swift 実 UI を立ち上げなくても業務 parity を検証できる構造にする。
4. **契約境界:** schema から valid/invalid request cases、unknown operation、body size、wrong method、auth scope、GUI/headless capability、nullable patch、revision precondition を生成。生成器そのものだけを試験するのでなく、実 handler が wire validation を満たすことを確認する。
5. **再生・並行性:** Go table/property tests で shuffle permutation、repeat、entryId jump、古い generation report、重複 next、cancel と完成競合、owner 以外 report を検証。race test と、snapshot/FFT 取得が scan/transcode 中も待たない benchmark を置く。Audio callback latency は実機で測る。
6. **Sync durability:** snapshot ページ間更新、origin duplicate、sequence hole、crash-before/after commit、retention expiry、tombstone、owner offline、再起動後 transfer resume。metadata＋journal＋ack が中途半端に確定しない fault injection を行う。
7. **media:** Range/HEAD/If-Range/ETag/304/416、MIME と profile 一致、encoder failure、partial upload、hash mismatch、disconnect kill/reap、lease expiry、relay slow consumer を実 byte fixture で検証。ADTS の任意 TCP chunk 分割から frame を復元できることを確認する。
8. **platform:** C allocation/free、callback 寿命、shutdown 中 callback、request cancellation、Swift Sendable、Windows Wails の生成 façade を確認。watchOS の DTO-only target、URLSession streaming/backpressure、cache 容量は専用 matrix。

App 155 メソッドの移設台帳と route table を機械的に突合し、削除対象を含む disposition がないものを CI エラーにする。手書きの「だいたい同じ API」確認だけで終えない。

## 9. 移行計画・並列実装境界・実機検証

開発ブランチ内で段階的に完成させるが、ユーザー向け提供は一回の cutover。旧 API と新 API を同時に公開する release は作らない。既存データは検証付き一回変換を行い、互換 API を残す理由にはしない。

| phase | 実施内容 | exit criteria |
|---|---|---|
| 0: 契約 spike | Track union、patch null、error、event、bridge envelope、Range descriptor の最小 schema。生成候補固定。watchOS と c-archive の型読込、TLS pin＋media loader を実験。 | Go/Swift/TS fixture roundtrip、全対象 OS の compile 証拠、byte streaming が全件 buffering にならない証拠。失敗時は schema subset/transport adapter を修正してから進む。 |
| 1: domain と永続基盤 | ID migration、SQLite repository、change log、principal、error、capability、job、event bus。旧 JSON の read-only migration input を設計。 | データ複製で Track/playlist/history/lyrics/artwork の参照保存、再実行耐性、crash recovery、バックアップから復元。旧 API を増築しない。 |
| 2: vertical slice | listTracks → createSession → replaceQueue → Go playback → event → media GET を3 transportで実装。公式 embed adapter を同じ session に接続。 | transport parity、headless 能力制限、同曲重複 queue、pause/seek/next の generation 試験。 |
| 3: 機能全面化 | lyrics/playlist/metadata/settings、normalise/scan/CD/MTP、pairing/TLS、Sync journal/transfers、TV receiver、offline plan を完成。 | 第4節の全 operation と旧機能 disposition にテスト又は明示削除が対応。GUI 必須 job が headless から開始されない。 |
| 4: 全クライアント切替 | Mac、Mobile/Watch/TV、TS が generated SDK だけを使い、選曲・gain・prefetch の手書き業務判断を除去。 | ソース検索で旧 method / route 使用ゼロ。4 OS＋Windows の主要 flow、offline plan roundtrip、revocation、再接続を通す。 |
| 5: cutover / 清掃 | reflection/App binding、旧 handlers、旧 DTO、query device token、非公式 YouTube audio path を削除。データ変換を有効化。 | clean generation、contract parity、migration リハーサル、実機検証、旧 secret/settings/route 不在の確認。ロールバックは事前 backup＋旧バイナリ復元、二重 runtime では行わない。 |

### 9.1 複数実装担当へ渡す所有境界

この提案の作成に sub-agent は使っていない。以下は実装チームの並列作業計画である。

| 担当 | 書込所有領域 | 並列開始条件 / 禁止事項 |
|---|---|---|
| contract / integration | `api/**`, `tools/apigen/**`, generated Go/Swift/TS、CI、composition root | Phase 0 から。生成物を他担当が直接変更しない。contract request はこの担当へ集約。 |
| Go domain | `internal/domain/**`, `internal/application/**`, repository / platform adapters | Phase 1 から。transport-specific JSON を domain に導入しない。 |
| Go transport | `internal/transports/**`, `cmd/uxcore/**`, Wails façade、LAN bootstrap | Phase 1 の registry/principal 確定後。旧 `server/app_*.go` の抽出は Go domain 担当とファイル単位で予約する。 |
| Swift Mobile | `UX-Music-Mobile/**`（Mobile、Watch、TV、receiver、media platform adapter） | Phase 0 の generated package 凍結後、fixture server で並列。共通 Swift generated package は read-only。 |
| Swift Mac | `UX-Music-Mac/**`（bridge wrapper 利用、views、embed、OS dialogs） | bridge envelope と ABI freeze 後。C header は contract/transport 担当が所有。 |
| TS renderer | `src/renderer/**` の手書き部分 | generated SDK / fixture freeze 後。`wailsjs` 出力と common TS client を手修正しない。 |

Swift Mobile と Mac と TS は Phase 2 と並行できる。TLS/media spike 未合格のまま全画面を書き換えること、複数担当が `server.App` に新規 exported method を追加することは禁止する。domain extraction の途中に contract を変える場合、fixture と全 consumer compile を同じ integration change に含める。

### 9.2 主な5リスクと実機で確認する事項

| リスク | 緩和と合格条件 |
|---|---|
| Swift codegen と watchOS 制約 | Phase 0 で最小 OS・oneOf・nullable・Sendable・URLSession cancel を compile/実機検証。watch は永続 SSE 不要、Go watchOS runtime を前提にしない。 |
| TLS pinning と Apple media pipeline | iPhone / Watch / TV の background download、AVPlayer resource loader、self-signed device cert、IPv6/mDNS/port change を実機検証。token の平文 HTTP fallback を作らない。 |
| Go 所有化とオフライン UX の衝突 | offline plan を Go golden と Swift executor で一致検証。Watch 単体、phone 不在、host 停止でも prepared queue の pause/seek/skip/repeat が動くこと。任意 queue 編集の制約は製品判断に明示。 |
| ID/DB/Sync の一括移行と欠損 | 複製データで playlist 重複/欠損、同名 album、歌詞訳、artwork、play count、remote-only 曲を照合。途中 kill と再実行、owner offline、disk full、duplicate history で破壊しないこと。 |
| 音声 hot path / relay / OS engine の競合 | Mac で output change、sleep/wake、embed終了とnext競合、tap permission、headless handoff、MTP抜去、CD cancelを検証。TV/phone の遅い Wi-Fi と再接続、Windows Wails で再生 parity を確認。 |

追加の実機観測値は first-audio latency、seek latency、最大 queue サイズ時の event decode、メモリ上限、scan/normalise 同時実行中の audio underrun、relay latency と drift。閾値は既存の実機 baseline を測って Phase 0/2 で固定する。根拠なしに「1秒未満」を保証しない。YouTube official embed の background / user-gesture / tap 動作と provider の利用可能な metadata/caption API は別途確認し、動作しない環境では正しい capability を返す。

## 10. ユーザーに決めてほしい製品上の論点

設計を止めるための質問ではない。以下の推奨を暫定決定として実装計画に織り込んだ。schema 選択、transport、ID、error 形式などの技術判断をユーザーへ投げ返さない。

| 製品判断 | 推奨・この案の前提 | 選ばなかった場合の影響 |
|---|---|---|
| 切断中の iPhone/Watch/TV で任意 queue 編集まで必須か | 初期は Go が準備した offline queue の再生・選択・repeat/shuffle 切替まで。任意編集は接続後。 | 必須なら Go policy を動かす対象 runtime の追加検証又は配布可能な編集 plan 言語を別設計する。Swift へ業務ロジックを戻す案は採らない。 |
| companion に library を変更させる既定権限 | 初期 grant は参照＋再生操作。YouTube追加・playlist編集はホストで許可した端末だけ。 | 全端末編集を既定にするなら pairing UI の scope preset を変える。技術的な一律全権 token には戻さない。 |
| 所有端末が不在の metadata / playlist 編集を即時反映する必要があるか | owner 復帰まで pending。play history は常に offline 記録して merge。 | 即時多端末編集が必須なら playlist 順序を含む conflict UX と CRDT を追加する。これは API の別名問題ではなく製品挙動の増加。 |
| ペア端末の有効期限と再ペア負担 | 365日、有効期間内の自動 rotation、revoke は即時。証明書予告なし変更は再ペア。 | 無期限を選ぶなら expiry policy だけ変更可能だが、scope/revocation/TLS は維持する。 |
| relay の期待値 | 初期は1台を主 target とした同伴再生。複数受信は許すが部屋間の厳密同期を保証しない。 | 同期 multiroom が必須なら timestamped media clock / jitter buffer / clock synchronisation を独立工程に追加し、ADTS over HTTP の採用を再評価する。 |

互換性不要、単一バイナリ、Go 所有、公式 YouTube のみ、`deviceAuthTokens`、QR redeem、旧名称を戻さないことは既決事項であり再決定を求めない。
