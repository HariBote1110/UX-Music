# P3-08 実装・TDD 報告

編集範囲は `internal/syncrunner/**` と `progress/api-redesign/p3-08/**`。git commit は行っていない。以下の Go コマンドはすべて repository root から実行した。`go.mod`／`go.sum` は未変更。並列 worker の package と既知の server テストは実行していない。

## Red

追加: `internal/syncrunner/service_test.go`。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/syncrunner -count=1
```

出力、exit 1:

```text
# ux-music-sidecar/internal/syncrunner [ux-music-sidecar/internal/syncrunner.test]
internal/syncrunner/service_test.go:31:7: undefined: Protocol
internal/syncrunner/service_test.go:32:35: undefined: Service
internal/syncrunner/service_test.go:40:38: undefined: raw
internal/syncrunner/service_test.go:47:108: undefined: Service
internal/syncrunner/service_test.go:48: undefined: New
internal/syncrunner/service_test.go:48: undefined: Options
internal/syncrunner/service_test.go:49:222: undefined: raw
internal/syncrunner/service_test.go:68: undefined: read
internal/syncrunner/service_test.go:69: undefined: read
internal/syncrunner/service_test.go:79: undefined: NewPeerClient
internal/syncrunner/service_test.go:79: too many errors
FAIL ux-music-sidecar/internal/syncrunner [build failed]
FAIL
```

コミット案: `test: Sync runner と設定・owner 提案の契約テストを追加`

## Green

追加: `service.go`、`policy.go`、`jobs.go`、`run.go`、`proposal.go`、`assets.go`、`peer.go`。既存テストを gofmt した。最初の実装確認で未使用 import を修正した。

上記と同じコマンド。出力、exit 0:

```text
ok  ux-music-sidecar/internal/syncrunner  8.511s
```

コミット案: `feat: Sync の実行・owner 提案・方針と peer 認可を実装`

## 追加 Red／Green

追加: `assets_test.go`、`convergence_test.go`。実 uploadservice を使う媒体転送、子 Job、履歴、取消し競合、保存 DTO、通知、batch 上限の検証を追加した。以下は実行出力の該当箇所を抜粋する。行番号は各実行時点のもの。

### 媒体転送と適用後の取消し

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/syncrunner -run 'TestDeferredAssetResendAndResume|TestOwnerProposalCancellation' -count=1
```

最初は CommitUpload の戻り値が実契約の Asset と一致していないこと、late cancel の補助メソッドがないことで exit 1。戻り値を契約どおり Asset に合わせ、UploadCreate.purpose=sync とした。再開 offset の永続化と取消しフックを実装した後、exit 0:

```text
ok  ux-music-sidecar/internal/syncrunner  3.208s
```

コミット案: `feat: Sync 媒体の再開可能な転送と提案の遅延取消しを実装`

### import 済み track の子 Job

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/syncrunner -run TestPullDownloadsImportedReplica -count=1
```

Red、exit 1:

```text
--- FAIL: TestPullDownloadsImportedReplica (0.75s)
    assets_test.go:315: child downloads=0
FAIL
FAIL ux-music-sidecar/internal/syncrunner  1.458s
FAIL
```

assetId がない file track でも import 後に Downloader を呼ぶよう修正。子 Job の fixture の owner ID もホスト ID にした。次のコマンドは exit 0:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/syncrunner -run 'TestPullDownloadsImportedReplica|TestSyncModes' -count=1
```

```text
ok  ux-music-sidecar/internal/syncrunner  4.745s
```

コミット案: `fix: カタログ取込み後の file track を子 Job でダウンロード`

### 拒否の終端状態と通知

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/syncrunner -run 'TestSyncHistoryConvergence|TestRejectedOnlyPartial' -count=1
```

Red、exit 1:

```text
--- FAIL: TestRejectedOnlyPartial (0.56s)
    convergence_test.go:206: rejections reported succeeded
FAIL
FAIL ux-music-sidecar/internal/syncrunner  5.067s
FAIL
```

拒否だけの run も partiallySucceeded に修正した。別の Red は、原子的に確定した終端 Job の通知不足を検出した:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/syncrunner -run TestSyncProgressAndRunDeduplication -count=1
```

```text
--- FAIL: TestSyncProgressAndRunDeduplication (0.86s)
    convergence_test.go:174: committed terminal job was not notified
FAIL
FAIL ux-music-sidecar/internal/syncrunner  1.296s
FAIL
```

Jobs が jobs.Notifier を実装する場合、runner 自身の終端 Commit 後に通知するよう実装した。進捗は既存 jobs API を使用する。履歴・通知の検証は exit 0:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/syncrunner -run 'TestSyncProgressAndRunDeduplication|TestSyncHistoryConvergence' -count=1
```

```text
ok  ux-music-sidecar/internal/syncrunner  5.199s
```

コミット案: `fix: Sync の永久拒否と原子的な Job 完了を正しく通知`

### 停止時の記録と取消し結果

`TestDeferredAssetResendAndResume/resume` は、媒体転送中に pause したとき deferred の件数が消える問題を検出した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/syncrunner -run TestDeferredAssetResendAndResume/resume -count=1
```

