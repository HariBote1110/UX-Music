# P4-A4 GUI の音声初期化とホスト executor の接続

## 結果と起動経路

Phase 4 計画・P4-00 調査・A1/A2 報告は依頼内容に一致していた。A1 の配信と A2 の所有権移譲の間にあった起動順の不整合を接続した。

- Wails：`main.go` の既存 `Bind: server.WailsBindings(app)` → 共通音声初期化 → `startAPIRuntime` → facade の Bind。その後の `App.Startup` は同じプレイヤーと runtime を再利用する。
- 旧 native：`uxm_start_gui` → `startGUI` → `startGUIWithPlatform` → `server.NativeAPIRuntime` → `server.StartNative` → 共通 Startup。
- native v2：変更前は `uxm_v2_start_gui` → `v2Start` → 独立した `NewAPIRuntime` だった。変更後は `v2Start` → `startV2GUI` → 上記の App 起動経路を使い、App と同じ runtime・native core・dispatcher を保持する。
- 音声は App ごとの `sync.Once` で「生成 → 旧終了コールバック登録 → 保存音量適用」を一度だけ行う。最初の runtime 構築・配信より前に完了する。IPC・LAN・デバイス watcher などは runtime 構築後の `startGUIServices` から始める。
- `startAPIRuntime` の opt-in 判定・`AudioHostPlayer` 接続を維持した。モード OFF/未指定では旧再生所有権を維持する。`--serve` と native v2 headless は音声生成・ホスト接続を行わない。
- A1 の LAN 振分け、A2 の所有権ガード、9 個の `uxm_v2_*` alias、契約・内部 package・依存ファイルは変更していない。ルートの `main.go` は既存の接続を使うため変更不要だった。

## Red

変更ファイル：`server/app_gui_startup_test.go`、`cmd/uxcore/gui_startup_test.go`。実機音声・GUI を起動せず本番の Startup 制御を通すため、`server/app.go` にコンストラクタ・初期コールバック・音量・Wails 接続・GUI 副作用の seam を用意した。最初のテスト追加直後は seam 未定義のコンパイル失敗（[red-compile.txt](red-compile.txt)）。続いて順序を修正せず seam と処理抽出を加え、動作上の Red を得た（[red-order.txt](red-order.txt)）。native 準備関数と v2 起動 seam の枠だけ追加した段階で、次の Red も取得した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 ./server ./cmd/uxcore -run '^TestGUI|^TestV2'
```

末尾（全文：[red-native.txt](red-native.txt)）：

```text
--- FAIL: TestGUIStartupAudioOrder (12.79s)
    --- FAIL: TestGUIStartupAudioOrder/wails/mode=1 (1.66s)
        app_gui_startup_test.go:111: players=0 callbacks=0 samePlayer=false
        app_gui_startup_test.go:111: host attached=false mode="1"
        app_gui_startup_test.go:111: volume=-1 want saved 0.37
        app_gui_startup_test.go:41: GUI services: players=0 callbacks=0 samePlayer=false
        app_gui_startup_test.go:128: host attached=false mode="1"
    --- FAIL: TestGUIStartupAudioOrder/wails/mode=0 (1.35s)
        app_gui_startup_test.go:111: players=0 callbacks=0 samePlayer=false
        app_gui_startup_test.go:111: volume=-1 want saved 0.37
        app_gui_startup_test.go:41: GUI services: players=0 callbacks=0 samePlayer=false
    --- FAIL: TestGUIStartupAudioOrder/wails/mode= (1.64s)
        app_gui_startup_test.go:111: players=0 callbacks=0 samePlayer=false
        app_gui_startup_test.go:111: volume=-1 want saved 0.37
        app_gui_startup_test.go:41: GUI services: players=0 callbacks=0 samePlayer=false
    --- FAIL: TestGUIStartupAudioOrder/native/mode=1 (1.37s)
        app_gui_startup_test.go:41: GUI services: players=0 callbacks=0 samePlayer=false
        app_gui_startup_test.go:128: host attached=false mode="1"
    --- FAIL: TestGUIStartupAudioOrder/native/mode=0 (1.46s)
        app_gui_startup_test.go:41: GUI services: players=0 callbacks=0 samePlayer=false
    --- FAIL: TestGUIStartupAudioOrder/native/mode= (1.40s)
        app_gui_startup_test.go:41: GUI services: players=0 callbacks=0 samePlayer=false
    --- FAIL: TestGUIStartupAudioOrder/native-v2/mode=1 (1.33s)
        app_gui_startup_test.go:124: players=0 callbacks=0 samePlayer=false
        app_gui_startup_test.go:124: host attached=false mode="1"
        app_gui_startup_test.go:124: volume=-1 want saved 0.37
        app_gui_startup_test.go:41: GUI services: players=0 callbacks=0 samePlayer=false
        app_gui_startup_test.go:128: host attached=false mode="1"
    --- FAIL: TestGUIStartupAudioOrder/native-v2/mode=0 (1.31s)
        app_gui_startup_test.go:124: players=0 callbacks=0 samePlayer=false
        app_gui_startup_test.go:124: volume=-1 want saved 0.37
        app_gui_startup_test.go:41: GUI services: players=0 callbacks=0 samePlayer=false
    --- FAIL: TestGUIStartupAudioOrder/native-v2/mode= (1.27s)
        app_gui_startup_test.go:124: players=0 callbacks=0 samePlayer=false
        app_gui_startup_test.go:124: volume=-1 want saved 0.37
        app_gui_startup_test.go:41: GUI services: players=0 callbacks=0 samePlayer=false
