# P3-01 ライブラリ読取り側の統合

この文書の配置先は `progress/api-redesign/p3-01/INTEGRATION.md`。今回の worker は `internal/librarycatalog/**` だけを編集する指示のため、担当 package 内に納品する。オーケストレーターが所定位置へ移動する。

## コンストラクターと接続

`librarycatalog.New(Options{Repository, Clock, Playlists, Recommendations, Stat, ResolveGrant})` は `*Catalog` を返す。

- `Repository`: 全 unit と同じ `repository.Repository`。旧 store は読まない。
- `Clock`: `func() time.Time`。未指定時は `time.Now`。カーソルの発行時刻と15分の寿命に使用。
- `Stat`: `func(string) (os.FileInfo, error)`。読めないファイルではエラーを返すこと。既定実装は `os.Open` と `File.Stat`。track は regular file、root は directory であることも確認する。
- `ResolveGrant`: `func(context.Context, application.Caller, api.GrantId) (string, error)`。P3-11 が Caller に許可した directory grant の絶対ローカルパスを返す。無指定で非空 roots を設定すると `capability_unavailable`。失効・所有者・directory kind の検証は grant 提供側で行う。

P3-16 は LibraryService の `GetTrack`, `ListTracks`, `GetAlbum`, `ListAlbums`, `GetArtist`, `ListArtists`, `ListAlbumTracks`, `ListLoudness`, `GetLibraryRoots`, `SetLibraryRoots`, `SetAlbumTrackOrder`, `TrackInventory` をこの Catalog に委譲する。LibraryService の残りの操作は他 unit が担当するため、この型単体は LibraryService 全体を実装しない。各操作は既存の `context.Context, application.Caller, api.<Operation>Request` を受け、生成済み DTO と error を返す。

`GetCollectionPreferences` と `SetCollectionPreferences` も同じ port 規約のメソッドとして実装済み。P3-16 が port に加える。`*Catalog` は `playback.CollectionResolver` を実装する。

P3-06 からは以下の二つを注入する。具体 package の相互 import は不要。

```go
type PlaylistTracks interface {
    PlaylistTrackIds(context.Context, application.Caller, api.PlaylistId) ([]api.TrackId, error)
}
type RecommendationTracks interface {
    RecommendationTrackIds(context.Context, application.Caller, api.CollectionRef) ([]api.TrackId, error)
}
```

存在しない collection は注入先でも `*apicore.APIError` の `not_found` とする。recommendation は受け取った ref の revision を検査すること。playlist の注入 interface は revision を受け取らないため、ref の revision 検査を行えない点は残課題。公開契約や注入 interface をこの unit で変更していない。

## 保存と revision

読取りはリクエストごとに一つの snapshot を使用し、ProjectTrack の inventory もその snapshot を共有する。PlaylistTracks 等の注入先が取得する snapshot は別になる。

書込みは entities、各 entity と同内容の ChangeLog、receipt を一つの CommitRequest に入れる。Commit の ExpectedRevision は snapshot の revision。競合時は最大8回、新しい snapshot から再計算し、上限後は `resource_busy`。競合した試行は保存されず、成功する commit は一度だけ。

`setAlbumTrackOrder` は album revision、`setCollectionPreferences` は preference revision（未作成は `0`）、`setLibraryRoots` は repository revision と expectedRevision を比較する。保存後の entity revision は成功 commit の repository revision。roots はパスの SHA-256 先頭24文字を `root_` に付けた ID を使い、LibraryRoots と LibraryRootLocators に保存する。旧 roots は同じ commit で削除する。絶対パス、NUL、不正な重複を検査する。

冪等性キーは既存 port の `Caller.RequestID`。principal（権限・credential generation 込み）、操作、RequestID に結合して receipt を保存する。同じキーと内容は保存済み DTO を返し、commit しない。同じキーで異なる内容は `precondition_failed`。キーなしは `invalid_request`。P3-16 は再送時にも同じ RequestID を渡すこと。

## ソートとフィルター

- tracks: 既定は小文字化した title、同値は ID 昇順。`title`, `id`, `trackNumber` と `-` 接頭辞を受け付ける。trackNumber は discNumber → trackNumber、欠落値は0。
- albums: 既定は小文字化した title → ID。`title`, `id` と `-` 接頭辞。
- artists: 既定は小文字化した name → ID。`name`, `id` と `-` 接頭辞。同名でも ID を統合しない。
- album tracks: 保存した TrackOrder。未設定では discNumber → trackNumber → ID。部分的な旧 order が存在すれば未指定曲を末尾に置く。新規 order の設定は完全な permutation のみ許可。
- loudness: trackId → metric → algorithmVersion → assetHash → 数値 value。
- preferences: collectionId 昇順。
- roots: displayName → rootId 昇順。

tracks/albums/artists の query と filter は対象の title/name に対する大文字小文字を区別しない部分一致で、両方ある場合は AND。loudness と preferences の filter は trackId / collectionId に対する同じ部分一致。tracks の albumId/artistId/playlistId、albums の artistId は ID で絞る。自由形式の filter/sort に契約の構文定義がないため、この規則を選択した。album tracks・loudness・preferences の非空 sort と未知の sort は `invalid_request`。

page limit は1〜200、既定100。カーソルは MAC を検査し、resource・query・revision・principal/権限・発行時刻を結合する。limit は変更可能。改ざん・別 resource/query は `invalid_request`、revision/principal 変更・期限切れは `cursor_expired`。Artist の PageRef は artistId 条件付きの ListAlbums / ListTracks に渡す。Album の PageRef は ListAlbumTracks に渡す。

CollectionResolver は album order と listTracks の query/order を再利用し、playlist/recommendation は注入先へ委譲する。libraryQuery はページ cursor を受け付けず、limit を全件解決の件数制限として使わない。全 kind で5000件まで、5001件以上は maximum/actual 付きの `payload_too_large`。

## inventory と残課題

LocalAudio は保存された FileLocator と読み取り可能な regular file が必要。Track source の assetId に対応する Assets レコードがあれば AssetID を設定。ReplicaProvenance の originDeviceId を返し、quarantined は除外。DownloadJobID は nil。実際の peer 到達性の監視はこの package にはなく、provenance 以外の推測をしない。

ページの eventWatermark は既存 playback service と同じ `0`。外側の response envelope は runtime が取得する実際の watermark を使用する。P3-16 はイベント連携で確認すること。

ホストで確認するものは P3-16 の port 合成・イベント配送、P3-06 の実 resolver、P3-11 の grant と ACL、Phase 5 移行後のデータ形式・ID、全体テストと公開 DTO の各言語 compile。新 module、契約追加、schema/collection の新設は不要。P1-01 への必須契約変更依頼はない。playlist revision の検査方法は P3-06/P3-16 と調整する。
