# P3-09 MTPサービス統合報告

## 接続方法

`mtpservice.New(Options{Repository, Clock, Random, Jobs, Backend, Grants, Issuer, Importer})` を使用する。変更対象は `internal/mtpservice/**` と本ディレクトリ。コミットは実行していない。

| 依存 | 接続するもの |
|---|---|
| Repository | 共通の `repository.Repository`。所有・終了は合成側で管理 |
| Clock | `func() time.Time`。省略時は `time.Now`、テストは固定時計 |
| Random | `io.Reader`。省略時は `crypto/rand.Reader` |
| Jobs | `AcceptInCommit(context.Context, jobs.AcceptRequest, jobs.CommitExtras) (Job, error)` と `Start(string, jobs.Runner) error`。共通 `*jobs.Service` |
| Backend | package内の `MtpBackend`。本番は `NewProductionBackend(mtp.NewManager())`、テストは切断・停止可能なメモリ内デバイス |
| Grants | `ResolveGrant(ctx context.Context, caller application.Caller, id apitypes.GrantId) ([]string, apitypes.FileGrantKind, error)` |
| Issuer | `IssueFileGrant(ctx context.Context, caller application.Caller, paths []string) (apitypes.GrantId, error)` |
| Importer | `ImportLocalFiles(context.Context, application.Caller, apitypes.ImportLocalFilesRequest) (apitypes.Job, error)` |

`*platformservice.Service` が `GrantResolver`、`*libraryjobs.Service` が `LibraryImporter` を満たすことをテストのコンパイル時assertionで検証した。platformserviceにはプログラムからgrantを発行する公開メソッドがないため、Issuerは指定のfallback署名で宣言した。新規module・collection・schemaは追加していない。

既存PlatformServiceの `DeleteMtpEntry`、`PlanMtpTransfer`、`TransferMtpFiles` と引数・戻り値が一致する。他7操作も `Method(ctx, application.Caller, apitypes.<Operation>Request) (apitypes.<Result>, error)` の公開メソッドとして実装した。P3-16がportとfacadeへ追加すること。全操作でlocal principalと契約入力を検証する。

## セッションと一覧

- `mtps_` + 192bit乱数。principal kind・device ID・credential generationとMTP機器に束縛し、同じ機器への再openは既存セッションを返す。別principalが所有する機器は `resource_busy`。
- sessionとUSB handleはメモリ内。close/ejectは `closed` を返す。後続利用は `not_found` とConflictErrorDetails。切断を検出した呼出しは `deviceDisconnected`、終了済みセッションは `sessionEnded`。
- 古いセッションの遅延した切断通知が再接続後のセッション索引を削除しない。Job受付からrunner終了まで機器を予約し、eject/closeは転送完了を待たず `resource_busy` を返す。mkdirと他の転送・削除Jobも実行中は拒否する。
- entriesは既定100件、最大200件。cursorは乱数で、principal・query・session・parent/storage・世代に束縛し、15分で失効する。mkdir/delete/transferで世代を進め、古いcursorは `cursor_expired`。一覧途中の世代変更も検出する。
- storageもentriesと同じページングに対応した。既定100件・最大200件、principal・session・世代・queryに結合したopaque cursorとsnapshotRevisionを使う。未対応filter/sortはinvalid_request。キャッシュページでも切断・世代変更を検査する。
- 機器一覧にはmanufacturer/model/deviceVersion/serialNumber/productを保持する。失敗を空配列へ変換しない。

## 計画・転送・削除

