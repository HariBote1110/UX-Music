# P3-C3 TDD・受入報告

契約・生成物・許可された consumer の最小修正を完了した。共有 checkout 全体の受入は libraryjobs の2テスト・計5ケースが失敗する。並行 P3-INF の JobDefinition ChangeLog 追加と既存の「全 ChangeLog が空」assertion が衝突している。1分以上置いた再実行でも再現し、jobs/service.go だけ HEAD にする読み取り専用 Go overlay では成功した。担当外のコード・assertion は編集していない。

全 Go コマンドはリポジトリルートで `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod` を指定した。tools/apigen は `go -C tools/apigen` で別 module へ移動した。git commit は指示どおり実行せず、分割案を記載する。go.mod / go.sum と tools/apigen の依存ファイルも変更していない。

## Red：契約テスト

変更ファイル：`tools/apigen/p3_c3_test.go`、`tools/apigen/integration_test.go`、`api/fixtures/p3_c3_test.go`。

既存 exposure / collection テストに新 checkpoint の欄と必須 kind の検査を追加した。新規テストは公開 schema の追加・削除・任意化、paging 入力の一致、pin 型、共有 enum、配列上限と実際の超過拒否を検査する。Go DTO の JSON 往復と kin-openapi validation を追加した。pin は SHA-256 から計算し、往復の期待値は入力を JSON encode / decode して比較する。配列の境界超過は要求上限の配列に1要素追加して生成する。

`go test -C tools/apigen -run 'TestP3C3|TestP1InternalExposure|TestStorageCollectionSchemas' -count=1`：終了1。以下は先頭部分。全出力は [red-apigen.txt](red-apigen.txt)。

```text
--- FAIL: TestP1InternalExposure (0.14s)
    integration_test.go:128: internal checkpoint missing kind
    integration_test.go:128: internal checkpoint missing cursor
    integration_test.go:128: internal checkpoint missing direction
--- FAIL: TestStorageCollectionSchemas (0.10s)
    integration_test.go:239: stored checkpoints must identify their kind
--- FAIL: TestP3C3Contract (0.10s)
    --- FAIL: TestP3C3Contract/SyncProposalItemResult (0.00s)
        p3_c3_test.go:38: missing schema SyncProposalItemResult
    --- FAIL: TestP3C3Contract/RelayStreamDescriptor (0.00s)
        p3_c3_test.go:39: missing RelayStreamDescriptor.lease
    --- FAIL: TestP3C3Contract/Dependency (0.00s)
        p3_c3_test.go:39: missing Dependency.problem
    --- FAIL: TestP3C3Contract/DiscMetadataSearchResult (0.00s)
        p3_c3_test.go:39: missing DiscMetadataSearchResult.releases
    --- FAIL: TestP3C3Contract/DiscRelease (0.00s)
        p3_c3_test.go:38: missing schema DiscRelease
    --- FAIL: TestP3C3Contract/SyncSnapshotPage (0.00s)
        p3_c3_test.go:39: missing SyncSnapshotPage.originWatermarks
    --- FAIL: TestP3C3Contract/SyncTransferItemResult (0.00s)
```

`go test ./api/fixtures -run TestP3C3SchemaRoundTrip -count=1`：終了1。

```text
# ux-music-sidecar/api/fixtures_test [ux-music-sidecar/api/fixtures.test]
api/fixtures/p3_c3_test.go:35:62: undefined: api.NetworkInterface
api/fixtures/p3_c3_test.go:36:52: undefined: api.NetworkPeer
api/fixtures/p3_c3_test.go:40:55: undefined: api.YouTubeThumbnail
api/fixtures/p3_c3_test.go:43:53: undefined: api.MtpTransferTarget
api/fixtures/p3_c3_test.go:46:129: undefined: api.ListMtpStoragesQuery
api/fixtures/p3_c3_test.go:48:48: undefined: api.DiscRelease
api/fixtures/p3_c3_test.go:54:54: undefined: api.OriginWatermark
api/fixtures/p3_c3_test.go:57:60: undefined: api.SyncTransferItemResult
api/fixtures/p3_c3_test.go:58:60: undefined: api.SyncProposalItemResult
FAIL	ux-music-sidecar/api/fixtures [build failed]
FAIL
```

コミット案：`test: Phase 3追補の契約・保存型とJSON往復検証を追加`

