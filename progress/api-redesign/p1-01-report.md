# P1-01 実装報告

## 結果

操作143件、公開event kind 17種類、error code 23種類。fixtureは220件、そのうち保存台帳への対応がF01–F59の59件。イベント元台帳の50行には内部化・削除・結果参照への移設も含まれるため、公開kind数とは一致しない。

契約、生成器、Go/registry/TS/Swift package入力/Cの生成物を作成した。業務処理は追加していない。サブエージェント、ネットワーク経由の依存取得、git write、Swift build/testは実行していない。

## Red

変更ファイル:

- `tools/apigen/go.mod`, `go.sum`, `.gitignore`
- `tools/apigen/contract_test.go`
- `tools/apigen/ts/package.json`, `package-lock.json`。指定どおりPhase 0からNodeツールをコピーし、`node_modules` はgit管理外。

コマンド（`tools/apigen` 内）:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./... -run 'TestContractCompleteness|TestGeneratedReproducibility|TestExposure|TestFixtureRoundTrip|TestABILayout' -count=1
```

契約未作成での実出力:

```text
--- FAIL: TestContractCompleteness (0.00s)
    contract_test.go:33: open ../../api/openapi.yaml: no such file or directory
--- FAIL: TestExposure (0.00s)
    contract_test.go:45: open ../../api/openapi.yaml: no such file or directory
--- FAIL: TestGeneratedReproducibility (0.00s)
    contract_test.go:51: open ../../api/openapi.yaml: no such file or directory
--- FAIL: TestFixtureRoundTrip (0.00s)
    contract_test.go:52: open ../../api/openapi.yaml: no such file or directory
--- FAIL: TestABILayout (0.00s)
    contract_test.go:53: open ../../api/openapi.yaml: no such file or directory
