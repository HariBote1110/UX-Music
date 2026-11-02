# Phase 0: 単一 OpenAPI からの Go・TypeScript 生成実験

## 目的／仮説

2026-11-02。確定方針は [README §2](../../progress/api-redesign/README.md)、スキーマ規則は [astra-proposal §3](../../progress/api-redesign/astra-proposal.md)。単一の OpenAPI 3.0.3 から代表 DTO と HTTP 型を生成し、三状態 patch・discriminator・未知値・decimal string・バイナリ応答を共有できるか検証した。成果物はこのノートで、コードは破棄可能な実験用である。

**結果は条件付き採用。** Go と TS の既知の形は同一契約から生成できる。ただし「生成型だけで検証と未知フィールドの無損失往復も完成する」という仮説は棄却する。Swift は同じ契約と fixture による後続検証が必要である。

## 環境

| 項目 | 実測／固定版 |
|---|---|
| OS／Go | darwin/arm64、`go version go1.25.5 darwin/arm64` |
| Go 生成器 | `github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen v2.8.0` |
| Go runtime／nullable | `github.com/oapi-codegen/runtime v1.7.0`／`github.com/oapi-codegen/nullable v1.1.0` |
| OpenAPI 検証 | `github.com/getkin/kin-openapi v0.142.0` |
| Node／npm | `v26.0.0`／`11.12.1` |
| TS 生成器／型検査／実行 | `openapi-typescript 7.13.0`／`typescript 5.9.3`／`tsx 4.20.6` |
| probe 補助 | Python `3.14.0`、PyYAML `6.0.3` |
| 後続 Swift の指定版 | `apple/swift-openapi-generator 1.14.1`（ここでは未実行） |

ネットワーク取得、Swift build、シミュレータ、git commit は実施していない。Go の全コマンドはワークスペース内 GOCACHE、`GOPROXY=off GOFLAGS=-mod=mod` で実行した。nullable は既存モジュールキャッシュと go.sum に存在する版のみ使用し、spike の go.mod に直接依存として登録された。既存の kin-openapi と runtime も直接依存へ移動した。既存版の変更、Node 依存追加はない。

## 手順

唯一の編集元は [openapi.yaml](../codegen/openapi.yaml)。[fixtures/manifest.json](../codegen/fixtures/manifest.json) に **41 件（accept 31、reject 9、acceptUnknown 1）** を登録した。すべて有効な JSON 構文で、reject は契約上の不正を表す。Swift はこの fixture を変更せず再利用する。

採用した限定規則:

- object／union は名前付き schema、oneOf は `$ref` と明示 discriminator mapping。allOf 継承は使わない。
- `durationSeconds` は `number` + `format: double`。未指定の `number` が Go の float32 になるため。
- 参照の隣の `nullable` に依存せず、`NullableAlbumId` という nullable scalar を名前付きで定義した。wire は AlbumId と同じ opaque string。
- action 戦略は指定どおり各フィールドに `SetString | ClearValue` を使う。したがって durationSeconds の set も文字列になる。nullable 戦略では number のままである。
- free-form object は CallRequest.payload のみで、説明は `typed per operation by the registry`。SuccessResponse.result は、この代表実験では名前付き TrackPage に具体化した。全操作の result registry 生成までは実験していない。
- object の未知フィールドは禁止していない。Go の通常 struct による保持可否を別途検証する。
- `If-Match` は引用符付き ETag を渡せる string。Revision 本体の decimal string とは分ける。

初回 Red の実際の実行コマンド（リポジトリルート、出力は evidence に保存）:

```sh
GOCACHE=$PWD/api_redesign_research/codegen/go/.gocache GOPROXY=off GOFLAGS=-mod=mod go -C api_redesign_research/codegen/go test ./...
(cd api_redesign_research/codegen/ts && npx tsc --noEmit)
```

以後の検査は次でも再現できる:

```sh
python3 api_redesign_research/codegen/make_fixtures.py
# Red: 生成物が存在しない状態で以下の Go/TS 検査を実行した。
cd api_redesign_research/codegen/go
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./...
cd ../ts
npx tsc --noEmit
npx tsx test/fixtures.test.ts
```

生成・probe・再生成は次で再現できる（リポジトリルートから）:

```sh
sh api_redesign_research/codegen/generate.sh
python3 api_redesign_research/codegen/verify_reproducible.py
```

generate.sh 内の実コマンド（各ディレクトリへ移動後）:

