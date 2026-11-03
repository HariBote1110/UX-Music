# P3-05 歌詞サービスの統合報告

P3-RF更新済み。今回の変更・Red/Green・受入結果は [P3-RFレポート](../p3-rf/REPORT.md) を参照。以下の初回TDD出力は過去の記録として保持する。


P3-RFでP3-C2の受付基盤とRequestID規則を採用した。変更は担当packageと本書・P3-RFレポートに限定し、コミットは実行していない。

## 接続方法

`lyricsservice.New(Options{Repository, Clock, Jobs, Files, Tracks, Assets})` を使用する。4操作の引数と戻り値は既存の `application.LibraryService` の各メソッドと一致する。

- `Repository` は必須。寿命は呼出側で管理する。
- `Clock` は省略時 `time.Now`。テストでは固定時刻を注入する。
- `Jobs` は `AcceptInCommit(context.Context, jobs.AcceptRequest, jobs.CommitExtras)` と `Start(string, jobs.Runner)` の狭い interface。`*jobs.Service` を直接渡せる。受理後は Jobs 所有の context で実行する。
- `Files.Read(ctx, caller, kind, id)` は `upload` または `grant` を解決し、ファイル名と UTF-8 内容を返す。アップロードの所有者、用途、grant の期限と権限を実装側で検査する。呼出者のパスを渡さない。
- `Tracks` は任意。既定は呼出ごとの同一 Snapshot から `storage.Tracks` を読む。
- `Assets.Prepare(ctx, caller, asset, bytes)` は不変の本文を保存し、本物の principal に束縛した MediaLease を発行する。内容アドレスによる同一 asset の再準備を許容すること。`Assets` 未接続の export は `dependency_unavailable`。
- local の import は `storage.LocalIdentity` のホスト DeviceId を Job 所有者に使う。未保存なら `dependency_unavailable`、壊れた identity なら `internal_error`。

## 確定した動作

- 未知の TrackId は `not_found`。存在する曲の歌詞未登録は `revision: "0"`、`available: false`、`cues: []` の LyricsDocument。
- put は StringPatch の未指定・set・clear を区別する。expectedRevision は保存済み歌詞の revision と比較し、不一致には currentRevision を含む `revision_conflict` を返す。歌詞の更新 revision は成功する repository commit の revision。
- plain/LRC/SRT/VTT を検証する。既存 `internal/lyrics` にはパーサーが存在しないため、この package に実装した。既存の公開 `SanitizeFileName` はファイル名照合に再利用する。LRC は複数時刻タグ、metadata、offset に対応し、時刻順に並べる。字幕は時刻範囲と改行を扱う。
- `translation` は不透明な文字列として保持する。翻訳形式用の独自 schema や属性は作っていない。import の `.ja` 接尾辞を翻訳として認識する。
- import は mappings の順、次に grantIds の順に処理する。明示 mapping は TrackId を使用し、grant は legacy と同様にファイル stem／曲名と照合する。underscore の空白化とファイル名 sanitise を適用する。一意に照合できないファイルは `skipped` とし、理由を ApiError に載せる。
- 成功したファイルの JobItem status は契約 enum の `succeeded`（意味は applied）。読込・解析・指定 TrackId の失敗は `failed` と ApiError。itemId の連番から元の入力順を特定できる。
- 最大200ファイルを1 batch とする。同じ曲への変更は入力順に反映して1 entity にまとめる。歌詞、JobItemPage、JobDefinition、JobRecord、各 entity の ChangeLog、Receipt を同一 commit で確定する。Receipt の batch 番号により二重反映を防ぐ。
- 取消し前に確定した batch とその JobItems は残る。準備中の batch は破棄し、その未確定ファイルの JobItems は作らない。Job の running 状態と repository revision を commit の条件にするため、Cancel の commit が先なら歌詞だけが後から確定しない。
- put/export は entity、対応する ChangeLog、Receipt を1 commit に入れる。repository の revision 競合だけ fresh Snapshot から再試行する。再送は principal kind/device/generation・operation・RequestID に束縛する。同じ RequestID に異なる入力は `precondition_failed`。RequestID が空の場合は `invalid_request`。入力 hash の代用は廃止した。
- export は SHA-256 から `ast_` + 32桁の prefix を作り、Asset DTO を `storage.Assets` に保存する。本文の元の書式を保持し、本文がない既存文書は cues から描画する。本文と lease の保存・配信は Assets adapter が担う。lease の AssetId と ETag の一致を検査する。
- export の Receipt 有効期限は lease の期限。期限切れの download authority を24時間再送しない。

