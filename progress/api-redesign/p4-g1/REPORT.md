# P4-G1「修正1」作業報告

この節が最新の結果である。下段の従来報告は当時の記録として保持した。従来報告の「K1 hook 未接続」は今回解消した。

`phase4-plan.md` と `p4-00/survey.md` を先に読み、依頼の移行方針との矛盾がないことを確認した。K1 が追加した `playback.HostStateObserver` はそのまま利用でき、`internal/**` の変更は不要だった。コミット・依存関係・バージョン・担当外ファイルの変更は行っていない。

以下の Go コマンドにはすべて `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod` を付けた。生ログはこのディレクトリの `fix1-*.txt` に保存した。

## 修正1: Red

変更ファイルは `server/hostengine_observer_test.go`。期待する位置・長さ・再生状態は実行した fake player の `Snapshot()`、時刻は実行時の clock、通知完了の判定は実際の directive watermark から取得する。再生開始位置と seek の実測値を指示値からずらし、指示値をそのまま通知する実装を検出する。

nil のケースは既存の `TestHostEngineDirectivesHandoverKeepsAttachment` を修正前に再実行し、報告どおりの panic を再現した。

### nil publisher の再現

コマンド: `go test -count=1 ./server -run '^TestHostEngineDirectivesHandoverKeepsAttachment$' -timeout=3m`。ログ: [fix1-red-nil.txt](fix1-red-nil.txt)。

```text
testing.tRunner.func1()
	/usr/local/go/src/testing/testing.go:1875 +0x31c
panic({0x102083d00?, 0x102f7c280?})
	/usr/local/go/src/runtime/panic.go:783 +0x120
ux-music-sidecar/server.(*hostEngine).publishNative(0x1400625d200)
	/Users/yuki/GitHub/UX-Music-native-bridge/server/hostengine_buffers.go:27 +0x78
ux-music-sidecar/server.(*hostEngine).fence(0x1400625d200, {0x1400517a7e0, 0x23})
	/Users/yuki/GitHub/UX-Music-native-bridge/server/hostengine.go:231 +0x190
ux-music-sidecar/server.TestHostEngineDirectivesHandoverKeepsAttachment(0x140004848c0)
	/Users/yuki/GitHub/UX-Music-native-bridge/server/hostengine_test.go:361 +0x2d8
testing.tRunner(0x140004848c0, 0x1022838e8)
	/usr/local/go/src/testing/testing.go:1934 +0xc8
created by testing.(*T).Run in goroutine 1
	/usr/local/go/src/testing/testing.go:1997 +0x364
FAIL	ux-music-sidecar/server	2.073s
FAIL
```

### 実測アンカーの欠落

コマンド: `go test -count=1 ./server -run '^TestHostEngineObservesActualState$' -timeout=3m`。ログ: [fix1-red-observer.txt](fix1-red-observer.txt)。