```sh
# codegen/
python3 probe31.py
# codegen/go/
export GOCACHE="$PWD/.gocache" GOPROXY=off GOFLAGS=-mod=mod
go tool oapi-codegen --config cfg.yaml ../openapi.yaml
go tool oapi-codegen --config cfg-pointers.yaml ../openapi.yaml
go tool oapi-codegen --config cfg-31.yaml ../openapi-3.1.yaml
# codegen/ts/
npx --no-install openapi-typescript ../openapi.yaml --output gen/schema.d.ts
```

Go の主設定は models + std-http-server + strict-server + embedded-spec、`skip-prune: true`、`nullable-type: true`。比較用 cfg-pointers.yaml は nullable-type 無指定の models のみ。TS の生成フラグは `--output` のみで、enum や optional の変換は加えていない。型検査には `strict: true`、`exactOptionalPropertyTypes: true` を使う。Node の型定義が未導入のため、tsc は types.test.ts と生成型を検査し、fixtures.test.ts は tsx で実行する。Node 用の型 shim／依存は追加していない。

### TDD の実行記録

| 段階 | 主な変更ファイル | 実行コマンド／証拠 | 提案コミットメッセージ（未コミット） |
|---|---|---|---|
| Red | fixtures/**、make_fixtures.py、go/fixtures_test.go、ts/test/**、ts/tsconfig.json | 上記 go test／tsc。生成物がない状態で失敗。[Go 全出力](../codegen/evidence/red-go.txt)・[TS 全出力](../codegen/evidence/red-ts.txt) | `research: 共通契約 fixture と生成前の失敗テストを追加` |
| Red（追加観測） | go/semantics_test.go、go/server_test.go、Track.precision fixture | 同じ go test。未生成 pointergen で失敗後、精度 fixture が float32 への丸めを検出。[精度の出力](../codegen/evidence/red-precision.txt) | `research: 三状態と HTTP 応答および小数精度の期待を固定` |
| Green | openapi.yaml、go/cfg*.yaml、go/gen/**、go/pointergen/**、go/probe31/**、go/server.go、go/go.mod、go/*_test.go、ts/gen/**、probe31.py | generate.sh、go test、tsc、tsx。以下に最終出力を転記。[Go](../codegen/evidence/green-go.txt)・[TS](../codegen/evidence/green-ts.txt) | `research: 単一 OpenAPI から Go と TS を生成し境界挙動を検証` |
| 整理・再現性確認 | go/testdata/http.json、generate.sh、verify_reproducible.py、.gitignore、本ノート、INDEX.md | 上記検査後に再生成。5 ファイル SHA-256 一致。[全出力](../codegen/evidence/reproducible.txt) | `research: コード生成の再現性と採否および Swift 検証項目を記録` |

Red の抜粋:

```text
fixtures_test.go:12:2: package uxm-api-spike/gen is not in std (/usr/local/go/src/uxm-api-spike/gen)
FAIL uxm-api-spike [setup failed]
error TS2307: Cannot find module '../gen/schema' or its corresponding type declarations.
roundtrip mismatch: ..."durationSeconds":0.12345679,...
```

最終 Green の出力（TS の環境由来 deprecation 表示を除く）:

```text
ok  uxm-api-spike  0.398s
?   uxm-api-spike/gen         [no test files]
?   uxm-api-spike/pointergen  [no test files]
?   uxm-api-spike/probe31     [no test files]
# npx tsc --noEmit: 出力なし、exit 0
TestFixtures: accept=31, invalid JSON parsed without validation=9, detected unknown=1
TestPatchTriState: 14 fixture cases
TestUnsupportedRuntimeValidation: missing discriminator parses; generated types perform no checks
```

## 結果

OK は指定 fixture 範囲で成功、NG は標準生成物のみでは満たせない性質、workaround は追加設定／境界処理が必要な性質。TS の型検査の参照先は [types.test.ts](../codegen/ts/test/types.test.ts)、実行試験は [fixtures.test.ts](../codegen/ts/test/fixtures.test.ts)。表の各行に対応する試験名を付した。

| 形／性質 | Go | TypeScript | 根拠となる試験名 |
|---|---|---|---|
| Track の file／youtube、optional、artists、availability | OK | OK（kind narrowing） | Go `TestFixtures`、`TestDiscriminatorHelpers`／TS `TestFixtures`、`source`、`SourceKind` |
| ID／Revision／Cursor／ByteSize | OK（wire は文字列） | OK（wire は文字列） | Go `TestFixtures`／TS `RevisionString`、`ByteSizeString`、`TestFixtures` |
| Track の未知フィールドの保持 | **NG**、decode は通るが futureField が消える | OK（raw JSON の往復。型に未知プロパティはない） | Go `TestUnsupportedUnknownTrackFieldRoundtrip`／TS `TestFixtures` |
| nullable patch の省略／null／値 | workaround: `nullable-type: true` で OK | OK: optional と null は別型 | Go `TestNullableTriState`、`TestFixtures`／TS `PatchTitle`、`PatchAlbum`、`PatchDuration`、`TestPatchTriState` |
| nullable patch の既定 Go pointer | **NG**: null が省略に潰れる | OK（上行と同じ型） | Go `TestUnsupportedDefaultPointersLoseNull`／TS `PatchTitle`、`TestPatchTriState` |
| action patch の省略／clear／set | OK（duration の value も string） | OK（同じ制約） | Go `TestActionTriState`、`TestDiscriminatorHelpers`／TS `action`、`ActionDurationString`、`TestPatchTriState` |
| ApiError／ErrorDetails の全分岐 | OK | OK | Go `TestFixtures`、`TestDiscriminatorHelpers`／TS `details`、`TestFixtures` |
| CallRequest／CallResponse の全分岐 | OK（result は TrackPage の具体例） | OK | Go `TestFixtures`、`TestDiscriminatorHelpers`／TS `response`、`TestFixtures` |
| EventEnvelope／EventPayload の既知分岐 | OK | OK | Go `TestFixtures`、`TestDiscriminatorHelpers`／TS `event`、`EventKind`、`TestFixtures` |
| 未知 event kind の安全な検出／保持 | OK: raw union を保持、dispatch は error | workaround: typed cast 前に `knownEvent` で kind 検査 | Go `TestUnknownKindDetectableAndPreserved`／TS `TestFixtures` |
| oneOf の As*/From*、kind dispatch | OK（ただし As* 単体は kind を検証しない） | OK（discriminated union） | Go `TestDiscriminatorHelpers`、`TestUnsupportedAsHelpersDoNotValidateKind`／TS `source`、`event`、`action`、`response`、`details`、`job`、`media` |
| Job／JobResult の全分岐と warning | OK | OK | Go `TestFixtures`、`TestDiscriminatorHelpers`／TS `job`、`TestFixtures` |
| MediaResolution の全分岐 | OK | OK | Go `TestFixtures`、`TestDiscriminatorHelpers`／TS `media`、`TestFixtures` |
| 小数の意味的往復 | workaround: `format: double` で OK | OK | Go `TestFixtures/valid/Track.precision.json`／TS `TestFixtures` |
| 必須欠落・不正 enum・不正 revision・NaN 風文字列の拒否 | workaround: OpenAPI 検証が必要 | **NG**: 型生成器に runtime validator はない | Go `TestUnsupportedDecodeValidation`、`TestOpenAPIRequestValidationMiddleware`／TS `TestUnsupportedRuntimeValidation`、`TestFixtures`、`RevisionString` |
| strict HTTP、If-Match→412、Range→206／416、バイナリ＋ヘッダ | OK（最小 fake 実装） | OK（HTTP 型のみ、binary は string） | Go `TestStrictHTTP`／TS `BinaryIsString` |
| SSE 宣言／5 操作の transport metadata | OK（framing 自動生成は対象外） | OK（paths 型の生成） | Go `TestSchemaTransportMetadata`／TS `OperationNames`、`SSEIsString` |
| OpenAPI 3.1 probe | OK: 生成成功、64 型宣言は同じ | 未実験（3.0.3 のみ） | Go `TestOpenAPI31ProbeModelDeclarationsMatch`、`TestOpenAPI31ProbeGeneratesNullableSameTypes` |

