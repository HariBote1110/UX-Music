# P3-RF 実装・検証報告

指定5パッケージにP3-C2の既存契約・基盤を採用した。operation・契約・依存は追加していない。コミット、git書込み、go.mod/go.sum、application、server、contracttest、phase3-plan.mdの編集は行っていない。他workerの変更は対象外。開始時のgo.sum変更は他担当のものとして保持した。

developmentスキルを適用し、ユーザー指定に従ってコミット規則をメッセージ案で代替した。共有progress/INDEX.mdは所有範囲外なので本書を記録先とした。サブエージェントは使用していない。

## 決定ごとの変更

| 決定 | 変更ファイル（internal/以下） | 内容・検証 |
|---|---|---|
| 1 | lyricsservice/service.go、service_test.go、refit_test.go | hashによるRequestID代用を廃止。put/export/importで空IDを拒否。既存の同一キー再送・異入力拒否のassertionを維持。 |
| 2 | lyricsservice/service.go・import.go、libraryjobs/service.go・runner.go、librarymetadata/service.go・jobs.go・runner.go、loudnessjobs/service.go、4packageのaccept_refit_test.go | 狭いJobs interfaceにAcceptInCommitを採用。受付・定義・Receipt・期待revisionを同時確定。新Snapshotで最大8回再試行。バッチでの要求Receipt再書込みとloudnessのReceipt単独commitを除去。 |
| 3 | libraryjobs/runner.go・refit_test.go、librarymetadata/artwork.go・jobs.go・runner.go・service.go・reasons.go・service_test.go・refit_test.go | LibraryItemResultの6 action、ArtworkImportItemResult、共有理由enum、fileTitle/fileAlbumTitle、clear結果を採用。setAlbumArtworkの省略入力を拒否。 |
| 4 | libraryjobs/runner.go・refit_test.go | Track・空Album・未参照Artistの削除と同じcommitにTombstoneRecordとそのChangeLogを保存。revisionはsnapshot+1で算出した削除commitのrevision。ホストIDはLocalIdentityから取得。 |
| 5 | pairingservice/service.go・refit_test.go | 既存送信元別10回/分にホスト全体60回/分を追加。注入時計・mutex・既存メモリ履歴を使用。 |
| 6 | p3-02/03/04/05/07のINTEGRATION.md、本ディレクトリ | 閉じた基盤・契約差分を現状へ置換。初回実装時のTDD出力は過去記録として保持。 |

新規・変更DTOは既存OpenAPI検証ヘルパーで検証した。Job、ApiError、JobItem/Page、LibraryItemResult、ArtworkImportItemResult、MetadataUpdateItemResult、TrackMetadataItem/Snapshot、ArtworkAssignmentResult、TombstoneRecordを含む。

## TDDの共通実行条件

以下の全Goコマンドはrepository rootで、`GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod`を指定した。Redの完全な出力はリンク先に保存し、以下には該当箇所を抜粋する。初回受付RedはCommitRequestのbyte列を含むため、長い詳細行は省略した。

実行したRedコマンド：

```sh
go test ./internal/lyricsservice ./internal/pairingservice -run 'TestLyricsIdempotencyRequiresRequestID|TestPairingHostWideLimit' -count=1
go test ./internal/lyricsservice ./internal/libraryjobs ./internal/librarymetadata ./internal/loudnessjobs -run TestAcceptInCommitAtomic -count=1
go test ./internal/librarymetadata -run TestAcceptInCommitAtomic -count=1
go test ./internal/libraryjobs ./internal/librarymetadata -run 'TestLibraryItemResults|TestDeleteWritesTombstones|TestArtworkImportItemResult|TestLibraryOnlyReasonMapping|TestFileTitleComparison|TestArtworkClearResult' -count=1
go test ./internal/libraryjobs ./internal/librarymetadata -run 'TestDeleteWritesTombstones|TestFileTitleComparison' -count=1
```

順に[ID・制限Red](red-identity-limit.txt)、[受付Red](red-accept.txt)、[metadata受付Red](red-accept-metadata.txt)、[結果DTO Red](red-dto.txt)、[修正後のテストでのRed](red-dto-corrected.txt)。いずれもexit 1。

初回テスト記述でapi.TagReloadという存在しない型を使ったため、生成済みTrackSelectionへ訂正し、実装前にmetadata受付の動作Redを再実行した。fileTitleテストも入力のquery/body誤りを訂正してから値欠落のRedを再確認した。tombstoneのRedは結果型欠落が先に失敗したため、assertion順を変えてtombstone欠落そのものを確認した。assertionは削除していない。

## lyricsservice：テスト→実装→整理