```text
--- FAIL: TestHostEngineObservesActualState (31.81s)
    --- FAIL: TestHostEngineObservesActualState/play (5.04s)
        hostengine_observer_test.go:63: anchor={AnchoredAt:2026-11-04 20:54:21.041489 +0000 UTC Playing:true PositionMs:0 Rate:1} want snapshot anchor={AnchoredAt:2026-11-04 20:54:21.041489 +0000 UTC Playing:true PositionMs:26750 Rate:1}
    --- FAIL: TestHostEngineObservesActualState/pause (5.02s)
        hostengine_observer_test.go:63: anchor={AnchoredAt:2026-11-04 20:54:21.041489 +0000 UTC Playing:false PositionMs:0 Rate:1} want snapshot anchor={AnchoredAt:2026-11-04 20:54:21.041489 +0000 UTC Playing:false PositionMs:26750 Rate:0}
    --- FAIL: TestHostEngineObservesActualState/play#01 (5.03s)
        hostengine_observer_test.go:63: anchor={AnchoredAt:2026-11-04 20:54:21.041489 +0000 UTC Playing:true PositionMs:0 Rate:1} want snapshot anchor={AnchoredAt:2026-11-04 20:54:21.041489 +0000 UTC Playing:true PositionMs:26750 Rate:1}
    --- FAIL: TestHostEngineObservesActualState/seek (5.02s)
        hostengine_observer_test.go:63: anchor={AnchoredAt:2026-11-04 20:54:21.041489 +0000 UTC Playing:true PositionMs:60000 Rate:1} want snapshot anchor={AnchoredAt:2026-11-04 20:54:21.041489 +0000 UTC Playing:true PositionMs:30000 Rate:1}
    --- FAIL: TestHostEngineObservesActualState/next (5.05s)
        hostengine_observer_test.go:63: anchor={AnchoredAt:2026-11-04 20:54:21.041489 +0000 UTC Playing:true PositionMs:0 Rate:1} want snapshot anchor={AnchoredAt:2026-11-04 20:54:21.041489 +0000 UTC Playing:true PositionMs:26750 Rate:1}
    hostengine_observer_test.go:66: anchor={AnchoredAt:2026-11-04 20:54:21.041489 +0000 UTC Playing:true PositionMs:0 Rate:1} want snapshot anchor={AnchoredAt:2026-11-04 20:54:21.041489 +0000 UTC Playing:true PositionMs:26750 Rate:1}
FAIL
FAIL	ux-music-sidecar/server	32.330s
FAIL
```

### 再生指示のない engine 交換

コマンド: `go test -count=1 ./server -run '^TestHostEngineObservesEngineSwapWithoutPlayback$' -timeout=3m`。ログ: [fix1-red-engine-swap.txt](fix1-red-engine-swap.txt)。

```text
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
--- FAIL: TestHostEngineObservesEngineSwapWithoutPlayback (8.53s)
    hostengine_observer_test.go:242: swapped engine session={AckedDirectiveWatermark:3 AuthorityDeviceId:dev_efe66d57-9538-4bcb-9231-a97c2bf7bc2e AuthorityEpoch:4 BootEpoch:boot_0e891ffb-6f3a-4f3e-b16f-623201ead145 CurrentEntryId:0x140065b9a00 DirectiveWatermark:3 EngineInstanceId:0x140065b9a10 ExecutionMode:online OfflineExecution:<nil> PendingClaim:<nil> PendingDirectiveCount:0 PendingDirectives:0x1400958b338 PendingDirectivesPageRef:<nil> Phase:interrupted PositionAnchor:{AnchoredAt:2026-11-04 21:00:17.78032 +0000 UTC Playing:false PositionMs:26750 Rate:1} QueueRevision:1 ResolvedPolicy:{Analysed:true Repeat:off Shuffle:false} Revision:11 SessionId:ps_ef02666294bf9ccd00f1dc1925b40572 State:open TargetDeviceId:dev_efe66d57-9538-4bcb-9231-a97c2bf7bc2e Volume:1} snapshot={Position:0 Duration:0 Playing:false Paused:false Live:false Generation:0}
FAIL
FAIL	ux-music-sidecar/server	9.060s
FAIL
```

### ack による実測値の上書き

コマンド: `go test -count=1 ./server -run '^TestHostEngineObserverWriterPath$' -timeout=3m`。ログ: [fix1-red-ack-anchor.txt](fix1-red-ack-anchor.txt)。

```text
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
--- FAIL: TestHostEngineObserverWriterPath (6.93s)
    hostengine_observer_test.go:94: acknowledgement replaced sample: anchor={AnchoredAt:2026-11-04 21:00:35.939634 +0000 UTC Playing:true PositionMs:5.5409999999999995 Rate:1} last={session:ps_680fc6f368c88d4563ad9b2e889229e1 engine:eng_observer epoch:2 anchor:{AnchoredAt:{wall:14029562886161693648 ext:1858138085 loc:0x106b572a0} Playing:true PositionMs:0 Rate:1} err:<nil>}
    hostengine_observer_test.go:132: host engine did not converge
FAIL
FAIL	ux-music-sidecar/server	7.482s
FAIL
```

