# P1-01 契約追補の実装報告

指定された10項目の契約追補と再生成は完了した。生成器の全テスト、再生成一致、イベント基盤テストは成功した。**受け入れ条件全体は未達**。全体 build/test は、既存の `internal/migration` にある型依存4箇所でコンパイルに失敗する。これは実行環境の制約ではなく、必須の契約変更と既存利用側コードの互換性の問題である。所有範囲外のコードや go.mod / go.sum は変更していない。コミット・サブエージェント・Swift ビルドは実行していない。

全 Go コマンドは `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod` を付けて実行した。`tools/apigen/ts/node_modules` は既に存在したためコピー不要。生成器内の TypeScript 呼出しと fixture 検証は `tools/apigen/ts` から `npx --no-install` を使用して成功した。

## Red

変更ファイル: `tools/apigen/integration_test.go` を追加。resourceId / lanes / 保存スキーマの不足、内部スキーマの存在と公開操作からの間接参照禁止、全 number の double と生成 Go の float64 を検証した。

実行場所: `tools/apigen`。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./... -run 'TestP1|TestAllNumbersUseFloat64' -count=1
```

出力（exit 1）:

```text
--- FAIL: TestP1IntegrationContract (0.11s)
    --- FAIL: TestP1IntegrationContract/EventSubscription (0.00s)
        integration_test.go:31: missing property EventSubscription.lanes
    --- FAIL: TestP1IntegrationContract/JobDefinition (0.00s)
        integration_test.go:27: missing schema JobDefinition
    --- FAIL: TestP1IntegrationContract/CredentialRecord (0.00s)
        integration_test.go:31: missing property CredentialRecord.secretRef
        integration_test.go:31: missing property CredentialRecord.needsPairing
        integration_test.go:31: missing property CredentialRecord.legacyPeerAddress
    --- FAIL: TestP1IntegrationContract/LegacyDeviceRecord (0.00s)
        integration_test.go:27: missing schema LegacyDeviceRecord
    --- FAIL: TestP1IntegrationContract/ReplicaProvenance (0.00s)
        integration_test.go:31: missing property ReplicaProvenance.unverifiedArtworkName
        integration_test.go:31: missing property ReplicaProvenance.originCountRaw
        integration_test.go:31: missing property ReplicaProvenance.quarantined
        integration_test.go:31: missing property ReplicaProvenance.originalValue
    --- FAIL: TestP1IntegrationContract/MigrationCommit (0.00s)
        integration_test.go:31: missing property MigrationCommit.appliedRevision
        integration_test.go:31: missing property MigrationCommit.backupRef
        integration_test.go:31: missing property MigrationCommit.summary
    --- FAIL: TestP1IntegrationContract/MigrationIdMapping (0.00s)
        integration_test.go:27: missing schema MigrationIdMapping
    --- FAIL: TestP1IntegrationContract/EventEnvelope (0.00s)
        integration_test.go:31: missing property EventEnvelope.resourceId
    integration_test.go:47: SelectionStatistic.lastSkippedAt must be optional
--- FAIL: TestP1InternalExposure (0.14s)
    integration_test.go:66: JobDefinition must exist and be x-internal
    integration_test.go:66: LegacyDeviceRecord must exist and be x-internal
    integration_test.go:66: MigrationIdMapping must exist and be x-internal
