# P3-INF 基盤追補の引継ぎ

変更範囲は internal/jobs、internal/uploadservice、internal/media、本ディレクトリのみ。契約、server、go.mod / go.sum は変更していない。コミットは実行していない。並行担当の差分はそのまま保持した。

## P3-16 が接続する API

- jobs の公開シグネチャは変更なし。共通 repository と Notifier を渡し、起動時は Recover、終了時は Close を呼ぶ。
- 共有する `*uploadservice.FileBlobStore` に `DeleteBlob(ctx, hash) error`、`ListBlobs(ctx) ([]string, error)`、`WithBlobLock(ctx, hash, func() error) error` を追加した。既存 BlobStore interface は拡張せず、既存 upload adapter の互換性を保持した。
- P3-16 は排除・孤児回収を `WithBlobLock(ctx, hash, func() error { /* 参照再検査 */; return store.DeleteBlob(ctx, hash) })` で囲む。既存 mediadownloads の BlobPath / os.Remove をこの耐久削除へ差し替える。参照再検査では、DB 上の参照と active lease の両方を再確認する。
- upload、download、media、回収処理には必ず同じ store インスタンスを渡す。ロックはプロセス内・インスタンス内だけで共有する。
- `media.Options.Blobs` は OpenBlob / StatBlob のみの狭い interface。同じ FileBlobStore をそのまま渡す。
- `media.Service.ActiveLease(assetID) bool` を mediadownloads.Options.Leases に渡す。ローカル interface によるコンパイル時適合検査を追加した。未期限切れかつ未失効の lease が一つでもあれば true。
- `media.Options.LeaseGuard = downloads.WithLeaseGuard` を渡す。解決・存在確認・発行・更新の全体を guard に含め、存在確認と発行の間の排除を防ぐ。ロック順序は download の guard → media 内部ロック。guard 内から Touch は呼ばない。
- `media.Options.OnLocalRead = func(ctx context.Context, assetID string) { _ = downloads.Touch(ctx, assetID) }` を渡す。Touch のエラーを監視する場合も秘密・パスをログへ出さない。

## jobs の ChangeLog

各 entry は、同じ commit に渡す EntityChange の collection / ID / Value / Delete を使う。Put の Value は保存済み JSON と一致する。既存 CommitExtras.ChangeLog は順序・値を保持し、その後ろへ jobs 自身の entry を追加する。

| 経路 | 同一 commit の追加 entry |
|---|---|
| Accept / AcceptInCommit | jobDefinitions の JobId を Put 1件 |
| Start | jobDefinitions の JobId を Put 1件 |
| ReportProgress | jobDefinitions の JobId を Put 1件 |
| SetResult | jobDefinitions の JobId を Put 1件 |
| AppendItems | 保存する jobItems 各ページの Put と、jobDefinitions の Put 1件 |
| Finish | jobDefinitions の JobId を Put 1件 |
| Cancel / CancelAtRevision | jobDefinitions の JobId を Put 1件 |
| Recover | interrupted にする Job ごとに jobDefinitions を再保存し Put 1件。全 Job を一つの commit で確定 |

現実装に jobs の削除・掃除 API はない。共通変換は EntityChange.Delete も保持する。空 AppendItems、拒否された更新、終端後の自動 Finish、回復対象のない Recover は追加 entry を書かない。fault injection は ChangeLog 書込み後の失敗でも entity・JobRecord・ChangeLog が残らないことを検証した。既存 acceptance の全 crash point 試験も維持した。

Recover は従来 JobRecord だけを書いていた。今回の決定 A の対象に揃え、対象の JobDefinition も同じ commit に再保存する。公開 Job の revision と Notifier の動作は変更していない。

## イベント射影の差異

指定資料は ChangeLog からの公開イベント射影に言及するが、現 HEAD の server/apiruntime_events.go は Subscribe で collection の snapshot 差分を検出する。runtimeCollections に jobDefinitions / jobItems は含まれず、今回の追記で直接イベントは増えない。ただし runtimeInvalidation の default は library.changed を作るため、P3-16 が ChangeLog 駆動へ統合する際は **jobDefinitions と jobItems を公開イベントから除外**する。Job の公開イベントは引き続き Notifier を使う。server は変更していない。

## blob 削除・競合制御

DeleteBlob はファイル削除後に親ディレクトリを fsync する。既にファイルがない場合も親が存在すれば fsync し、前回の fsync 失敗を再試行できる。親自体が存在しない場合も成功する。ListBlobs は正しい小文字 SHA-256 名の通常ファイルだけを hash の昇順で返す。