最後のログの追加タイムアウトは、テストが detach と engine 交換を混同していたためである。最終テストでは別の engine を attach して権威を交換し、実際の directive watermark と通知件数を対応させて executor の完了を待つ。

## 修正1: Green

変更ファイルは `server/hostengine.go`、`server/hostengine_buffers.go`、新規の `server/hostengine_observer.go`。`cmd/uxcore/**` の従来の G1 差分は保持し、今回の追加変更はない。

- Clock / FFT を省略可能なポインタにした。本番 constructor は両方を生成する。両方 nil なら snapshot や clock に触れず終了し、一方だけ nil でもその publisher を省略する。ログは出さない。
- 本番 constructor で `r.Playback` を `playback.HostStateObserver` として保持する。再生・一時停止・再開・シーク・曲変更は directive の実行と ack 後、自然終了は有効な finish を executor が受け取った時、engine の交換・fence は executor の権威切替・停止時に通知する。
- 通知は executor がその場で読んだ snapshot を使う。音声 callback は従来どおり finish をキューへ送るだけで、observer を呼ばない。定期 tick、session の API read、native のバッファ read からも observer を呼ばない。
- `ObserveHostState` のエラーは呼出し元で無視する。テストの recorder と helper の戻り値では拒否を検査できる。古い engine / epoch の拒否後も executor が停止処理を終え、別の observer エラーを注入しても play / pause / resume / seek / stop の ack が完了することを確認する。

### 追加ケースを含む通常テスト

コマンド: `go test -count=1 ./server -run '^TestHostEngine(Observes|Observer|DirectivesHandoverKeepsAttachment)' -timeout=5m`。ログ: [fix1-green-observer-final.txt](fix1-green-observer-final.txt)。

```text
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  	ux-music-sidecar/server	9.606s
```

## 修正1: Refactor と追加判断

範囲を広げる整理は行っていない。アンカーの変換は `observeHostState` に集約し、各 executor 経路から同じ処理を呼ぶ。`git diff --check -- server/hostengine.go server/hostengine_buffers.go server/hostengine_observer.go server/hostengine_observer_test.go` は終了値 0、出力なし。

整形・差分検査の生ログ: [fix1-refactor-final.txt](fix1-refactor-final.txt)。末尾:

```text
$ git diff --check -- server/hostengine.go server/hostengine_buffers.go server/hostengine_observer.go server/hostengine_observer_test.go progress/api-redesign/p4-g1/REPORT.md
出力なし
終了値: 0
$ gofmt -l server/hostengine.go server/hostengine_buffers.go server/hostengine_observer.go server/hostengine_observer_test.go
出力なし
終了値: 0
```

依頼の decisions に明記されていなかった選択は次のとおり。

- ホストには可変速度の snapshot 項目がないため、`Playing && !Paused` なら rate 1、それ以外は 0 とする。位置は実測秒を ms へ変換し、採取時刻は runtime clock の UTC 値にする。
- prefetch の prepare を含む ack も K1 の controller projection を進める。最終的に実測値を残すため、状態を変える directive だけに絞らず、実行した各 directive の ack 後に通知する。これは tick や read による通知ではない。
- engine の binding が変わった時だけ通知し、通知自身が発行する invalidation では再通知しない。初回の idle session の claim は player の状態を変えないため、その結果の session / epoch を記憶するだけにする。これにより初回 claim の直後に余分な revision 更新を挟まない。
- engine の交換時に停止した旧 engine のサンプルは旧 session / engine / epoch で送り、K1 による stale 拒否を無視する。新 engine は自身の snapshot を通知する。

## 修正1: 全受入

