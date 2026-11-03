# P3-15 TDD 実行記録

全コマンドは repository root で実行。共通環境は以下。

```sh
export GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod
```

コミットは指示により行っていない。go.mod/go.sum の手動編集、新規依存追加はない。並行worker稼働中に共有go.sumの追加差分を観測したため、この差分を本単位の納品へ含めず、オーケストレーター側で発生元と復元要否を確認する。

## Red

変更ファイル：`internal/uploadservice/service_test.go`。必須8テストを先に追加。

コマンド：`go test ./internal/uploadservice -count=1`（終了1）。出力：

```text
# ux-music-sidecar/internal/uploadservice [ux-music-sidecar/internal/uploadservice.test]
internal/uploadservice/service_test.go:29:26: undefined: Service
internal/uploadservice/service_test.go:29:70: undefined: FileBlobStore
internal/uploadservice/service_test.go:32:39: undefined: Options
internal/uploadservice/service_test.go:32: undefined: NewFileBlobStore
internal/uploadservice/service_test.go:32: undefined: Options
internal/uploadservice/service_test.go:32: undefined: New
internal/uploadservice/service_test.go:37:122: undefined: WithUploadBody
internal/uploadservice/service_test.go:47:58: undefined: Options
internal/uploadservice/service_test.go:48:82: undefined: NewFileBlobStore
FAIL    ux-music-sidecar/internal/uploadservice [build failed]
FAIL
```

コミット案：`test: 再開可能アップロードと Asset 確定の契約テストを追加`

## Green

追加ファイル：`internal/uploadservice/service.go`、`blob.go`。

コマンド：`go test ./internal/uploadservice -count=1 -race`（終了0）。出力：

```text
ok  ux-music-sidecar/internal/uploadservice  27.458s
```

コミット案：`feat: アップロードの再開と永続 Asset 保存を実装`

## 追加Redと修正

変更ファイル：`service_test.go`。本文だけ異なる冪等再送、取消commit失敗、同時writerのテストを追加。

コマンド：`go test ./internal/uploadservice -run 'TestWriteIdempotencyBindsBody|TestFailedCancelPreservesStaging' -count=1`（終了1）。出力：

```text
--- FAIL: TestWriteIdempotencyBindsBody (0.36s)
    service_test.go:359: error <nil>, want precondition_failed
--- FAIL: TestFailedCancelPreservesStaging (0.27s)
    service_test.go:361: internal_error: internal error
FAIL    ux-music-sidecar/internal/uploadservice  1.000s
FAIL
```

変更ファイル：`service.go`、`blob.go`、`service_test.go`。本文ハッシュをReceiptに追加。取消を先にcommitしてからstagingを削除。削除の再試行情報もReceiptに保存。追加の競合・再起動・権限テストを実装。

コマンド：`go test ./internal/uploadservice -count=1 -race`（終了0）。出力：

```text
ok  ux-music-sidecar/internal/uploadservice  5.379s
```

コミット案：`fix: 本文の異なる再送を拒否し取消保存失敗時の staging を保持`

## Refactor

変更ファイル：`service.go`、`blob.go`、`service_test.go`。追加ファイル：`assets.go`、`expiry.go`、本記録と `INTEGRATION.md`。Asset読取りと期限回収を分離。OpenAPI読込をテスト内で共有し、エラーDTOも検証。

コマンド：`go test ./internal/uploadservice -count=1 -race`（終了0）。出力：

```text
ok  ux-music-sidecar/internal/uploadservice  5.471s
```

コマンド：`go vet ./internal/uploadservice`（終了0、出力なし）。

コマンド：`go build ./internal/uploadservice`（終了0、出力なし）。

コミット案：`refactor: Asset 参照と期限回収を分離し統合手順を記録`