## P3-RFの受付更新

受付は `AcceptInCommit(ctx, AcceptRequest, CommitExtras)` で Job・JobDefinition・要求 Receipt を1回の commit に保存し、同じ Snapshot の revision を ExpectedRevision に渡す。競合時は新しい Snapshot から認可・入力・冪等性を再検査し、最大8回で `resource_busy`。成功後だけ `Start` する。Receipt は principal kind/device/generation・operation・RequestID と入力 hash に束縛し、同一入力の再送は JobDefinition と JobRecord から初回 queued 応答を復元する。異なる入力は `precondition_failed`、空の RequestID は `invalid_request`。歌詞の同期更新も競合再試行を8回に揃えた。export Receiptのlease期限は維持する。importの受付Receiptは期限なし。

## 契約との差分判断・依頼

- P1-01: 現在の ExportLyricsRequest には出力 format の項目がないため、保存された format を出力する。「指定形式への変換」が必要なら契約に format を追加する必要がある。未定義の query は追加していない。非ページ操作の cursor/limit/filter/sort は `invalid_request`。snapshotRevision は歌詞 document revision と比較する。
- P3-11/P3-16: FileReader の認可付き upload/grant 解決を接続する。grant は local のみ許可する。device が grantIds を指定すると `permission_denied`。
- media/P3-16: TextAssets adapter を接続する。既存 Asset schema は本文を保持せず descriptor のみなので、本文保管と principal に束縛した実際の300秒 lease 発行にこの追加 dependency が必要。架空のダウンロード URL は発行していない。
- P3-01: FileLocator を TrackId キーで提供する既存配置を使用する。曲名または locator の stem に一致する曲が複数あれば誤適用を避けて skip する。
- 本書は指定の progress パスに配置済み。追加 module、collection、schema の依頼はない。

## 初回実装時のTDD記録（P3-RFの検証は別レポート）

### Red

前回の実行でも Red は確認済み。再開時は部分実装が不完全だったため、残存テストで再確認した。

対象ファイル: `service_test.go`。再開時の残存実装: `service.go`、`import.go`、`formats.go`。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/lyricsservice -count=1 -race
```

出力（exit 1）:

```text
--- FAIL: TestLyricsLifecycle (10.03s)
    --- FAIL: TestLyricsLifecycle/formats (6.38s)
        service_test.go:204: internal_error: internal error
    --- FAIL: TestLyricsLifecycle/partial_import (1.84s)
        service_test.go:231: invalid_request: invalid request
    --- FAIL: TestLyricsLifecycle/batch_cancellation (1.81s)
        service_test.go:266: invalid_request: invalid request
FAIL
FAIL	ux-music-sidecar/internal/lyricsservice	10.492s
FAIL
```

有効な host identity を fixture に保存し、lease の DeviceId を修正した後も import の Red を確認した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/lyricsservice -run TestLyricsLifecycle/partial -count=1
```

```text
--- FAIL: TestLyricsLifecycle (0.37s)
    --- FAIL: TestLyricsLifecycle/partial_import (0.37s)
        service_test.go:231: invalid_request: invalid request
FAIL
FAIL	ux-music-sidecar/internal/lyricsservice	0.751s
FAIL
```

