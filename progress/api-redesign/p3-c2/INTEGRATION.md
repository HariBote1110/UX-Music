# P3-C2 契約・保存・Job 基盤追補の引継ぎ

前回の未コミット差分を確認して再利用し、再生成と受入検証を実施した。担当範囲は api/**、tools/apigen のテスト、internal/storage、internal/jobs、本ディレクトリのみ。他の Round C 作業は変更していない。go.mod / go.sum、生成器本体、server/** は変更せず、git commit は実行していない。

## 変更と採用先

| 対象 | 変更 | 採用担当 |
|---|---|---|
| JobItemResult | LibraryItemResult: trackId と action（added / updated / unchanged / locatorRemoved / removed / fileDeleted） | P3-02 の scan / import / delete |
| JobItemResult | ArtworkImportItemResult: artworkId / assetId / sha256 / byteSize / mediaType | P3-03 の artwork import |
| JobItemResult | DiscTrackItemResult: trackNumber ≥ 1、任意 title / trackId。失敗は JobItem.error の ApiError | P3-10 の ripDisc。DiscRipResult.failedItemsRef の参照先に使用 |
| JobItemResult | MtpPlanItemResult: 任意 trackId / entryId / assetId / byteSize / unmatchedReason | P3-09 の planMtpTransfer |
| JobItemResult | MtpEntryItemResult: entryId | P3-09 の deleteMtpEntry |
| JobItemResult | DiscoveryItemResult: DeviceCandidate、PeerPairingItemResult: deviceId | P3-17 の discoverDevices / pairPeer |
| MetadataUpdateItemResult | 任意 libraryOnlyReason | P3-03 |
| TrackMetadataItem | unwritableReason を共通 enum に変更。任意 fileTitle / fileAlbumTitle を追加 | P3-03 のファイル側値の比較表示 |
| ArtworkAssignmentResult | artworkId を任意に変更 | P3-03 の clear 応答 |
| TombstoneRecord | x-internal の保存 DTO と storage.Tombstones / Schemas を追加 | P3-02 の削除、P3-18 の Sync |
| jobs.Service | AcceptInCommit と CommitExtras を追加 | P3-02 / P3-03 / P3-04 / P3-05、P3-16 の受付統合 |

追加7 variant は kind discriminator の mapping に登録した。operation の追加・削除・scope・transport 変更はない。既存の Go 型名と定数名を維持した。

MtpTransferPlan はページ参照だけを持ち、既存 TransferItemResult は AssetId が必須なので、未一致の曲をそのまま表せない。計画用 variant の unmatchedReason は noLibraryMatch / ambiguousLibraryMatch / missingLocalFile / unsupportedFormat。JobItem.itemId で項目を識別し、利用できる元 ID を設定する。転送は既存 TransferItemResult を使う。削除は asset を仮造せず entryId を返す。discoverDevices の候補ページと pairPeer の項目にも型を追加した。登録前の失敗で deviceId が不明なら result を省略し error を設定する。

searchDiscMetadata は既存 DiscMetadataSearchResult.releasesPageRef / providers / errors、importYouTubePlaylist は既存 YouTubeImportItemResult で表現できるため変更しない。

## 確定事項と補足判断

- **決定3：** ArtworkAssignment.artworkId は必須のまま。set / clear を明示し、keep は setAlbumArtwork を呼ばないこと。結果だけ artworkId を省略できる。既存 Go の文字列代入を壊さないよう x-go-type-skip-optional-pointer を用い、空文字列を omitempty で省略する。Round B の入力省略要求は今回の決定を優先して採用しない。
- **決定5：** TombstoneRecord は collection / entityId / deletedAt（date-time）/ revision（削除時の Revision）が必須、ownerDeviceId は任意。collection は tombstones、キーは `<collection>/<entityId>`。保持期間と回収条件は P3-18 が決める。ChangeLog.Delete はそのまま維持し、各サービスでの tombstone 書込みは後続作業。
- **決定6：** 公開契約の「60 per host per minute」を維持する。実装は送信元アドレス別10回/分と host 全体60回/分の両方を課す。schema 変更は不要。P3-16 が P3-07 と調整して host 制限を追加・検証する。
- MetadataLibraryOnlyReason は librarymetadata の現行値を維持する。値は `no readable local file`、`file tags could not be read`、`file tags are not writable`、`audio format or file permissions do not permit tag writeback`、`unsupported format`、`tag writeback was not requested`、追加の `writeTagsDisabled`。unsupported format は注入 TagData と既存テストで使われる。自由形式の adapter 理由はこの enum へ正規化する必要がある。writeTags=false の新結果には writeTagsDisabled を使用する。
- 共通理由 enum に x-go-type: string を指定して従来の *string 代入を維持した。schema / TypeScript / Swift 入力では列挙制約が残る。Go の代入だけでは検証されないため公開境界で schema 検証する。
- 既存 fixture manifest に別の追補 manifest を足し、Go と TypeScript で新7 variant と clear 結果を往復検証する。既存 fixture / 生成器の構造を変更しない。

## AcceptInCommit の使用条件

`AcceptInCommit(ctx, AcceptRequest, CommitExtras) (apitypes.Job, error)` を追加した。CommitExtras は任意 ExpectedRevision（*string）、Entities、ChangeLog、Receipt（*repository.Receipt）。JobDefinition と JobRecord を合わせて、1回の repository.Commit で確定する。通常の Accept は空 extras で委譲する。

ExpectedRevision 指定時の ErrRevisionConflict は再試行も変換もせず返す。呼出し側で新 snapshot の revision、認可、入力、冪等キーと Receipt を再検証してから再受付する。省略時は既存 Accept と同じ競合再試行を行う。Start は受理成功後だけ呼ぶ。受付と実行開始の commit は別のまま。

Receipt.Response は加工せず保存する。新しい JobId は内部採番なので、渡す Receipt は呼出側が事前に組み立てられる形式にする。Receipt から完全な受付応答を再構成する形式や Input との対応は採用側の責務で、今回 callback や Receipt 書換え機能は追加していない。Round B の各サービスは今回変更していないので、従来の受付競合窓は採用が終わるまで残る。

## TDD の証拠

全コマンドの共通環境は repository root の `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod`。コミット規約は今回の明示指示に従いメッセージ案で代替した。

### Red

対象は tools/apigen/integration_test.go（TestP1InternalExposure / TestStorageCollectionSchemas / TestP3C2Contract）、internal/jobs/accept_commit_test.go（TestAcceptInCommitAtomic / TestAcceptInCommitConflict）。前回の作業には実装も残っていたため、今回の Red は `.gocache/p3-c2-red` に git archive HEAD を展開し、追加テストだけをコピーして再現した。共有作業ツリーの実装は巻き戻していない。

`go test -C .gocache/p3-c2-red ./internal/jobs -run 'TestAcceptInCommitAtomic|TestAcceptInCommitConflict' -count=1`（終了コード1）:

```text
# ux-music-sidecar/internal/jobs [ux-music-sidecar/internal/jobs.test]
internal/jobs/accept_commit_test.go:13:40: undefined: CommitExtras
internal/jobs/accept_commit_test.go:14:9: undefined: CommitExtras
internal/jobs/accept_commit_test.go:73:16: s.AcceptInCommit undefined (type *Service has no field or method AcceptInCommit)
internal/jobs/accept_commit_test.go:156:14: s.AcceptInCommit undefined (type *Service has no field or method AcceptInCommit)
FAIL	ux-music-sidecar/internal/jobs [build failed]
FAIL
```

`go test -C .gocache/p3-c2-red/tools/apigen -run 'TestP1InternalExposure|TestStorageCollectionSchemas' -count=1`（終了コード1）:

```text
--- FAIL: TestP1InternalExposure (0.17s)
    integration_test.go:130: TombstoneRecord must exist and be x-internal
--- FAIL: TestStorageCollectionSchemas (0.12s)
    integration_test.go:308: Tombstones must map tombstones to TombstoneRecord
FAIL
exit status 1
FAIL	ux-music/tools/apigen	0.652s
```

コミット案：`test: 契約追補とJob受付の原子性・競合仕様を追加`

### Green

対象は api/openapi.yaml、api/OVERRIDES.md、api/generated/**、api/fixtures/**、internal/storage/layout.go、internal/jobs/service.go、および上記テスト。前回の実装を維持して生成物を更新した。

`go run -C tools/apigen . generate`（終了コード0、出力なし）。

`go run -C tools/apigen . check`:

```text
Generated files match the contract.
```

`go test -C tools/apigen ./... -count=1`:

```text
ok  	ux-music/tools/apigen	15.536s
```

`go test ./internal/jobs -count=1 -race`:

```text
ok  	ux-music-sidecar/internal/jobs	64.255s
```

コミット案：`feat: Job項目結果と削除記録・原子的なJob受付を追補`

### Refactor

対象は internal/jobs/accept_commit_test.go と本書。成功時の Commit 呼出しが1回であること、Receipt 本文が保持されること、競合エラーが同じインスタンスで返ることを補強し、二重 Snapshot.Close を除去した。テスト補強中に List / ChangeLog の第2戻り値（cursor）を error と誤認したコンパイルエラーを修正し、再実行した。公開 API の追加変更や無関係な整理は行っていない。

コミット案：`refactor: Job受付の検証を補強し追補の採用条件を記録`

Refactor 後の `go test ./internal/jobs -count=1 -race`（終了コード0）:

```text
ok  	ux-music-sidecar/internal/jobs	57.198s
```

## 受入検証


以下はすべて終了コード0。上記の generate / check / apigen 全テスト / jobs 全 race テストと合わせて、指定された受入を全件実行した。`-lobjc` の重複リンク警告は出たが失敗はない。

`go build ./...`:

```text
# ux-music-sidecar/cmd/spike-processtap
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/cmd/uxcore
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/cmd/synctest
ld: warning: ignoring duplicate libraries: '-lobjc'
```

`go test ./internal/storage ./internal/contracttest ./internal/librarycatalog ./internal/lyricsservice ./internal/playlistservice ./internal/libraryjobs ./internal/librarymetadata ./internal/loudnessjobs ./internal/pairingservice -count=1`:

```text
?   	ux-music-sidecar/internal/storage	[no test files]
# ux-music-sidecar/internal/contracttest.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  	ux-music-sidecar/internal/contracttest	52.006s
ok  	ux-music-sidecar/internal/librarycatalog	11.230s
ok  	ux-music-sidecar/internal/lyricsservice	5.104s
ok  	ux-music-sidecar/internal/playlistservice	1.132s
ok  	ux-music-sidecar/internal/libraryjobs	11.706s
ok  	ux-music-sidecar/internal/librarymetadata	13.309s
ok  	ux-music-sidecar/internal/loudnessjobs	12.968s
ok  	ux-music-sidecar/internal/pairingservice	7.378s
```

`UXM_LEDGER_STRICT=1 go test ./internal/contracttest -run TestLegacyCoverageLedger -count=1`:

```text
# ux-music-sidecar/internal/contracttest.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  	ux-music-sidecar/internal/contracttest	0.452s
```

`go vet ./internal/jobs ./internal/storage` と `git diff --check` は出力なし、終了コード0。

## 未検証事項・残るリスク・他単位への依頼

- **ホスト検証：** Swift 入力と package / fingerprint は再生成済み。Swift build plugin による型・client の実生成とビルド、clear の省略・共通理由 enum・新 union の decode を確認する。Swift / xcodebuild / Simulator は実行していない。新しい fixture の往復検証は Go / TypeScript で行い、Swift fixture テンプレートは今回変更していない。
- **P3-11：** DiscTrackItemResult を failedItemsRef の項目に使用し、取込後に trackId を設定する。MtpPlanItemResult と unmatchedReason、MtpEntryItemResult を採用する。転送結果は既存 TransferItemResult を使用する。実機 MTP / CD と OS adapter の動作はホストで確認する。
- **P3-16：** Round B の受付を AcceptInCommit に移し、Receipt の形式・再送・競合時の再検証と成功後 Start を統合する。ArtworkAssignment の keep を呼出し省略に揃え、clear 結果の artworkId 省略と metadata の新フィールドを採用する。PairingSecrets の生 ChangeLog / hash は公開イベントへ流さず、射影・除外の回帰テストを追加する。P3-07 と host 全体60回/分＋送信元別10回/分の両制限を実装・検証する。
- **P3-C：** 本追補の追加 variant、理由 enum、内部 collection と OVERRIDES 台帳を次の契約合成に含める。今後 enum 値を増やす場合は librarymetadata の adapter 出力との整合を確認する。
- **P3-17：** DiscoveryItemResult / PeerPairingItemResult を採用し、公開 item に秘密を含めない。
- **P3-18：** tombstones の保持・GC と削除時 revision を業務変更と同一 commit で保存する方針を決める。保存場所を追加しただけでは Sync の削除保持は完成しない。
- **統合検証：** 他 unit の採用後に今回の受入を再実行する。server の既知失敗 TestMetadataLibrarySaveFailureRestoresFiles は変更・実行していない。全体 `go test ./...` は今回の指定対象外であり、指定 package 群と全体 build を検証した。