--- FAIL: TestAllNumbersUseFloat64 (0.13s)
    integration_test.go:131: schemas/SeekDirectiveAction/properties/positionSeconds must use format double
    integration_test.go:131: schemas/VisualisationFrame/properties/rms must use format double
    integration_test.go:131: schemas/VisualisationFrame/properties/fft/items must use format double
    integration_test.go:131: schemas/OfflineState/properties/positionSeconds must use format double
    integration_test.go:131: schemas/PlaybackProcessing/properties/targetLufs must use format double
    integration_test.go:131: schemas/DiagnosticSnapshot/properties/cpuPercent must use format double
    integration_test.go:131: schemas/DiagnosticSnapshot/properties/rms must use format double
    integration_test.go:131: schemas/LyricsCue/properties/endSeconds must use format double
    integration_test.go:131: schemas/LyricsCue/properties/startSeconds must use format double
    integration_test.go:131: schemas/SetNumber/properties/value must use format double
    integration_test.go:131: schemas/SetVolumeDirectiveAction/properties/volume must use format double
    integration_test.go:131: schemas/EngineReport/properties/positionSeconds must use format double
    integration_test.go:131: schemas/Track/properties/durationSeconds must use format double
    integration_test.go:131: schemas/NormalisationItemResult/properties/gainDb must use format double
    integration_test.go:131: schemas/PlaybackSettings/properties/targetLufs must use format double
    integration_test.go:131: schemas/PlaybackSettings/properties/defaultVolume must use format double
    integration_test.go:131: schemas/LoudnessMeasurement/properties/value must use format double
    integration_test.go:131: schemas/SeekPlaybackCommand/properties/positionSeconds must use format double
    integration_test.go:131: schemas/EqualiserBand/properties/frequencyHz must use format double
    integration_test.go:131: schemas/EqualiserBand/properties/gainDb must use format double
    integration_test.go:131: schemas/EqualiserBand/properties/q must use format double
    integration_test.go:131: schemas/SelectionStatistic/properties/score must use format double
    integration_test.go:131: schemas/NormalisationCreate/properties/explicitGainDb must use format double
    integration_test.go:131: schemas/NormalisationCreate/properties/targetValue must use format double
    integration_test.go:131: schemas/DiscTrack/properties/durationSeconds must use format double
    integration_test.go:131: schemas/SetVolumePlaybackCommand/properties/volume must use format double
    integration_test.go:151: generated Go must use float64 for every number, including array items
    integration_test.go:151: generated Go must use float64 for every number, including array items
    integration_test.go:151: generated Go must use float64 for every number, including array items
    integration_test.go:151: generated Go must use float64 for every number, including array items
    integration_test.go:151: generated Go must use float64 for every number, including array items
    integration_test.go:151: generated Go must use float64 for every number, including array items
    integration_test.go:151: generated Go must use float64 for every number, including array items
    integration_test.go:151: generated Go must use float64 for every number, including array items
    integration_test.go:151: generated Go must use float64 for every number, including array items
    integration_test.go:151: generated Go must use float64 for every number, including array items
    integration_test.go:151: generated Go must use float64 for every number, including array items
    integration_test.go:151: generated Go must use float64 for every number, including array items
    integration_test.go:151: generated Go must use float64 for every number, including array items
    integration_test.go:151: generated Go must use float64 for every number, including array items
    integration_test.go:151: generated Go must use float64 for every number, including array items
    integration_test.go:151: generated Go must use float64 for every number, including array items
    integration_test.go:151: generated Go must use float64 for every number, including array items
    integration_test.go:151: generated Go must use float64 for every number, including array items
    integration_test.go:151: generated Go must use float64 for every number, including array items
    integration_test.go:151: generated Go must use float64 for every number, including array items
    integration_test.go:151: generated Go must use float64 for every number, including array items
    integration_test.go:151: generated Go must use float64 for every number, including array items
    integration_test.go:151: generated Go must use float64 for every number, including array items
    integration_test.go:151: generated Go must use float64 for every number, including array items
    integration_test.go:151: generated Go must use float64 for every number, including array items
    integration_test.go:151: generated Go must use float64 for every number, including array items
    integration_test.go:160: generated Go has no float64 numbers
FAIL
FAIL	ux-music/tools/apigen	0.727s
FAIL
```

コミット案: `test: P1 統合の契約追補と非公開境界の回帰テストを追加`

## Green

変更ファイル:

- `api/OVERRIDES.md`
- `api/fixtures/event-known.json`
- `api/fixtures/event-unknown.json`
- `api/fixtures/field-F36.json`
- `api/generated/c/layout.golden.json`
- `api/generated/c/uxm_abi.h`
- `api/generated/go/types.gen.go`
- `api/generated/registry/openapi.yaml`
- `api/generated/registry/registry.go`
- `api/generated/swift/.gitignore`
- `api/generated/swift/Package.swift`
- `api/generated/swift/Sources/UXMAPIClient/Module.swift`
- `api/generated/swift/Sources/UXMAPIClient/openapi-generator-config.yaml`
- `api/generated/swift/Sources/UXMAPIClient/openapi.yaml`
- `api/generated/swift/Sources/UXMAPITypes/Operations.swift`
- `api/generated/swift/Sources/UXMAPITypes/openapi-generator-config.yaml`
- `api/generated/swift/Sources/UXMAPITypes/openapi.yaml`
- `api/generated/swift/Tests/UXMAPITests/FixtureTests.swift`
- `api/generated/swift/Tests/UXMAPITests/Fixtures/event-known.json`
- `api/generated/swift/Tests/UXMAPITests/Fixtures/event-unknown.json`
- `api/generated/ts/operations.ts`
- `api/generated/ts/schema.d.ts`
- `api/openapi.yaml`
- `tools/apigen/ts/test/fixtures.ts`

`tools/apigen/integration_test.go` には resourceId 必須の確認も追加した。`api/openapi.yaml` の追補後、`tools/apigen` で次を実行した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go run . generate
```

