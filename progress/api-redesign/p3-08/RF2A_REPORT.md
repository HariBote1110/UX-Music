# P3-RF2a 採用・受入報告

既存の未コミット差分を保持して再開し、決定1〜5を確認した。再開後のコード修正は、カタログ取込みで YouTube source を file source に変換してしまう不具合への回帰テストと種別判定だけ。その他の実装は前回の差分を継続して検証した。

編集範囲は internal/syncprotocol、internal/syncrunner、p3-08、p3-18 のみ。git 書込み、依存変更、server の単体テスト、Swift／Xcode／Simulator、ネットワーク操作、サブエージェント起動は行っていない。コミット規律は今回の指示による免除を適用し、日本語コミット案を示す。進捗の索引は担当範囲内の両 INTEGRATION.md からこの報告へリンクする。

## 決定事項と結果

| 決定 | 採用した振舞い | 主な検証 |
|---|---|---|
| 1 | asset 未着でも Track・ReplicaProvenance・source.assetId を保存。FileLocator は作らない。runner が媒体のない file replica を DownloadTracks へ渡し、子 Job の終端まで待つ。catalogueOnly は要求しない | 両 package の TestCatalogueBeforeMedia、TestDeferredAndRejected、TestNoDuplicateTransfer、TestPullDownloadsImportedReplica |
| 2 | peer／direction ごとの SyncCheckpointRecord に kind・direction・opaque cursor を保存。cursor Receipt と pull:<peer> 規約を廃止 | TestCursorRecords（保存 schema、再起動復元、cursor Receipt 不在） |
| 3 | 同一固定 Snapshot の originWatermarks を保存し、全ページへ返す。ローカル ImportSyncSnapshot が entity・provenance を batch 単位で commit、marks は最終 commit のみ。初回／cursor_expired／全件圧縮後に snapshot と後続 delta で回復 | 両 package の TestSnapshotRecoveryWithWatermarks、TestOriginWatermarksFixed、TestSnapshotCrashAfterObservationCommit、TestSnapshotRevisionAndIdempotency。marks 省略時の resync_required も維持 |
| 4 | 転送・proposal の JobItem.result を専用 union variant にする。拒否要約は50件まで、全件 archive は保持。適用後取消しの tooLate を項目にも保存 | TestSyncItemResults（各 variant と JobItemPage を schema 検証） |
| 5 | jobs ChangeLog 不足を補う回避策はなかった。P3-INF が追加する基盤経路と runner 独自 commit の entry が各 entity に一つだけ対応 | TestJobsChangeLog |

## TDD 記録の読み方

以下の Go コマンドはすべてリポジトリルートで実行し、先頭に次の環境指定を付ける。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod
```

前回のフェーズログは標準出力・標準エラーだけを保存しており、実行時の正確なコマンド文字列は残っていない。前回分のコマンド欄は出力から復元した対象テストの再現コマンドであり、今回 Red を再実行した記録ではない。完了済み実装を戻して Red を作り直してはいない。再開後に実行したコマンドはその旨を明記する。出力は要点をそのまま転載し、全文のログへリンクする。

## internal/syncprotocol：テスト

### 決定1：カタログ先行

変更：protocol_test.go。旧 TestMissingAssetDefers を TestCatalogueBeforeMedia に変更し、asset 不足で deferred になる旧仕様から、applied・ack 前進・provenance・assetId 保持・locator 不在を要求する新仕様へ置換した。既存 assertion の削除による通過ではない。

再現コマンド：`go test ./internal/syncprotocol -run TestCatalogueBeforeMedia -count=1`

Red：

```text
--- FAIL: TestCatalogueBeforeMedia (0.16s)
    protocol_test.go:931: statuses=[deferred] want=[applied]
