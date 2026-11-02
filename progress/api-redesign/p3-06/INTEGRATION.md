# P3-06 プレイリストと推薦の引き継ぎ

本資料は `progress/api-redesign/p3-06/INTEGRATION.md` 用の原稿である。今回の明示的な所有範囲は `internal/playlistservice/**` のみであり、範囲外への書込み禁止を優先してここに置いた。オーケストレーター側で指定の progress パスへ配置すること。コミット、go.mod/go.sum の変更、他担当ファイルの変更はしていない。

## 接続

- `playlistservice.New(Options{Repository: repo, Clock: clock})` を `application.Dependencies.Playlist` に渡す。`Service` は `application.PlaylistService` の全10メソッドを実装し、コンパイル時に適合を検査する。
- `Tracks` は任意。省略時は同じ request snapshot の `storage.Tracks` / `storage.Albums` を読む。
- 注入する場合の `TrackLookup` は `LookupTrack(context.Context, repository.Snapshot, TrackId) (Track,error)` と `LookupAlbum(context.Context, repository.Snapshot, AlbumId) (Album,error)`。渡した snapshot から読み、見つからない場合は APIError の not_found を返すこと。
- `PlaylistTrackIds(ctx, caller, playlistID)` と `RecommendationTrackIds(ctx, caller, ref)` は P3-01 の構造的インターフェースと同じ形。librarycatalog を import しない。P3-01 の Options.Playlists / Options.Recommendations に同じ Service を渡せる。
- 全操作は同期処理であり Job を作らない。registry の scope 検査を前提とし、サービスでも local/device の principal を要求する。Playlist に owner/kind フィールドはないため、認証された端末間で共有する。

## 保存とページ

更新は一つの snapshot を読み、一回の成功 commit に entities・各 entity の ChangeLog・receipt をまとめる。repository 全体の revision 競合時は新しい snapshot から再試行し、Playlist の expectedRevision も検査し直す。リプレイは principal 種別、device ID、credential generation、operation、RequestID で束縛した receipt を返す。同じキーで入力が異なる場合は precondition_failed。

Playlist ID は改名でも変わらない。新規 entry の恒久 ID は `playlistID/乱数` で、そのまま storage.PlaylistEntries のキーにする。既存 playback の複合 ID 方針に合わせ、collection/schema を追加していない。移行済みの単独 ID は `MigrationIdMapping{Kind: playlistEntryParent, LegacyKey: entryID, NewId: playlistID}` から親を解決する。同一曲の重複を保持し、削除後は position を詰める。並べ替えは全 entry ID の置換のみ受け付ける。

追加 source は inlineTrackIds、album、playlist、recommendation、libraryQuery に対応。参照型は revision を検査し、解決後の上限は5000曲。未知曲があれば全要求を invalid_request で拒否し、ValidationErrorDetails.fields に未知 ID を列挙する。エラー時に一部だけ保存しない。空配列等の一般的な入力 schema 検証は dispatcher が担う。

ページ上限は200、既定は100。HMAC カーソルは resource・revision・principal・credential generation・scope・検索条件に束縛し、15分で失効する。filter/sort の非空指定は invalid_request。Playlist 一覧はタイトル、同値なら ID の順。再起動で署名鍵が変わるため既存カーソルは失効する。ページの eventWatermark は他の読み取りサービスと同じく `0` を返し、最終 envelope の watermark は実行境界が採取する。

## 推薦の決定

旧 `server/situation_playlists.go` を生成 DTO で実装した。各 bucket は最大20曲、同順位は repository の ID 順で固定する。

| ID | 契約 kind | 選曲 |
|---|---|---|
| recently_added | recent | Track revision の降順、同値は ID 順 |
| most_played | mostPlayed | 再生回数の降順。回数がない場合は最終再生時刻の降順 |
| random_pick | random | 旧実装同様の一定間隔抽出。2曲以上のときだけ生成 |
| rediscover | analysed | 再生実績があり30日以上古い曲。最終再生時刻の古い順 |
| artist_spotlight | analysed | アーティスト別の再生回数を重みにした日単位の選択 |
| album_deep_cut | analysed | 再生回数の多いアルバムを優先し、内部では回数の少ない曲順 |
| genre_mix / decade_mix | analysed | ジャンルを優先し、ない場合は年代。日単位で選択 |
| analysed | analysed | SelectionStatistic のスキップ罰点が小さい順。未記録曲は0点 |