このコミットへまとめるテスト関連差分：上記3ファイルに加え、`tools/apigen/contract_test.go`、`tools/apigen/ts/test/fixtures.ts`、`api/fixtures/roundtrip_test.go`、`api/fixtures/union-JobResult-21.json`、`api/fixtures/manifest-p3-c3.json`、`api/fixtures/p3-c3.ts`、`api/fixtures/sync-transfer-item.json`、`api/fixtures/sync-proposal-item.json`。後者は Green で追加した新 variant の全 union 網羅と TypeScript の往復検証、および廃止フィールドの fixture 更新である。

## Green：契約・生成物

変更ファイル：`api/openapi.yaml`、`api/OVERRIDES.md`、`api/generated/**`、`internal/storage/layout.go`。

新しい collection は不要。SyncCheckpoints と SidecarAssignment は従来の Schemas 登録を維持し、保存規約を layout.go に記載した。既存 Go 型名とトップレベル関数名の削除がないことを HEAD と比較した。公開 union に2 variant を追加し、fixtures の網羅性も保った。

`go run -C tools/apigen . generate`：終了0、出力なし。

`go test -C tools/apigen -run 'TestP3C3|TestP1InternalExposure|TestStorageCollectionSchemas' -count=1`：終了0。

```text
PASS
ok  	ux-music/tools/apigen	2.335s
```

`go test ./api/fixtures -run TestP3C3SchemaRoundTrip -count=1`：終了0。

```text
ok  	ux-music-sidecar/api/fixtures	0.829s
```

コミット案：`feat: ネットワーク・媒体・同期の契約不足を追補しDTOを再生成`

生成途中に YAML の編集と `$ref` の description sibling が kin-openapi に拒否されたため、列挙のインデントを直し、description を親 schema へ移してから再生成した。最終 document は kin-openapi の Validate と生成 check を通過している。

## Green：consumer のコンパイル修正

変更ファイルと意図：

| ファイル | 変更 |
|---|---|
| internal/platformservice/grants.go | 削除された FileSelection.Cancelled の設定を除去。status / grants を維持 |
| internal/platformservice/service_test.go | Cancelled boolean の assertion を Status == cancelled に置換。取消し・timeout・終了処理の既存意味を維持し、既存 status / grants assertion は削っていない |
| internal/discservice/operations.go | 廃止された ReleasesPageRef と架空 URL を除去し、必須 Releases を空配列で設定。候補を詰める振舞いは P3-RF2 |
| internal/syncprotocol/snapshots.go | 必須化した保存 kind を snapshot に設定 |
| internal/syncrunner/run.go | 必須化した保存 kind を既存 direction から pullCursor / pushCursor に設定。cursor の保存先変更は P3-RF2 |

契約更新直後の `go build ./...`：終了1。先頭のエラーを示す。全出力は [consumer-red-build.txt](consumer-red-build.txt)。

```text
# ux-music-sidecar/internal/discservice
internal/discservice/operations.go:251:145: unknown field ReleasesPageRef in struct literal of type apitypes.DiscMetadataSearchResult
# ux-music-sidecar/internal/platformservice
internal/platformservice/grants.go:75:27: unknown field Cancelled in struct literal of type apitypes.FileSelection
```

修正後の `go test ./internal/storage ./internal/platformservice ./internal/deviceservice ./internal/mtpservice ./internal/discservice ./internal/officialyoutube ./internal/syncprotocol ./internal/syncrunner ./internal/relayservice -count=1`：終了0。

```text
?   	ux-music-sidecar/internal/storage	[no test files]
ok  	ux-music-sidecar/internal/platformservice	3.477s
ok  	ux-music-sidecar/internal/deviceservice	7.802s
ok  	ux-music-sidecar/internal/mtpservice	15.190s
ok  	ux-music-sidecar/internal/discservice	13.787s
ok  	ux-music-sidecar/internal/officialyoutube	11.553s
ok  	ux-music-sidecar/internal/syncprotocol	17.073s
ok  	ux-music-sidecar/internal/syncrunner	29.337s
ok  	ux-music-sidecar/internal/relayservice	5.970s
```

コミット案：`fix: 廃止フィールドの参照と同期checkpointの保存形を新契約へ追従`

## Refactor：検証の補強と引継ぎ