Redのファイル：refit_test.go、accept_refit_test.go。上記ID・受付Redコマンドを実行。

```text
--- FAIL: TestLyricsIdempotencyRequiresRequestID (0.35s)
    refit_test.go:15: got <nil>, want invalid_request
--- FAIL: TestAcceptInCommitAtomicLyricsservice (0.43s)
```

テストコミット案：`test: 歌詞のRequestID必須化とJob受付の原子性を検証`

Greenのファイル：service.go、import.go、service_test.go。fixtureに明示RequestIDを追加し、remoteの認可テストにもIDを設定して従来のpermission_denied検証を保持した。入力hashはReceiptの異入力検出に残す。

実装コミット案：`fix: 歌詞の冪等キーとJob受付を共通規則へ統一`

整理：同期mutateも8回再試行へ揃え、importはprincipalを解決する前のCallerでキーを作る。Receiptと耐久Inputを同時保存し、再送は同じJobの初回応答を復元。所有するリクエスト・scopeのコピーを維持。

整理コミット案：`refactor: 歌詞の受付応答復元と競合処理を整理`

## libraryjobs：テスト→実装→整理

Redのファイル：accept_refit_test.go、refit_test.go。受付・結果DTO・訂正後Redコマンドを実行。

```text
--- FAIL: TestAcceptInCommitAtomicLibraryjobs (0.40s)
--- FAIL: TestLibraryItemResults (0.43s)
    refit_test.go:28: missing LibraryItemResult
--- FAIL: TestDeleteWritesTombstones (0.73s)
    --- FAIL: TestDeleteWritesTombstones/removeMembership (0.45s)
        refit_test.go:53: tombstones=0 want=3
    --- FAIL: TestDeleteWritesTombstones/trashLocalFile (0.28s)
        refit_test.go:53: tombstones=0 want=3
```

テストコミット案：`test: ライブラリJob受付と項目結果・削除記録の仕様を追加`

Greenのファイル：service.go、runner.go、service_test.go。added / updated / unchanged / locatorRemoved / removed / fileDeletedを返し、scan・import・両delete modeを検証する。tombstoneの時刻・ホスト・revisionと、元Deleteと同じcommitに含まれることを検証した。

実装コミット案：`fix: ライブラリJobを原子的に受理し削除tombstoneを保存`

整理：既存isBatchとバッチ観測をJobItems有無で判定するように更新した。新たに原子的になった受付を項目バッチと誤認しないためで、バッチ数・ChangeLog一致・最大200項目・取消し・障害時のassertionを維持する。要求Receiptのバッチ再書込みは廃止。

整理コミット案：`refactor: 受付と項目バッチの観測条件を分離`

## librarymetadata：テスト→実装→整理

Redのファイル：accept_refit_test.go、refit_test.go。metadata受付・結果DTO・訂正後Redコマンドを実行。

```text
--- FAIL: TestAcceptInCommitAtomicLibrarymetadata (0.51s)
--- FAIL: TestLibraryOnlyReasonMapping (1.25s)
    --- FAIL: TestLibraryOnlyReasonMapping/unsupported_formatunsupported_format (0.45s)
        refit_test.go:23: reason=<nil> want=unsupported format
--- FAIL: TestFileTitleComparison (0.43s)
--- FAIL: TestArtworkImportItemResult (0.27s)
    refit_test.go:45: missing artwork result
--- FAIL: TestArtworkClearResult (0.26s)
    refit_test.go:53: omitted artworkId accepted
```

テストコミット案：`test: メタデータの受付原子性と追補DTO・画像解除を検証`

Greenのファイル：service.go、jobs.go、runner.go、artwork.go、reasons.go、service_test.go。WriteTags=falseをwriteTagsDisabledへ統一。adapterの既知理由は明示表でenumに対応させ、未知理由はfile tags are not writableとする。比較と更新の両境界をテストする。書込不能でも読めたfileTitle/fileAlbumTitleを返す。

実装コミット案：`fix: メタデータJobの原子的受付と追補結果型を採用`

旧zero unionのkeepテストはinvalid_requestを要求するテストへ変更した。既存set/clearのassertionは保持し、clearのJob.ResultとartworkId省略を追加検証。最初のGreen実行でclearの結果作成条件が空IDを除外する旧分岐を検出したため、成功時はclearでも結果を作るよう修正した。要求Receiptのバッチ再書込み・未使用runner.accepted・正規化後の空理由分岐・null入力救済分岐を除去した。

整理コミット案：`refactor: メタデータの旧受付保存と入力救済分岐を除去`

## loudnessjobs：テスト→実装→整理

Redのファイル：accept_refit_test.go。受付Redコマンドを実行。

