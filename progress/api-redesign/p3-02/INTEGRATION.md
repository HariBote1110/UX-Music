# P3-02 ライブラリ走査・取込・削除 Job の統合

## P3-16 への公開インターフェース

`internal/libraryjobs.New(Options{Repository, Clock, Jobs, Grants, Scanner, Files, IDs}) *Service` を使用する。次の3メソッドは `internal/application/ports.go` と同じ引数・返却型を持つ。

- `ScanLibrary(context.Context, application.Caller, api.ScanLibraryRequest) (api.Job, error)`
- `ImportLocalFiles(context.Context, application.Caller, api.ImportLocalFilesRequest) (api.Job, error)`
- `DeleteTracks(context.Context, application.Caller, api.DeleteTracksRequest) (api.Job, error)`

Repository と Jobs は必須。Jobs は `Accept(context.Context, jobs.AcceptRequest) (api.Job, error)` と `Start(string, jobs.Runner) error` だけを要求する。`*jobs.Service` をそのまま渡せる。起動時の `Recover`、終了時の `Close` は composition が管理し、Jobs を repository より先に閉じる。

Scanner は `Scan(context.Context, []string) ([]scanner.Song, error)`、Files は `Remove(string) error`、IDs は `ID(kind, key string) string`。省略時は `ProductionScanner`、`os.Remove` の adapter、決定的な SHA-256 ベースの ID を使用する。IDs の実装は同じ kind/key に同じ ID を返し、異なるキーを衝突させず、並行呼出しに対応すること。生成形式は移行データ同様の `track_` / `album_` / `artist_` に32桁の16進値を続けたもの。テストは別の決定的 IDSource を注入する。

Clock の省略値は `time.Now`。本サービスの Receipt は librarycatalog と同じく期限なしであり、時刻を DTO に追加しない。テストでは固定時計を渡す。

local 呼出しで DeviceID が空の場合、同じ受付 snapshot の `LocalIdentity` から host の `dev_...` を解決する。未配置なら `dependency_unavailable`。dispatcher の scope 検査は前提とし、サービス内では scan/import と `trashLocalFile` の local 制約を検査する。LAN の `removeMembership` は許可する。

## P3-11 の GrantResolver

以下の型をこの package 内に宣言した。P3-11 は同じシグネチャの実装を注入する。

```go
type GrantResolver interface {
    ResolveGrant(ctx context.Context, caller application.Caller, id api.GrantId) (paths []string, kind api.FileGrantKind, err error)
}
```

scan は `directory` の1パス、track import は `file` の1件以上のパスを要求する。絶対パスであることと NUL がないことを検査し、重複パスを除去する。未知・期限切れ・所有者不一致・用途不一致は Resolver が検査する。Resolver の `*apicore.APIError` はそのまま伝播する。期限切れ grant を再解決せず受付済み Job を再送できるよう、冪等性の照合は grant 解決より先に行う。

## 走査と分類

`rootIds` と `grantIds` が両方省略された場合は全 LibraryRoot、それ以外は指定 root と directory grant の和集合を走査する。明示した空配列は「全 root」には変換しない。存在しない root は受付前に `not_found`。ProductionScanner は共有 `internal/scanner.ScanLibrary` を呼び、artwork 出力先を空にして画像抽出を行わない。走査前に WalkDir のエラーを確認し、読めない root を空の走査結果として扱わない。

- FileLocator の正規化パスが一致する場合は既存 TrackId を保持し、`skipped` として記録する。既存タグ・手動編集・統計は上書きしない。
- 新規ファイルはその場で登録し、コピー・移動を行わない。Track、FileLocator、FileProvenance、Album、Artist を同じバッチで保存する。FileProvenance.SourceUrl は外部 URL のないファイルでは空文字とする。
- Artist 名と Album 名の比較は前後空白除去・小文字化。新規 Album はタイトルと album artist の組で識別する。album artist が未設定なら track artist を使用する。同じタイトルで別 album artist の Album を統合しない。
- 既存の同名 Artist/Album が一意なら既存 ID を再利用する。複数の同名 ID は任意の1件へ統合しない。librarycatalog は分類 ID を生成しないため、この新規 ID 方針を本サービスで補っている。
- Album の既存 TrackOrder を保持し、新規曲は discNumber → trackNumber → ID で末尾に追加する。ページの表示・query・cursor は librarycatalog に委ねる。
- 走査対象 root 内で検出されなかったファイルは FileLocator だけを削除し、Track と provenance を保持する。Track の LocalAudio/Playable を false にし、availability を unavailable にする。履歴・playlist の TrackId は保持される。
- このサービスが生成した Track は決定的なパス ID を持つため、元のパスへファイルが戻ると同じ Track に locator を復元できる。既存 metadata・statistics・provenance を保持する。
- `.ux-metadata-working.*` と `.ux-metadata-backup-*` はサービス側でも除外する。共有 scanner 側は `.ux-metadata-` 全体を除外する。

外部 analyzer は呼び出さない。loudness は P3-04 の明示操作に委ね、走査中に音声解析を起動しない。`purpose=lyrics` は P3-05、`purpose=artwork` は P3-03 を示す `capability_unavailable` を Job 受付前に返す。P3-16 は用途ごとに所有サービスへルーティングする。