FAIL
FAIL ux-music-sidecar/internal/syncprotocol 0.549s
```

全文：[rf2a-01-red.txt](rf2a-01-red.txt)。Green は同ログ組の両 package 実行：

```text
ok  	ux-music-sidecar/internal/syncprotocol	0.574s
ok  	ux-music-sidecar/internal/syncrunner	4.653s
```

コミット案：`test: 媒体未着の同期トラックをカタログとして受理する検証へ更新`

### 決定3：snapshot 回復・水位・中断

変更：recovery_test.go。201 track でページ境界をまたぎ、途中 commit の失敗時に marks が未保存であること、再起動して先頭からの取込み、後続 delta、observation と TrackStatistics の重複防止を検査する。追加で観測ページの保存後に最終 commit を失敗させ、history stream も重複しないことを検査する。ownerRevision の大・同・小、同 RequestID 再送・異入力・欠落、relay allowlist、ローカル墓標保護も検査する。

再現コマンド：`go test ./internal/syncprotocol -run 'TestSnapshot|TestOriginWatermarksFixed' -count=1`

最初の Red（[全文](../p3-18/rf2a-03-red.txt)）：

```text
internal/syncprotocol/recovery_test.go:72:27: sink.service.ImportSyncSnapshot undefined (type *Service has no field or method ImportSyncSnapshot)
FAIL ux-music-sidecar/internal/syncprotocol [build failed]
```

Green（[全文](../p3-18/rf2a-03-green.txt)）：

```text
ok  	ux-music-sidecar/internal/syncprotocol	1.770s
```

境界条件の Red（[全文](../p3-18/rf2a-03-edge-red.txt)）：

```text
--- FAIL: TestSnapshotMarksDoNotDiscardNewEntity (0.16s)
    recovery_test.go:201: statuses=[duplicate] want=[applied]
--- FAIL: TestSnapshotCannotReplaceLocalTombstone (0.07s)
    recovery_test.go:217: error=<nil> want=permission_denied
FAIL
```

Green（[全文](../p3-18/rf2a-03-edge-green.txt)）：

```text
ok  	ux-music-sidecar/internal/syncprotocol	1.872s
```

追加検証（[全文](../p3-18/rf2a-03-additional.txt)）：

```text
ok  	ux-music-sidecar/internal/syncprotocol	0.861s
```

コミット案：`test: 水位付きスナップショットの中断回復と履歴重複防止を検証`

### 再開後の回帰修正：YouTube source の保持

変更：protocol_test.go に TestCataloguePreservesYouTubeSource。delta／snapshot の双方で source と availability の保持、保存 Track の schema を検査する。

実行コマンド（Red）：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/syncprotocol -run '^TestCataloguePreservesYouTubeSource$' -count=1
```

実出力（[全文](../p3-18/rf2a-01-youtube-red.txt)）：

```text
--- FAIL: TestCataloguePreservesYouTubeSource (0.23s)
    --- FAIL: TestCataloguePreservesYouTubeSource/delta (0.16s)
        protocol_test.go:990: catalogue import changed the YouTube source or availability
    --- FAIL: TestCataloguePreservesYouTubeSource/snapshot (0.07s)
        protocol_test.go:990: catalogue import changed the YouTube source or availability
FAIL
FAIL	ux-music-sidecar/internal/syncprotocol	0.637s
FAIL
```

実行コマンド（Green）：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/syncprotocol -run '^TestCatalogue(PreservesYouTubeSource|BeforeMedia)$' -count=1
```

実出力（[全文](../p3-18/rf2a-01-youtube-green.txt)）：

```text
ok  	ux-music-sidecar/internal/syncprotocol	0.769s
```

コミット案：`test: 同期カタログ取込みで YouTube source を保持する回帰検証を追加`

## internal/syncprotocol：実装・整理

| フェーズ | 変更ファイルと内容 | 日本語コミット案 |
|---|---|---|
| 決定1 Green | import.go：asset の存在確認を取込み前提から除去。locator のない file track の availability を remote とし、source.assetId を保持 | `feat: 媒体取得に先行して同期カタログを保存` |
| 決定3 Green | snapshot_import.go、snapshots.go：固定 marks の生成・spool metadata への保存・全ページ返却、ローカル import、最終 batch のみ marks 保存 | `feat: 水位付きスナップショットの原子的な取込みを実装` |
| 決定3 整理 | entities.go：snapshotEntity provenance を扱う。import.go：真正な delta だけ change provenance を保存。ranges.go：SnapshotThrough を保持。service.go／changes.go：全履歴圧縮時の snapshot cursor を扱い、通常 cursor の欠落検査は維持 | `refactor: スナップショット由来の状態と差分履歴を区別` |
| 境界条件 Green | snapshot_import.go：marks 以下の未知 entity を捨てず、ローカル墓標の owner を保護。TrackStatistics を観測から導出し、再送で二重加算しない | `fix: スナップショット回復の所有権と観測の重複判定を修正` |
| 再開後 Green | import.go：TrackSource.Discriminator が file の場合だけ FileTrackSource へ変換。生成 AsFileTrackSource は種別検査をしないため、先に discriminator を確認 | `fix: 同期カタログの媒体補正を file source に限定` |

決定3の全体回帰で、通常 cursor まで圧縮時の検査を省く不具合を検出した（[rf2a-03-regression.txt](rf2a-03-regression.txt)）：

```text
--- FAIL: TestChangePaging (1.43s)
    protocol_test.go:328: error=<nil> want=cursor_expired
