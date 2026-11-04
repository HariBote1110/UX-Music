# P4-A2 ホスト音声 executor

## 実装と接続条件

Phase 4 計画と P4-00 調査は依頼内容に一致していた。`startAPIRuntime` は `UXM_HOST_EXECUTOR=1` を起動時に読み、GUI かつ既存 `audio.Player` がある場合だけ `AudioHostPlayer` を接続する。既定・`0`・`true` は無効で、ヘッドレスでは接続しない。構築済み runtime のモードは環境変数を変更しても変わらない。

**A1 担当の接続作業が必要**：現在の `server/app.go` はプレイヤー生成前に `a.startAPIRuntime(ctx)` を呼ぶ。さらに作業中の A1 配線 `server/apiruntime_serving.go` の `WailsBindings` / `wailsBindings` は、`Startup` より前に `startAPIRuntime` を呼ぶ。

必要な順序は、既存プレイヤーの生成 → 旧 `SetOnFinished(a.handlePlaybackFinished)` 登録 → 保存音量適用 → 初回 `startAPIRuntime` → Wails Bind / local IPC / LAN 配信である。**Startup 内だけの呼出し移動では Wails を解決しない**。A1 側で GUI 音声初期化を一度だけ行う共通処理にまとめ、Wails Bind 前の runtime 構築と native Startup の両方から使い、後続 Startup では既存プレイヤーを作り直さず旧コールバックも再登録しない構成にする必要がある。音声デバイス watcher は runtime 構築後に開始する。

`app.go` と A1 の配信コードは別担当の所有なので本単位では変更していない。この接続変更なしでは GUI 製品は opt-in しても HostPlayer が nil のままになる。会話中にも担当への依頼と Wails Bind 前構築の追加条件を提示した。

旧終了処理は `server/app_queue.go` の `handlePlaybackFinished`。**旧 `SetOnFinished` の登録箇所はキューファイルではなく `server/app.go`**。上記の起動順なら登録は所有権移譲前だけで、移譲時に解除される。終了 report・履歴・次 directive は既存 hostengine を再利用し、再生 core と契約は変更していない。

## 所有権

- 旧プレイヤー操作の実行中は読み取りロックを保持し、所有権移譲は実行中の操作が戻るまで待つ。移譲を予約した後、旧終了コールバックを解除して旧再生を停止する。
- 接続中の旧 AudioPlay/Pause/Resume/Stop/Seek、WebView tap 開始・停止、キュー設定・選曲・曲送りは `host executor owns playback` エラーを返す。旧終了コールバックと返り値のない旧音量・gain・EQ 操作は no-op。
- 旧デバイス変更も停止・再開を伴うため拒否する。既定デバイス watcher は通知を続けるが、接続中はプレイヤーを切り替えない。
- status・snapshot 相当の各 getter・デバイス列挙・FFT は維持する。旧キューの shuffle/loop 設定など、直接再生しない状態更新は維持する。
- 停止または runtime 構築に失敗したら旧コールバックと旧所有権を戻す。正常終了時も executor の停止・detach 完了後に戻す。audio.Player の Close は引き継がない。

## TDD の記録

### Red

変更ファイル：`server/apiruntime_host_test.go`（最初にモード切替テストを追加）。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 ./server -run '^TestAppHostExecutorMode$'
```

出力末尾（全文：[red-mode.txt](red-mode.txt)）：

```text
--- FAIL: TestAppHostExecutorMode (20.36s)
    --- FAIL: TestAppHostExecutorMode/on (2.76s)
        apiruntime_host_test.go:39: host attached = false, want true
FAIL
FAIL ux-music-sidecar/server 20.990s
FAIL
```

### Green

変更ファイル：`server/apiruntime.go`（`startAPIRuntime` のみ）、`server/app_audio.go`、`server/app_queue.go`、`server/hostengine.go`、`server/hostengine_player.go`、`server/apiruntime_host_test.go`。

fake HostPlayer で新契約の play → finished → report → 次曲を実行し、旧 AudioPlay/QueueNext 等が拒否されること、読み取り継続、構築失敗後の復元、既定・無効・ヘッドレスを検証。曲パス・キュー状態・getter 値・操作前カウンタを実行中の戻り値から取得し比較した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 ./server -run '^TestAppHostExecutor'
```