コミット案: `test: 歌詞4形式と翻訳・部分失敗・バッチ取消しの仕様を追加`

### Green

対象ファイル: `import.go`、`service_test.go`。local の Job owner に LocalIdentity を使い、契約に従う fixture を使用した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/lyricsservice -count=1
```

```text
ok  	ux-music-sidecar/internal/lyricsservice	3.548s
```

追加の回帰 Red: `service_test.go` に export Receipt の期限検証を追加した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/lyricsservice -run TestExportReceiptLifetime -count=1
```

```text
--- FAIL: TestExportReceiptLifetime (0.51s)
    service_test.go:421: receipt expiry 2026-11-04 00:00:00 +0000 UTC exceeds lease expiry 2026-11-03 00:05:00 +0000 UTC
FAIL
FAIL	ux-music-sidecar/internal/lyricsservice	0.919s
FAIL
```

`service.go` で export Receipt の期限を修正し、上記の package 全体テストを再実行した（exit 0）。

```text
ok  	ux-music-sidecar/internal/lyricsservice	5.127s
```

コミット案: `feat: 歌詞の永続化・一括取込Job・asset出力を実装`

### Refactor・受入検証

対象ファイル: `formats.go`、`service_test.go`、`formats_test.go`、本書。字幕の区切り用正規表現を事前コンパイルし、検証用 OpenAPI の読込を1回にまとめた。DTO の検証は各返却値に対して継続して実行する。実 repository、固定時計、Job 基盤を使い、時刻の期待値は time.Duration から計算する。原子性、Receipt 再送、競合再試行、grant の local 制約、翻訳の opaque 保存も検証する。

最終受入コマンド（exit 0）:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/lyricsservice -count=1 -race
```

```text
ok  	ux-music-sidecar/internal/lyricsservice	14.960s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/lyricsservice
```

出力なし（exit 0）。

コミット案: `refactor: 歌詞解析の正規表現と契約検証を整理`

## ホストでの検証・残るリスク

- 全 unit の生成完了後に指定の race テスト、vet とルート全体の build/test を再実行する。P3-RFでは指定5packageとcontracttest・全体buildを検証済み。Swiftとシミュレーターは未実行。
- P3-16 の composition に4メソッドを直接接続し、HTTP/bridge/Wails の envelope と errors、認可、イベントを検証する。
- 実 FileReader で grant の期限、device の upload 所有者、用途、巨大ファイルの上限、I/O 中の取消しを確認する。サービスは最大200ファイル分の本文を batch ごとに保持する。外部 Reader が context を無視すれば、その I/O の終了は待つが取消し後の batch は確定しない。
- 実 TextAssets で本文取得、SHA-256/ETag、300秒 lease、credential rotation/revoke、principal 束縛、再送と期限切れ後の再発行を確認する。準備後に repository commit が失敗すると未参照の不変 asset が残り得るため、adapter 側の cleanup 方針も確認する。
- JobItemPage を歌詞と同じ commit に含めるため、既存 jobs.Service と同じ保存配置を package 内で構築している。jobs の保存形式が変わる場合は同時更新が必要。公開 JobHandle.AppendItems の別 commit では取消しとの原子性を保てないため、この方法を採った。
- Job の進捗は耐久 Job.Progress に反映する。batch 更新自体では JobHandle.ReportProgress の通知を発行しない。歌詞の ChangeLog、最終 Job の jobs.Notifier 通知と、UI の再取得での反映を統合検証する。
- パーサーは基本的な LRC/SRT/VTT の検証・cue 化を実装する。WebVTT の全拡張構文や全ての独自 LRC タグを網羅するものではない。原文を保存するため、対応している入力の書式は export で保持する。
- process crash 後の Job 回復は jobs.Recover の既存仕様に従う（resumeCapability は none）。確定済み歌詞・JobItems は残るが、自動再開はしない。
