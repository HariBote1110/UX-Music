# P4-K5 報告

## K5-1：grantDroppedFiles（ドロップされたパスの grant 発行）

### 変更内容

- 契約（`api/openapi.yaml`）
  - `POST /v1/local/dropped-files`、`operationId: grantDroppedFiles`。transports は bridge・wails、scope は local、capability は `platform.gui`、`x-gui-only: true`、call class は `command`、deadline は 5000 ms。
  - 要求スキーマ `GrantDroppedFilesRequest { body: DroppedFiles }`。`DroppedFiles { paths: string[] }`（minItems 1、maxItems 200、必須）。
  - 応答は `GrantDroppedFilesResponse`（result は `FileSelection`、status は常に `selected`）。
  - 操作 ID の一覧に追加。`api/OVERRIDES.md` に add-operation の行を追加。
- 実装（`internal/platformservice/grants.go`）
  - `Service.GrantDroppedFiles` を追加。本人確認は `local`（selectLocalFiles と同じ）。
  - 検査は全件一括。絶対パスでない・空・NUL を含む・重複（Clean 後に比較）・件数 0 または 201 以上は `invalid_request`。存在しないパス（Stat 失敗）は `precondition_failed`。いずれの場合も grant を発行しない。
  - 種別は Stat で決める（ディレクトリは `directory`、それ以外は `file`）。Stat はシンボリックリンクを辿る。格納するパスは報告されたパスを Clean したもので、ダイアログの回答と同じ扱い。
  - grant の発行は `newGrants` に切り出し、ダイアログ（`SelectLocalFiles`）と共有した。有効期限は 12 時間、`selectedDirectory` はディレクトリのとき真。ダイアログの挙動は変えていない（既存テストが通る）。
  - 再実行の受領結果（`selections`）は selectLocalFiles と同じ仕組み。同じ要求 ID・同じ内容なら同じ grant を返し、内容が違えば `precondition_failed`。エラーでは受領結果を作らない。
- 配線
  - `internal/application/ports.go`：`PlatformService` に `GrantDroppedFiles` を追加。
  - `internal/application/facade.go`：経路 `grantDroppedFiles` を追加。
  - `internal/phase3adapters/ports.go`：`platformPort` の可用性と委譲を追加。
  - `internal/application/facade_test.go`：フェイクに委譲メソッドを追加。
  - `internal/contracttest/ledger_test.go`：`progress/api-redesign/p4-k5/new-operations.txt` を追加の一覧に加えた。
  - `progress/api-redesign/p4-k5/new-operations.txt`：`grantDroppedFiles`。
  - Wails は汎用の `Invoke` で受けるため、サーバーの経路表の変更は不要だった。bridge も汎用の dispatch を通る。`cmd/uxcore` の本体は変更していない。

### コミット

- `8fba1a3c` test: ドロップされたパスの grant 発行（grantDroppedFiles）の受入テストを追加（Red）
  - `internal/platformservice/dropped_files_test.go`（内部パッケージ。grant 数を `s.grants` で数えるため）
  - `cmd/uxcore/dropped_files_v2_test.go`
  - Red の記録：`progress/api-redesign/p4-k5/red-platformservice.txt`（ビルド失敗：`GrantDroppedFiles` と `api.DroppedFiles` が未定義）、`red-uxcore.txt`（`not_found` の応答）
- `845064f1` feat: ドロップされたパスの grant を発行する grantDroppedFiles を追加（契約・生成物・実装）

### テスト結果（末尾の出力）

- `go test -count=1 ./internal/platformservice -run DroppedFiles`：全件 PASS（`ok ux-music-sidecar/internal/platformservice 0.413s`）。
- `go vet ./cmd/... ./internal/... ./server`：終了コード 0（出力はリンカの警告のみ）。
- `go test -count=1 -race ./cmd/uxcore ./internal/platformservice`：終了コード 0。
  - `ok  ux-music-sidecar/cmd/uxcore  141.773s`
  - `ok  ux-music-sidecar/internal/platformservice  4.760s`
- `go test -count=1 ./internal/...`：`internal/playback` の `TestQueueReplaceLarge` のみ失敗（既知の負荷依存）。単独で再実行すると成功（`ok ux-music-sidecar/internal/playback 0.865s`）。`internal/contracttest` は `ok ... 345.546s`（台帳テストを含む）。
- `go test -count=1 ./server -run 'APIRuntime|Platform|Grant|Wails'`：終了コード 0（`ok ux-music-sidecar/server 3.414s`）。
- `go test -C tools/apigen -count=1 ./...`：終了コード 0（`ok ux-music/tools/apigen 10.476s`）。
- 生成器を 2 回実行：2 回目で追跡対象ファイルに差分なし（ハッシュの md5 で確認）。
- `bash cmd/uxcore/ctest_v2/run.sh`：終了コード 0。末尾は `C harness: N=1200 accepted=72 completed=72 rejected=1128; holder/clock/FFT/dialog-accept/dialog-cancel/cancel/late-result/exactly-once/barrier OK`。

### 生成物の変更（クライアントが従うこと）

- Go（`api/generated/go/types.gen.go`）：`DroppedFiles{Paths []string}`、`GrantDroppedFilesRequest{Body DroppedFiles}`、`GrantDroppedFilesResponse`。
- bridge の入力は `{"body":{"paths":["/abs/a.flac","/abs/album"]}}`。要求 ID は操作ごとに一意にすること（同じ ID の再利用は受領結果の再生になる）。
- TypeScript（`api/generated/ts/operations.ts`、`schema.d.ts`）：`grantDroppedFiles` を追加。Wails は `Invoke` に同じ JSON を渡す。
- Swift（`api/generated/swift/...`）：`Operations.swift` と各 `openapi.yaml` を更新。`FixtureTests.swift` はハッシュのみ変更。
- C（`api/generated/c/uxm_abi.h`、`layout.golden.json`）：ハッシュのみ変更。C 構造体は変更なし。
- 生成物のヘッダー行の SHA-256 は、spec の変更に伴い変わった（`da39a24d…`）。

### ホストで確認すること

- Mac：ドロップされたパスを上記の入力で `uxm_invoke`（ABI）に渡し、応答の `grants[].grantId` を使う操作（ライブラリのルート設定など）が成功すること。ドロップ後に `status` が `selected` で返ること。
- Mac・Wails：`platform.gui` の capability が出ている環境でのみ呼べること。ドロップ先が存在しないとき（移動済み）は `precondition_failed` になること。
- シンボリックリンクの扱い：リンク先がディレクトリならそのリンクは `directory` の grant になる。壊れたリンクは `precondition_failed`。
- Mac の既存 `FileSelection.swift` は grant を発行しないため、ドロップ経路は新しい操作へ移す必要がある（K5 の後続項目で扱う）。