FAIL
FAIL    ux-music/tools/apigen    0.427s
FAIL
```

コミット案: `test: API契約の完全性・公開範囲・生成再現性の失敗テストを追加`

## Green

変更ファイル:

- `api/openapi.yaml`, `OVERRIDES.md`, `abi/uxm_abi.h`
- `api/fixtures/manifest.json`, JSON fixture群、`roundtrip_test.go`
- `tools/apigen/main.go`, `layout.go`, `templates/Package.swift`, `templates/FixtureTests.swift`
- `tools/apigen/ts/generate.ts`, `tsconfig.json`, `test/fixtures.ts`, `test/node.d.ts`
- `api/generated/{go,registry,ts,swift,c}/**`
- root `go.mod`, `go.sum`
- 台帳パーサーも更新。表外のavailability通知、同一kindの進捗payloadを省略せず照合した。

Redと同じテストコマンドの成功時出力:

```text
ok      ux-music/tools/apigen    7.290s
```

初回の全テスト（追加の境界条件検査を含む）:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./... -count=1
```

```text
ok      ux-music/tools/apigen    6.773s
```

コミット案: `feat: 統一OpenAPI契約と三言語・C ABI生成器を実装`

## Refactor・最終検証

変更ファイル:

- Goの生成器・テストをgofmtし、C probeの文字列処理を整理。
- `tools/apigen/contract_test.go` にカタログのL/B/Wとの全件照合、保存propertyの実データ存在検査、追加の契約境界条件検査を追加。
- `api/openapi.yaml` と生成物を最終照合。detachを本人receiver.reportでもLAN公開する形へ修正。lease認証、共有エラーヘッダー、型付きscope一覧、Setのenum制約を明記。
- エラー表の抽出は単語だけの `unauthenticated` / `cancelled` も含むよう強化。除外されていた2コードとfixtureを追加し、最終23コードを確認。
- `api/fixtures/roundtrip_test.go` は未知kindを生成unionのdiscriminator helperで検出し、未知payloadの往復も検査。
- `tools/apigen/ts/test/fixtures.ts` は全fixtureの型と内容の一致、誤ったoperation/request型のcompile時拒否を検査。
- SwiftPMビルド成果物のgitignoreと比較対象外処理を追加。
- 一時的な契約起草用スクリプトを削除。契約を再作成する別の編集元は残していない。
- `api/README.md`, `P1-01-REPORT.md` を追加。

最終コマンド（`tools/apigen` 内）:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./... -run 'TestContractCompleteness|TestGeneratedReproducibility|TestExposure|TestFixtureRoundTrip|TestABILayout' -count=1
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go run . check
```

```text
ok      ux-music/tools/apigen    8.592s
Generated files match the contract.
```

rootでの最終コマンド:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go build ./api/...
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./api/...
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go build ./...
```

API build/vetは出力なしで成功。全体buildの出力は後掲。いずれもexit 0。

コミット案: `refactor: 生成処理を整理し台帳・transport・fixtureの照合を強化`

契約SHA-256: `682cd9b3b55720b064798012273c90fe1e6a59d04c19438d9d679cb0b84f54cc`。

## 生成上の構造化

生成器が扱えず型の意味を変更した箇所はない。次の構造を明示した。

- 元台帳の `jobs / progress` は6種類のpayloadを共有する。外側は `jobs.progress → JobProgressEvent`、内側の `progress` は `JobProgressPayload` のdiscriminator付きunionとした。各元payloadの名前を維持し、kindを増やして元台帳を改変しない。
- Setは値の型ごとのnamed objectと共通ClearValue。数値・整数・bool・配列を文字列に変換しない。enum設定やfeature scopeにも専用Setを設けた。Goのunionはoapi-codegen標準のRawMessageとhelperを使う。
- 各操作にpath/query/header/bodyを束ねる名前付きRequest、HTTP JSON成功用の具体Responseを設けた。registryとTS mapは共通Requestと結果DTOを参照する。
- MediaResource、engine report/result、Job result/item、directive actionも名前付きmemberの閉じたunionとした。relayはRange非対応のstream descriptorを使い、immutable mediaのRangeヘッダーを流用しない。
- openapi-typescript APIのASTを標準printerで出力し、生成元SHAのコメントヘッダーを添えるだけで、生成された型の置換・修正はしていない。

生成物の先頭ヘッダーの扱い: byte同一性が必要なspecコピーとfixtureコピーはそのまま保存する。Swift manifestは必須のtools-versionを先頭行に保つ。JSON goldenはコメントを入れず `_generated.notice` にSHAと生成通知を置く。それ以外は生成通知とSHAのコメントヘッダーを付ける。

## 資料との不一致・今回の選択

- カタログにlocal invitation cancelがない。要求を優先して `cancelPairingInvitation` を追加し、OVERRIDESに根拠を記載した。151件 − 削除9件 ＋ 追加1件 = 143件。
- scope localの `reloadTrackTags`、Sync policy/runは `/local/` 配下へ移した。detachは本人receiver.reportのLAN操作を維持し、local管理者の許可は追加条件として記載。
- F25/F35/F55は廃止済みなので、fixtureはactive fieldを再導入せずMigrationIssueの処置記録を指す。private保存DTOはx-internalにし、公開操作から参照しない。
- default device scopesは全feature scope。最上位決定を優先してsync.read/writeも含む。local/devices.manageはfeature scope enumにも含めない。
- uploadのlibrary.write「または」sync.writeを `x-scope-mode: any` で示した。Job・event・engineの追加認可条件はoperationのdescriptionを含め後続unitが適用する。
- C関数名はstart_gui/run_headless、invoke/cancel/set_completion_handler、read_clock/read_fftなどへ統一。clockの旧state欄はstructSizeとし、再生状態はsessionで扱う。callbackのCLOSED/OPEN/CLOSE通知でsubscription終了とdialog取消を表す。
- shared failureのHTTP statusはastra表に従う。cancelledはcompletion専用、resync_requiredはevent-controlでHTTP statusを割り当てない。range_not_supportedは400。

## root moduleの依存差分

追加:

- `github.com/oapi-codegen/runtime v1.7.0`
- その必要依存 `github.com/apapsch/go-jsonmerge/v2 v2.0.0`（indirect）

MVSによる既存requirementの上昇は5件:

| module | 変更前 | 変更後 |
|---|---|---|
| github.com/labstack/echo/v4 | v4.13.3 | v4.15.1 |
| github.com/mattn/go-colorable | v0.1.13 | v0.1.14 |
| golang.org/x/crypto | v0.36.0 | v0.46.0 |
| golang.org/x/net | v0.38.0 | v0.48.0 |
| golang.org/x/text | v0.23.0 | v0.32.0 |

root go.sumは必要なchecksumを20行追加し、既存行の削除なし。kin-openapiと生成器用x/toolsの新規requirementはrootへ追加していない。generatorのmoduleは独立。

## 全体buildの変更前後

変更前もrootの同じ環境変数で `go build ./...` がexit 0。出力:

```text
# ux-music-sidecar/cmd/spike-processtap
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/cmd/synctest
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/cmd/uxcore
ld: warning: ignoring duplicate libraries: '-lobjc'
```

変更後もexit 0。実出力:

```text
# ux-music-sidecar/cmd/spike-processtap
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/cmd/synctest
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/cmd/uxcore
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar
ld: warning: ignoring duplicate libraries: '-lobjc'
```

## ホストでの確認と残るリスク

ホストでは `api/generated/swift` の `swift build` / `swift test` を実行し、macOS 14 / iOS 17 / watchOS 10 / tvOS 17を対象にUXMAPITypesとUXMAPIClientの両targetをcross-build・テストする。fixtureのSetString/ClearValue/省略・0/空配列・日時・未知kindの検出も確認する。3つのApple依存は要求された版にexactで固定している。

今回、Swift生成pluginの実行と4 OSでのcompile結果はまだない。特に全契約へ拡大したunionとclientの生成をホストで確認する必要がある。C layoutはこのホストarchitectureでccにより実測し、clockは56 byte・8 byte alignmentを保持する。別architectureへABIを展開する場合もlayoutを照合する。

型の往復とschemaの完全性は検証済み。現在のscope、owner/origin、状態遷移などの業務検証・認可・配送・永続化を実装したとはしていない。これらはP1-02以降の受入試験で検証する。生成型への独自validatorは追加していない。