```

元の cursor_expired assertion は維持し、全件圧縮時に作成した snapshot cursor だけを区別して修正した。再現コマンド：`go test ./internal/syncprotocol ./internal/syncrunner -count=1`。整理後の実出力（[全文](rf2a-03-refactor.txt)）：

```text
ok  	ux-music-sidecar/internal/syncprotocol	6.041s
ok  	ux-music-sidecar/internal/syncrunner	9.772s
```

再開後は既存の整理を保持し、不要な構造変更は追加していない。

## internal/syncprotocol：文書

p3-18/INTEGRATION.md の asset による deferral、snapshot 回復、marks 保存、provenance、合成時の依頼、検証と制約を現状へ置換した。

コミット案：`docs: 同期プロトコルのカタログ先行とスナップショット回復を引継ぎへ反映`

## internal/syncrunner：テスト

### 決定1：カタログ適用後の媒体取得

変更：assets_test.go、service_test.go。TestCatalogueBeforeMedia を追加し、catalogueOnly の有無で子 Job の要求数を計算する。TestDeferredAndRejected は、asset 不足 track を deferred とする旧 fixture を、未転送の entry を持つ playlist の deferral に変更した。TestNoDuplicateTransfer は asset 未着 track を使い、回復 snapshot が繰り返されないことを検査する。TestPullDownloadsImportedReplica は子 Job の再要求がないことを維持する。TestDeferredAssetResendAndResume は、媒体が中断しても catalogue disposition は既に applied である新仕様へ変更した。

再現コマンド：`go test ./internal/syncrunner -run 'TestCatalogueBeforeMedia|TestDeferredAssetResendAndResume|TestDeferredAndRejected|TestNoDuplicateTransfer' -count=1`

Red（[全文](rf2a-01-red.txt)）：

```text
--- FAIL: TestDeferredAssetResendAndResume (1.52s)
    --- FAIL: TestDeferredAssetResendAndResume/resend (0.88s)
        assets_test.go:125: catalogue imports=2 want=1
    --- FAIL: TestDeferredAssetResendAndResume/resume (0.64s)
        assets_test.go:109: paused upload lost its applied catalogue disposition
--- FAIL: TestCatalogueBeforeMedia (1.14s)
--- FAIL: TestDeferredAndRejected (0.55s)
--- FAIL: TestNoDuplicateTransfer (0.64s)
```

Green は上記 rf2a-01-green.txt の両 package 成功出力。コミット案：`test: カタログ先行時の媒体取得と再送の期待値を更新`

### 決定2：cursor record

変更：cursors_test.go。SyncCheckpointRecord の schema、pull／push 復元、記録 commit 内の cursor Receipt 不在を検査する。

再現コマンド：`go test ./internal/syncrunner -run TestCursorRecords -count=1`

Red（[全文](rf2a-02-red.txt)）：

```text
--- FAIL: TestCursorRecords (0.85s)
    cursors_test.go:30: cursor not stored in checkpoint
FAIL
```

Green（[全文](rf2a-02-green.txt)）：

```text
ok  	ux-music-sidecar/internal/syncrunner	2.933s
```

コミット案：`test: 同期カーソルを checkpoint record だけから復元する検証を追加`

### 決定3：圧縮後の snapshot と delta

変更：recovery_test.go、service_test.go、convergence_test.go。全件圧縮した repository を wrapper で再現し、snapshot 作成直後の delta も取得する。cursor_expired による再回復でも observation と統計が重複しない。marks 省略時だけ従来の resync_required を期待する。

再現コマンド：`go test ./internal/syncrunner -run 'TestSnapshotRecoveryWithWatermarks|TestSnapshotFallback|TestSnapshotCannotSilentlySkipMissingLog' -count=1`

Red（[全文](rf2a-03-red.txt)）：

```text
--- FAIL: TestSnapshotRecoveryWithWatermarks (0.76s)
    recovery_test.go:54: {"error":{"code":"resync_required","message":"resync required","retryable":false},...}
