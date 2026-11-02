# P1-06 契約追補への追従

パッケージ独自の保存定義を `apitypes.JobDefinition` に置換し、jobId・operationId・ownerDeviceId も保存する。コレクション名は `storage.JobDefinitions` と `storage.JobItems` を使用する。

## Red

変更: `service_test.go`。生成型での読み戻し、必須フィールド、input の保持、スキーマ適合を検証した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/jobs -run TestGeneratedJobDefinitionRoundTrip -count=1
```

出力（終了コード1）:

```text
--- FAIL: TestGeneratedJobDefinitionRoundTrip (0.23s)
    service_test.go:514: JobDefinition: Error at "/jobId": minimum string length is 1
        Schema:
          {
            "minLength": 1,
            "type": "string"
          }

        Value:
          ""
FAIL
FAIL	ux-music-sidecar/internal/jobs	0.621s
FAIL
```

コミット案: `test: Job 定義の生成型による保存契約の検証を追加`

## Green

変更: `service.go`、`runner.go`、`service_test.go`。生成型を受理・更新・読取りへ接続し、Input の返却時に JSON へ変換する。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/jobs -count=1
```

出力（終了コード0）:

```text
ok  	ux-music-sidecar/internal/jobs	5.464s
```

コミット案: `fix: Job の永続定義を生成 DTO に統一`

## Refactor

変更: `service.go`、`runner.go`、`pages.go`、`service_test.go`、本書。コレクション定数を storage に統一した。生成型の任意 JSON 入力を読み込む際は `UseNumber` を指定し、以前の RawMessage と同じく大きな整数を丸めない。取消しによる再保存後にも 9007199254740993 が保持されることを検証した。

検証コマンド・出力は下記の最終検証を参照。

コミット案: `refactor: Job の保存先を共通化し JSON 入力の精度を維持`

## 判断・制約・ホスト確認

- 指定外の細部: ownerDeviceId は既存 Job と同じ所有者を保存し、local の場合は既存の識別子 `local` を使う。input は生成型の任意 JSON 値として保持し、読取り時の数値精度を維持する。
- 生成型の仕様上、input の null と省略は読取り後に区別されない。JSON の空白も返却時に正規化される。
- ホストでは既存 Job の再起動回復と runner の input 受渡しを統合確認する。追補以前の保存定義には新しい必須識別子がないため、既存データの継続利用方針は統括担当が確認する。
- P1-01 への追加契約変更依頼、新規モジュール依頼はない。
- コミットは実行していない。変更は指定範囲内のみ。

## 最終検証

ルートから実行。3コマンドとも終了コード0。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/migration ./internal/jobs ./internal/events -count=1 -race
```

```text
ok  	ux-music-sidecar/internal/migration	10.065s
ok  	ux-music-sidecar/internal/jobs	40.854s
ok  	ux-music-sidecar/internal/events	8.180s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/migration ./internal/jobs ./internal/events
```

出力なし。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go build ./...
```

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

範囲外にも並行作業中の差分がある。go.mod では既存 golang.org/x/sys v0.47.0 が indirect から direct へ移動していた。新規モジュールの追加ではない。更新の実行元は未特定であり、指定 GOFLAGS=-mod=mod のコマンドによる自動更新の可能性もある。本担当は go.mod / go.sum の手動編集や依存追加をしておらず、範囲外の差分は戻していない。統括担当は範囲外の変更元と統合後の最終検証を確認すること。Swift・シミュレータ等の実行は行っていない。