出力末尾（全文：[green-host.txt](green-host.txt)）：

```text
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  ux-music-sidecar/server 12.410s
```

### Refactor と受入検査

変更ファイル：`server/app_audio.go`、`server/apiruntime_host_test.go`。デバイス watcher も実行中操作を保護し、デバイス列挙のテスト seam を追加。生成済みプレイヤーと adapter が同一であること、実行中の旧操作との引渡しも検証する。

周辺の既存テストを含む race 検査：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 -race ./server -run '^TestAppHostExecutor|^TestHostEngine|^TestHandleDefaultOutputChange|^TestAudio|^TestQueue' -timeout=60m
```

出力末尾（全文：[green-host-race.txt](green-host-race.txt)）：

```text
ok  ux-music-sidecar/server 273.566s
```

所有権移譲テスト追加後の race 検査：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 -race ./server -run '^TestAppHostExecutor' -timeout=5m
```

出力末尾（全文：[refactor-host-race.txt](refactor-host-race.txt)）：

```text
ok  ux-music-sidecar/server 153.837s
```

契約テスト：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 ./internal/contracttest -run 'TestPhase2|Host'
```

出力末尾（全文：[contract-host.txt](contract-host.txt)）：

```text
# ux-music-sidecar/internal/contracttest.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  ux-music-sidecar/internal/contracttest 29.348s
```

該当テストは `TestPhase2EndToEnd` と `TestHostRestartRecovery`。既存の host/session シナリオは同じ `phase2_test.go` に `TestDirectiveRecovery`、`TestSessionTargetLifecycle`、`TestOutputReadModelIsolation`、`TestOfflineToOnline` もある。

静的検査：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./server
```

出力なし、終了コード 0（[vet-server.txt](vet-server.txt)）。

最後に、所有権引渡し中の待機と、旧 stop/gain が fake の操作前カウンタ・値を変えない検査を強化した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 -race ./server -run '^TestAppHostExecutor' -timeout=10m
```

出力末尾（全文：[final-host-race.txt](final-host-race.txt)）：

```text
ok  ux-music-sidecar/server 163.315s
```

追加テストは `TestAppHostExecutorMode`、`TestAppHostExecutorPlaybackOwnership`、`TestAppHostExecutorConstructionFailureReleasesOwnership`、`TestAppHostExecutorWaitsForLegacyPlayerCall`。

周辺検査には既存の `TestHostEngineDirectives`、`TestHostEngineDirectivesOrderAndFencing`、`TestHostEngineDirectivesAcrossInstances`、`TestHostEngineDirectivesProcessingGainAuthority`、`TestHostEngineDirectivesHandoverKeepsAttachment` を含む。

全体 race 検査：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 -race ./server -timeout=60m
```

終了コード 1。全文：[server-race.txt](server-race.txt)。出力末尾：

```text
--- FAIL: TestProductionLANExactMethodAndPath (0.00s)
    --- FAIL: TestProductionLANExactMethodAndPath/PATCH_/v1/tracks/track-id/metadata (0.00s)
        lan_routing_test.go:82: reached "legacy"; want "contract"
    --- FAIL: TestProductionLANExactMethodAndPath/POST_/v1/local/shutdown (0.00s)
        lan_routing_test.go:82: reached "contract"; want "legacy"
[API] runtime unavailable; serving legacy API only
FAIL
FAIL ux-music-sidecar/server 862.562s
FAIL
```

既知失敗の抜粋：

```text
--- FAIL: TestMetadataLibrarySaveFailureRestoresFiles (0.17s)
    app_song_metadata_test.go:621: cache changed [map[fileSize:7818 id:one metadataRevision:1 path:/var/folders/6p/lqsdh9814kg7g1wggpf9h6lw0000gn/T/TestMetadataLibrarySaveFailureRestoresFiles662145589/001/sample.flac title:changed]]
```