```text
--- FAIL: TestAcceptInCommitAtomicLoudnessjobs (0.41s)
```

テストコミット案：`test: 音量Jobの受付原子性と競合再送を検証`

Greenのファイル：service.go。Receipt単独commitを削除し、同一SnapshotのrevisionでAcceptInCommitを呼ぶ。既存の別commitによるReceipt失敗回復経路は削除。

実装コミット案：`fix: 音量Jobと冪等Receiptを一括受理`

整理：outputPath・startJobへ既存の出力grant検証と要求コピーをまとめた。通常テストでTestRetryQueuedAcceptanceが再送時の開始を要求することを確認し、そのassertionを変更せずqueued JobのStart再試行を維持した。再受付は発生しない。

整理コミット案：`refactor: 音量Jobの開始再試行と出力先検証を整理`

## pairingservice：テスト→実装→整理

Redのファイル：refit_test.go。ID・制限Redコマンドを実行。

```text
--- FAIL: TestPairingHostWideLimit (0.06s)
    refit_test.go:19: got <nil> want rate_limited
```

テストコミット案：`test: ペアリングのホスト全体試行制限を検証`

Greenのファイル：service.go。既存の送信元別sliding windowを同じmutex内で合計し、60回を超える受付を拒否する。6送信元×10回、別送信元の61回目、注入時計による1分後の復帰を検証。

実装コミット案：`fix: ペアリングにホスト全体60回毎分の制限を追加`

整理：保存collectionや追加カウンターは設けず、期限切れ履歴除去後の合計を使う。既存の再送・同時送信元制限・IPv4正規化のテストを保持。

整理コミット案：`docs: ペアリングの送信元別とホスト全体の制限を記録`

## Green・整理後の検証出力

全packageの通常テスト（exit 0、[完全出力](green-all.txt)）：

```sh
go test ./internal/lyricsservice ./internal/libraryjobs ./internal/librarymetadata ./internal/loudnessjobs ./internal/pairingservice -count=1
```

```text
ok  	ux-music-sidecar/internal/lyricsservice	3.498s
ok  	ux-music-sidecar/internal/libraryjobs	10.065s
ok  	ux-music-sidecar/internal/librarymetadata	12.585s
ok  	ux-music-sidecar/internal/loudnessjobs	9.890s
ok  	ux-music-sidecar/internal/pairingservice	5.704s
```

受付テストを補強した。既存fixtureのentityをCrashHook付きの実repositoryへseedし、AfterReceiptsで失敗させ、Job・JobDefinition・Receipt・entityが残らずrevisionも進まないことを検証する。競合時には別commitで実際にrevisionを進め、新Snapshotでの受付成功、8回上限、delete/updateの古い期待revision再検査も確認した。replayは同一Job DTOかつ受付commitが1回のまま。Startはfakeとして分離し、受付transactionだけを観測する。

```sh
go test ./internal/lyricsservice ./internal/libraryjobs ./internal/librarymetadata ./internal/loudnessjobs -run TestAcceptInCommitAtomic -count=1
```

補強途中の成功出力（exit 0、[完全出力](green-accept-strengthened.txt)）：

```text
ok  	ux-music-sidecar/internal/lyricsservice	1.096s
ok  	ux-music-sidecar/internal/libraryjobs	1.443s
ok  	ux-music-sidecar/internal/librarymetadata	1.903s
ok  	ux-music-sidecar/internal/loudnessjobs	1.558s
```

さらにstale expectedRevision・import action・理由の読取境界を補強した最終受入（exit 0）：

```sh
go test ./internal/lyricsservice ./internal/libraryjobs ./internal/librarymetadata ./internal/loudnessjobs ./internal/pairingservice -count=1 -race
```

```text
ok  	ux-music-sidecar/internal/lyricsservice	25.690s
ok  	ux-music-sidecar/internal/libraryjobs	59.546s
ok  	ux-music-sidecar/internal/librarymetadata	73.304s
ok  	ux-music-sidecar/internal/loudnessjobs	57.622s
ok  	ux-music-sidecar/internal/pairingservice	7.500s
```

```sh
go vet ./internal/lyricsservice ./internal/libraryjobs ./internal/librarymetadata ./internal/loudnessjobs ./internal/pairingservice
go build ./...
go test ./internal/contracttest -count=1
UXM_LEDGER_STRICT=1 go test ./internal/contracttest -run TestLegacyCoverageLedger -count=1
```

vetは出力なし、exit 0。[build出力](acceptance-build.txt)（exit 0）：

```text
# ux-music-sidecar/cmd/spike-processtap
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/cmd/synctest
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/cmd/uxcore
ld: warning: ignoring duplicate libraries: '-lobjc'
```

