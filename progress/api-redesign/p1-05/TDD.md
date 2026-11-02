# P1-05 TDD と検証記録

すべて repository root で実行した。各 Go コマンドに指定の cache・offline module 設定を付けた。git commit は実行していない。

## Red

変更ファイル: `facade_test.go`。実 repository と response validation 有効の dispatcher を使うテスト、および fake port を先に追加した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/application -count=1
```

```text
# ux-music-sidecar/internal/application [ux-music-sidecar/internal/application.test]
internal/application/facade_test.go:55:53: undefined: Caller
internal/application/facade_test.go:55:102: undefined: TrackInventory
internal/application/facade_test.go:73:68: undefined: Caller
internal/application/facade_test.go:74:65: undefined: Caller
internal/application/facade_test.go:75:59: undefined: Caller
internal/application/facade_test.go:76:71: undefined: Caller
internal/application/facade_test.go:77:73: undefined: Caller
internal/application/facade_test.go:78:64: undefined: Caller
internal/application/facade_test.go:79:64: undefined: Caller
internal/application/facade_test.go:80:62: undefined: Caller
internal/application/facade_test.go:80:62: too many errors
FAIL ux-music-sidecar/internal/application [build failed]
FAIL
```

コミット案: `test: application facade の契約投影と要求効果のテストを追加`

## Green

変更ファイル: `ports.go`、`facade.go`、`projections.go`、`errors.go`、`facade_test.go`。生成 DTO を使う port、登録、可用性、投影、エラー変換を実装した。fixture の補完データを DeviceId と最小文字数の契約に合わせた。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/application -count=1
```

```text
ok  	ux-music-sidecar/internal/application	0.908s
```

コミット案: `feat: 型付き port と repository を使う application facade を実装`

## Refactor と回帰確認

変更ファイル: 上記 Go ファイルと `projections_test.go`、`INTEGRATION.md`、`TDD.md`。

登録対象と可用性を一つの route 定義に統合した。非空 AlbumTrackPage、全 Job 操作の登録、repository の Job/identity を優先する投影を確認する追加テストは修正前に失敗した。これらを修正し、最終的に 65 操作を登録した。一時的な作成補助スクリプトは削除した。

追加検証では可用性の local/remote/downloading/unavailable/officialPlayerRequired、FileLocator 欠損、ゼロ値の Settings patch、capabilities の理由、並行 Invoke、nil port を確認した。manifest の既存 fixture は対応 schema と要求 body に利用し、存在しない入力は必須 property から補完した。revision を比較する smoke テストでは、その時点の repository revision に置き換えた。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/application -count=1
```

```text
ok  	ux-music-sidecar/internal/application	1.750s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/application -run 'TestFacadeProjection|TestRequestEffects|TestCapabilityUnavailable' -count=1
```

```text
ok  	ux-music-sidecar/internal/application	0.791s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/application -count=1 -race
```

```text
ok  	ux-music-sidecar/internal/application	4.815s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/application
```

出力なし、終了コード 0。

コミット案: `refactor: facade の登録定義と投影処理を共通化し回帰検証を拡充`