時刻は注入 Clock を使い、seed と rediscover の基準は UTC 日付単位に固定した。selectionVersion は repository revision・UTC 日付・アルゴリズム版のハッシュを uint64 の decimal string にしたもの。古い ref は precondition_failed。同じ入力と日付で同じ選曲・順序になり、resolver はその順序のまま返す。

旧スコアはスキップ時に増えるため、推薦の analysed は高得点を優先しない。選択統計の更新や時間減衰の保存処理はこのサービスの担当に含めていない。

## TDD の記録

すべてリポジトリのルートから実行。各 Go コマンドには `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod` を指定した。前回の Red は確認済みで、今回は未完実装を先に読んでから再確認した。

### Red

引き継いだファイル：`service_test.go`、未完の `service.go` / `reads.go`。この確認前には実装を変更していない。

コマンド：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/playlistservice -count=1
```

出力：

```text
# ux-music-sidecar/internal/playlistservice [ux-music-sidecar/internal/playlistservice.test]
internal/playlistservice/service.go:34:37: cannot use (*Service)(nil) (value of type *Service) as application.PlaylistService value in variable declaration: *Service does not implement application.PlaylistService (missing method ListPlaylistRecommendations)
internal/playlistservice/service.go:177:163: unknown field Issues in struct literal of type apitypes.ValidationErrorDetails
internal/playlistservice/service.go:177:193: unknown field Path in struct literal of type apitypes.ValidationIssue
internal/playlistservice/reads.go:117:33: s.recommendationTrackIDs undefined (type *Service has no field or method recommendationTrackIDs)
internal/playlistservice/service_test.go:76:25: s.ListPlaylistRecommendations undefined (type *Service has no field or method ListPlaylistRecommendations)
internal/playlistservice/service_test.go:77:15: s.ListPlaylistRecommendations undefined (type *Service has no field or method ListPlaylistRecommendations)
internal/playlistservice/service_test.go:79:174: s.RecommendationTrackIds undefined (type *Service has no field or method RecommendationTrackIds)
FAIL ux-music-sidecar/internal/playlistservice [build failed]
FAIL
```

コミット案：`test: プレイリストのライフサイクルと推薦の契約検証を追加`

### Green

変更：`service.go` の検証詳細修正、`recommendations.go` の実装、既存3ファイルの gofmt。

同じテストコマンドの出力：

```text
ok  ux-music-sidecar/internal/playlistservice  0.661s
```

コミット案：`feat: プレイリスト操作と決定的な推薦サービスを実装`

追加の境界テストを `edge_cases_test.go` に先に記述したところ、保存キーと恒久 ID の不一致を検出した。同じテストコマンドの出力：

```text
--- FAIL: TestEntryIdentityAndMigration (0.17s)
    edge_cases_test.go:43: storage key "489f8f7f5fc594650faa420847a473f9/1d44b5222cf1a486b2dd74ad6e20e01c" differs from permanent entry ID "1d44b5222cf1a486b2dd74ad6e20e01c"
FAIL
FAIL ux-music-sidecar/internal/playlistservice  0.990s
FAIL
```

ID を修正した後の race テスト出力：

```text
ok  ux-music-sidecar/internal/playlistservice  3.809s
```

旧スコアがスキップ罰点であることを期待値に反映し、先にテストを変更して順序の不一致も確認した：

```text
--- FAIL: TestCursorBindingsAndRecommendations (0.09s)
    edge_cases_test.go:117: analysed: [track_2 track_1] != [track_3 track_1 track_2]