## 削除

`expectedRevision` は受付 snapshot の repository revision と照合し、不一致なら `currentRevision` 付き `revision_conflict`。同じ RequestID の再送はこの照合より前に受付済み応答を返す。

`removeMembership` はファイルを残す。`trashLocalFile` は Files を通してファイルを除去する。既に存在しないファイルは除去済みとして成功させる。除去に失敗した曲は entity を残し、失敗項目に型付き error を保存する。OS の permission error は `permission_denied`、未知の I/O error は `internal_error` とし、ローカルパスや OS エラー本文は公開しない。他の曲は処理を継続し、失敗があれば Job は `partiallySucceeded` になる。

成功した曲について Track、FileLocator、FileProvenance、ReplicaProvenance、ArtworkAssociation、TrackStatistics、SelectionStatistic、Lyrics、legacy の count base を削除する。空になった Album/Artist も削除し、残った Album の TrackOrder/TrackCount を更新する。共有 Asset/ArtworkDescriptor と履歴 stream は削除しない。ファイル I/O 後の snapshot で locator のパス変更を検出した場合、その曲の entity 削除は `precondition_failed` とする。

## Job・原子性・冪等性

受付は `Accept` → `Start`。runner は受理リクエストと独立した Job context で動作する。200項目以下ごとに以下を1回の repository.Commit で書く。

- entity の変更と、全変更に対応する ChangeLog（削除は Delete=true）
- JobItemPage、JobDefinition の ItemPages 更新、JobRecord の revision/progress 更新
- バッチ Receipt。最初のバッチには受付応答の RequestID Receipt も含める

バッチごとに新しい snapshot を取得し、ExpectedRevision を指定する。revision 競合は snapshot から最大8回組み直し、その後は `resource_busy`。repository.Subscribe callback 内では Commit しない。バッチ準備・I/O 中に snapshot を保持せず、commit 直前に running 状態を再検査する。取消しと競合したバッチは捨て、確定済みバッチは残す。空の Job でも空の項目ページと Receipt を確定して PageRef を読取り可能にする。最終結果は既存 JobHandle.SetResult/Finish で確定し、最終 Job revision に PageRef を合わせる。

冪等キーは principal の kind・元の DeviceID・credential generation・operation・Caller.RequestID のハッシュ。RequestID なしは `invalid_request`、同じキーで異なる入力は `precondition_failed`、同じ入力は最初の queued Job DTO を返し、commit を行わない。全ファイルが既存でも、異なる RequestID は別 Job を作り、Track は追加しない。

受付直後から最初のバッチまでの再送も保証するため、JobDefinition.Input にキー・入力ハッシュ・元の request を格納する。最初のバッチ以降は Receipt の保存済み応答を使う。その前とバッチ失敗時は JobDefinition と JobRecord から受付応答を復元する。同一プロセス内の複数 Service の同時受付は mutex で直列化する。

## 契約・既存 API との差分と依頼

1. **P3-C / Jobs / P3-16：受付の transaction 境界。** 現在の Jobs.Accept は独立 commit であり、Receipt や期待 repository revision を引数に取れない。したがって「受付・RequestID Receipt・受付前 revision 検査」を厳密に同じ transaction にはできない。上記の durable JobDefinition で重複受付を防ぎ、Receipt を最初のバッチに含めた。revision 検査と Accept の間に別 writer が入る窓は残る。複数プロセスで同じ repository を操作する場合も mutex では受付競合を防げない。将来 Accept に ExpectedRevision・冪等キー・Receipt の原子的保存を追加することを依頼する。
2. **P3-C：専用 JobItemResult。** 現契約の union は normalisation/loudness/metadata/YouTube/transfer のみ。scan/import/delete 用の結果型がないため、別用途の union は流用せず `itemId=TrackId`、status、型付き error を使用する。追加・削除結果参照と失敗参照は同じ JobItems を指す。現 jobs.ListJobItems は filter を拒否するので、P3-16 は status と操作の意味で分類すること。追加/削除/locator 喪失/復元を区別する typed item と status 別参照の契約を依頼する。
3. **P3-C / Sync：tombstone。** SyncChange.kind=tombstone はあるが、layout に tombstone の保存 collection はない。新 collection は追加せず、削除ごとの ChangeLog.Delete を同じ commit に保存する。Sync が永続 tombstone revision を必要とする場合の保持配置を決めること。
4. **P3-11：grant 実装。** 上記 Resolver の構造的互換性、所有者・期限・用途の検査を確認すること。
5. **P3-16：composition。** 3メソッドの接続、用途別 import、LocalIdentity の事前配置、Jobs.Recover/Close、ChangeLog と Notifier によるイベント再取得を確認すること。バッチ進捗は durable Job.Progress に保存するが、独自の progress 通知は追加していない。

Accept 後 Start 前に終了・障害が起きた Job は基盤の Recover により interrupted になる。再送は同じ受付応答を返し、自動再開はしない。resumeCapability は none。

## TDD の記録

