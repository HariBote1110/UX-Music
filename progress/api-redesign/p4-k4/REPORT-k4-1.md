# K4-1: ネイティブ選択の grant を Go が発行・登録する

## 変更内容

- ホストの選択応答を paths 形式に変更した。
  - `{"status":"selected","paths":["/abs/path", ...]}` または `{"status":"cancelled"}`。
  - 旧形式（grants を含む応答）は受け付けない。`status` が不明な応答、空の `selected`、JSON として解釈できない応答は `invalid_request` とする。
- `cmd/uxcore/abi_v2.go`: `v2DialogPresenter` を追加した。ホストへ要求を転送し、応答の paths を返す。`v2Dialogs.SelectLocalFiles` は `platformservice.Service.SelectLocalFiles` へ委譲する。grant の発行と登録は platformservice が行う。
- `internal/platformservice/service.go`: 要求 ID を `DialogRequestID(ctx)` で presenter に渡すようにした。
- `internal/platformservice/grants.go`: 相対パスを `filepath.Abs` で補正せず、`invalid_request` として拒否するようにした（空・NUL も従来どおり拒否）。
- `api/abi/uxm_abi.h`: `uxm_dialog_result` に応答 JSON の説明コメントを追加した。ジェネレーターで `api/generated/c/uxm_abi.h` を再生成した（コメントのみの差分）。
- `cmd/uxcore/ctest_v2/main.c`: 受理ケースは paths 応答、取消ケースは `{"status":"cancelled"}`、取消後の遅延応答は paths 形式にした。受理ケースは `"grantId":"grant_` の出力を確認する。
- 要求 ID を 3 ケースで別々にした。選択結果は要求 ID で再生（replay）されるため、同じ ID を再利用すると 2 件目の要求が 1 件目の受領結果を返してしまう。

## コミット

- `8f1f4efc` test: ネイティブ選択の paths 応答と grant 登録・不正パス拒否のテストを追加（Red。失敗ログ: `progress/api-redesign/p4-k4/red-platformservice.txt` と `red-dialog.txt`）
- `d69f3bfe` test: 取消後の応答テストを cancelled のエラー応答に合わせる
- `7daff9d0` feat: ネイティブ選択の grant を Go の platformservice で発行・登録する

C 構造体レイアウト（`api/generated/c/layout.golden.json`）と Go / TS の生成型は変更していない。

## テストの結果

- `go vet ./cmd/... ./internal/platformservice`: 終了コード 0（出力なし）。
- `go test -count=1 -race ./cmd/uxcore ./internal/platformservice`: 終了コード 0。
  - `ok  ux-music-sidecar/cmd/uxcore  112.098s`
  - `ok  ux-music-sidecar/internal/platformservice  4.383s`
  - 初回実行では `TestABIArchives`（C ハーネス）が失敗した。原因は要求 ID の再利用による受領結果の再生であり、修正後に再実行して成功した。
- `go test -count=1 ./internal/...`: `internal/playback` の `TestQueueReplaceLarge` のみ失敗した（既知の負荷依存の失敗）。単独で再実行すると成功した: `ok  ux-music-sidecar/internal/playback  0.862s`。
- `go test -C tools/apigen -count=1 ./...`: 終了コード 0。`ok  ux-music/tools/apigen  11.305s`。
- `bash cmd/uxcore/ctest_v2/run.sh`: 終了コード 0。末尾の出力は `C harness: N=1200 accepted=72 completed=72 rejected=1128; holder/clock/FFT/dialog-accept/dialog-cancel/cancel/late-result/exactly-once/barrier OK`。
- ジェネレーターを 2 回実行した。2 回目で追跡対象ファイルに差分は出ない。

## 未解決の問題（重要）