FAIL
```

Green（[全文](rf2a-03-green.txt)）：

```text
ok  	ux-music-sidecar/internal/syncrunner	7.546s
```

コミット案：`test: 圧縮済み履歴をスナップショットと差分から回復する検証を追加`

### 決定4：項目結果

変更：item_results_test.go。transfer／rejections／pause／proposal を検査し、51拒否のうち要約50件・私有 archive 全件、適用 revision、適用後取消しの tooLate を確認する。

再現コマンド：`go test ./internal/syncrunner -run TestSyncItemResults -count=1`

Red（[全文](rf2a-04-red.txt)）：

```text
--- FAIL: TestSyncItemResults (4.14s)
    --- FAIL: TestSyncItemResults/transfer (1.05s)
        item_results_test.go:26: transfer item result absent
    --- FAIL: TestSyncItemResults/rejections (1.47s)
        item_results_test.go:40: rejection item result absent
    --- FAIL: TestSyncItemResults/pause (0.78s)
        item_results_test.go:51: paused item result absent
    --- FAIL: TestSyncItemResults/proposal (0.84s)
        item_results_test.go:63: proposal item result absent
FAIL
FAIL	ux-music-sidecar/internal/syncrunner	4.532s
FAIL
```

Green（[全文](rf2a-04-green.txt)）：

```text
ok  	ux-music-sidecar/internal/syncrunner	6.189s
```

コミット案：`test: 同期転送と owner 提案の項目結果をスキーマで検証`

### 決定5：ChangeLog 監査

変更：changelog_test.go。基盤 jobs と runner の commit 内で、JobDefinitions／JobItems の各変更に一致する ChangeLog が一つだけあることを検査する。削除すべき回避策は存在しなかったため、意図的な Red や不要な実装変更は作っていない。

再現コマンド：`go test ./internal/syncrunner -run TestJobsChangeLog -count=1`

実出力（[全文](rf2a-05-audit.txt)）：

```text
ok  	ux-music-sidecar/internal/syncrunner	1.218s
```

コミット案：`test: 同期ジョブと基盤の ChangeLog に重複や欠落がないことを確認`

## internal/syncrunner：実装・整理

| フェーズ | 変更ファイルと内容 | 日本語コミット案 |
|---|---|---|
| 決定1 Green | assets.go：適用済み replica の DownloadTracks、媒体状態による除外、accepted catalogue 後の push。run.go：deferred 以外も媒体処理へ渡す | `feat: 同期カタログの適用後に媒体転送を実行` |
| 決定2 Green | run.go：kind・direction・cursor を record に保存し、同じ record から復元。cursor Receipt を除去 | `refactor: 同期カーソルの保存を checkpoint record に統一` |
| 決定3 Green | run.go：snapshotImporter のローカル interface、全ページ検証、ImportSyncSnapshot、snapshot.checkpoint 後の delta 取得。旧 genuine delta 再生による bootstrap を置換 | `feat: 初回同期と期限切れカーソルをスナップショットから回復` |
| 決定4 Green | jobs.go：TransferArchive の entity 対応・enum・最大50件の公開要約。run.go：各転送項目へ result。proposal.go：適用 revision と tooLate を項目へ記録 | `feat: 同期転送と owner 提案の項目結果を公開` |
| 決定5 監査 | 本体変更なし。既存の runner 独自 commit の ChangeLog は必要なので保持 | `test: 基盤採用後の同期ジョブの変更記録を監査` |

決定1〜4の整理は上記 snapshot の共通表現と既存の transferResult に集約し、無関係な refactor は行っていない。整理後の両 package 回帰成功は rf2a-03-refactor.txt、最終状態は以下の受入で検査する。

## internal/syncrunner：文書

p3-08/INTEGRATION.md の解決済みの4つの契約差異を採用済みの振舞いへ置換した。jobs ChangeLog 不足の記述も閉じ、子 Job、cursor、snapshot、公開項目結果と全件 archive、late cancel hook の引継ぎを更新した。この報告を追加した。

コミット案：`docs: 同期 runner の追補採用と RF2a 受入結果を記録`

## 再開後の対象検証

実行コマンド：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/syncprotocol ./internal/syncrunner -run 'TestCatalogueBeforeMedia|TestCataloguePreservesYouTubeSource|TestDeferredAndRejected|TestNoDuplicateTransfer|TestCursorRecords|TestSnapshot|TestOriginWatermarksFixed|TestSyncItemResults|TestJobsChangeLog' -count=1
```

実出力（[全文](rf2a-resume-focused.txt)）：

```text
ok  	ux-music-sidecar/internal/syncprotocol	7.469s
ok  	ux-music-sidecar/internal/syncrunner	13.346s
```

## 最終受入

全コマンド終了コード0。YouTube source の回帰修正を含む最終コードで実行した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/syncprotocol ./internal/syncrunner -count=1 -race
```

実出力（[rf2a-acceptance-race.txt](rf2a-acceptance-race.txt)）：

```text
ok  	ux-music-sidecar/internal/syncprotocol	18.813s
ok  	ux-music-sidecar/internal/syncrunner	186.141s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/syncprotocol ./internal/syncrunner
```

標準出力・標準エラーなし、終了コード0（[rf2a-acceptance-vet.txt](rf2a-acceptance-vet.txt) は空が正常）。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go build ./...
```