本体の無関係な整理は行わなかった。テストに配列の実上限検査、pin・正整数・sequence の不正値、共通 direction / cancelOutcome enum の一致、全選択状態・依存問題 enum、論理 MTP query と SyncRunResult の Go 往復を補強し、gofmt を実行した。変更ファイルは前述の2新規テストと本ディレクトリ。採用前の新欄は無理にサービスへ配線していない。

`go test -C tools/apigen ./... -count=1`：終了0。Go / TypeScript の fixture 往復、公開露出・union 網羅・C ABI probe を含む最終出力：

```text
ok  	ux-music/tools/apigen	9.437s
```

テスト補強は第1コミットへ、本ディレクトリの日本語引継ぎは第3コミットへまとめられる。文書だけ分ける場合の案：`docs: P3-C3の採用先と受入結果を記録`。

## 受入コマンドと実出力

`go run -C tools/apigen . check`：終了0。

```text
Generated files match the contract.
```

`go build ./...`：終了0。既存の重複リンク警告のみ。

```text
# ux-music-sidecar/cmd/spike-processtap
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/cmd/synctest
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/cmd/uxcore
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar
ld: warning: ignoring duplicate libraries: '-lobjc'
```

`go vet ./internal/...`：終了0、出力なし。

`go test ./internal/storage ./internal/contracttest ./internal/platformservice ./internal/deviceservice ./internal/mtpservice ./internal/discservice ./internal/officialyoutube ./internal/syncprotocol ./internal/syncrunner ./internal/relayservice ./internal/mediadownloads ./internal/librarycatalog ./internal/libraryjobs ./internal/librarymetadata ./internal/loudnessjobs ./internal/lyricsservice ./internal/playlistservice ./internal/pairingservice -count=1`：終了1。

```text
?   	ux-music-sidecar/internal/storage	[no test files]
# ux-music-sidecar/internal/contracttest.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  	ux-music-sidecar/internal/contracttest	63.357s
ok  	ux-music-sidecar/internal/platformservice	6.393s
ok  	ux-music-sidecar/internal/deviceservice	12.544s
ok  	ux-music-sidecar/internal/mtpservice	23.231s
ok  	ux-music-sidecar/internal/discservice	17.733s
ok  	ux-music-sidecar/internal/officialyoutube	13.668s
ok  	ux-music-sidecar/internal/syncprotocol	28.206s
ok  	ux-music-sidecar/internal/syncrunner	43.237s
ok  	ux-music-sidecar/internal/relayservice	7.366s
ok  	ux-music-sidecar/internal/mediadownloads	34.050s
ok  	ux-music-sidecar/internal/librarycatalog	8.906s
--- FAIL: TestAtomicity (0.57s)
    service_test.go:510: orphan changes
--- FAIL: TestRepositoryRollback (1.77s)
    --- FAIL: TestRepositoryRollback/after_entities (0.42s)
        service_test.go:738: changes survived rollback
    --- FAIL: TestRepositoryRollback/after_change_log (0.46s)
        service_test.go:738: changes survived rollback
    --- FAIL: TestRepositoryRollback/after_receipts (0.45s)
        service_test.go:738: changes survived rollback
    --- FAIL: TestRepositoryRollback/after_jobs (0.44s)
        service_test.go:738: changes survived rollback
FAIL
FAIL	ux-music-sidecar/internal/libraryjobs	25.017s
ok  	ux-music-sidecar/internal/librarymetadata	21.643s
ok  	ux-music-sidecar/internal/loudnessjobs	16.859s
ok  	ux-music-sidecar/internal/lyricsservice	7.133s
ok  	ux-music-sidecar/internal/playlistservice	2.916s
ok  	ux-music-sidecar/internal/pairingservice	7.596s
FAIL
```

ログ更新から108秒以上経過後の `go test ./internal/libraryjobs -count=1`：終了1。

```text
--- FAIL: TestAtomicity (0.24s)
    service_test.go:510: orphan changes
--- FAIL: TestRepositoryRollback (1.00s)
    --- FAIL: TestRepositoryRollback/after_entities (0.25s)
        service_test.go:738: changes survived rollback
    --- FAIL: TestRepositoryRollback/after_change_log (0.25s)
        service_test.go:738: changes survived rollback
    --- FAIL: TestRepositoryRollback/after_receipts (0.25s)
        service_test.go:738: changes survived rollback
    --- FAIL: TestRepositoryRollback/after_jobs (0.25s)
        service_test.go:738: changes survived rollback
FAIL
FAIL	ux-music-sidecar/internal/libraryjobs	7.087s
FAIL
```