--- FAIL: TestGUIAudioInitialisationDoesNotOverwriteExecutorCallback (1.27s)
    app_gui_startup_test.go:41: GUI services: players=0 callbacks=0 samePlayer=false
    app_gui_startup_test.go:172: Startup overwrote executor callback: registrations=1
FAIL
FAIL	ux-music-sidecar/server	15.932s
--- FAIL: TestV2GUIUsesAppRuntime (3.06s)
    gui_startup_test.go:38: v2 created a separate runtime: GUI starts=0 sameRuntime=false
uxcore instance lock: user data directory is already in use by wails (serve, pid 50605)
FAIL
FAIL	ux-music-sidecar/cmd/uxcore	5.583s
FAIL
```

Wails・native・native v2 の ON/OFF/未指定で、配信開始前のプレイヤー未生成を検出した。ON では HostPlayer 未接続も検出した。Bind 後に設定した executor の終了コールバックが Startup で上書きされることも検出した。v2 が App の起動を通らず別 runtime を作るテストも失敗した。

ヘッドレスの音声未生成・未接続は変更前から正しいため、その保護テストは最初から成功した。既に正しい挙動に対する失敗は作っていない。

## Green

変更ファイル：`server/app.go`、`server/apiruntime_serving.go`、`server/apiruntime.go`（`startAPIRuntime` のみ）、`cmd/uxcore/main.go`、`cmd/uxcore/abi_v2.go`。

共通初期化を `sync.Once` で保護し、各 GUI の最初の runtime 構築前から呼ぶ。native v2 の platform adapter は同じ App runtime に注入する。終了時には共有 runtime の close に加えて App の終了・ロック解放も行う。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 ./server ./cmd/uxcore -run '^TestGUI|^TestV2|^TestAppHostExecutorMode'
```

末尾（全文：[green-startup.txt](green-startup.txt)）：

```text
# ux-music-sidecar/cmd/uxcore.test
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  	ux-music-sidecar/server	25.710s
ok  	ux-music-sidecar/cmd/uxcore	3.578s
```

テストは作成されたプレイヤーのポインター、保存設定を読み直して得た音量、実際の runtime/core/dispatcher を比較する。手計算による期待値は使っていない。音声生成と初期コールバックの各 1 回は受入要件そのもの。A2 の生成済みプレイヤーに対するモード検査も成功した。