実出力（[rf2a-acceptance-build.txt](rf2a-acceptance-build.txt)）：

```text
# ux-music-sidecar/cmd/spike-processtap
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/cmd/synctest
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/cmd/uxcore
ld: warning: ignoring duplicate libraries: '-lobjc'
```

重複する -lobjc の linker warning のみで終了コード0。

```sh
git diff --stat go.mod go.sum
git diff --check
```

両方とも出力なし、終了コード0。変更・未追跡ファイルが指定4ディレクトリ内だけであることも確認した。

補助診断として `go test ./internal/syncrunner -count=1 -race -v -timeout=180s` も実行した。この実行だけは追加した180秒制限に到達して終了コード1になった（[ログ](rf2a-race-diagnostic.txt)）。その時点では TestPeerSyncPinning 内の schema 読込み中だった。指定どおりの制限追加なしの全受入コマンドは上記のとおり成功し、runner は186.141秒で完了した。


## 決定事項に明示されていなかった選択

- ローカル import は pages slice を採用した。全ページを検証し、observation を参照 entity より後ろへ安定ソートして、元のページ件数で batch を区切る。したがって commit 数はページ数と等しいが、commit 内の entity は転送ページと同じ並びとは限らない。
- snapshot の統計値そのものを加算せず、既存の TrackStatistics を保持して永続 observation identity から一度だけ加算する。元 observation を保持する現在の snapshot と整合する。
- cursor key は peer と direction を hash 化し、expiresAt は既存保存型の必須欄として埋める。復元可否はこの時刻で判定せず、送信元の opaque cursor 検証に任せる。
- imported 件数は applied の件数とし、duplicate は archive の別件数に残す。
- ready cache または cache を伴わない Asset descriptor があれば媒体ありと扱う。実 blob の有無は狭い Downloader ポートでは確認できないため、P3-INF／P3-13 の保存整合を前提にする。
- Options.Assets は既存呼出し元互換性のため保持し、protocol のカタログ取込みからは使用しない。

## 次の契約追補へ渡す不足

- SyncCheckpointRecord に originWatermarks の欄はない。固定 marks は checkpoint に対応する既存 SnapshotMetadata.Snapshot と command Receipt に保存する。record 単体での復元が要件なら型付き欄が必要。
- observation の deviceSequence と catalogue の ChangeLog sequence が同じ origin に混在する。marks の数値だけで未知 entity を duplicate 扱いにはできないため、ownerRevision と observation identity で判定する。共通の origin sequence または stream を区別する marks が必要。
- repository Snapshot は全件圧縮後の head／floor を返さない。固定 snapshot の cursor には限定的な識別を付けて回復を可能にしたが、完全な圧縮検出、元 commit revision、消えた履歴の厳密な水位は基盤側の API 追補が必要。
- 非空 playlist は entry 本文がないため deferred のまま残る。snapshot import では resync_required として marks を進めない。既報の非空 playlist entry 転送、未知 ID の型なし tombstone、疎な receivedRanges／relay ack、provenance の正式な型と key、upload 期限切れ再作成は継続課題。今回公開契約は変更していない。

## 残るリスクとオーケストレーターの確認

- 実 P3-13 Downloader と共通 blob store を使い、カタログ先行後の child Job、媒体取得、再起動、取消しを合成検証する。ここでは実 jobs／repository と fake Downloader を使用した。
- P3-16 の RunAuto 起動、Notifier／Cancel ラッパー、CancelAppliedProposal hook、公開イベント射影を接続して検査する。私有 archive／provenance／Receipt を公開イベントへ流さない。
- snapshot の途中失敗は commit 間の障害注入で検証した。実プロセス強制終了・電源断、spool と DB の同時復元、実 LAN の認証／pin／失効、実ディスク不足、Swift 各 DTO の decode はホストで検証する。
- snapshot import は全件をメモリに収集する。ChangeLog、provenance、observation の走査と永久 Receipt の保存量は、大規模データで性能・保持方針の検証が必要。
- 全件圧縮して保持墓標も失った後の削除済み replica の掃除は今回の snapshot upsert／tombstone import では扱わない。未知 tombstone と同様、次の追補で方針を確定する。
- 既知の失敗である TestMetadataLibrarySaveFailureRestoresFiles を含む server テストは実行・編集していない。全ルート test は今回の受入対象ではなく、指定2 package の race／vet と全体 build を実施する。