最終コードの全件 race は完了。終了値は既知の legacy テストによる 1 で、失敗は `TestMetadataLibrarySaveFailureRestoresFiles` だけだった。`server` は 1392.188 秒、`cmd/uxcore` は 65.565 秒。data race と panic の報告はない。

コマンド: `go test -count=1 -race ./server ./cmd/uxcore -timeout=60m -v`。ログ: [fix1-accept-race-final.txt](fix1-accept-race-final.txt)。`-v` はケース名の検証用に加えた。

失敗名と G1 / B4 の主要ケースの出力抜粋:

```text
--- FAIL: TestMetadataLibrarySaveFailureRestoresFiles (0.16s)
--- PASS: TestServiceCLIIPCJobAndPagination (29.31s)
--- PASS: TestServiceCLIPairAndAutoSyncPinnedTLS (29.98s)
--- PASS: TestServiceCLIPairingSessions (14.51s)
--- PASS: TestHostEnginePublishesNativeBuffers (14.16s)
--- PASS: TestNativeBuffersWithoutHost (13.71s)
--- PASS: TestHostEngineObserverWriterPath (15.32s)
--- PASS: TestHostEngineObserverErrorsAreIgnored (14.27s)
--- PASS: TestHostEngineObservesActualState (14.26s)
--- PASS: TestHostEngineObservesEngineSwapWithoutPlayback (27.25s)
--- PASS: TestHostEngineDirectives (14.25s)
--- PASS: TestHostEngineDirectivesOrderAndFencing (13.75s)
--- PASS: TestHostEngineDirectivesAcrossInstances (27.45s)
--- PASS: TestHostEngineDirectivesProcessingGainAuthority (0.00s)
--- PASS: TestHostEngineDirectivesHandoverKeepsAttachment (13.47s)
```

同ログの末尾:

```text
=== RUN   TestStartConflictReturnsHolder/gui
uxcore instance lock: user data directory is already in use by wails (gui, pid 70465)
=== RUN   TestStartConflictReturnsHolder/headless
uxcore instance lock: user data directory is already in use by wails (serve, pid 70465)
--- PASS: TestStartConflictReturnsHolder (0.00s)
    --- PASS: TestStartConflictReturnsHolder/gui (0.00s)
    --- PASS: TestStartConflictReturnsHolder/headless (0.00s)
=== RUN   TestCoreLockReleaseAndFailure
uxcore instance lock: mkdir /var/folders/6p/lqsdh9814kg7g1wggpf9h6lw0000gn/T/TestCoreLockReleaseAndFailure3608783125/002/file: not a directory
--- PASS: TestCoreLockReleaseAndFailure (0.00s)
=== RUN   TestGUIAcquireRetainsResidentHandoff
--- PASS: TestGUIAcquireRetainsResidentHandoff (0.00s)
=== RUN   TestGUIHandoffTimeoutReturnsResidentHolder
uxcore instance lock: user data directory is already in use by wails (serve, pid 70465)
--- PASS: TestGUIHandoffTimeoutReturnsResidentHolder (0.00s)
PASS
ok  	ux-music-sidecar/cmd/uxcore	65.565s
FAIL
```

B4 の元の許容候補だった `TestServiceCLIIPCJobAndPagination` と `TestServiceCLIPairAndAutoSyncPinnedTLS` は、最終実行ではどちらも成功した。B4 の追加修正中に中間ログで失敗した `TestServiceCLIPairingSessions` も最終実行では成功した。追加修正前の全件実行 `fix1-accept-race.txt` は、中間の observer テストと B4 の途中状態を含む記録として保持し、最終判定には使わない。

### vet

コマンド: `go vet ./server ./cmd/uxcore`。ログ: [fix1-accept-vet-final.txt](fix1-accept-vet-final.txt)。

```text

```

出力なし、終了値 0。

### ルートビルド

コマンド: `go build -o /dev/null .`。ログ: [fix1-accept-build-root-final.txt](fix1-accept-build-root-final.txt)。

