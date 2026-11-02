# Phase 0: 同一 OpenAPI 3.0.3 からの Swift 生成実験（Part A）

## 目的／仮説

2026-11-02。[codegen-go-ts.md](codegen-go-ts.md) の「次の一手」を実施した。Go／TS に使った **無変更の** [openapi.yaml](../codegen/openapi.yaml)（OpenAPI 3.0.3）と [41 fixture](../codegen/fixtures/manifest.json) を apple/swift-openapi-generator に渡し、macOS／iOS／watchOS／tvOS で意味のある Swift 型が得られるかを検証した。

| 仮説 | 反証条件 |
|---|---|
| H1: 同一 yaml を無変更で生成でき、全 accept fixture が往復する | 生成失敗、または yaml の書換えが必要 |
| H2: types のみ（DTO-only）の target を、HTTP client 抜きで作れる | client 生成と型生成を分離できない |
| H3: nullable の三状態（省略／null／値）が生成型だけで保たれる | null が省略に潰れる（Go の pointer と同じ失敗） |
| H4: 生成 Codable だけで必須・enum・oneOf・pattern を拒否できる | 拒否されない fixture がある |
| H5: 4 プラットフォームすべてでコンパイルできる | いずれかの cell が失敗 |

## 環境

| 項目 | 値 |
|---|---|
| ホスト | macOS 26.6.2、arm64 |
| Xcode／Swift | Xcode 26.5 (17F42)、Swift 6.3.2（tools-version 6.0、言語モード 6） |
| SDK | macosx26.5／iphoneos26.5／watchos26.5／appletvos26.5 |
| シミュレータ runtime（実在） | iOS 27.0（24A5355p）、watchOS 27.0、tvOS 27.0（24J5289o）。**26.5 の iOS／watchOS runtime はあるが、iPhone 17 等の指定 UDID は 27.0 側**、tvOS は 27.0 のみ（SDK 26.5 でビルドして 27.0 runtime で動かす構成になる） |
| swift-openapi-generator／runtime／urlsession | 1.14.1／1.13.1／1.3.2（`exact:`、Package.resolved で確認）。推移依存: OpenAPIKit 6.4.0、swift-http-types 1.8.0、Yams 6.2.2 ほか |
| runtime／urlsession の最小 OS | macOS 10.15・iOS 13・tvOS 13・watchOS 6。**指定した macOS 14／iOS 17／watchOS 10／tvOS 17 で足りる（引上げ不要）** |

パッケージ: [codegen/swift](../codegen/swift/)。`UXMAPITypes`（`generate: [types]`）、`UXMAPIClient`（`generate: [client]` + `additionalImports: [UXMAPITypes]`）、比較用 `UXMAPITypesTriState`（後述）、テスト `UXMAPITests`（Swift Testing）。`openapi.yaml` と `Fixtures` は symlink で元ファイルを指し、複製していない。

## 手順

```sh
cd api_redesign_research/codegen/swift
swift test                      # macOS。Red は設定ファイルを外した状態で commit 47f852da
./matrix.sh macOS 'generic/platform=macOS'                     # 以下 iOS / iOS Simulator / watchOS / watchOS Simulator も同様
xcodebuild test -scheme UXMAPI-Package -destination 'platform=iOS Simulator,id=5420F836-E4E0-4D94-A28D-277C46D486BD' \
  -derivedDataPath DerivedData -skipPackagePluginValidation -skipMacroValidation -collect-test-diagnostics never
# tvOS（xcodebuild では不可。下記）
swift build --target UXMAPITypes --sdk "$(xcrun --sdk appletvos --show-sdk-path)" --triple arm64-apple-tvos17.0 --scratch-path .build-tvos-tvOS
```

TDD: Red（[evidence/red-swift-test.txt](../codegen/swift/evidence/red-swift-test.txt)、生成設定が無く plugin が失敗）→ Green（[evidence/green-swift-test-macos.txt](../codegen/swift/evidence/green-swift-test-macos.txt)）。Green に至るまでの実測修正は 3 つ: (1) `.copy` の symlink が dangling になる→`.process`（後述）、(2) 未知 event の失敗は `dataCorrupted` でなく `keyNotFound`、(3) null patch の 3 行は往復不能（期待どおりで、UNSUPPORTED 試験に分離）。

## 結果

### 生成物の事実

- `Components.Schemas.*`（struct／oneOf は `@frozen enum`）、`Operations.*`、`APIProtocol`（types 側）、`Client`（client 側）。plugin は build 時生成で、生成物はリポジトリに入らない。
- **types と client の分離は可能**: 設定の `generate` で出し分け、client 側は `additionalImports` で UXMAPITypes を import する。UXMAPITypes は OpenAPIRuntime のみに依存（URLSession transport 非依存）で、Mac bridge や watchOS が DTO だけを使える。client は型を再生成しない（空ファイルの Types*.swift が出るだけ）。
- 命名は既定の defensive。例: `EventPayload` の case は `queue_period_changed`、`readMedia` のヘッダは `Content_hyphen_Range`、ボディは `.audio__ast_`。`namingStrategy: idiomatic` は未検証（ここでは既定のまま採用判断を行わない）。
- 生成 struct の Codable は **Swift 標準の合成**（`decodeIfPresent`）。`format: uri` は `String`、`uuid` も `String`、`date-time` のみ `Foundation.Date`。