1. **runtime 側の grant 表と共有されていない。** ABI の Platform 差し替え（`Ports.Platform`）は `v2Dialogs` を使い、そこで作られる platformservice は runtime 内部の合成（`phase3adapters.Composition`）が持つ platformservice と別物である。ライブラリ、ディスク、インポートの `ResolveGrant` は合成側の表を見るため、ネイティブ選択で発行した grant はそれらの操作で解決できない。現状では `TestV2Dialog*` の `env.platform.service.ResolveGrant` によるテストでしか登録を確認できない。
   - 解決には `server/` の配線変更が必要である（`server/apiruntime.go` と `server/apiruntime_serving.go` の `NativeAPIRuntime` 周辺）。案は次のいずれか。
     - (a) 合成の `Phase3.FileDialog` に presenter を渡し、`selectLocalFiles` を合成の platform port に任せる。ただしその場合、`getDependencies`、`getDiagnostics` などの他の platform 操作も ABI で利用可能になる。
     - (b) 合成の platform service を取り出せる口を `server` に追加し、`v2Dialogs.SelectLocalFiles` がそれへ委譲する。
   - 本項目の許可範囲（`cmd/uxcore/**`、`internal/platformservice/**`）と、もう一方の作業者が `server/` を編集中であることから、ここでは配線を変更していない。どちらの案を取るかは判断が必要である。
2. **C ハーネスは登録を確認していない。** ABI 上のどの resolve 操作も、ネイティブ選択で発行された grant を見られない（上記 1）。C ハーネスは grant の発行（`grant_` 接頭辞）のみを確認する。登録の確認は Go テストで行う。

## Mac ワーカーへの注意（Swift 側の変更点）

`UX-Music-Mac/Sources/Bridge/FileSelection.swift` の `FileSelectionDialogs` は次の形式で応答すること。

- 選択時: `{"status":"selected","paths":["/absolute/path", ...]}`。paths は絶対パスで空でなく、NUL を含まないこと。種別 `file` は 1 件、`files` は複数件、`folder` は 1 件のディレクトリ。
- 取消時: `{"status":"cancelled"}`。
- grant ID（`grants.mint(for:)` の結果）や `grants` 配列は送らないこと。grant は Go が発行する。
- `uxm_dialog_result` は取消またはタイムアウト後の応答を拒否する（`UXM_INVALID`）。その応答は無視すること。

## ホストで確認すべきこと

- 実機またはシミュレータで Mac アプリからファイル選択を行い、得られた grant を使う操作（ライブラリのルート設定など）が成功することを確認する。上記の未解決問題 1 があるため、現状では失敗する見込みである。
- Swift 側が paths 形式で応答していること。

## 追補: 選択 presenter を runtime の単一 platformservice に注入（未解決の配線問題の解消）

判断（調整者）: presenter だけを runtime 内の単一 platformservice に注入し、`Ports.Platform` は差し替えない。`getDependencies` などの ABI 利用可能性も合成の報告に従う。

### 変更

- `server/apiruntime.go`: `APIRuntimeOptions.FileDialog`（`platformservice.DialogPresenter`）を追加し、`phase3.FileDialog` へ渡す。`startAPIRuntime` は `Ports.Platform` を設定しない。
- `server/apiruntime_serving.go`: `NativeAPIRuntime(app, ctx, dialogs platformservice.DialogPresenter)` は presenter を `app.apiDialogs` に保存する。
- `server/app.go`: `apiPlatform application.PlatformService` を `apiDialogs platformservice.DialogPresenter` に置き換える。指示の許可外のファイルだが、フィールド型の変更に必要な最小限の変更である。
- `internal/phase3adapters/composition.go`: platformservice の `Headless` を `o.Headless && o.FileDialog == nil` とする。ヘッドレス ABI（`uxm_run_headless`）は以前、ホストのダイアログへ問い合わせていた。presenter がある場合は同じ動作を保つ。
- `cmd/uxcore/abi_v2.go`: `v2Dialogs` は `core` だけを持つ `presenter`（`Select` を実装）になった。`service`、`OperationAvailability`、`SelectLocalFiles` と `newV2Dialogs` は削除した。ヘッドレスと GUI の両方で `FileDialog` として渡す。
- `OperationAvailability` の扱い: 旧実装は `selectLocalFiles` のみ常に利用可能とし、他は `missingService` としていた。`selectLocalFiles` の利用可能性は合成の platformservice でも常に真であり、presenter がない場合の呼び出し時の失敗（`capability_unavailable`）も同じである。したがって、失われた挙動はない。他の platform 操作は合成の報告どおりに利用可能になる（調整者の判断どおり）。操作ごとの利用可能性は個別には確認していない。
- `cmd/uxcore/main.go`, `ctest_fixture.go`, `gui_startup_test.go`: 引数の型を presenter に変更し、`Ports` ではなく `FileDialog` を渡す。

