# P3-03 メタデータ・タグ・画像の統合

P3-RF更新済み。今回の変更・Red/Green・受入結果は [P3-RFレポート](../p3-rf/REPORT.md) を参照。以下の初回TDD出力は過去の記録として保持する。


変更範囲は `internal/librarymetadata/**` と本ディレクトリのみ。契約、storage、application、server、依存定義は変更していない。コミットは行わず、下記に日本語のメッセージ案を記載する。

## コンストラクターとポート

```go
librarymetadata.New(Options{Repository, Clock, Jobs, Tags, Artwork, Grants})
```

`*Service` を返す。P3-16 は以下を同名の LibraryService メソッドへ直接委譲する。引数・返却値は既存の `context.Context, application.Caller, api.<Operation>Request` と結果 DTO、error に一致する。

- `GetTrackMetadata` → `TrackMetadataSnapshot`
- `UpdateTrackMetadata` → 受理済み `Job`
- `ReloadTrackTags` → 受理済み `Job`
- `SetAlbumArtwork` → 受理済み `Job`

`ImportArtwork(ctx, caller, api.LocalFileImport) (api.Job, error)` は追加の通常メソッド。P3-16 は `importLocalFiles` の purpose が `artwork` のときにここへルーティングする。LibraryService 全体をこの型だけで実装する構成ではない。

`Repository` は共有の実 repository、`Jobs` は同じ repository を使う `*jobs.Service`。Jobs の interface は `AcceptInCommit(context.Context, jobs.AcceptRequest, jobs.CommitExtras)` と `Start(string, jobs.Runner)`。起動時の `Recover` と終了時の `Close` は構成側が担当する。Service は1ホストにつき1個を共有する。

`Clock` は `func() time.Time`、未指定なら `time.Now`。現在このサービス自体が返す DTO に発行日時はなく、Receipt も期限なしなので時刻による状態遷移はない。テストには固定時計を注入した。

`Tags` は `Read(ctx, path) (TagData, error)` と `Write(ctx, workingPath, TagWrite) error`。未指定時は本 package の `TaglibIO` を使用する。TagData は title、album、TrackMetadata、書込可否・理由、埋込み画像の有無、bitrate、duration。TagWrite は typed patch と任意の album 文字列・画像 bytes。画像 nil は維持、非 nil の空 bytes は削除。実 adapter は go-taglib を使い、書込み後にタグと画像 bytes を読み戻して検証する。

`ArtworkStore` は `Put(ctx, artworkID, bytes)` / `Get(ctx, artworkID)`。不変データの保管を実装し、同じ内容 ID への再 Put を許容すること。ImportArtwork は画像 SHA-256 の先頭32桁から `art_` / `ast_` / `rend_` の ID を作り、Assets と ArtworkDescriptors を保存する。media 側は descriptor の asset ID と、同じ hash suffix を持つ artwork ID の bytes を接続する。本文保管 adapter は P3-16 が注入する。本文の準備後に commit が失敗した場合、未参照の不変 bytes が残る可能性がある。

GrantResolver は指定どおりの構造的 interface：

```go
type GrantResolver interface {
    ResolveGrant(ctx context.Context, caller application.Caller,
        id api.GrantId) (paths []string, kind api.FileGrantKind, err error)
}
```

ImportArtwork は local caller と file grant の絶対パスのみ許可する。grant の所有者、用途、有効期限、シンボリックリンクの境界は resolver が検証する。未知・失効の APIError は受理前にそのまま返す。受理時に認可したパスを Job input に固定する。directory grant は `invalid_request`。

## 読取り・パッチ・保存

GetTrackMetadata は一つの repository Snapshot を使い、選択の重複 TrackId を除去する。mixedFields は選択全体の差異を各 item に載せる。省略されたパッチは既存値を維持し、`kind: set` は空文字・0・空配列を保持する。clear は任意値を外し、文字列・リストを空にする。適用後の Track と各保存 DTO を OpenAPI schema で検証する。