```text
# ux-music-sidecar
ld: warning: ignoring duplicate libraries: '-lobjc'
```

終了値 0。追跡対象の `ux-music-sidecar` は上書きしていない。

### uxcore archive ビルド

コマンド: `build_dir=$(mktemp -d "$PWD/cmd/uxcore/ctest_v2/.build/fix1-final-build.XXXXXX"); bash scripts/build-uxcore.sh "$build_dir"`。ログ: [fix1-accept-build-uxcore-final.txt](fix1-accept-build-uxcore-final.txt)。

```text
uxcore ABI verified: legacy=14 v2=15 union=29 symbols and snapshot fields
```

終了値 0。出力先は書込み許可範囲のリポジトリ内に限定した。

### C ハーネス

コマンド: `UXM_USER_DATA_PATH=$PWD/cmd/uxcore/ctest_v2/.build/data-fix1-final bash cmd/uxcore/ctest_v2/run.sh`。ログ: [fix1-accept-c-harness-final.txt](fix1-accept-c-harness-final.txt)。

```text
ABI symbols: legacy=14 v2=15 union=29 OK
C layout: all sizeof/alignof/offsetof match layout.golden.json
uxcore instance lock: user data directory is already in use by ctest (gui, pid 70174)
C harness: N=1200 accepted=72 completed=72 rejected=1128; holder/clock/FFT/dialog-accept/dialog-cancel/cancel/late-result/exactly-once/barrier OK
uxcore instance lock: user data directory is already in use by ctest (gui, pid 70217)
C harness: N=1200 accepted=72 completed=72 rejected=1128; holder/clock/FFT/dialog-accept/dialog-cancel/cancel/late-result/exactly-once/barrier OK
```

終了値 0。通常・host 無効の両モードで成功。race リンクの `malformed LC_DYSYMTAB` と重複 `-lobjc` は linker warning として記録し、data race の検出とは区別する。

## 修正1: ホストで確認することと残るリスク

1. clean worktree で指定の server / uxcore race、vet、ルートビルド、archive ビルド、C ハーネスを再実行する。`server/repository.sqlite*` が残らないことも確認する。
2. `UXM_HOST_EXECUTOR=1` の実音声で、再生・一時停止・再開・シーク・次曲・曲末・engine 交換時に session の `positionAnchor` が実測に追従し、native Clock / FFT も更新されることを確認する。
3. Mac の Swift / Xcode のリンク、native ダイアログの選択と取消、別プロセスとの instance lock / holder 表示を確認する。これらの実機確認と従来報告の ABI 競合専用 status の未定義は今回の Go 修正の対象外である。

通知と ack は別 transaction なので、同時操作の revision 競合は公開 API の競合として呼出し側で再取得・再試行する必要がある。observer のエラーは依頼どおり再試行せず無視する。shutdown では executor context が取消済みの場合があり、停止サンプルが拒否されても停止・detach を続行する。次の engine の binding 時に新しい実測アンカーを通知する。

`go.mod`・`go.sum`・追跡バイナリの SHA-256 は開始時と一致し、全テスト終了後も `server/repository.sqlite*` の残留はない（[fix1-scope-audit.txt](fix1-scope-audit.txt)）。内部 package と B4 所有の `server/app*.go`・`server/cli_*.go`・`cmd/synctest/**` は編集していない。

## 修正1: コミット案（テスト → 実装 → 文書、未実行）

1. `test: ホスト状態の実測通知とengine交換時のアンカーを検証`
2. `fix: native公開のnilを許容しホスト状態observerを接続`
3. `docs: G1修正1のTDDと全件検証結果を記録`

---

# 修正1以前の作業記録

# P4-G1 native v2 ABI 補完

## 再開時の棚卸し