原因の切り分け：`git show HEAD:internal/jobs/service.go` を `.gocache/p3-c3-head-jobs.go` に読み出し、Go overlay の Replace でこの1ファイルだけ HEAD にした。共有 checkout の foundation ファイル自体は変更していない。

`go test -overlay .gocache/p3-c3-head-jobs-overlay.json ./internal/libraryjobs -count=1`：終了0。

```text
ok  	ux-music-sidecar/internal/libraryjobs	7.005s
```

P3-INF / 合成側は `internal/libraryjobs/service_test.go:510` と `:738` 付近の rollback 検証を、変更対象の業務 entity / item / receipt が残らない検証として維持しながら、新たに意図して保存する JobDefinition ChangeLog と区別して追従する必要がある。全体の空件数 assertion を単に削る修正は提案しない。本 unit の編集許可には libraryjobs を含まない。

`UXM_LEDGER_STRICT=1 go test ./internal/contracttest -run TestLegacyCoverageLedger -count=1`：終了0。

```text
# ux-music-sidecar/internal/contracttest.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  	ux-music-sidecar/internal/contracttest	0.450s
```

`git diff --stat go.mod go.sum`、`git status --porcelain -- go.mod go.sum tools/apigen/go.mod tools/apigen/go.sum`、`git diff --check`：いずれも出力なし。server 単体テストは実行しておらず、server/repository.sqlite は作成していない。

## 指定資料との相違・補足判断

| 項目 | 判断 |
|---|---|
| 既存 pause enum | HEAD に存在しなかった。現在の runner の3値を共通 enum とし、既存 Go 代入を string alias で維持 |
| RelayCreate の LeaseTTL | 公開入力には存在しない。削除なし。内部設定の固定化は P3-RF2 に引継ぎ |
| MTP の型付き enum | duplicatePolicy / unmatchedReason は既に型付き。既存 Go 型名を維持し、duplicateReason を別の任意欄として追加 |
| 新しい公開情報の必須性 | 「新欄は未設定、実採用は P3-RF2」に合わせて NetworkStatus の追補・DiscMetadata.revision・originWatermarks・descriptor.lease 等は任意。新しい入れ子 DTO の識別値は必須。origin marks がなければ圧縮済み履歴を回復可能とは扱わない |
| MTP target の省略 | target は任意、指定時の storageId は必須。folderEntryId の省略は root。trackIds は library upload 用。既存 grant / entry 入力との業務検証は採用側へ引継ぎ |
| thumbnail サイズ・CD year | width / height は正整数、year は0〜9999。整数は既存の安全な整数上限内。HTTPS のみを schema で検証 |
| relay descriptor | lease の返却欄もなかったので任意 MediaLease を追加。再取得を表現可能にし、新操作は作らない |
| deferred 理由 | asset 不足専用 enum は存在しない。observation 等に必要な deferred status を維持 |
| 保存型の登録 | 対象は既に Schemas に登録済みで collection の新設不要。kind を必須化し現保存 producer を追従 |
| progress 索引・version | 許可範囲外の共通 INDEX と版番号は編集していない。判断は本ディレクトリと OVERRIDES に記録 |

## ホストでの確認・残るリスク

- P3-INF との合成で libraryjobs の上記 assertion を追従し、指定受入コマンドを再実行する。現 checkout 全体のテスト成功は主張しない。
- Swift は OpenAPI 入力と package / fingerprint を再生成した。ホストで build plugin による型生成と Swift ビルド、新 enum・union・省略値を decode する。xcodebuild / Simulator / Swift build は実行していない。
- P3-RF2 は [INTEGRATION.md](INTEGRATION.md) の各パッケージ表にある実際の採用を実装する。特に CD の公開候補、timeout 状態、catalogue 即時 import、snapshot の marks と原子的 import、relay の再取得・300秒固定が残る。
- P3-16 はイベントの公開射影、ChangeLog sequence と Broker の一致、SecretStore、grant、実機 adapter、media の lease / blob 排他、sync / relay の hook を接続する。
- 実機 CD / MTP / mDNS / TLS、合成後の media I/O、履歴圧縮からの snapshot 回復とクライアントの相互運用はホストで検証する。
- 本 unit は旧 API / 保存値との互換処理を追加していない。optional 情報の欠落を成功した回復や空候補の取得完了と誤認しないよう、P3-RF2 の採用後に統合テストを行う。