ファイルを現在読み、書込不能・欠落・読込失敗はその item の tagWritable=false と理由にする。他の item は返す。fileMetadata・fileTitle・fileAlbumTitle・bitrate・duration・fileHasArtworkは読めた場合に返す。書込不能でも読めた値を返す。unwritableReasonは共有enumに正規化する。比較では空の数値と0を同一視し、タグ書込可能時に比較する。埋込み画像あり・曲の画像なしでも Album.ArtworkId があれば artwork mismatch にしない。ローカルパスは公開 DTO に載せない。

update は受理前に repository revision、setAlbumArtwork は album revision を検査する。不一致は currentRevision 付き `revision_conflict`。Job 実行時は fresh Snapshot から変更を組み立てる。album artwork は実行時も元 album revision を再検査する。

ArtistText の変更では Track.Artists と Artist を、再読込みでは加えて Album の参照を更新する。albumId の移動では旧・新 Album の件数・順序・revision を同じ commit で更新する。再読込みの空 album は albumId を外す。既存 Artist/Album が一意に一致すれば ID を保持し、新規は P3-02 と同じ正規化文字列の SHA-256 による ID 規則を使う。ArtistText は P3-02 と同様、表示文字列全体を一つの artist credit として扱う。旧 Artist entity は削除せず revision を進める。

1 item を1 batch とした。上限200件を満たし、ファイルロックを一つだけ保持する。各 batch は変更 DTO、対応する全 ChangeLog、JobItemPage、JobDefinition、JobRecord、batch Receiptを一度の Commit で確定する。ExpectedRevision は Snapshot の revision。競合だけ最大8回 fresh Snapshot から再試行し、上限は `resource_busy` の failed item。無期限に再試行しない。

Job が running であることと repository revision を同時に検査する。取消しの commit が先なら、未確定のデータと JobItem は保存されない。取消し前の batch は残る。全失敗は failed、一部失敗は partiallySucceeded。JobHandle の SetResult / Finish、および AcceptInCommit / Start の lifecycle commit は既存 jobs が担当する。

受付は `AcceptInCommit(ctx, AcceptRequest, CommitExtras)` で Job・JobDefinition・要求 Receipt を1回の commit に保存し、同じ Snapshot の revision を ExpectedRevision に渡す。競合時は新しい Snapshot から認可・入力・冪等性を再検査し、最大8回で `resource_busy`。成功後だけ `Start` する。Receipt は principal kind/device/generation・operation・RequestID と入力 hash に束縛し、同一入力の再送は JobDefinition と JobRecord から初回 queued 応答を復元する。異なる入力は `precondition_failed`、空の RequestID は `invalid_request`。

ReplicaProvenance がある曲は originDeviceId と実行主体を照合する。local の主体 ID は LocalIdentity.DeviceId。別 owner の変更は permission_denied。registry scope は dispatcher と jobs.AcceptInCommit が検査する。local Job の所有者には LocalIdentity の実 DeviceId を使う。

JobResult 内の page ref は SetResult / Finish 後の最終 Job revision を参照する。listJobItems にそのまま渡す回帰テストを含む。batch の進捗は耐久 Job.Progress に入り、個別の ReportProgress 通知は発行しない。イベントは entity の ChangeLog と jobs の終端通知を接続する。

## ファイルトランザクションと libraryOnly

writeTags=false、読めないファイル、書込不能形式はライブラリのみ更新する。succeeded の MetadataUpdateItemResult.libraryOnly=true とし、同じ JobItem.Error の型付き APIError に理由を残す。MetadataUpdateItemResult.libraryOnlyReasonにも共有enumを設定する。writeTags=falseはwriteTagsDisabled。adapterの理由はreasons.goの明示表で正規化し、未知の理由はfile tags are not writableにする。既存JobItem.Errorも維持する。