Red、exit 1:

```text
--- FAIL: TestDeferredAssetResendAndResume (0.82s)
    --- FAIL: TestDeferredAssetResendAndResume/resume (0.82s)
        assets_test.go:109: paused transfer lost its deferred disposition [{dev_b push 0 0 0 [] peerUnreachable}]
FAIL
FAIL ux-music-sidecar/internal/syncrunner  1.213s
FAIL
```

batch 処理を processBatch に抽出し、媒体失敗前に返された disposition を保存するよう修正。関連テストは exit 0:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/syncrunner -run 'TestDeferredAssetResendAndResume|TestRunCancellationResult' -count=1
```

```text
ok  ux-music-sidecar/internal/syncrunner  2.652s
```

さらに、取消された run が終了時に結果を付けることを先にテストして、exit 1 を確認した:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/syncrunner -run TestRunCancellationResult -count=1
```

```text
--- FAIL: TestRunCancellationResult (0.69s)
    convergence_test.go:291: cancelled run has no resumable result
FAIL
FAIL ux-music-sidecar/internal/syncrunner  1.115s
FAIL
```

runner 終了時に永続取消し状態を確認し、RecordCancelledRun で結果を付けるよう実装。同じコマンドは exit 0:

```text
ok  ux-music-sidecar/internal/syncrunner  1.077s
```

コミット案: `fix: Sync の停止項目と取消し後の再開可能な結果を保持`

## Refactor と最終検証

変更: batch の import／asset／再送処理の抽出、外部入力のコピー、進捗・終端通知の分担、認可情報の再読込み、容量エラーの変換、拒否 track の download 除外を整理した。前述のテストファイル3つを更新し、INTEGRATION.md と本書を追加した。

snapshot にある entity の真正な delta が失われているのに成功扱いになる経路を追加テストで検出した。Red コマンド:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/syncrunner -run TestSnapshotCannotSilentlySkipMissingLog -count=1
```

exit 1 の出力に `snapshot entity without authentic delta was reported complete` と succeeded の Job DTO が現れた。snapshot の entity identity／owner revision の集合と delta の被覆を検査し、未被覆なら cursor を進めず resync_required に修正した。payload 本体は集合に保持しない。関連テストは exit 0:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/syncrunner -run 'TestSnapshotCannotSilentlySkipMissingLog|TestSnapshotFallback|TestSyncHistoryConvergence' -count=1
```

```text
ok  ux-music-sidecar/internal/syncrunner  5.755s
```

コミット案: `refactor: Sync の batch と終端処理を整理し snapshot の欠落検知を追加`

最終受入は21個のトップレベルテストとその subtest を実行し、exit 0。変更後の受入結果:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/syncrunner -count=1 -race
```

```text
ok  ux-music-sidecar/internal/syncrunner  133.338s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/syncrunner
```

出力なし、exit 0。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go build ./internal/syncrunner
```

出力なし、exit 0。指定範囲のファイル一覧と go.mod／go.sum の差分なしも確認した。

最終コミット案: `feat: Sync runner と owner 提案・同期方針・peer 認可を追加`

## 判断・未検証・依頼

決定事項に明記されていない細部は、未作成 policy の flac／both／無効という既定値、準備中の renditionId=original、既存 playlist entries の維持、reject の部分成功、通知用 Jobs ラッパー、late cancel の補助フックである。

契約不足への代用は、cursor／upload state の永久 Receipt、Sync item archive の JobDefinition.input、proposal 結果の SyncRunResult。新規保存 collection や未定義の wire field は導入していない。snapshot は直接 import できないため真正な保持 delta で復旧する。coverage 用に snapshot の entity identity／revision の件数に比例するメモリを使う。

未検証なのは全サービス合成、実 LAN／credential rotation と失効、公開 Job イベント、実 P3-13 と asset 未着 track の循環依存、実 FreeSpace と容量枯渇、プロセス断からの復旧、Swift／Xcode／Simulator。オーケストレーターが P3-16 合成後に確認すること。

P3-11 への依頼は ID／SecretStore／保存 root／FreeSpace の構成。P3-16 への依頼はポート委譲、RunAuto の呼出し、Notifier／Cancel の Jobs ラッパー、適用後 cancel フックと expectedRevision、private collection のイベント射影。P3-C／P3-18／P3-13 への依頼は snapshot import、専用 cursor、Sync item／proposal result、asset 未着 track の pull、playlist entry 転送、relay ack と sequence 欠番。詳細は [INTEGRATION.md](INTEGRATION.md)。

残る運用リスクは、Job の commit と通知の間のプロセス断、期限切れ upload の再作成、peer が削除した完了 asset の扱い、archive／永久 Receipt の保持容量。transcoding は Phase 4。これらを今回の fake／TLS テストだけで実機検証済みとは扱わない。