- 完了済み（再検証待ち）: HostPlayer の snapshot・FFT をホスト接続時、既存 tick、再生操作後、停止時に公開。ABI 読取りは atomic pointer 経由。前回の Go テストと C ハーネスの成功ログがある。
- 完了済み（再検証待ち）: `uxm_v2_instance_lock_holder` は旧 ABI と同じ holder JSON を返す。C ハーネスに比較がある。
- 完了済み（再検証待ち）: `selectLocalFiles` は既存の `v2Dialogs` → `RequestDialog` → 登録ハンドラ → `DialogResult` を通る。Go と C に選択・取消の往復検査がある。前回の `red-dialog.txt` は実装の欠落ではなく、テストの envelope 読取り階層の誤りで失敗している。修正後の baseline は成功している。
- 未実装（契約に状態コードなし）: lock 衝突を区別する定数は `api/abi/uxm_abi.h` と生成ヘッダに存在しない。依頼の例外規定に従い ABI は変更せず報告する。現状の戻り値は `UXM_FAILED`。
- 途中: 全受入の race 実行。前回 `race.txt` は cmd/uxcore の成功までで、server の完了記録がない。
- 未着手: 最終 REPORT の検証結果・ホスト確認事項・コミット案。

`phase4-plan.md` と `p4-00/survey.md` は依頼の移行方針と整合している。survey の operation 数等は調査時点の記述で、並行中の K1 変更は担当外として保持する。

## 制約と判断

- 9 個の v2 alias、契約・生成物、担当外ファイルは変更しない。コミットは依頼により実行しない。
- K1 の位置アンカー hook は再開時点では実装が存在せず、テストのみがある。内部 package には手を加えない。
- 実装と検証の詳細は、以下に追記する。

## TDD: Red（前回の証跡）

前回ログにはコマンド行が記録されていないため、以下の個別コマンドは今回再実行した対応コマンドである。失敗の出力そのものは前回ログを保存した。

- テスト: `server/hostengine_buffers_test.go`。ホストの位置・generation の更新、正規化した FFT bin・RMS、一時停止・終了、ホストなしを検査する。
- 対応コマンド: `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 ./server -run 'TestHostEnginePublishesNativeBuffers|TestNativeBuffersWithoutHost'`。
- [red-server.txt](red-server.txt) の末尾:

```text
--- FAIL: TestHostEnginePublishesNativeBuffers (1.65s)
    hostengine_buffers_test.go:36: host runtime does not expose native playback buffers
--- FAIL: TestNativeBuffersWithoutHost (1.31s)
    hostengine_buffers_test.go:82: host runtime does not expose native playback buffers
FAIL
FAIL ux-music-sidecar/server 3.503s
```

- テスト: `cmd/uxcore/ctest_v2/main.c`、`cmd/uxcore/ctest_fixture.go`、`cmd/uxcore/ctest_v2/run.sh`。本番 archive のシンボル・layout 検査を保持し、別 tag の fake HostPlayer archive で ABI を実行する。
- 対応コマンド: `UXM_USER_DATA_PATH=<リポジトリ内の検証用ディレクトリ> bash cmd/uxcore/ctest_v2/run.sh`。
- [red-c-harness.txt](red-c-harness.txt) の末尾:

```text
ABI symbols: legacy=14 v2=15 union=29 OK
C layout: all sizeof/alignof/offsetof match layout.golden.json
uxcore instance lock: user data directory is already in use by ctest (gui, pid 64644)
Assertion failed: (strcmp((char *)holder.data,legacy_holder)==0), function main, file main.c, line 78.
cmd/uxcore/ctest_v2/run.sh: line 15: 64644 Abort trap: 6           "$out/ctest"
```

- `cmd/uxcore/dialog_v2_test.go` は登録ハンドラが実際に受けたリクエストと、選択・取消の返信を completion 内の envelope まで検査する。既存実装は baseline で成功済みであり、この機能の実装欠落を示す Red はない。[red-dialog.txt](red-dialog.txt) はテスト側の誤りの記録としてのみ残す。
- 今回の再開では製品コードの追加変更をしていないため、新規の Red はない。

## TDD: Green（実装）