- uploadはfile/directory grantを解決し、そのファイルを同一SnapshotのFileLocator/Trackへ照合する。完全パス一致を優先し、次にNFC・全半角・大小文字を正規化したファイル名で照合する。directory grantは再帰列挙し、symlinkファイルは辿らない。
- P3-C3のtrackIds（最大5000件）は同一SnapshotのTrackと生きたFileLocatorから直接解決する。locatorなし・ファイル消失はmissingLocalFile、存在しないtrackはnoLibraryMatch。grantIds経路も維持し、uploadではtrackIdsかgrantIdsのいずれか一方を指定する。
- target指定時はstorageIdとfolderEntryIdの所属・directory種別を検査し、folder省略はroot。target全体を省略したときは従来どおりbackend先頭storageの `/Music` を使う。hierarchyありはその下にartist/albumを作る。解決後のstorage・destinationを私有計画に保存し、再実行時に既定先を再選択しない。albumは同じSnapshotから参照する。
- 計画の各項目は `MtpPlanItemResult`。`noLibraryMatch`、`ambiguousLibraryMatch`、`missingLocalFile`、`unsupportedFormat` を設定する。架空のAssetIdは作らず、読めるローカル音声は実バイトのSHA-256からasset IDとbyte sizeを計算する。
- duplicateはskip/overwrite/rename。衝突時は `MtpPlanItemResult.duplicateReason` に `alreadyOnDevice` または `nameConflict` を設定する。skipは従来の `JobItem.error` のConflictErrorDetailsも保持する。同名・同サイズを既存扱いにするため、機器上の同サイズ別内容は区別できない。renameは拡張子前に連番を付ける。
- 計画はJobDefinition.Inputへ保存し、実行側は所有者・計画Jobの成功・session世代を再検査する。世代が変わった計画は `precondition_failed` / `planStale`。upload直前にも元ファイルの内容hashとサイズを照合する。
- downloadは選択したentryと子孫ファイルを対象にする。出力directory grantを解決し、private stagingへ取得後に `os.Root` のhandleを通して公開する。overwrite以外は排他的なLinkを使用し、後から現れた同名ファイルを上書きしない。symlinkによる許可先外への書込みを拒否する。一時ファイル・staging directoryは取消し・切断・失敗時にも除去する。
- 完了したdownloadはfile grantをIssuerへ登録し、Importerをpurpose `track`、RequestID `mtp-import:<JobId>` で受理させる。取消し時も完了済みファイルの登録・import受付を試みる。この後処理には取消された転送contextを引き継がない。importのJob完了待ちは行わない。
- 転送成功は `TransferItemResult`。中断前の確定項目は保持する。切断後の残りは型付きApiErrorの失敗項目とし、Job全体もfailed。通常の一部失敗はpartiallySucceeded。計画時のskip項目はその計画結果を保持する。
- deleteはentryごとの `MtpEntryItemResult`。非空folderの非再帰削除を拒否し、再帰指定時は子から順に処理する。expectedRevisionは一覧のsession世代と比較する。
- library entityは書かない。取込みはImporterの責務。

## 保存・冪等性・イベント

受付は `AcceptInCommit` を使い、JobDefinition・JobRecord・Receipt・ExpectedRevisionを同じ1 commitにする。RequestIDは必須。同一principal・operation・RequestIDを同じ入力で再送すると当初のqueued応答を再構成し、commitもStartも増やさない。入力が違えば `precondition_failed`。Receiptは入力hashを保持し、同一Snapshot内のJobDefinition.Input.keyから当該Jobを引く。JobIdを外部で採番しないための方式である。競合はfresh Snapshotから最大8回試行し、尽きたら `resource_busy`。

計画は最大200項目を1 batch、転送と削除は完了済み項目を保持するため1ファイルを1 batchとする。JobItemPage・JobDefinition・JobRecord・対応するentityのChangeLog・batch Receiptを同一commitへ入れる。running状態とrepository revisionを検査するので、取消しが先にcommitされた場合はその後の項目commitを拒否する。型付きMtpTransferProgressもJobDefinitionに保存する。終端結果はJobHandle経由で設定し、共通Jobsの完了通知を利用する。

USB操作・ファイル公開とrepositoryは分散transactionではない。USB成功後にcancelや耐久commit失敗が起きると、物理的な変更に対応するJobItemが残らない窓がある。同期commandも副作用は競合再試行中に1回だけ実行するが、Receiptの永続化失敗やプロセス停止からUSB副作用を巻き戻せない。overwrite中断では旧機器ファイルを失う可能性がある。実機で確認すること。

## P3-16・P3-11・P3-Cへの依頼

- **P3-16:** 10操作を接続し、同一Repository/Jobs/LocalIdentityを渡す。旧Appと本番adapterでManagerを共有しない。Jobs.Recoverをrunner起動前に実行し、終了時はJobs.CloseをRepository.Closeより先に行う。Start前に停止したqueued Jobは再受付で実行を再開しない。
- **P3-11/P3-16:** fallback署名どおりのIssuerを接続する。発行したfile grantは元のCallerに束縛し、platformserviceのResolveGrantから解決できること。実装済みResolverの署名には差分がない。
- **P3-16:** 現在のserver/apiruntime_events.goのruntimeCollectionsにはJobDefinition/JobItemsがなく、共通JobsのNotifierはJobHandleからの通知しか配信しない。batchで保存したprogress/itemsをcommit後に安全に射影して `jobs.progress` / itemイベントへ接続する。local.mtp.changedもメモリ上のsession/device変化から配信する。JobDefinition.Input内のローカルパス・principal情報をイベントへそのまま出さない。
- **Jobs/P3-16:** 結果内のPageRefは、SetResultとFinishがそれぞれ1回revisionを進める現行Jobsに合わせて終端revisionを設定する。基盤側の更新回数を変える際はTestPlanRevisionAndPageRefも確認する。

P3-INFによりAcceptInCommit / Start / SetResult / FinishのJobDefinition ChangeLogは基盤側で補完済み。本サービスの項目commitは従来どおり全entityのChangeLogを保持する。

今回のP3-RF2cのTDD出力・コミット案・残る確認は [RF2_REPORT.md](RF2_REPORT.md)。以下は初回構築時の記録。