writeTags=true かつ書込可能なら、canonical path ごとにロックし、元と同じディレクトリに `.ux-metadata-working-*.<ext>` と `.ux-metadata-backup-*` を作る。権限・bytes をコピーして working にだけタグを書く。repository commit 成功後に working を元へ rename する。commit が失敗した時点では元ファイルを変更していないので、元 bytes を保持したまま working と backup を削除する。失敗 item は別の失敗記録 batch で保存する。

通常終了、準備失敗、競合、取消し、commit 失敗、rename 失敗で作業コピーを削除する。同じパスへの別 Job は preparation から commit・rename・cleanup まで待つ。待機中の取消しに対応する。lock 取得後に locator が変わった場合は precondition_failed にして、ロックしていない新パスを書かない。曲 ID の重複は除去し、別 ID が同じファイルを指す場合は順番に処理する。

artworkId の set は既存 descriptor の存在を検査し、ArtworkAssociations と Track.ArtworkId を保存する。タグを書ける場合は ArtworkStore の bytes を埋め込む。clear は曲の association を削除し、埋込み画像を取り除く。省略は維持。Album artwork は Album.ArtworkId を library 側で更新し、継承して参照する。ファイルには書かない。

repository とファイル置換の間に共通トランザクションはない。commit 後の rename 失敗では library の変更が既に耐久化している。JobItem を failed に訂正し、作業コピーを消すが、確定済み library は戻さない。このケースは専用の障害注入テストで検証する。commit→rename 間の process crash を回復する耐久ジャーナルは、現在の storage schema に存在しない。

## 契約差分・後続依頼

- P3-11：上記 GrantResolver を実装する。認可したパスを受理 Job に固定する点、失効後も受理済み Job に実行権を与える方針を統合確認する。
- P3-16：4ポートと artwork purpose の routing、共有 Jobs・Repository・単一 Service、ArtworkStore の実体・media 配信、LocalIdentity、イベントと scope を接続する。schema・コレクションの追加はこの unit ではしていない。
- P3-C2の結果型・比較項目は採用済み。artwork importはArtworkImportItemResultにartworkId / assetId / sha256 / byteSize / mediaTypeを返す。
- 決定3に従いArtworkAssignment.artworkIdは必須のまま。set / clearを明示し、keepは操作自体を呼ばない。省略入力はinvalid_request。clear成功時もArtworkAssignmentResultを返し、artworkIdだけを省略する。
- P3-02：新規 Artist/Album の ID 規則を合わせた。旧 Artist entity の不要分の削除はこの unit では行わない。全 unit の参照整理方針を統合時に確認する。

追加 module は使っていない。画像取込は標準 library の PNG/JPEG decoder で検査し、32 MiB までの原本を保存する。変換・thumbnail の生成は行わない。旧 UI の WebP 取込を維持するには、WebP decoder（例：golang.org/x/image/webp）または既存の画像検証 adapter の追加が必要。go.mod / go.sum は変更していない。

## 初回実装時のTDD記録（P3-RFの検証は別レポート）

### Red

変更：service_test.go。必須ケースと再読込み・再送のテストを先に追加した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/librarymetadata -count=1 -race
```

出力（exit 1、抜粋）：

```text
internal/librarymetadata/service_test.go:35:56: undefined: TagData
internal/librarymetadata/service_test.go:36:60: undefined: TagWrite
internal/librarymetadata/service_test.go:36: undefined: applyPatch
internal/librarymetadata/service_test.go:44:24: undefined: Service
internal/librarymetadata/service_test.go:45: undefined: New
FAIL ux-music-sidecar/internal/librarymetadata [build failed]
FAIL
```

コミット案：`test: メタデータと画像の更新・復元・排他仕様を追加`

### Green

変更：service.go、jobs.go、files.go、artwork.go、taglib.go、service_test.go。typed patch の discriminator は kind。clear を適用するときは新しい値へ decode し、削除済みポインタが残らないようにした。

Red と同じコマンドの出力（exit 0）：

```text
ok  ux-music-sidecar/internal/librarymetadata 19.046s
```

コミット案：`feat: メタデータと画像のJob・タグ取引を実装`

### 追加の Red→Green と整理

変更：edge_test.go、albums.go、projections.go、runner.go、および既存実装。以下は回帰テストを先に実行して確認した Red の出力。

```text
# go test ./internal/librarymetadata -run TestJobResultPageRef -count=1 相当
--- FAIL: TestJobResultPageRef (0.27s)
    edge_test.go:69: revision_conflict: revision conflict