出力なし（exit 0）。契約変更に合わせてイベントと credential の fixture、TypeScript の型付き fixture を更新し、再度生成した。C の構造体や ABI サイズは変更せず、契約の SHA-256 表記のみ更新された。Swift のスキーマ・設定・fixture は生成器が更新し、Swift のコンパイル自体は実行していない。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./... -count=1
```

出力（exit 0）:

```text
ok  	ux-music/tools/apigen	8.838s
```

resourceId 必須化後、リポジトリルートで既存イベントテストも実行した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/events -count=1
```

出力（exit 0）:

```text
ok  	ux-music-sidecar/internal/events	1.008s
```

したがって resourceId の暫定任意化は行っていない。既存 Go producer は required な string のゼロ値を JSON に出力するため、テストが通るだけでは実リソース ID の設定を保証しない。

コミット案: `feat: P1 各担当の契約追補を反映して API 型を再生成`

## Refactor・検証補強

変更ファイル: `tools/apigen/integration_test.go`、`api/P1-INTEGRATION.md`（本書）。実装の整理は不要だったため生成器本体は変更していない。テストでは required 配列の一致確認に slices.Contains を使い、任意の JSON 値（null・真偽値・数値・文字列・配列・オブジェクト）、新規保存レコードの必須項目、負の itemPages / entityCounts の拒否、日時のない SelectionStatistic を検証した。

実行場所: `tools/apigen`。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./... -count=1
```

出力（exit 0）:

```text
ok  	ux-music/tools/apigen	6.884s
```

コミット案: `test: JSON 原値と移行要約の境界検証を補強して引継ぎを記録`

## 受け入れコマンド

実行場所: `tools/apigen`。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go run . check
```

出力（exit 0）:

```text
Generated files match the contract.
```

