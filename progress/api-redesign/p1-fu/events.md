# P1-07 契約追補への追従

ResourceID を生成 EventEnvelope.resourceId に接続し、空の ID を全レーンで拒否する。進捗合流には生成DTO側のリソースIDを使う。レーン集合の絞込みとカーソルへの結合は既存実装を維持し、テストで保護した。

## Red

変更: `broker_test.go`。全レーンでの空 resourceId の拒否、配信 DTO への反映、レーン絞込み、集合が異なるカーソルの拒否、集合の重複・順序・省略の扱いを検証した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/events -run 'TestRequiredResourceID|TestSubscriptionLaneFilter' -count=1
```

出力（終了コード1）:

```text
--- FAIL: TestRequiredResourceID (0.25s)
    broker_test.go:615: accepted empty resourceId for library.changed
    broker_test.go:615: accepted empty resourceId for engine.directive
    broker_test.go:620: wire resourceId=""
FAIL
FAIL	ux-music-sidecar/internal/events	0.619s
FAIL
```

レーン絞込みとカーソル検証は既存実装で成功した。失敗を作るための製品コード変更はしていない。

コミット案: `test: イベントの必須リソース ID とレーン購読契約を検証`

## Green

変更: `broker.go`、`envelope.go`、`subscription.go`、`broker_test.go`。producer の ResourceID を公開 DTO に反映し、検証と進捗合流を DTO の ResourceId に統一した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/events -count=1
```

出力（終了コード0）:

```text
ok  	ux-music-sidecar/internal/events	1.179s
```

コミット案: `fix: イベントの resourceId を公開 DTO に反映して必須検証`

## Refactor

変更: `broker_test.go`、本書。生成 EventEnvelope.ResourceId を直接指定した場合も配信できることを補強した。既存のレーン正規化・フィルター・カーソル結合には重複実装を追加していない。

検証コマンド・出力は下記の最終検証を参照。

コミット案: `test: 生成イベント DTO のリソース ID 入力互換性を保護`

## 判断・制約・ホスト確認

- source compatibility のため、既存の公開フィールド ResourceID を維持した。内部専用メタデータではなく wire の resourceId の入力として扱う。非空なら ResourceID を優先し、省略時は生成型 ResourceId を使う。いずれも空の場合は Publish/Enqueue が拒否する。
- 省略レーンは全レーン。順序と重複を無視した同一集合は同じカーソル結合となり、異なる集合は拒否する。
- P1-08/P1-09 は生成 EventSubscription.Lanes を既存 SubscribeRequest.Lanes に変換して渡すこと。既存公開識別子の削除・改名はない。
- ホストでは各 transport の resourceId 実値、lanes の入力変換、再接続時のカーソルを確認する。
- 既存のメモリ履歴・directive outbox の保持制約は継続する。空白だけの ID は契約上 opaque な非空文字列として扱う。
- P1-01 への追加契約変更依頼、新規モジュール依頼はない。コミットは実行していない。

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