# go test ./internal/librarymetadata -run TestAcceptanceHasNoReceiptOnlyCommit -count=1
--- FAIL: TestAcceptanceHasNoReceiptOnlyCommit (0.47s)
    edge_test.go:263: acceptance used a separate receipt-only commit

# go test ./internal/librarymetadata -run TestArtistAndAlbumReloadProjection -count=1
--- FAIL: TestArtistAndAlbumReloadProjection (0.46s)
    edge_test.go:367: projection not refreshed ...

# go test ./internal/librarymetadata -run TestInstallFailureHasFailedItem -count=1
--- FAIL: TestInstallFailureHasFailedItem (0.47s)
    edge_test.go:419: install failure retained a successful item ...
```

全コマンドは同じ GOCACHE / GOPROXY / GOFLAGS を指定。最初の page ref の実行は `-run 'TestJobResultPageRef|TestRevisionAndLocalRules|TestPatchSetClearAndOmitted|TestTaglibAdapter'`。上記の長い DTO 出力だけを省略した。テスト用 gate は競合再準備でも動く sync.Once に整理した。

受理処理と runner を分割し、変更 DTO の重複を同一 entity へまとめた。実 repository、固定時計、実 jobs、ディスクに bytes を書く fake Tags を使用。Taglib adapter は Go だけで WAV を組み立てて読取り・bitrate・duration・書込不能判定を検証した。全返却 DTO と保存 DTO を kin-openapi で検証する。

最終受入コマンド（exit 0）：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/librarymetadata -count=1 -race
```

```text
ok  ux-music-sidecar/internal/librarymetadata 45.159s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/librarymetadata
```

出力なし、exit 0。追加 module、ネットワーク、Swift、シミュレーターは使用していない。

コミット案：`refactor: 冪等受理とJob実行を分離し契約・競合検証を補強`

## ホストで行う検証と残るリスク

- この package の race / vet を再実行し、全 unit の結合後に全体の Go build/test と P3-16 の契約 fixture を実行する。server の既知の赤 TestMetadataLibrarySaveFailureRestoresFiles は実行していない。本 package の TestCommitFailureRestoresFile が新 repository で同じ復元保証を検証し、置換する。
- 実 MP3 / FLAC / M4A / Ogg / Opus の set / clear / 複数画像削除・日本語タグをホストで検証する。実音源への書込み試験はこの環境では行わず、adapter の読取りだけを自前 WAV で検証した。TagLib の一部形式で書き方が正規化される場合、厳密な読戻し検証が失敗 item になる可能性がある。
- 原本コピーは bytes と POSIX 権限を保持する。旧実装の macOS 拡張属性の cp -p は呼ばないため、拡張属性・ACL の保持をホストで検証する。ファイルはディレクトリ内 rename に必要な権限を持つ必要がある。
- Service の file lock / 受理 mutex はインスタンス内。他 process・別 Service・外部 editor の同時更新、ハードリンクの別名は保護対象外。JobDefinitionの冪等検索は受付応答の復元時に索引を走査する。
- Accept と Start の間で停止した Job は既存 jobs.Recover の interrupted に従う。resumeCapability は none。確定済み batch と最終画像 bytes の清掃・GC、commit 後のファイル置換の crash 回復は構成側で検討する。