invalid 9 件のうち Go の `json.Unmarshal` が拒否するのは number に `"NaN"` を渡す 1 件だけ。残る 8 件は必須、enum、pattern、oneOf の制約を通過する。すべて `VisitJSON` と kin-openapi の `openapi3filter.ValidateRequest` を用いたテスト用 middleware では拒否した。応答 DTO も検証できるよう、後者には DTO ごとの合成 request route を用いた。生成 strict handler 自体に schema validation を組み込んだわけではない。`TestUnsupportedStrictServerDoesNotValidateRequiredFields` は実際の `/v1/calls` に必須欠落を送り、200 になってしまう現状を固定する。HTTP の入力境界と bridge/Wails の registry 境界には明示的な検証が必要である。

unknown event の `acceptUnknown` は **schema 上有効という意味ではない**。schema validator は拒否する。受信側が typed decode／dispatch 前に未知 kind を検出し、再取得等に移れるという耐性の要件である。Go の ValueByDiscriminator は unknown error を返し、Discriminator と raw union の往復は成功する。TS の tiny check は kind だけを判定し、必須フィールドまでの検証は提供しない。

opaque ID は専用 schema に分けたが、Go では string alias、TS でも string となり、ID 同士の取り違えを型で防ぐ nominal typing は得られない。Revision の数字 pattern も型だけでは保証されない。byteSize／revision の大きな値は JSON number にせず、そのまま文字列で保存した。