[契約テスト出力](acceptance-contract.txt)（exit 0）：

```text
# ux-music-sidecar/internal/contracttest.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  	ux-music-sidecar/internal/contracttest	54.172s
```

[strict台帳出力](acceptance-ledger.txt)（exit 0）：

```text
# ux-music-sidecar/internal/contracttest.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  	ux-music-sidecar/internal/contracttest	1.058s
```

リンク時の-lobjc重複警告のみ。別workerの編集中packageに起因する失敗はなく、60秒待機・再実行は不要だった。既知のserverテストは実行・編集していない。

最後にmetadataの未使用分岐を除去した後、該当packageを再検証した（exit 0）。全5packageのvetも再実行し、出力なし・exit 0。`git diff --check`も出力なし・exit 0。

```sh
go test ./internal/librarymetadata -count=1 -race
```

```text
ok  	ux-music-sidecar/internal/librarymetadata	63.381s
```

## 明示決定以外の選択・文書との相違

- AcceptInCommitはJobId採番後にReceiptを更新しないため、Receiptには入力hash、JobDefinition.Inputには要求キーを保存し、JobRecordから初回queued応答を復元する。deviceserviceの方式を踏襲。Job IDを仮造したReceiptや別commitは使わない。
- 新規Job受付Receiptは期限なしとし、loudnessの旧24時間期限もlibrarycatalogに揃えた。歌詞put/exportの既存期限、特にexportのlease期限は維持する。
- 複数Serviceの競合もExpectedRevisionで検出する。既存のpackage内mutexは維持し、共有基盤は変更しない。
- libraryOnlyReasonの未知adapter文字列は公開enumの汎用理由へ対応させる。permission denied / read-only file systemは権限・形式の理由、unsupported audio formatはunsupported formatへ対応。内部診断をenumへ直接流さない。
- 旧INTEGRATIONにあるkeep入力任意化の依頼はP3-C2決定3で上書きされるため取り下げた。P3-C2の読取必須資料には依頼内容との不一致はなかった。古い各unit文書の未対応記述をP3-RFで更新した。
- jobs.AcceptInCommit自体が追加するJobDefinitionのChangeLogをまだ作らない点は、phase3-plan.mdにも既存の引継ぎ事項として記載されている。採番前の呼出側から正しいIDを追加できないため、本作業では基盤を変更していない。項目・業務entity・tombstoneの全変更にはChangeLogを付けている。

## ホストでの確認・残るリスク・他単位への依頼

- **P3-11：** 認可済みgrant/upload・実ファイルI/Oを接続し、期限・所有者・用途を確認する。実音源のタグ読書き、FFmpeg、画像本文・歌詞assetの実保管は今回のfakeによるservice試験を超えるためホストで確認する。秘密領域の権限・保存先・バックアップも既存依頼どおり。
- **P3-16：** 更新した狭いJobs interfaceへ同一repositoryのjobs.Serviceを注入する。初回queued応答の再送、空RequestIDエラー、clear結果、理由enum、fileTitle/fileAlbumTitle、型付きJobItemsをHTTP/bridge/Wailsのenvelope・scope・eventsと結合検証する。keep時はsetAlbumArtworkを呼ばない。pairing Serviceはホストで1個を共有し、RemoteAddrからWithSourceAddressを設定する。PairingSecretsの非公開ChangeLogを生公開しない。loudnessのStart失敗後の同一Job再開始は維持している。
- **P3-C：** 契約・collection・moduleの新規追加依頼はない。jobs側のJobDefinition ChangeLogについて既存の基盤課題を解消する場合は基盤担当で対応する。今後理由enumを増やす場合はreasons.goの対応表と双方の境界テストを合わせる。
- **P3-18：** tombstonesはcollection/entityIdのキーで、元削除と同じrevisionを持つ。保持期間・peer ack・CompactTombstonesは担当側で検証する。
- Swift/Xcode/Simulator、実UI・OS adapter、全packageのgo test ./...は未実行。指定されたGo受入は全件実行済み。orchestratorは差分レビュー後、全worker合成状態で指定受入を再実行してコミットする。
- DBとファイル削除・タグrename・不変asset本文の保管は共通transactionを持たない。既存の取消し・復元・未参照本文GCの制約は維持する。tombstone永続化はDB削除との原子性を満たすが、物理削除を取り消す機能を追加していない。
- limiterはメモリ内で再起動時にリセットされる。初回受付応答の復元はJobDefinitionの索引走査を使用するため、長期間のJob蓄積時の負荷は将来の基盤索引設計で扱う。

文書コミット案：`docs: P3-RFの契約採用と検証・合成条件を記録`