### 結果表（fixture／形 × 結果）

OK＝指定範囲で成功。NG＝標準生成のみでは満たせない。

| 形／性質 | Swift 結果 | 根拠となる試験名（`Tests/UXMAPITests`） |
|---|---|---|
| accept 31 件のうち 27 件（Track local／youtube／precision、TrackPage、ApiError、CallRequest／Response、EventEnvelope queue／job、Job、MediaResolution、Actions patch 7 件、Nullable patch の omitted／値 4 件）の decode→encode→意味比較 | **OK** | `FixtureTests.acceptRoundtrip`（27 行） |
| Nullable patch の明示 null 3 件（title／albumId／durationSeconds） | **NG**: null が省略に潰れ `{}` で再出力 | `FixtureTests.unsupportedNullRowsLost`、`PatchTests.unsupportedGeneratedCollapsesNull` |
| Track の未知フィールド（Track.extra） | **NG（欠落）**: Go と同じく `futureField` を捨てる。他のキーは保持 | `FixtureTests.unsupportedExtraTrackFieldDropped` |
| reject 9 件 | decode だけで拒否 **7 件**、拒否されない **2 件**（下表） | `FixtureTests.rejectByDecode`（9 行）、`unsupportedPatternNotEnforced`、`unsupportedLiteralNullAccepted` |
| acceptUnknown（未知 event kind） | **OK（検出可）**: クラッシュせず `DecodingError.keyNotFound(kind)` を throw、メッセージに `future.event`。raw envelope（payload を `OpenAPIObjectContainer`）での再読込で `cursor` 等を取得可 | `FixtureTests.unknownEventKind` |
| oneOf discriminator dispatch 全分岐 | **OK**: TrackSource(file/youtube)、ErrorDetails、CallResponse、EventPayload、JobResult、MediaResolution 3 種。未知／欠落 discriminator は throw | `DiscriminatorTests.*` |
| Actions patch の全分岐（omitted／clear／set × 3 フィールド） | **OK**（durationSeconds の set は String） | `PatchTests.actionsBranches`（7 行） |
| decimal string・Cursor | **OK**: `Revision`／`ByteSize`／`Cursor` は `typealias = String`（9007199254740993 を保持）。durationSeconds は `Double`（0.123456789012345 が厳密一致） | `FixtureTests.decimalStringsAndCursor` |
| 日時 | 既定の `JSONDecoder` では `occurredAt` を **decode できない**。runtime の `DateTranscoder(.iso8601)` を使う decoder が必要（生成 client は内部で使う）。Mac bridge／watchOS が client なしで JSON を扱う場合はこの設定が必須 | `FixtureTests.unsupportedDefaultDecoderDates` |
| readMedia のバイナリ | **OK**: 200／206 とも `HTTPBody`（非同期ストリーム）。`Data`／base64 ではない。Range 要求ヘッダと Content-Range／ETag／Accept-Ranges は型付き。416 は `FailureResponse` | `OperationShapeTests.readMediaIsHTTPBody`、`readMediaStreams` |
| SSE の応答型 | `subscribeEvents` の 200 は `.text_event_hyphen_stream(HTTPBody)`、**生成器は SSE を型付けしない**。runtime 付属の `asDecodedServerSentEventsWithJSONData(of: EventEnvelope.self)` で `EventEnvelope` に復号できる | `OperationShapeTests.sseShape` |
| client の形 | `Client: APIProtocol`、5 operation すべて、URLSession transport で生成 | `OperationShapeTests.clientShape` |

reject 9 件の内訳:

| fixture | decode のみ | 理由 |
|---|---|---|
| Track.missing-discriminator／missing-required／source-missing-required、CallRequest.missing-required、TrackMetadataPatchActions.missing-value | 拒否 | 必須キー欠落（合成 Codable は非 Optional を必須化） |
| Track.invalid-enum | 拒否 | enum は raw-value enum |
| Track.nan-string | 拒否 | `durationSeconds: Double` に文字列は不可 |
| **Track.revision-nondigit**（pattern） | **拒否されない** | `Revision` は `String` の alias で pattern を見ない。Go／TS と同じく明示 validator が必要 |
| **TrackMetadataPatchActions.literal-null** | **拒否されない** | Optional の `decodeIfPresent` が null を nil（省略）にする。上記三状態問題と同根 |

### 三状態 patch の判定

- 生成された `TrackMetadataPatchNullable` は `title: String?` 等の単純 Optional。生成器に `nullable` を二重 Optional／wrapper にする設定は見つからなかった（設定項目は generate／accessModifier／additionalImports／filter／namingStrategy／nameOverrides／typeOverrides／featureFlags）。**そのままでは NG**。
- **`typeOverrides.schemas` で解決できる**: `TrackMetadataPatchNullable: TrackMetadataPatchTri` と設定し、手書き型（`Patch<T> = omitted | null | value`、`contains` と `decodeNil` を使う ~50 行）に差し替える。`UXMAPITypesTriState` target が実例で、7 行すべて往復し（`TypeOverrideTests.overriddenNullableRoundtrip`）、operation の入力 `updateTrackMetadata` のボディ型も差し替わる（`operationInputUsesOverride`）。手書き型単体の三状態区別は `PatchTests.wrapperDistinguishes`／`wrapperRoundtrip`。手書き型の追加は schema ごとに必要。