## TDDの証拠

全Goコマンドはrepository rootで `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod` を指定した。スキルのコミット指示は今回の明示的な免除に従い、日本語メッセージ案で代替した。共有progress/INDEX.mdやversionファイルは所有範囲外なので編集していない。

### Red

変更: `internal/mtpservice/service_test.go`。先にfake device・実repository・固定時計と5必須テストを書いた。

`go test ./internal/mtpservice -count=1`（終了コード1）:

```text
# ux-music-sidecar/internal/mtpservice [ux-music-sidecar/internal/mtpservice.test]
internal/mtpservice/service_test.go:27:7: undefined: GrantResolver
internal/mtpservice/service_test.go:28:7: undefined: LibraryImporter
internal/mtpservice/service_test.go:37:58: undefined: ErrDisconnected
internal/mtpservice/service_test.go:47: undefined: ErrDisconnected
internal/mtpservice/service_test.go:55:24: undefined: Service
internal/mtpservice/service_test.go:56: undefined: New
internal/mtpservice/service_test.go:56: undefined: Options
FAIL ux-music-sidecar/internal/mtpservice [build failed]
FAIL
```

コミット案: `test: MTP一覧・セッション・計画と転送中断の仕様を追加`

### Green

変更: `service.go`、`sessions.go`、`reads.go`、`plans.go`、`runner.go`、`backend.go` とテストfixture。Job保存時のowner解決を同一SnapshotのLocalIdentityに揃え、初回の5テストを通した。

`go test ./internal/mtpservice -count=1`（終了コード0）:

```text
ok  	ux-music-sidecar/internal/mtpservice	6.845s
```

コミット案: `feat: MTPセッションと計画・転送・削除Jobを実装`

### Refactor・検証補強

変更: 上記package内ファイルと本書。出力をos.Rootへ整理し、205項目のbatch、4種類の未一致、重複3方針、取消し前の完了済み項目、download清掃・import、cursor束縛、冪等性、競合上限、PageRefの終端revisionを補強した。返却DTO・JobItem・JobItemPage・保存JobDefinition・Track fixture・ApiErrorをOpenAPIで検証する。

`go test ./internal/mtpservice -count=1`（終了コード0）:

```text
ok  	ux-music-sidecar/internal/mtpservice	6.998s
```

`go test ./internal/mtpservice -count=1 -race`（終了コード0）:

```text
ok  	ux-music-sidecar/internal/mtpservice	47.774s
```

追加監査で遅延切断が再open後のsession索引を消す競合を検出した。先にTestLateDisconnectKeepsReplacementSessionを追加し、`go test ./internal/mtpservice -run TestLateDisconnectKeepsReplacementSession -count=1` でRedを確認:

```text
--- FAIL: TestLateDisconnectKeepsReplacementSession (0.43s)
    service_test.go:1040: late disconnect forgot the replacement session
FAIL
FAIL ux-music-sidecar/internal/mtpservice 0.825s
FAIL
```

session索引の削除前にID一致を検査し、同じコマンドでGreenを確認:

```text
ok  	ux-music-sidecar/internal/mtpservice	0.808s
```

コミット案: `refactor: MTP出力先と取消し処理を整理しセッション再接続の競合を防止`

修正後の最終 `go test ./internal/mtpservice -count=1 -race`（終了コード0）:

```text
ok  	ux-music-sidecar/internal/mtpservice	50.417s
```

`go vet ./internal/mtpservice` は終了コード0、出力なし。raceリンク時にmacOSの `malformed LC_DYSYMTAB` 警告が出たが、race検出・テスト失敗はなかった。`gofmt -l internal/mtpservice` と担当範囲の空白検査も出力なし。

## ホストで確認すること・残る制約

- 実MTP機器でdevice情報、USB切断、mkdir/delete、upload/download、Unicode名、容量不足、overwrite中断、抜き差し、ejectを確認する。pkg/mtp.Managerは最初の機器しか選択できないため、本adapterも1台だけを列挙する。複数機器対応にはpkg/mtpの公開API追補が必要。
- pkg/mtpのUSB呼出し自体にはcontextがない。ファイル間で取消し、download完了後の公開前にも確認するが、実行中の1ファイルのUSB転送は即時停止できない。実機で応答時間を測る。
- 取消し後の完了済みdownloadのgrant発行/import受付が失敗した場合、Jobのcancelled状態は保持される。ファイルは残るため、再取込みのUI/運用を合成側で用意する。
- 再接続・デバイス外部操作の変化はbackendへのprobeで検知する。session/receiptとUSBの永続的な整合・外部操作の完全追跡を保証しない。
- Swift/Xcode/Simulator、実機、facade/event配線、全体buildは今回実行していない。既知失敗を持つserver packageも変更・実行していない。
- 初回構築時のgo.sum差分は前ラウンドで処理済み。P3-RF2cではgo.mod / go.sumを変更していない。