race 検出はない。失敗は上記の metadata と、並行作業中の A1 管轄 `server/lan_routing_test.go` のみ。後者は本単位で編集していない。全体検査実行中に A1 のテストも更新されており、最新 checkout の同テスト単独再実行は成功した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 -race ./server -run '^TestProductionLANExactMethodAndPath$' -timeout=5m
```

出力末尾（全文：[unowned-lan-race.txt](unowned-lan-race.txt)）：

```text
ok  ux-music-sidecar/server 1.524s
```

最新ソースで同じ全体コマンドを再実行した結果、失敗は既知の `TestMetadataLibrarySaveFailureRestoresFiles` **1 件のみ**。race 検出なし。A2・A1 の追加テストを含むその他は成功した（[server-race-final.txt](server-race-final.txt)）。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 -race ./server -timeout=60m
```

最終出力末尾：

```text
[YouTube][App] AddYouTubeLink url="https://youtu.be/abcdefghijk" captionMode=auto captionLanguage="" captionVssId=""
[YouTube][App] download failed: download sentinel
[API] runtime unavailable; serving legacy API only
[API] runtime unavailable; serving legacy API only
[API] runtime unavailable; serving legacy API only
FAIL
FAIL	ux-music-sidecar/server	684.109s
FAIL
```

**Go 検査の受入条件は充足した。製品での HostPlayer 接続は冒頭の A1 初期化順修正が別途必要**。

最新 checkout での `go vet ./server` も出力なし、終了コード 0（[vet-server-final.txt](vet-server-final.txt)）。終了後も `server/repository.sqlite` は存在せず、`go.mod` / `go.sum` の差分はない。担当する本番ファイルの `git diff --check` も成功した（[final-checks.txt](final-checks.txt)）。

## コミットメッセージ案（依頼に従いコミット未実行）

1. `test: ホスト音声 executor の opt-in と旧再生の所有権を検証`
2. `feat: 既存音声プレイヤーをホスト executor に排他的に接続`
3. `docs: P4-A2 の検証結果と起動順の接続条件を記録`

## ホスト側で確認すること

1. A1 の `app.go` と Wails Bind 前構築で上記の初期化順変更を反映し、Mac/Wails の新経路が公開される前に HostPlayer が接続されることを確認する。Startup が既存プレイヤーと hostengine の終了コールバックを上書きしないことも確認する。
2. `UXM_HOST_EXECUTOR=1` の GUI でホスト宛 session を作り、実ファイルの再生・pause/resume・seek・stop、自然終了から次曲への進行を確認する。終了 report と履歴が一度だけ記録され、旧終了イベントが発火しないことも確認する。
3. 旧 AudioPlay と QueueNext が所有権エラーになり、音声が二重再生しないことを確認する。旧 status/devices/FFT の読み取りは継続すること。
4. 環境変数なしの GUI で旧再生、`UXM_HOST_EXECUTOR=1 --serve` でホスト音声が接続されないこと、通常終了時の音声停止を確認する。
5. 統合後の clean worktree で Go 検査を再実行し、Xcode・Wails GUI・実音声のビルド／動作を確認する。

## 決定事項以外の選択と残るリスク

- App のフィールドを追加できないため、接続している App の所有権を `app_audio.go` 内のロック付き map に保持し、失敗・終了で削除する。プレイヤー操作に使うロックは所有権移譲と競合する書込みを防ぐ。
- 旧 remote 再生が残したローカル mute は移譲時に解除する。host executor へ引き渡した音声が無音になることを避ける。
- 起動時のプレイヤー生成失敗では既存どおり runtime を構築し、ホスト出力を広告しない。
- 本単位は旧 `app_live_loudness.go` や native embed/relay 全体の移行を含まない。それらの移行はクライアント担当で行う。新 executor が旧キューの進行や旧 renderer の終了通知を使うことはない。
- 起動順の接続条件が最大の未統合事項。現時点の単体テストは生成済みの App プレイヤーを `startAPIRuntime` に渡す条件で検証している。
