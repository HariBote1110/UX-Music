# P3-01 再開作業の報告

コミットは実行していない。go.mod / go.sum と他 unit のファイルは編集していない。

## Red

前回作業の実装・テストを読み、未完のまま再実行した。

対象: 前回作成済みの `catalog_test.go`、`catalog.go`、`reads.go`、`writes.go`、`resolver.go`。再開後、`catalog_test.go` の同名 ID と PageRef の検証を補強し、`behaviour_test.go` に inventory・カーソル・commit の検証を追加した。

コマンド:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/librarycatalog -count=1
```

出力の先頭と末尾（中間の schema/DTO JSON 表示は省略）:

```text
--- FAIL: TestCatalogReads (0.66s)
    catalog_test.go:146: ArtistPage: Error at "/items/0/tracksPageRef/cursor": minimum string length is 1
FAIL
FAIL    ux-music-sidecar/internal/librarycatalog    2.020s
FAIL
```

契約のカーソルエラー分類を追加確認した際の Red:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/librarycatalog -run TestCursorBindingsAndFiltering -count=1
```

```text
--- FAIL: TestCursorBindingsAndFiltering (0.25s)
    behaviour_test.go:92: got cursor_expired: cursor expired, want invalid_request
FAIL
FAIL    ux-music-sidecar/internal/librarycatalog    0.618s
FAIL
```

コミット案: `test: ライブラリ読取りと順序保存の契約テストを追加`

## Green

対象: `catalog.go`、`reads.go`。Artist に必須の tracksPageRef を設定し、tracks/albums の実際の検索条件へ結合。改ざん・検索条件変更の invalid_request と、snapshot/主体/期限の cursor_expired を区別した。他の前回実装は維持した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/librarycatalog -count=1
```

```text
ok      ux-music-sidecar/internal/librarycatalog    5.278s
```

コミット案: `feat: ライブラリカタログとコレクション解決を実装`

## Refactor

対象: `catalog.go`、`reads.go`、`writes.go`。roots の整列を共通化して設定応答にも適用。loudness の比較から JSON エンコードを除去し、型付き比較に変更。未使用の helper と、現行 schema にない idempotencyKey の将来向け探索処理を削除した。キーは既存 Caller.RequestID に統一。

追加検証は `catalog_test.go`、`behaviour_test.go`。実 repository、固定時計、注入 Stat、OpenAPI 検証を使用。5000/5001 の limit details、四種類の resolver、album の保存順序、単一 snapshot、roots の権限・パス・削除、revision retry、再送時の commit 抑止、entity と ChangeLog の一致、保存 DTO の schema を確認した。

最終受入結果は下記へ追記。

コミット案: `refactor: カタログの整列と再送処理を整理`

## 統合時の確認・選択・残るリスク

詳細は同じディレクトリーの INTEGRATION.md を参照。

- 本 worker の編集範囲制約に従い、統合文書も package 内に置いた。オーケストレーターは `progress/api-redesign/p3-01/INTEGRATION.md` へ移動すること。
- schema が定義していない filter/sort の意味は部分一致と上記文書の安定順を採用。未作成 preference の revision は0。roots は正規化パス由来の安定 ID。
- P3-11 は grant の所有者・期限・directory kind と実ファイル ACL を検証。P3-06 は recommendation ref の revision と未存在を検証。
- PlaylistTracks の既定 interface に revision が渡らないため、playlist の参照 revision を Catalog で照合できない。P3-06/P3-16 と解決方法を確認する。
- 全件読み込み後の整列・ページングであり、大規模カタログの速度とメモリーはホストで測定すること。カーソル署名鍵は Catalog ごとに生成し、再生成時には古い cursor が無効になる。
- provenance は到達性の実測ではない。remote availability の実サービスとの整合を統合時に確認すること。
- P3-16 は外側 envelope の watermark、ChangeLog からのイベント、LibraryService の他 unit との合成、再送時の RequestID 維持を確認する。
- Phase 5 の移行後データ、全体の Go テスト、生成 DTO のホスト compile をオーケストレーターが確認する。
- 契約/schema/module の追加は不要。P1-01 と module 管理者への追加依頼はない。

## 最終受入結果

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/librarycatalog -count=1 -race
```

```text
ok      ux-music-sidecar/internal/librarycatalog    46.214s
```

終了コード0。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/librarycatalog
```

出力なし、終了コード0。