### Wails 経路（手順 3）

`startAPIRuntime` は以前から `a.apiPlatform` を `Ports.Platform` に入れていた。Wails 経路では `NativeAPIRuntime` が呼ばれないため `apiPlatform` は nil で、差し替えは起きていなかった。したがって Wails の grant は合成の表に入り、library・disc・import から解決できていた。今回の変更後も `apiDialogs` は nil のままであり、挙動は変わらない。ただし、Wails 経路では `selectLocalFiles` にダイアログ presenter が注入されていないため、現状は `capability_unavailable` を返す（今回の変更前から同じ）。

### テスト（TDD）

- Red（コミット `ac695b07`、ログ `red-library-root-abi.txt`）: ABI 経由でフォルダ選択の grant を `setLibraryRoots` に渡すと `not_found` となった。
- Red（コミット `89eaa35d`、ログ `red-library-root-runtime.txt`）: `server/apiruntime_native_dialog_test.go` は `APIRuntimeOptions.FileDialog` がないためコンパイルに失敗した。
- Green: コミット `705ad740`（実装）、`cc192b87`（テスト修正と C ハーネス）。

### C ハーネスによる登録の確認

`cmd/uxcore/ctest_v2/main.c` は、`folder` の選択（paths `["/tmp"]`）で発行された grant を、`getLibraryRoots` で読んだ revision とともに `setLibraryRoots` へ渡す。結果が `available:true` の `roots` であることを確認する。ABI 経由で登録が確認できる。両モード（通常と `--mode-off`）で成功する。

モード間の問題: 両モードは同じ一時データディレクトリを共有するため、同じ `requestId`（`roots-set`）で別の grant を渡すと、保存された受領結果とハッシュが合わず `precondition_failed` になった。モードごとに要求 ID を分けて解決した。

### テスト結果（最終コード）

- `go vet ./cmd/... ./internal/platformservice ./server ./internal/phase3adapters`: 終了コード 0。
- `go test -count=1 -race ./cmd/uxcore ./internal/platformservice`: 終了コード 0。
- `go test -count=1 ./server -run 'APIRuntime|Native|Serving'`: 終了コード 0。
- `go test -count=1 ./cmd/uxcore`: 終了コード 0（`ok ux-music-sidecar/cmd/uxcore 20.397s`）。
- `go test -count=1 ./internal/...`: `internal/playback` の `TestQueueReplaceLarge` のみ失敗（既知の負荷依存）。単独では `ok ... 0.936s`。
- `go test -C tools/apigen -count=1 ./...`: 終了コード 0（`ok ... 10.108s`）。
- `bash cmd/uxcore/ctest_v2/run.sh`: 終了コード 0（通常モードと `--mode-off` の両方で `C harness: ... OK`）。
- ジェネレーター入力は今回変更していないため、再実行は不要。

### 追加要件: `server/repository.sqlite` と `server/sync-snapshots/` の混入

- 原因: 新規テスト `TestRuntimeFileDialogGrantResolvesInLibraryRoots` が `runtimeFor` に `DataDir` を指定していなかった。その場合 `NewAPIRuntime` は `config.GetUserDataPath()` を使い、テストの作業ディレクトリ（`server/`）に書き込んだ。`runtimeFor` の `UXM_USER_DATA_PATH` は設定時に読まれないため、隔離されなかった。
- 修正: `runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t), ...})` とした（既存テストと同じ方法）。
- 対応: 2 つの未追跡パスを削除した。`go test -run TestRuntimeFileDialogGrant ./server` を 2 回実行しても再作成されないことを確認した。`git status --short server/ cmd/ internal/` にも未追跡の混入はない。
- `cmd/uxcore` のテストは `config.SetUserDataPath(t.TempDir())` で隔離しており、混入を起こさなかった。

### 残りのリスク

- 他の platform 操作（`getDependencies`、`getDiagnostics`、`shutdownLocalInstance`、`getVisualisation` など）の ABI 上の利用可能性は、個別に確認していない。
- Wails 経路の `selectLocalFiles` はダイアログ presenter がないため、利用不可のまま（今回の変更で変わらない）。