- `server/hostengine.go`、`server/hostengine_buffers.go`: engine が所有する Clock / FFT を単一 writer で公開。FFT は任意の analyser interface から取得し、既存 App の wrapper も委譲する。uint8 の bin は既存 native FFT に合わせて 0〜1 の float32 にする。
- `cmd/uxcore/abi_v2.go`: 起動時にホストのバッファを atomic pointer に接続し、`uxm_read_clock` / `uxm_read_fft` で参照する。ホストなしは sequence 0 の既存バッファを使う。holder は `instanceLockHolderJSON()` を使い、存在しなければ JSON `null` を返す。
- ダイアログは既存の `v2Dialogs.SelectLocalFiles` が nativebridge の JSON（request は `body` を含む typed request、reply は `FileSelection`）を中継する。accept、cancel、invoke の取消、遅延 reply の拒否をテストで確認する。
- ロック競合は旧内部コード `2` を `UXM_CANCELLED` として転用しない。両ヘッダの enum は `OK/FAILED/CANCELLED/NOT_STARTED/SHUTTING_DOWN/RATE_LIMITED/INVALID/TIMED_OUT/BUFFER_TOO_SMALL` のみで、競合専用値がない。

## TDD: Refactor

- 前回の仕上げは実装範囲内の整理のみ。再開後のコード変更なし。`git diff --check -- cmd/uxcore server/hostengine.go` は出力なし、終了 0。
- バージョン定義・依存関係・所有外ファイルは変更していない。

## 再開後の検証

Go の全コマンドは `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod` を付けて実行した。C ハーネスの script 自体にも同じ環境設定がある。検証用 archive とデータはリポジトリ内の無視対象 `cmd/uxcore/ctest_v2/.build/` に置いた。

### C ハーネス

コマンド: `UXM_USER_DATA_PATH=$PWD/cmd/uxcore/ctest_v2/.build/data-final-retry bash cmd/uxcore/ctest_v2/run.sh`。

初回起動は SIGKILL（[c-harness-resume.txt](c-harness-resume.txt)）で終了し、同じバイナリの直接再実行は成功した（[c-harness-retry.txt](c-harness-retry.txt)）。原因は特定していない。その後の script 全体の再実行は並行 K1 の途中状態に当たり、`internal/playback/queue.go` の `Track.ArtistIds`、`internal/pairingservice/approval.go` の構文などでコンパイル失敗した。所有外のコードを変更せず、最大30分・15秒間隔の foreground loop で再試行し、5回目で終了 0。

[c-harness-final-attempt-5.txt](c-harness-final-attempt-5.txt) の末尾:

```text
ABI symbols: legacy=14 v2=15 union=29 OK
C layout: all sizeof/alignof/offsetof match layout.golden.json
uxcore instance lock: user data directory is already in use by ctest (gui, pid 19397)
C harness: N=1200 accepted=72 completed=72 rejected=1128; holder/clock/FFT/dialog-accept/dialog-cancel/cancel/late-result/exactly-once/barrier OK
uxcore instance lock: user data directory is already in use by ctest (gui, pid 19462)
C harness: N=1200 accepted=72 completed=72 rejected=1128; holder/clock/FFT/dialog-accept/dialog-cancel/cancel/late-result/exactly-once/barrier OK
```

通常モードでは実際の fake HostPlayer の snapshot / bin / RMS と比較し、tick による sequence 更新を確認する。ホストなしモードでは sequence 0 と空 FFT を確認する。位置自体の更新は Go の host test が fake snapshot を進めて確認する。競合の専用 status は未定義のため、ハーネスでは現行 `UXM_FAILED` と holder JSON の一致を検査している。

### 個別 Go テスト

コマンド: `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 ./cmd/uxcore ./server -run 'TestV2DialogRoundTrip|TestHostEnginePublishesNativeBuffers|TestNativeBuffersWithoutHost' -timeout=5m`。終了 0。

