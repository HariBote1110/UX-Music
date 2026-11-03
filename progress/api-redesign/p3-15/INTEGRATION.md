# P3-15 アップロードと Asset 保存の統合

## 接続

`uploadservice.New(Options{Repository, Clock, Random, Store, HostDeviceID, MaxUploadBytes, MaxOpenPerOwner, TTL, FreeSpace})` は `*Service` を返す。Repository と Store は必須。Clock は `func() time.Time`、Random は `io.Reader`、HostDeviceID は `func() string`。省略時は実時計、暗号乱数、4 GiB、所有者ごと16件、24時間となる。ホストIDは認証基盤と同じ安定した device ID を渡す。FreeSpace は任意の `func(context.Context) (int64, error)`。

Store は `NewFileBlobStore(root)` で生成する。専用の私有ディレクトリを渡し、同じ repository/store に対する Service はプロセス内で一つだけ共有する。複数 Service や複数プロセス間の staging 排他は提供しない。ディレクトリは0700、ファイルは0600。staging はランダムな参照、blob は全64桁の SHA-256 をキーとする。ファイルと関連ディレクトリを fsync し、同一ファイルシステム上の rename で promote する。同内容の既存 blob は検証して再利用する。

`CreateUpload`、`WriteUpload`、`CommitUpload`、`CancelUpload` は全て `context.Context, application.Caller, api.<Operation>Request` を受け、対応する生成DTOと error を返す。P3-16 が application port と facade に追加する。Job 操作はなく、jobs への依存は不要。

P3-16 は受付開始前に `ExpireUploads(ctx)` を呼び、その後も定期的に呼ぶ。New 自体はIOを行わない。返値は今回 expired にした件数。既に cancelled/expired/committed の記録に対応する staging と、open 記録のない孤児 staging も回収する。Service 自体は goroutine を起動しない。期限切れでも sweep 前は予約・件数に含める。

## writeUpload の本文

生成された `WriteUploadRequest` は本文 reader を持たない。既存 `apihttp.UploadSink.Write(ctx, *apicore.Request, io.Reader)` が HTTP の本文を受け取る。P3-16 は次の順で接続する。

1. `apicore.DecodeInput[api.WriteUploadRequest](request)` で生成リクエストを復号する。
2. Request の Principal、RequestID、Transport をそのまま `application.Caller` にする。
3. `service.WriteUpload(uploadservice.WithUploadBody(ctx, body), caller, input)` を呼ぶ。
4. 返された UploadOffset を `apicore.Result{Body: result}` に入れる。Dispatcher の既存 completion 処理が envelope を付ける。

`internal/apihttp/request.go` は Upload-Offset を headers と transfer.offset に入れ、Content-Length を transfer.byteSize に入れている。不明な Content-Length は transport が拒否する。service も両 offset の一致、実際の本文長、期待サイズを検査する。reader の Close は transport が所有する。他の transport から呼ぶ場合も WithUploadBody を使う。本文をJSONやメモリー全体に変換しない。

## 保存と復旧

各試行は一つの snapshot を使用し、成功する変更は entities、各変更と同じ ChangeLog、Receipt を一つの CommitRequest に入れる。ExpectedRevision が競合した場合は fresh snapshot から最大8回再試行し、上限では resource_busy。追記済み本文は同じリクエストの競合再試行では再消費しない。

冪等キーは Caller.RequestID。空は invalid_request。principal の kind、device ID、credential generation に結合し、操作名とリクエスト全体を入力ハッシュにする。同じキー・入力は保存済み結果、異なる操作・入力は precondition_failed。write はさらに本文のストリームSHA-256も結合し、再送本文を検証する。再送時も現時点の所有者・purpose scope を検査する。

書込前に必ず記録済み receivedBytes へ truncate してから追記する。append 完了後、offset の commit 前に失敗しても、再起動後の同じ offset への再送で回復できる。promote 後に repository commit が失敗した場合、次の commitUpload は blob をストリーム検証して完了できる。

repository とファイルシステムを横断した真の原子的 commit は既存基盤にはない。cancel・hash/size 不一致・expiry は、まず取消状態と Receipt を一つの repository commit で確定し、その後 staging を削除する。削除失敗はエラーとして返し、通常操作の Receipt 再送または sweep で削除を再試行する。この順序により、保存失敗時に open の記録だけ残して staging を失うことを避ける。削除直前のプロセス停止では、無効化済み staging が次の sweep まで残り得る。

既に committed の upload に新しいキーで commit した場合、要求の hash/size を検証して同じ Asset を返し、追加 commit/Receipt は作らない。これは既存完了状態からの読取りとして扱う。同じ内容を複数回 upload しても Asset は一つで、既存 Asset の contentType を保持する。