変更範囲は `internal/libraryjobs/**` と本書のみ。コミットは実行せず、既存の contract/storage/server・go.mod/go.sum は変更していない。共有 progress/INDEX.md は所有範囲外のため更新せず、本書に設計判断をまとめた。

### Red

追加：`internal/libraryjobs/service_test.go`。TestScanReconcile、TestImportRetry、TestDeleteModes、TestJobCancellation、TestAtomicity を先に追加した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/libraryjobs -count=1
```

```text
# ux-music-sidecar/internal/libraryjobs [ux-music-sidecar/internal/libraryjobs.test]
internal/libraryjobs/service_test.go:40:26: undefined: Service
internal/libraryjobs/service_test.go:44:163: undefined: raw
internal/libraryjobs/service_test.go:45:5: undefined: New
internal/libraryjobs/service_test.go:45:9: undefined: Options
internal/libraryjobs/service_test.go:47:161: undefined: raw
FAIL ux-music-sidecar/internal/libraryjobs [build failed]
FAIL
```

コミット案：`test: ライブラリJobの再照合・再送・削除・取消し・原子性を検証`

### Green

追加：`service.go`、`runner.go`。更新：`service_test.go`。host identity fixture を契約の `dev_` 形式に修正した。追加の復元テストでは先に失敗を確認した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/libraryjobs -run 'TestScanRestoresLocator|TestResultPageRef' -count=1
```

```text
--- FAIL: TestScanRestoresLocator (0.47s)
    service_test.go:266: scan: failed &{precondition_failed <nil> <nil> precondition failed <nil> <nil> <nil> false}
FAIL
FAIL ux-music-sidecar/internal/libraryjobs 1.124s
FAIL
```

復元・Receipt 再送・関連 entity 削除を実装し、並行再送、競合再試行、2バッチ目故障、実 SQLite の AfterEntities/AfterChangeLog/AfterReceipts/AfterJobs 故障も追加した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/libraryjobs -count=1
```

```text
ok  ux-music-sidecar/internal/libraryjobs 5.411s
```

コミット案：`feat: ライブラリ走査・その場取込・部分削除のJobを実装`

### Refactor・受入検証

追加：`inventory.go`。更新：`service.go`、`runner.go`、`service_test.go`、本書。分類・Album/Artist 更新を inventory.go に分離し、テストの OpenAPI 読込みを1回にまとめた。既存 provenance は復元時にも保持する。ProductionScanner の transaction copy 除外・取消し・存在しない root を確認するテストを加えた。

実 repository、固定時計、決定的 IDSource、fake scanner/remover/grant を使う。期待値は fixture の件数・ID・バッチ境界から計算する。返却 Job、JobResult、エラー、librarycatalog の TrackPage と、各保存 DTO を kin-openapi で検証する。最終結果 PageRef を実 jobs.ListJobItems に渡して取得できることも検証する。

最終コマンドと出力は以下に記録する。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/libraryjobs -count=1 -race
```

```text
ok  ux-music-sidecar/internal/libraryjobs 38.677s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/libraryjobs
```

出力なし、exit 0。両コマンドとも最終のコード・テストで実行済み。

コミット案：`refactor: ライブラリ分類とバッチ処理を分離して契約検証を整理`

## 未検証事項と残るリスク

- orchestrator は3ポートを合成後、HTTP/bridge/Wails の応答 envelope・認可・event と実 grant を検証すること。全体 build/test、Swift/Xcode/Simulator は今回実行していない。指定された既知の server テストの赤には触れていない。
- 音声を使うテストは fake scanner のみ。ProductionScanner の実 package 呼出しは transaction copy・非対応拡張子・取消し・不存在 root で検証し、WAV のタグ/FFprobe/実音声再生は実行していない。ホストで対応形式・タグ・読取権限・外部 ffprobe の有無を確認すること。
- 共有 scanner はファイル単位のタグ読取りエラーを返さず、ファイル名等へ fallback する。WalkDir の事前検査後にファイルが変化する競合と、走査中断の応答性はその実装に従う。context は走査前後で検査するが、実行中の legacy scanner 自体は強制中断できない。
- FileRemover の物理削除と SQLite は別資源なので、取消し・commit 故障でファイル削除だけが完了する可能性がある。entity は失敗バッチに含めないため、その場合は entity が残る。ファイルシステムまでのロールバックが必要なら将来の trash/staging adapter が必要。`trashLocalFile` の現実装は指定どおり os.Remove であり、OS のごみ箱移動ではない。
- 走査結果は共有 scanner の都合で一度全件取得し、inventory は commit ごとに全 Track/Album/Artist/locator を読む。snapshot を I/O 中に保持せず、項目 commit は200件以内だが、大規模ライブラリのメモリ・処理時間はホストで測定すること。
- locator を失った移行済み Track の ID は、本サービスのパス由来 ID と異なる場合がある。その曲の元パスは既存 schema では履歴保存されないため、戻ったファイルを同じ Track へ再結合できる保証はない。path/identity の履歴が必要なら P3-C で専用の内部保存型を検討すること。
- final result の成功参照と失敗参照、永続 tombstone、受付の原子性の制限は前節の依頼どおり。依存 module の追加依頼はない。