FAIL
FAIL ux-music-sidecar/internal/playlistservice  0.909s
FAIL
```

低罰点・未記録曲を優先するように修正。コミット案：`fix: エントリーの保存IDと推薦のスキップ罰点順を修正`

### Refactor と最終受入

変更：`recommendations.go` の統計結合を二重走査から map 結合に変更し、同一 snapshot で再読込する箇所を除去。アーティスト重みの合計もキーのソート後に計算して map 順序の影響をなくした。`reads.go` の保存 ID の説明を修正。`edge_cases_test.go` でカーソル改変・利用者差・検索差・期限・日付変化・ページ継続・本物の revision 競合・並列リプレイ・失敗時の無変更を検証。本資料を追加。

最終コマンドと出力：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/playlistservice -count=1 -race
```

```text
ok  ux-music-sidecar/internal/playlistservice  3.914s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/playlistservice
```

```text
（出力なし、終了コード0）
```

```sh
git diff --check -- internal/playlistservice
```

```text
（出力なし、終了コード0）
```

`TestPlaylistLifecycle` は作成・改名・重複追加・album 追加・削除・並べ替え・revision 競合・冪等性・未知曲・ページ・推薦・resolver 順序を確認し、返却する各 DTO 種別を実際の OpenAPI schema で検証する。Go の race/vet はこの担当パッケージを明示して実行した。

コミット案：`refactor: 推薦統計の結合を整理し競合とカーソルの境界検証を補強`

## 他担当への依頼とホスト確認

1. **P3-16：イベント変換不足。** `server/apiruntime_events.go` の runtimeCollections は playlists / playlistEntries を監視するが、`runtimeInvalidation` は両方を default の `library.changed` にする。`library.playlistChanged` の専用変換は存在しない。公開 PlaylistChanged schema は既にある。playlist ID、削除、revision を確定して専用 event へ変換し、三 transport で受信確認すること。今回 service の ChangeLog は全変更を同一 commit に記録する。
2. **P1-01：追加日時の保存不足。** Track に追加日時も旧ライブラリの挿入位置もないため、recently_added は revision 降順で代用した。metadata 更新でも順位が変わり、移行済みの同 revision 曲は ID 順になる。正確な旧挙動が必要なら任意 addedAt と移行値、または挿入順の保存契約を追補すること。今回独自 schema/collection は追加していない。
3. **P1-01 / P3-16：推薦 tracksPageRef の読み取り経路。** `recommendations/{id}/tracks` の PageRef を返すが、現行 listTracks の TrackQuery に recommendation ID がなく、この resource 専用の公開読取操作もない。resolver によるキュー生成は可能。PageRef を実際のページ取得へ結ぶ契約と実装を確認すること。
4. **P3-01：resolver の revision と snapshot。** PlaylistTrackIds の指定シグネチャには ref.Revision がない。CollectionResolver 側で playlist の古い ref を拒否する検査を確認すること。また catalog が既に持つ snapshot と delegated resolver が新しく取る snapshot の整合を結合テストで確認すること。
5. **オーケストレーター：資料配置と受入。** 本資料を指定 progress パスに置き、Go の受入2コマンドを再実行してコミットすること。依存 module の追加依頼はない。
6. **ホスト：製品配線。** facade にサービスを注入し、作成・改名・重複・album 追加・削除後の UI 無効化を確認すること。スラッシュを含む opaque entry ID の URL エンコードと remove/order の往復も確認すること。Swift ビルド、Xcode、simulator は本作業では実行していない。

## 残る制約

推薦は既存 schema の4 kind に収め、詳細 bucket は恒久的な ID で識別する。旧実装にあった日本語の表示名・説明・artwork collage は PlaylistRecommendation の現在の schema には含まれない。必要な場合は P1-01 が任意の表示項目を追補すること。

推薦 version は repository 全体の revision に束縛するため、無関係な更新でも ref が失効する。rediscover の判定は旧実装の実時刻から UTC 日単位へ丸め、同日内の安定性を優先した。統計読込と membership 読込は既存 collection の全走査であり、大規模ライブラリの実測は別途必要。極端な再生回数では artist/album の float64 重みが整数精度を失うが、走査順は固定して決定性を保つ。