## Refactor と受入検査

GUI の副作用を `startGUIServices` にまとめ、共有音声初期化と runtime 構築の後に呼ぶ。native v2 のダイアログ core も IPC/LAN の開始前に接続する。App の公開 method は追加せず、package 関数で native へ runtime を渡す。

変更ファイル：`server/app.go`（処理抽出）、`cmd/uxcore/main.go`（配信前のダイアログ core 接続）。

native の最終差分に対する追加 race 検査：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 -race ./cmd/uxcore -run '^TestV2|^TestGUI|^TestStart' -timeout=10m
```

末尾（全文：[refactor-native-race.txt](refactor-native-race.txt)）：

```text
# ux-music-sidecar/cmd/uxcore.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ld: warning: '/private/var/folders/6p/lqsdh9814kg7g1wggpf9h6lw0000gn/T/go-link-1253948965/000040.o' has malformed LC_DYSYMTAB, expected 98 undefined symbols to start at index 1626, found 95 undefined symbols starting at index 1626
ok  	ux-music-sidecar/cmd/uxcore	37.500s

exit_code=0
```

最終ソースの静的検査とビルド：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./server ./cmd/...
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go build -o /dev/null .
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod bash scripts/build-uxcore.sh "$PWD/progress/api-redesign/p4-a4/archive-output"
```

`vet` は出力なし、終了コード 0（[vet.txt](vet.txt)）。ルート build の末尾（[build-root.txt](build-root.txt)）：

```text
# ux-music-sidecar
ld: warning: ignoring duplicate libraries: '-lobjc'

exit_code=0
```

archive build の末尾（[build-uxcore.txt](build-uxcore.txt)）：

```text
uxcore ABI verified: legacy=14 v2=15 union=29 symbols and snapshot fields

exit_code=0
```

Wails bindings 用 build tag の検査も成功した（[build-bindings.txt](build-bindings.txt)）。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go build -tags bindings -o /dev/null .
```

```text
# ux-music-sidecar
ld: warning: ignoring duplicate libraries: '-lobjc'

exit_code=0
```

配布用一時ディレクトリは検証後に削除した。追跡済みのルートバイナリは上書きしていない。既存の linker warning は出るが、上記のビルドは成功している。

全体 race 検査：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 -race ./server ./cmd/... -timeout=60m
```

終了コード 1。失敗は既知の `TestMetadataLibrarySaveFailureRestoresFiles` 1 件のみ。DATA RACE・panic はない（全文：[race-all.txt](race-all.txt)）。失敗箇所と末尾：

```text
--- FAIL: TestMetadataLibrarySaveFailureRestoresFiles (0.20s)
    app_song_metadata_test.go:621: cache changed [map[fileSize:7818 id:one metadataRevision:1 path:/var/folders/6p/lqsdh9814kg7g1wggpf9h6lw0000gn/T/TestMetadataLibrarySaveFailureRestoresFiles3569325903/001/sample.flac title:changed]]
[API] runtime unavailable; serving legacy API only
FAIL
FAIL	ux-music-sidecar/server	814.035s
?   	ux-music-sidecar/cmd/cdrip-compare	[no test files]
?   	ux-music-sidecar/cmd/measure-app-memory	[no test files]
?   	ux-music-sidecar/cmd/spike-processtap	[no test files]
?   	ux-music-sidecar/cmd/spike-tapplayer	[no test files]
?   	ux-music-sidecar/cmd/synctest	[no test files]
ok  	ux-music-sidecar/cmd/uxcore	39.075s
?   	ux-music-sidecar/cmd/webkit-helpers	[no test files]
FAIL

exit_code=1
```

配信前のダイアログ接続を含む最終 native ソースで、既存の C archive/ABI harness を含む `cmd/...` 全体も再実行した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 -race ./cmd/... -timeout=60m
```

末尾（全文：[native-all-race.txt](native-all-race.txt)）：

```text
ok  	ux-music-sidecar/cmd/uxcore	38.559s
?   	ux-music-sidecar/cmd/webkit-helpers	[no test files]