### コンパイル行列（`xcodebuild build`、パッケージ scheme）

| scheme＼destination | macOS | iOS | iOS Simulator | watchOS | watchOS Simulator | tvOS | tvOS Simulator |
|---|---|---|---|---|---|---|---|
| UXMAPITypes | pass | pass | pass | pass | pass | **xcodebuild 不可**／swift build pass | **xcodebuild 不可**／swift build pass |
| UXMAPIClient | pass | pass | pass | pass | pass | 同上 | 同上 |
| UXMAPITypesTriState | pass | pass | pass | pass | pass | 同上 | 同上 |

tvOS の xcodebuild 失敗（最初のエラー全文）: `Unable to find a destination matching the provided destination specifier: { generic:1, platform:tvOS }` ／ 一覧に `error:tvOS 26.5 is not installed. Please download and install the platform from Xcode > Settings > Components.`（ホストに tvOS 26.5 platform が無い。SDK 自体は存在し、runtime は 27.0 のみ。生成 package の問題ではない）。代替として SwiftPM のクロスコンパイル `swift build --sdk <appletvos|appletvsimulator SDK> --triple arm64-apple-tvos17.0[-simulator]` を 3 target × 2 で実行し全 pass（[evidence/matrix](../codegen/swift/evidence/matrix/)）。ビルド警告は生成コードの `public import` 未使用（約 27 件）で、エラーはない。

### テスト実行

| 実行 | 結果 |
|---|---|
| macOS `swift test` | 29 tests／5 suites pass（パラメータ行はまとめて 1 test として数える） |
| iPhone 17 simulator（iOS 27.0 runtime）`xcodebuild test` | 29 tests／5 suites pass（[evidence/test-iossim.log](../codegen/swift/evidence/test-iossim.log)） |

資源の注意: fixture を symlink 経由で束ねるとき、`resources: [.copy("Fixtures")]` は **symlink のまま** バンドルへ入り、相対リンクが切れて読めなかった。`.process("Fixtures")` はディレクトリを平坦化して実体をコピーする。fixture の基底名は valid／invalid 間で一意なので、テストは manifest の相対パスの末尾名で引く（macOS と simulator の両方で動作）。

## 結論

| 項目 | 判定 |
|---|---|
| OpenAPI 3.0.3 ＋ swift-openapi-generator 1.14.1 を Swift の生成系とする（yaml は無変更で生成成功） | **採用**。openapi-swift-variant.yaml は不要だった |
| types のみの DTO target と client target の分離 | **採用**（`generate` と `additionalImports`） |
| 生成 Codable だけを入力検証とする | **棄却**（pattern と null-as-clear が通る。Go／TS と同様に明示 validator が要る） |
| nullable 三状態を生成型で表す | **棄却（そのままでは）／`typeOverrides` ＋手書き `Patch<T>` で OK**。契約を Set／Clear の action 戦略にすれば手書きは不要で、全分岐が生成型で往復する。Go の推奨（nullable）を維持するなら Swift は手書き型を 1 つ持つ |
| Track の未知フィールドを生成型で無損失保持 | **棄却**（Go と同じ。保持が必須なら raw JSON を別途保持する設計が必要） |
| 未知 event kind の安全な検出 | **採用**（throw＋raw envelope fallback で再取得へ移れる） |
| バイナリ応答の `HTTPBody` ストリーム | **採用** |
| SSE | **部分採用**: 型付きの購読は生成されず、`HTTPBody` を runtime の SSE decoder に通す adapter が必要 |
| 4 プラットフォームのコンパイル | **採用**（tvOS は xcodebuild でなく SwiftPM クロスビルドで確認。ホストの platform 欠落が原因） |

## 次の一手／未検証事項

- 日時は Date 型になり、DateTranscoder 設定が必須。client を使わない箇所（Mac bridge の JSON 経路）で同じ transcoder を共有する薄い層が要る。小数秒付き時刻（`iso8601WithFractionalSeconds`）の契約化も未決。
- `namingStrategy: idiomatic`、`filter`（必要 operation だけ生成）、`nameOverrides` による case 名の整形は未検証。
- client の実通信（URLSessionTransport の取消・ストリーム・pinning delegate との結合）は [tls-client-spike.md](tls-client-spike.md) の領域。生成 client が独自 `URLSession` を受け付ける点は未確認（`URLSessionTransport.Configuration(session:)` の存在は未実測）。
- tvOS の実機／simulator での実行は、platform 26.5 のインストール後に `xcodebuild test` で再確認が必要（このホストでは 27.0 runtime のみ）。
- 大きな契約（数百 schema）での生成時間・コンパイル時間は未測定。本 spike の生成は初回約 50 秒（plugin ビルド込み）。
