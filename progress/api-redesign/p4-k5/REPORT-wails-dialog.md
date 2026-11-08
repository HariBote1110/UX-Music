# K5-5: Wails 版にダイアログ presenter を注入し selectLocalFiles を動かす

## 変更内容

- `server/apiruntime_wails_dialogs.go`（新規）: `wailsDialogPresenter` を追加し、`platformservice.DialogPresenter` を実装した。
  - 種別 `file` は `OpenFileDialog`、`files` は `OpenMultipleFilesDialog`、`folder` は `OpenDirectoryDialog` を呼ぶ。
  - 要求の `filters` を `FileFilter` に変換して渡す。
  - 空の応答は取消（paths なし・エラーなし）として返す。戻すのはパスのみで、grant は platformservice が発行・登録する。
  - 要求の ctx が取り消されたら即座に戻る（契約どおり）。ネイティブのダイアログ自体は利用者が閉じるまで開いたままである。
  - Wails の ctx は呼び出し時に `app.ctx` から読む。ランタイムは Wails の `Startup` より前に作られるため、生成時点では ctx が存在しないからである。
- `server/apiruntime_serving.go`: `wailsBindings`（GUI 起動経路）で、ランタイム生成より前に `app.apiDialogs` が未設定なら presenter を設定する（1 行の配線）。ヘッドレス経路（`RunHeadlessServe`、`app_serve.go`）は設定しないので、`selectLocalFiles` は従来どおり利用不可である。
- 既存のネイティブ経路と legacy のダイアログメソッドは変更していない。

## 判断

- 要求（`FileSelectionRequest`）には title の項目がない。そのため `DialogOptions.Title` は空のままにした。タイトルを要求に追加するのは契約変更になるので、ここでは行っていない。
- 呼び出し時の ctx が nil の場合（Startup 前）は `ErrGUIRequired` を返す。Wails のダイアログは ctx なしで呼ぶと致命的に終了するため、防御を入れている。

## コミット

- `6254508c` test: Wails 版のファイル選択 presenter と起動経路の配線テストを追加（Red。ログ: `progress/api-redesign/p4-k5/red-wails-dialog.txt`。型が未定義のためビルドが失敗した）
- `6ac71206` test: Wails 配線テストのデータ領域を runtimeData で隔離（テストが `server/` に `repository.sqlite` と `sync-snapshots/` を作っていたため。`UXM_USER_DATA_PATH` は設定時に読まれないので `runtimeData` を使う）
- `8003b3bd` feat: Wails 版に選択 presenter を注入し selectLocalFiles をダイアログで応答させる

refactor は行わなかった。

## テスト

テストは `server/apiruntime_wails_dialogs_test.go`（fake の DialogProvider を使う）。

- `go vet ./server`: 終了コード 0（出力なし）。
- `go test -count=1 ./server -run 'Dialog|APIRuntime|Wails|Platform'`: 終了コード 0。
  - 末尾: `ok  ux-music-sidecar/server  1.991s`（ログ: `progress/api-redesign/p4-k5/accept-server.txt`）。
  - 対象のテストはすべて PASS: `RoutesKindsToMatchingDialog`、`ReturnsSelectedPaths`、`EmptyAnswerIsCancelled`、`HonoursRequestCancellation`、`WailsStartPathInstallsDialogPresenter`、`HeadlessStartPathLeavesDialogPresenterUnset`。
- `go test -count=1 -race ./internal/platformservice`: 終了コード 0。末尾: `ok  ux-music-sidecar/internal/platformservice  4.123s`（ログ: `progress/api-redesign/p4-k5/accept-race.txt`）。

注意: ヘッドレス経路のテストは、`startAPIRuntime` がもともと presenter を設定しないことを確かめるだけの弱いテストである。ヘッドレスと GUI の分岐を直接見る seam は既存にない。

## 生成型

変更なし。API 契約・生成物には触れていない。ただし、作業ツリーには他の作業者による `api/generated/**` と `api/openapi.yaml` の変更が残っており、これらは私の変更ではない（触っていない）。

## ホストで確認すること

- Wails の GUI で `selectLocalFiles`（kind `folder`、purpose `libraryRoot`）を呼び、ダイアログが開いて選択結果の grant が返ることを確認する。
- 取消時に `{status: cancelled}` が返ること、ダイアログを開く前に起動が完了していない場合は失敗すること（Startup 前の呼び出しは `ErrGUIRequired`）を確認する。
- 受け取った grant を `setLibraryRoots` で使えることを確認する（K4 の報告と同じ検証）。