[targeted-final.txt](targeted-final.txt) の末尾:

```text
# ux-music-sidecar/cmd/uxcore.test
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  ux-music-sidecar/cmd/uxcore 2.720s
ok  ux-music-sidecar/server 3.621s
```

同じ対象に `-race` を付けたコマンドも終了 0（[targeted-race-final.txt](targeted-race-final.txt)）。末尾:

```text
ok  ux-music-sidecar/cmd/uxcore 22.435s
ok  ux-music-sidecar/server 59.464s
```

race リンク時の `malformed LC_DYSYMTAB` と重複 `-lobjc` は linker の warning で、当該テストは成功し、data race の報告はない。

### 専用ビルド・ルートビルド・vet

- コマンド: `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod bash scripts/build-uxcore.sh cmd/uxcore/ctest_v2/.build/build-script-final`。終了 0。[build-uxcore-final.txt](build-uxcore-final.txt) の末尾:

```text
uxcore ABI verified: legacy=14 v2=15 union=29 symbols and snapshot fields
```

- コマンド: `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go build -o /dev/null .`。並行変更後の再実行も終了 0。[build-root-final.txt](build-root-final.txt) の末尾:

```text
# ux-music-sidecar
ld: warning: ignoring duplicate libraries: '-lobjc'
```

- コマンド: `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./cmd/uxcore ./server`。終了 0、標準出力・標準エラーなし（[vet-final.txt](vet-final.txt)）。

## 追加判断と残るリスク

- 契約の定数追加は行わない。ロック競合専用 status の公開には契約担当による ABI ヘッダの追加と、それに合わせた v2 変換・C/Swift 側検査が必要。
- K1 の `internal/playback/position_anchor.go` に `HostStateObserver.ObserveHostState` が検証中に追加されたことを確認した。この単位では native の Clock / FFT 公開を完了し、追加 hook への接続は行っていない。今回の時計は実際の HostPlayer snapshot から取得し、この hook に依存しない。
- native clock の定期公開は既存の1秒 tick を使う。UI は `observedAtUnixNanos` と `rate` で表示を補間する想定。FFT も同じ tick と状態変更時に更新される。
- race に対して clock は既存 nativebridge の atomic seqlock、FFT は短い read lock を使う。音声 callback に公開処理や新しい lock を追加していない。
- 同時作業中の checkout での検証であり、ホスト側の clean worktree 再検証が最終確認になる。

## ホスト側で確認すること

1. clean worktree で専用 build script、C ハーネス、race、vet を再実行する。race の許容失敗は既知の `TestMetadataLibrarySaveFailureRestoresFiles` のみ。
2. Xcode で Mac target をビルドし、9個の v2 alias を含むリンクが通ることを確認する。
3. `UXM_HOST_EXECUTOR=1` で実音源を再生し、位置・duration・generation・rate、FFT / RMS が更新されることと、一時停止・seek・曲変更・終了後の値を確認する。未設定時は sequence 0 を許容する。
4. 実際の複数プロセスで GUI の lock 競合を起こし、holder の app / mode / PID / startedAt を確認する。現行 status は `UXM_FAILED` のままである。
5. native の選択ダイアログで選択と取消を行い、v2 handler と `uxm_v2_dialog_result` の往復、終了時の dialog close、遅延返信の拒否を確認する。

## コミット案（実行していない）

1. `test: native v2 の時計・FFT・ロック保持者・ダイアログ往復を検証`
   - `server/hostengine_buffers_test.go`、`cmd/uxcore/dialog_v2_test.go`、C ハーネス・fixture・実行 script。
2. `fix: ホスト音声の時計とFFTをnative v2 ABIへ公開`
   - `server/hostengine.go`、`server/hostengine_buffers.go`、`cmd/uxcore/abi_v2.go`（holder JSON も含む）。
3. `docs: native v2 ABI補完の検証結果と契約不足を記録`
   - このディレクトリの REPORT と生ログ。