exit_code=0
```

最終確認では `server/repository.sqlite*` の残留なし。`go.mod`・`go.sum`・追跡済みルートバイナリの差分なし。担当ソースの `diff --check` と gofmt 検査も成功した（[final-checks.txt](final-checks.txt)）。並行 worker の Swift 変更は担当外として保持している。

## ホスト側の確認事項

1. clean worktree で Go の全体 race・vet・ルート build・配布 archive build を再確認する。既知の `TestMetadataLibrarySaveFailureRestoresFiles` 以外の失敗と `server/repository.sqlite*` の残留がないこと。
2. Wails の通常起動と正規の bindings 生成を確認する。`UXM_HOST_EXECUTOR=1` で Bind より前に同じ App プレイヤーが接続され、Startup 後もプレイヤーと終了コールバックが維持されること。
3. Xcode で native の旧 `uxm_start_gui` と新 `uxm_v2_start_gui` をそれぞれ単独の起動所有者としてリンク・起動する。App・LAN・local IPC・v2 が同じ runtime を使うこと、`selectLocalFiles` の callback と cancel、通常終了・再起動・ロック解放を確認する。
4. Wails/native 両方でホスト宛 session の実ファイル再生、pause/resume、seek、stop、自然終了から次曲への進行を確認する。終了 report と履歴が一度だけ記録され、旧終了コールバックが進行を二重実行しないこと。
5. opt-in 中に旧 AudioPlay/QueueNext が所有権エラーになり、status/devices/FFT の読み取りが続くこと。モード OFF/未指定で旧再生・保存音量が維持されること。Bluetooth/USB watcher の通知と所有権ガードも確認する。
6. `UXM_HOST_EXECUTOR=1 --serve` と native v2 headless でホスト音声を生成・広告しないこと。resident → GUI の引継ぎと終了後の resident 復帰も確認する。

## 決定事項以外の選択と残るリスク

- native v2 の GUI を App の既存起動・インスタンスロック・配信処理に合流させた。これにより従来の v2 専用 runtime をもう一つ作らない。headless v2 は従来の音声なし構築を維持した。
- native の platform adapter を初回構築時に渡すため App に未公開フィールドを加えた。App の reflection/Wails 公開面を増やさないため `NativeAPIRuntime` は package 関数にした。
- v2 GUI が所有した App は v2 終了時にも後始末する。旧と新の起動関数を同一プロセスで二重に呼ぶ運用は採用しない。既に起動している場合は追加起動を拒否する。終了後の新しい起動は新しい App を作る。
- v2 GUI のロック競合は既存の失敗コードで返す。`uxm_v2_instance_lock_holder` の既存の null 応答は変更しておらず、詳細な holder 表示は今回の対象外。
- 音声生成に失敗した場合も従来どおり runtime はホスト音声なしで構築する。一度だけ初期化する決定に従い、同じ App では生成を再試行しない。
- 既に runtime を渡された Wails テスト用 App と、キャンセル済み context の fallback では不要な音声生成を省く。本番の GUI 初回構築は必ず共通音声初期化を経る。
- Go テストは音声と GUI の副作用を seam で置き換える。native v2 の接続検査と server の App 起動検査を組み合わせているため、実際の AppKit・PortAudio・C callback を含む一続きの起動確認はホストで行う。
- 実機音声・GUI・Xcode は依頼どおりホスト側で確認する。既存の player Close・watcher 終了など、A2 以前のライフサイクル全体は変更していない。

## コミットメッセージ案

1. `test: GUI の音声初期化順と native v2 の runtime 共有を検証`
2. `fix: GUI 配信前に音声を一度だけ初期化してホスト executor へ接続`
3. `docs: P4-A4 の Red と検証結果・ホスト確認事項を記録`

依頼に従いコミットは実行していない。バージョン定義や担当外の進捗索引も変更していない。