### 3.1 probe と再生成

probe31.py は元文書をコピーして `openapi: 3.1.0` とし、nullable を `type: [元型, 'null']` に機械変換するだけ。v2.8.0 は **exit 0、stdout/stderr とも空、警告なしで生成した**。[openapi-3.1.yaml](../codegen/openapi-3.1.yaml) と [生成物](../codegen/go/probe31/models.gen.go) を残した。Go AST の比較で全64個の model／parameter 型宣言が3.0.3と一致し、nullable の省略／null／値の往復も同じだった。3.1 の他機能・TS・Swift は試していない。

再生成前後の SHA-256 は5対象すべて一致した。比較対象は 3.1 コピー、Go 主生成物、既定 pointer 比較物、3.1 probe 生成物、TS 生成型である。未追跡ファイルを含むため git diff だけに依存せず、バイト列で差分ゼロを確認した。fixture は期待値の正として読み、Go の既知 fixture 往復はキー順だけを無視して比較する。既知の Track extra 欠落は別の UNSUPPORTED 試験で明示的に差分を検証し、成功扱いで隠していない。

## 結論（採用／棄却）

**採用:** OpenAPI 3.0.3 の名前付き oneOf＋明示 mapping、decimal string、binary、`format: double`、Go v2.8.0 と TS 7.13.0 の組合せを、Go／TS の次段階の基準とする。patch は **nullable 戦略＋Go の `nullable-type: true` を推奨**する。省略／解除／設定を自然な JSON で保ち、durationSeconds を数値のまま扱え、全14 patch fixture が往復できた。明示 action 戦略も動くが、指定された SetString 統一では duration が文字列になり、契約と処理が冗長になる。

**棄却:** 既定 pointer による nullable patch、生成 Go decoder／strict handler だけでの検証、As* 単体による branch 判定、TS の型 assertion を runtime 検証とする設計、生成 struct だけで未知フィールドを保持できるという想定。未知 field の保持が必須という原案の要件は、通常の Track struct では未達であり、raw JSON の保持等を別途決める必要がある。

**3.0.3 は Go／TS では適切と確認できたが、三言語共通基準としての最終確定は Swift 待ち。** 3.1 は今回の Go では成功したため、「Go が未対応だから3.0.3」という主張は棄却する。一方、この実験から3.1へ変更する利益は得られず、Swift との共通 subset を固定する現行3.0.3方針を維持する。

## 次の一手（Swift／ホスト側）

1. **同じ openapi.yaml** を apple/swift-openapi-generator **1.14.1** に渡し、DTO-only target と HTTP client target を分けて macOS／iOS／watchOS／tvOS で compile する。ここで schema の書換えが必要なら三言語を同時に再検証する。
2. manifest の41 fixtureを無変更で decode→encode する。nullable の省略／null／値は Swift の通常の Optional と decodeIfPresent だけで潰れないか確認し、明示的 null wrapper の必要性を判断する。NullableAlbumId への参照、action 全分岐も検証する。
3. discriminator mapping、全 oneOf branch、未知 kind の安全な検出、欠落 discriminator／必須 field／不正 enum／pattern の拒否を検証する。unknown event は通常の成功 decode と同一視せず、raw envelope を読んで再取得へ移れることを確認する。
4. Track の未知 field が保持されるか、保持できないなら Go／Swift 共通で raw JSON をどこに残すか決める。小数精度、decimal string、opaque Cursor、日時も往復比較する。
5. audio/* が Data／HTTPBody 等のストリームとして扱われ、JSON base64 へ変換されないこと、Range／Content-Range／ETag／Accept-Ranges、412／416 の型を確認する。SSE extension は framing adapter が必要で、HTTP 型生成だけで購読は完成しない。
6. Sendable／concurrency、URLSession の取消・streaming・backpressure、最小 OS をホストで検証する。今回の固定 Range 1件を扱う fake server は、Range 全仕様・実機音声・メモリ性能の証拠には使わない。

コミットは実施していない。上記の提案メッセージで、ホスト側が必要な単位に分けてコミットできる。