実行場所: リポジトリルート。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go build ./...
```

出力（exit 1）:

```text
# ux-music-sidecar/internal/migration
internal/migration/identities.go:228:28: cannot use pointer(float32(math.Min(n, math.MaxFloat32))) (value of type *float32) as *float64 value in assignment
internal/migration/identities.go:549:48: cannot use at (variable of struct type "time".Time) as *"time".Time value in struct literal
internal/migration/settings.go:80:31: cannot use float32(clamped) (value of type float32) as float64 value in assignment
internal/migration/settings.go:88:28: cannot use float32(n) (value of type float32) as float64 value in assignment
# ux-music-sidecar/cmd/spike-processtap
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/cmd/synctest
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/cmd/uxcore
ld: warning: ignoring duplicate libraries: '-lobjc'
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/... ./api/... -count=1
```

出力（exit 1）:

```text
?   	ux-music-sidecar/internal/analyzer	[no test files]
# ux-music-sidecar/internal/migration [ux-music-sidecar/internal/migration.test]
internal/migration/identities.go:228:28: cannot use pointer(float32(math.Min(n, math.MaxFloat32))) (value of type *float32) as *float64 value in assignment
internal/migration/identities.go:549:48: cannot use at (variable of struct type "time".Time) as *"time".Time value in struct literal
internal/migration/settings.go:80:31: cannot use float32(clamped) (value of type float32) as float64 value in assignment
internal/migration/settings.go:88:28: cannot use float32(n) (value of type float32) as float64 value in assignment
ok  	ux-music-sidecar/internal/apicore	0.650s
ok  	ux-music-sidecar/internal/application	2.237s
?   	ux-music-sidecar/internal/config	[no test files]
ok  	ux-music-sidecar/internal/diagnostics	0.847s
ok  	ux-music-sidecar/internal/events	1.892s
ok  	ux-music-sidecar/internal/instancelock	1.714s
ok  	ux-music-sidecar/internal/jobs	6.376s
ok  	ux-music-sidecar/internal/lyrics	1.341s
FAIL	ux-music-sidecar/internal/migration [build failed]
ok  	ux-music-sidecar/internal/nativebridge	2.557s
ok  	ux-music-sidecar/internal/pathutil	2.252s
ok  	ux-music-sidecar/internal/playlist	2.760s
ok  	ux-music-sidecar/internal/repository	4.857s
ok  	ux-music-sidecar/internal/scanner	2.502s
?   	ux-music-sidecar/internal/storage	[no test files]
ok  	ux-music-sidecar/internal/store	3.890s
ok  	ux-music-sidecar/internal/uxsync	2.107s
ok  	ux-music-sidecar/internal/youtube	1.841s
ok  	ux-music-sidecar/api/fixtures	1.949s
?   	ux-music-sidecar/api/generated/go	[no test files]
?   	ux-music-sidecar/api/generated/registry	[no test files]
FAIL
```

`internal/migration` 以外の全 internal / api パッケージは成功した。`git diff --check` も成功し、出力なし。

## 指定事項以外に決めた細部

- 型が明示されていなかった `originCountRaw` は、未検証の値を丸めず保存できる文字列とした。十進数の制約は付けない。
- 新設の件数型は周辺スキーマと同じ非負整数・上限 9007199254740991 とした。
- input / originalValue は型制約のないスキーマに nullable: true を指定し、null も含む JSON 値を許可した。
- 新規 EventLane と既存 EventEnvelope の inline enum を併存させ、既存の Go EventEnvelopeLane 型・定数の互換性を維持した。列挙値は同一。
- fixture は追加必須項目だけを補った。変更理由・依頼元は [OVERRIDES.md](OVERRIDES.md#p1-統合で受けた追補) に記録した。所有範囲の制約に従い progress/ へは書いていない。

## 他担当への依頼と残るリスク

- **P1-04**: `internal/migration/identities.go:228` の `pointer(float32(...))` を float64 のポインターへ、同ファイル549行の LastSkippedAt を `*time.Time` へ、`settings.go:80` と88行の float32 明示変換を float64 に追従させる。今回の必須変更のままで全体 build/test を成功させるには、この4箇所の利用側修正が必要。
- **P1-04**: 新しい CredentialRecord / ReplicaProvenance / LegacyDeviceRecord / MigrationIdMapping を保存処理に接続する。既存の storedMigration は entities 等を保持しているため、summary から結果を再構築する実装への切替が別途必要。今回の MigrationCommit には entity の全コピーを追加していない。新しい必須 summary の生成・既存保存データの読取りも確認する。
- **P1-06**: package 内部の Job 定義を新しい生成 JobDefinition へ置換する。
- **P1-07**: producer が resourceId に実際のリソース ID を設定する。現時点の空文字列は schema に適合するが、進捗の合流キーとしての意味を満たさない。lane filter を transport へ接続する。
- **P1-01**: 追加の契約変更が必要な場合は api/** の担当へ戻す。今回の契約追補は統括判断どおり適用済み。
- **統括担当**: 新規モジュールの依頼はない。必須の float64 化・日時任意化と、現時点で全体 build/test を成功させるという条件は、利用側の所有範囲を維持したままでは同時に満たせない。上記4箇所は P1-04 の担当修正で解消する。
- **残る制約**: 生成 Go の任意 JSON 値は interface{} と omitempty で表現されるため、明示 null と省略は Go で再エンコードした際に区別されない。schema は両方を受理する。今回、独自のシリアライズ処理は追加していない。

## ホストで確認すること

1. Swift パッケージを再生成・ビルドし、型・fixture のテストを実行する。新規内部スキーマ、任意 JSON 値、EventLane、double の生成対応を確認する。
2. P1-04 の型追従後、指定の受け入れ4コマンドをすべて再実行する。コンパイル後に出る保存形式の不一致も P1-04 で解消する。
3. summary による移行の再実行、1行ごとの ID 対応、未信頼アドレスの非公開保存、JobDefinition の再起動回復を統合検証する。
4. 各 transport で resourceId の実値と lanes 省略時の全レーン購読、指定時の絞込みを確認する。