## P3-18 / P3-13 向けインターフェース

公開した `uploadservice.AssetStore` を依存として受け取る。

```go
type AssetStore interface {
    OpenAsset(context.Context, string) (io.ReadSeekCloser, api.Asset, error)
    AssetPath(context.Context, string) (string, error)
}
```

`*Service` が実装する。assets 記録のある committed blob のみを開く。OpenAsset の reader は利用側が Close する。AssetPath はホスト内部専用で、公開DTO・エラー・ログに載せない。認証・Syncでの対象選択は呼出側が行う。BlobStore 自体の参照を公開クライアントに渡さない。

Asset ID は `ast_` と SHA-256 の先頭32桁、sha256 は全64桁の小文字hex、byteSize は正規十進文字列。`internal/media/rendition.go` と同じ導出。upload は Asset だけを作り、tracks / albums / fileLocators は変更しない。実際の library import は P3-02/P3-18 が担当する。

P3-16 は media の locator 探索で解決できなかった場合に、この AssetStore を参照する fallback を追加する。現状の media は file locator のみから再解決するため、その接続がないと upload した Asset を配信できない。

## エラー

| 条件 | コード |
|---|---|
| byteSize が0、上限超過、期待サイズ超過、宣言より長い本文 | payload_too_large |
| 空RequestID、不正なhash/contentType/offset、短い本文 | invalid_request |
| 空き容量不足、認識できる ENOSPC | insufficient_storage |
| 所有者の open 件数上限 | rate_limited |
| 未認証 / purpose scope 不足 | unauthenticated / permission_denied |
| upload 不在・別所有者、利用可能な blob 不在 | not_found |
| durable offset と不一致 | revision_conflict |
| 完了・取消・期限切れへの write、hash/size不一致、キー再利用 | precondition_failed |
| 同じ upload への並行変更、競合再試行上限 | resource_busy |
| context取消 / 期限超過 | cancelled / deadline_exceeded |
| その他の保存・IO失敗 | internal_error |

契約に gone コードはないので precondition_failed を選択した。ConflictErrorDetails に offset 専用欄はないため、details は `{kind:"conflict", reason:"upload_offset_<十進offset>"}` とする。offset を repository revision と偽って currentRevision に入れない。公開エラーにパスや stagingRef は入れない。

## 契約との差分と他単位への依頼

- P3-C：UploadRecord に purpose/contentType がない。collection/schema を増やさず、暫定的に stagingRef の文字列を `{ref,purpose,contentType}` のJSONとして保存する。ref はランダムな内部キーでパスではない。専用の保存欄を追加して移行すること。現在の値は既存 UploadRecord schema に適合する。
- P3-C：offset conflict の currentOffset を型付きで返す必要があれば ConflictErrorDetails に追補する。現状は自由記述 reason を使用。
- P3-16：4メソッドの port/facade、UploadSink と WithUploadBody、boot/定期 sweep、media fallback を接続する。uploads の ChangeLog は私有メタデータを含むため、生JSONを公開イベントへ配信しないこと。assets の変更だけを公開用に射影する。
- P3-11：必須のコード変更依頼はない。必要に応じて専用 root と FreeSpace の本番実装を構成側へ提供する。root をユーザー入力や公開パスから作らない。
- P3-18/P3-13：上記 AssetStore を注入し、track import は各担当側で行う。

units.md の「UploadRecord/collection 未追加」は P3-C で解消済みだった。ledger.tsv の phase3Unit=P3-15 の行は0件。旧 `/v1/sync/library/import` 行は P3-18 に割り当てられているので、本単位は新しい4操作と媒体受領境界を実装した。

## 検証と残る確認

必須8テストに加え、本文を結合した冪等性、同時writer、取消commit失敗、promote後のcommit失敗、revision競合、ChangeLog/Receiptの同一commit、ローカル所有者、実本文長、Receipt再送時scopeの検査を含む16テスト。実 repository、TempDir、固定時計、計算したSHA-256を使用し、成功DTO・保存DTO・エラーDTOをOpenAPI検証する。

本環境で package の race test / vet / build を確認した。P3-16 合成後のHTTP stream・認証失効・イベント・media fallback、全体テスト、実際の電源断と fsync の保証はオーケストレーターが確認する。Swift/Xcode/Simulator の検証は本単位では実行していない。

残る制約は、単一Serviceによるプロセス内排他、promote後に取消・期限切れになった未参照blobのGCが未提供であること、ファイルとrepositoryの横断原子性がないこと。未参照blobはAssetとして登録されず配信されないが、容量回収には将来のGCが必要。