hash ごとに二段階のロックを持つ。WithBlobLock は Promote を除外する外側の guard、Promote / DeleteBlob は同じ内側の操作ロックを使う。これにより WithBlobLock の callback から DeleteBlob を呼んでも自己デッドロックしない。callback 内で同じ hash の Promote / WithBlobLock は呼ばない。単独 DeleteBlob 同士と Promote / DeleteBlob も操作ロックで直列化する。待機は context で中断でき、最後の利用者が抜けた hash のロックは除去する。

Promote の既存 hash 検証、rename、fsync、staging 再利用の動作は維持した。競合試験は100回の同時 Promote / Delete に加え、交互に最後の操作を確定させ、その状態と内容 hash / size を検査する。別の guard 試験では参照確認中の Promote を待機させ、Delete 後に Promote が完了して全体が残ることを確認する。

## media の blob fallback と通知時点

生きた locator がない file track は source.assetId から Asset descriptor を読み、共有 store の blob を開く。locator が存在しない場合と、locator の実ファイルが既に消えた場合の両方に対応する。AssetRef による解決・読取りにも対応し、ETag・ContentType・サイズは descriptor、Range は既存 ByteSource / HTTP の経路を使う。CacheEntryRecord が存在する場合は ready だけを許可し、evicting 等を配信しない。upload 由来のように cache entry がない committed Asset も配信できる。descriptor と実ファイルサイズを照合し、store の Promote 済み hash を信頼するため読取りの度に再ハッシュしない。

OnLocalRead は、実際に bytes を読んだ rendition が正常に Close された後に別 goroutine で1回だけ呼ぶ。Range も1読取りとして通知する。Open 失敗、metadata / HEAD のみ、読取り中断、context 取消しでは通知しない。Close は二重呼出しでも通知を重複しない。callback は media のロック外で動き、panic を回収する。context は WithoutCancel でリクエスト終了後も使えるようにする。遅い callback を応答は待たない。通知は永続キューではなく、プロセス終了で失われ得る。callback 自体が永久停止するとその goroutine は残るため、実際に渡す処理には適切な I/O timeout を設ける。

guard が callback 実行後にエラーを返す場合も、今回発行した lease を停止・除去してエラーを返す。既存 lease は維持する。全 hook / Blobs は省略可能で、未設定時は既存 locator 配信を維持する。

## オーケストレータが適用する既存テスト修正

consumer 再実行では libraryjobs の次だけが失敗し、他の10パッケージは成功した。担当外なので編集していない。

| テスト | 現在の assertion | 修正対象 |
|---|---|---|
| TestAtomicity | service_test.go:509 の `len(changes) != 0`（orphan changes） | 受付・Start・failed Finish の jobDefinitions Put 3件を許可し、それ以外は拒否 |
| TestRepositoryRollback/after_entities | service_test.go:737 の `len(changes) != 0`（changes survived rollback） | 同上 |
| TestRepositoryRollback/after_change_log | 同上 | 同上 |
| TestRepositoryRollback/after_receipts | 同上 | 同上 |
| TestRepositoryRollback/after_jobs | 同上 | 同上 |

それぞれの条件式の1行修正案（標準ライブラリ slices の import を追加）:

```go
if len(changes) != 3 || slices.ContainsFunc(changes, func(c repository.ChangeLogEntry) bool { return c.Collection != storage.JobDefinitions || c.ID != j.JobId || c.Delete }) {
```

batch の Track / JobItems 等の ChangeLog が漏れていない保証を残し、正常な Job 状態更新の3件も正確に要求する。初回の契約生成中には discservice / platformservice の旧フィールド参照でコンパイル失敗したが、約1分以上経過してからの再実行では解消した。

## 検証と残る確認

最終結果は対象3パッケージの `go test -race`、`go vet`、`go build ./...` が終了コード0。consumer 試験は上記 libraryjobs の5ケースだけで終了コード1。

TDD のコマンド・出力原文・段階ごとの変更ファイル・日本語コミット案は [TDD.md](TDD.md) を参照。受入結果の出力も同ディレクトリに保存した。go.mod / go.sum の差分は空。server テストは実行していない。

P3-16 統合時には、上記既存 assertion の修正、mediadownloads の耐久削除への差替え、共有インスタンスと両 guard の配線、公開イベントの除外、evicting / orphan の起動時照合を確認する。実プロセス停止・電源断からの fsync 耐久性、複数プロセス間の排他、実ディスク容量変動、実 transport を通す再生はこの単位の in-process 試験では検証していない。Swift / Xcode / simulator は実行していない。
