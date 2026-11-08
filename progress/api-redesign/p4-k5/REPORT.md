# P4-K5 報告

## K5-1：grantDroppedFiles（ドロップされたパスの grant 発行）

### 変更内容

- 契約（`api/openapi.yaml`）
  - `POST /v1/local/dropped-files`、`operationId: grantDroppedFiles`。transports は bridge・wails、scope は local、capability は `platform.gui`、`x-gui-only: true`、call class は `command`、deadline は 5000 ms。
  - 要求スキーマ `GrantDroppedFilesRequest { body: DroppedFiles }`。`DroppedFiles { paths: string[] }`（minItems 1、maxItems 200、必須）。
  - 応答は `GrantDroppedFilesResponse`（result は `FileSelection`、status は常に `selected`）。
  - 操作 ID の一覧に追加。`api/OVERRIDES.md` に add-operation の行を追加。
- 実装（`internal/platformservice/grants.go`）
  - `Service.GrantDroppedFiles` を追加。本人確認は `local`（selectLocalFiles と同じ）。
  - 検査は全件一括。絶対パスでない・空・NUL を含む・重複（Clean 後に比較）・件数 0 または 201 以上は `invalid_request`。存在しないパス（Stat 失敗）は `precondition_failed`。いずれの場合も grant を発行しない。
  - 種別は Stat で決める（ディレクトリは `directory`、それ以外は `file`）。Stat はシンボリックリンクを辿る。格納するパスは報告されたパスを Clean したもので、ダイアログの回答と同じ扱い。
  - grant の発行は `newGrants` に切り出し、ダイアログ（`SelectLocalFiles`）と共有した。有効期限は 12 時間、`selectedDirectory` はディレクトリのとき真。ダイアログの挙動は変えていない（既存テストが通る）。
  - 再実行の受領結果（`selections`）は selectLocalFiles と同じ仕組み。同じ要求 ID・同じ内容なら同じ grant を返し、内容が違えば `precondition_failed`。エラーでは受領結果を作らない。
- 配線
  - `internal/application/ports.go`：`PlatformService` に `GrantDroppedFiles` を追加。
  - `internal/application/facade.go`：経路 `grantDroppedFiles` を追加。
  - `internal/phase3adapters/ports.go`：`platformPort` の可用性と委譲を追加。
  - `internal/application/facade_test.go`：フェイクに委譲メソッドを追加。
  - `internal/contracttest/ledger_test.go`：`progress/api-redesign/p4-k5/new-operations.txt` を追加の一覧に加えた。
  - `progress/api-redesign/p4-k5/new-operations.txt`：`grantDroppedFiles`。
  - Wails は汎用の `Invoke` で受けるため、サーバーの経路表の変更は不要だった。bridge も汎用の dispatch を通る。`cmd/uxcore` の本体は変更していない。

### コミット

- `8fba1a3c` test: ドロップされたパスの grant 発行（grantDroppedFiles）の受入テストを追加（Red）
  - `internal/platformservice/dropped_files_test.go`（内部パッケージ。grant 数を `s.grants` で数えるため）
  - `cmd/uxcore/dropped_files_v2_test.go`
  - Red の記録：`progress/api-redesign/p4-k5/red-platformservice.txt`（ビルド失敗：`GrantDroppedFiles` と `api.DroppedFiles` が未定義）、`red-uxcore.txt`（`not_found` の応答）
- `845064f1` feat: ドロップされたパスの grant を発行する grantDroppedFiles を追加（契約・生成物・実装）

### テスト結果（末尾の出力）

- `go test -count=1 ./internal/platformservice -run DroppedFiles`：全件 PASS（`ok ux-music-sidecar/internal/platformservice 0.413s`）。
- `go vet ./cmd/... ./internal/... ./server`：終了コード 0（出力はリンカの警告のみ）。
- `go test -count=1 -race ./cmd/uxcore ./internal/platformservice`：終了コード 0。
  - `ok  ux-music-sidecar/cmd/uxcore  141.773s`
  - `ok  ux-music-sidecar/internal/platformservice  4.760s`
- `go test -count=1 ./internal/...`：`internal/playback` の `TestQueueReplaceLarge` のみ失敗（既知の負荷依存）。単独で再実行すると成功（`ok ux-music-sidecar/internal/playback 0.865s`）。`internal/contracttest` は `ok ... 345.546s`（台帳テストを含む）。
- `go test -count=1 ./server -run 'APIRuntime|Platform|Grant|Wails'`：終了コード 0（`ok ux-music-sidecar/server 3.414s`）。
- `go test -C tools/apigen -count=1 ./...`：終了コード 0（`ok ux-music/tools/apigen 10.476s`）。
- 生成器を 2 回実行：2 回目で追跡対象ファイルに差分なし（ハッシュの md5 で確認）。
- `bash cmd/uxcore/ctest_v2/run.sh`：終了コード 0。末尾は `C harness: N=1200 accepted=72 completed=72 rejected=1128; holder/clock/FFT/dialog-accept/dialog-cancel/cancel/late-result/exactly-once/barrier OK`。

### 生成物の変更（クライアントが従うこと）

- Go（`api/generated/go/types.gen.go`）：`DroppedFiles{Paths []string}`、`GrantDroppedFilesRequest{Body DroppedFiles}`、`GrantDroppedFilesResponse`。
- bridge の入力は `{"body":{"paths":["/abs/a.flac","/abs/album"]}}`。要求 ID は操作ごとに一意にすること（同じ ID の再利用は受領結果の再生になる）。
- TypeScript（`api/generated/ts/operations.ts`、`schema.d.ts`）：`grantDroppedFiles` を追加。Wails は `Invoke` に同じ JSON を渡す。
- Swift（`api/generated/swift/...`）：`Operations.swift` と各 `openapi.yaml` を更新。`FixtureTests.swift` はハッシュのみ変更。
- C（`api/generated/c/uxm_abi.h`、`layout.golden.json`）：ハッシュのみ変更。C 構造体は変更なし。
- 生成物のヘッダー行の SHA-256 は、spec の変更に伴い変わった（`da39a24d…`）。

### ホストで確認すること

- Mac：ドロップされたパスを上記の入力で `uxm_invoke`（ABI）に渡し、応答の `grants[].grantId` を使う操作（ライブラリのルート設定など）が成功すること。ドロップ後に `status` が `selected` で返ること。
- Mac・Wails：`platform.gui` の capability が出ている環境でのみ呼べること。ドロップ先が存在しないとき（移動済み）は `precondition_failed` になること。
- シンボリックリンクの扱い：リンク先がディレクトリならそのリンクは `directory` の grant になる。壊れたリンクは `precondition_failed`。
- Mac の既存 `FileSelection.swift` は grant を発行しないため、ドロップ経路は新しい操作へ移す必要がある（K5 の後続項目で扱う）。

## K5-2：normaliseAudio の grant 入力・profile 省略・音割れ防止・項目の出所

### 変更内容

- 契約（`api/openapi.yaml`）
  - `NormalisationCreate`：`trackIds` を必須から外し、`grantIds`（maxItems 5000）を足した。どちらか一方だけを空でなく渡す（違えば `invalid_request`、説明文に記載）。`profile` は任意。`preventClipping`（boolean、任意）を足した。必須は `backup`・`outputMode`・`preserveRelativeHierarchy`。
  - `NormalisationItemResult`：`trackId` を任意にし、`grantId`・`sourcePath`・`outputPath` を足した。`kind`・`gainDb`・`sourcePath`・`outputPath` が必須。`trackId` と `grantId` のどちらか一方を持つ（説明文に記載）。
  - 既存の共有 fixture `union-JobItemResult-0.json` を新しい必須項目に合わせた（TS 側 `fixtures.ts` も同じ）。
- 実装（`internal/loudnessjobs`）
  - `grants.go`（新規）：`target`（track または grant の項目）、`grantTargets`（grant の展開）、`expandFolder`（旧 `SelectFolderForNormalize` の規則：再帰、ドットで始まる名前を飛ばす、mp3・flac・wav・m4a・ogg（大文字小文字は無視）、パス順）、`commonParent`（Mac の `NormalizeBasePath.common` の移植）、`clippingSafeGain`（Mac の移植）。
  - `service.go`：`NormaliseAudio` は trackIds/grantIds の排他を検査し、overwrite と profile の併用を `invalid_request` にする。grant の展開は受付時に行い、空のフォルダは「precondition_failed の項目 1 件」にする（要求は拒否しない）。`accept` の重複検査は項目のキー（track の id、grant の解決後パス）で行う。`KeptFormatEncoder` を任意インターフェースとして追加（既存の `Encoder` は変えていない）。
  - `files.go`：`prepare` が grant の項目を扱う。profile 省略時は `outputExtension`（元の拡張子。separate の m4a/mp4 は flac）で符号化する。`preventClipping` は可逆出力（profile の flac/wav/alac、または profile 省略で .flac/.wav）のとき、`truePeakDbtp` を Analyser で測って gain を抑える。grant の項目は Track を読まず、測定は Analyser で行う（キャッシュなし）。
  - `adapters.go`：`FFmpegAdapter.EncodeKeptFormat` と `keptFormatArguments`（旧 `pkg/normalize` の codec・添付画像の規則をそのまま移植。ffmpeg のログ抑制の引数は `encodingArguments` と揃えた）。
  - `runner.go`：項目は `target` 単位で処理する。grant の項目は Track・asset・FileLocator を更新しない。separate + preserveRelativeHierarchy の grant の相対パスは共通の親フォルダから取る（ジョブ全体で一度計算）。ライブラリの曲は今までどおり `hierarchy`。失敗した normalise の項目も `grantId`／`trackId`・`sourcePath`・`outputPath` を持つ（`gainDb` は失敗時点の値、通常は 0）。`contentType` は拡張子から決める。
- 変更していないもの：旧 `pkg/normalize`・`server/app_normalize.go`、進捗・キャンセル・バッチ・最終状態の決め方。

### 判断したこと（brief に無かった点）

- 同じファイルが二つの grant（または、directory の展開と file の grant）で指定されたら `invalid_request`（同じファイルを二度書かないため）。
- `outputPath` は、書き込み先が決まる前に失敗した項目では `sourcePath` を入れる。overwrite のときも `sourcePath` と同じ値にする。
- 展開は要求の中（受付時）で行うため、大きなフォルダは要求の期限（5000 ms）に効く可能性がある。K5-3 の測定キャッシュと一緒に見直す。
- `preventClipping` を true にしたとき、Analyser が無ければ出力形式にかかわらず `dependency_unavailable`（lossy 出力では測らないが、受付時に要求を弾く）。
- 旧テストの `normal("overwrite", …)` は profile を渡していたが、新しい規則では invalid のため profile を外した。`setup` の符号化器は `keptFormatEncoder`（`encoderFunc` を包み、`EncodeKeptFormat` を足したもの）。既存の検査内容は変えていない。

### コミット

- `c2f80643` test: normalise の grant 入力・profile 省略・音割れ防止・フォルダ構成の受入テストを追加（Red）
  - Red の記録：`progress/api-redesign/p4-k5/red-normalise.txt`（ビルド失敗：`GrantIds`・`PreventClipping`・項目の新フィールドが未定義）
- `0bd21f0c` feat: normaliseAudio を grant 入力・profile 省略・音割れ防止・項目の出所つきに拡張（契約・生成物・実装・fixture）
- `bfaa3e50` test: normalise の受入テストを新しい契約（ポインタ型・要求 ID・解決後のパス）に合わせる
  - 赤の後に入れた修正。ポインタ型への書き換え、同じ要求 ID の再利用（受付の冪等性で弾かれる）の回避、解決後パスとの比較。

### テスト結果（末尾の出力）

- `go vet ./internal/... ./server ./cmd/...`：終了コード 0（リンカの重複ライブラリ警告のみ）。
- `go test -count=1 -race ./internal/loudnessjobs`：`ok  ux-music-sidecar/internal/loudnessjobs  62.625s`
- `go test -count=1 ./internal/... ./api/fixtures`：`internal/contracttest ok 349.642s`、`internal/loudnessjobs ok 20.563s`、`api/fixtures ok 0.359s`。`internal/playback` の `TestQueueReplaceLarge` だけが負荷で失敗（100000 件の置換が 5.57 s）。単独で再実行すると成功（`ok ux-music-sidecar/internal/playback 0.851s`）。
- `go test -count=1 ./api/fixtures`：`ok ux-music-sidecar/api/fixtures`（`0.359s`）
- `go test -count=1 ./server -run 'APIRuntime|Normal|Loudness'`：`ok ux-music-sidecar/server  5.188s`
- `go test -C tools/apigen -count=1 ./...`：`ok ux-music/tools/apigen  9.417s`
- 生成器を 2 回実行：2 回目で追跡対象ファイル（md5）に差分なし。
- 追加の受入テスト（`normalise_grants_test.go`）：grant の二件（形式を保つ）、フォルダの展開（隠しファイル・対象外拡張子を飛ばし、パス順、空の grant は失敗項目）、排他・重複・overwrite+profile の `invalid_request`、legacy 引数（flac・wav・mp3・m4a・mp4・ogg、添付画像、負の gain）、m4a→flac（separate）と m4a 維持（overwrite）、音割れ防止（可逆のみ）、共通の親フォルダ。

### 生成物の変更（クライアントが従うこと）

- Go（`api/generated/go/types.gen.go`）
  - `NormalisationCreate`：`TrackIds *[]TrackId`、`GrantIds *[]GrantId`、`Profile *DiscEncoding`、`PreventClipping *bool`。`trackIds` と `profile` は省略できる。
  - `NormalisationItemResult`：`TrackId *TrackId`（省略可）、`GrantId *GrantId`、`SourcePath string`、`OutputPath string`。
- TypeScript（`api/generated/ts/schema.d.ts`）：`NormalisationCreate` の `trackIds`・`grantIds`・`profile` は任意。`NormalisationItemResult` は `trackId` か `grantId` のどちらか一方。
- Swift（`api/generated/swift/...`）：同じ変更。Swift クライアントは `grantIds` を渡し、`profile` を省略できる。`FixtureTests.swift` に `p4K5*` の三件を追加。
- 追加した fixture：`api/fixtures/p4-k5-normalisation-create.json`、`p4-k5-normalisation-item-grant.json`、`p4-k5-normalisation-item-track.json`。
- 生成物のヘッダー（SHA-256）は spec の変更に伴い変わった。

### ホストで確認すること

- Mac・Wails：overwrite の要求に `profile` を付けると `invalid_request` になること。profile を省いたとき、ファイルが元の形式（flac は flac、mp3 は mp3）で書かれること。
- Mac：separate で m4a を渡すと `.flac` が出来ること。preventClipping を true にして flac 出力の最大ピークが 0 dBTP 以下になること（Analyser の true peak と、実際に書き出した音の比較）。
- 項目の結果で `trackId`／`grantId` のどちらか一方と `sourcePath`・`outputPath` が入ること（失敗した項目を含む）。
- 大きなフォルダ（数千ファイル）を grant で渡したときの要求時間（5000 ms の期限）。K5-3 で測定キャッシュと一緒に確認する。

## K5-3：previewNormalisation・測定の再利用・フォルダ grant の実行時展開

### 変更内容

- 契約（`api/openapi.yaml`）
  - `POST /v1/local/normalisation-previews`、`operationId: previewNormalisation`。transports は bridge・wails、scope は local、call class は job、deadline は 5000 ms。要求は `PreviewNormalisationRequest { body: NormalisationCreate }`（normaliseAudio と同じ schema・同じ検査）。応答の envelope は normaliseAudio と同じ形（`x-response-schema: Job`）。
  - `NormalisationPreviewResult { kind, itemsRef }` を JobResult の union に、`NormalisationPreviewItemResult` を JobItemResult の union に追加。項目は `trackId` か `grantId` のどちらか一方、`sourcePath`・`outputPath`・`plannedGainDb`・`appliedGainDb`・`clips`・`reencodesLossy` が必須、`measuredValue`・`truePeakDbtp` は任意。
  - x-internal の `LoudnessMeasurementCacheRecord { value, algorithmVersion }` を追加（クライアントには出ない）。
  - `api/OVERRIDES.md` に add-operation の行を追加（brief の対象一覧に無かったが、K5-1 と同じく操作の追加記録として必要と判断した）。
- 保存（`internal/storage/layout.go`）
  - 新 collection `loudnessMeasurementCache`（キー `<ファイル内容の sha256>:<metric>`、値 `LoudnessMeasurementCacheRecord`）。`Schemas` に登録。
- 実装（`internal/loudnessjobs`）
  - `files.go`：`prepare` を `plan`（測定・gain・音割れ防止・出力先。書き込みなし）と、従来どおりの apply（temp 作成・符号化・置換）に分けた。preview と normalise は `plan` を共有する。`secureDestination` に `create` を足し、計画時はフォルダを作らず、存在する祖先を解決する。`outputCodec`・`lossyCodec` を追加。
  - `measure`：読み順は Track.loudness（ハッシュ一致、track のみ）→ キャッシュ（algorithmVersion 一致）→ Analyser。新しい測定は `p.fresh` に入り、commit のとき一つずつキャッシュへ書く。analyseLoudness は従来どおり毎回測り、同じ仕組みでキャッシュも埋める。正常に書き出した後の値はキャッシュしない（新しいファイルは測り直す）。
  - `service.go`：`normalisationPlan` で normaliseAudio と preview の検査を共有。`jobPlan` で job の内容を受け渡す。受付は grant の解決と種別（file・directory）だけを見る（`checkGrants`）。同じ grant id の重複は従来どおり受付で invalid_request。
  - `grants.go`：`expandGrants` を runner の `Run` の先頭に移した。展開の規則（再帰・ドット名を飛ばす・拡張子・パス順）は変えていない。`walkDirectory` は変数にした（テストが歩行回数を数えるため）。
  - `runner.go`：`preview` の結果（`NormalisationPreviewItemResult`）を出す。項目の失敗時も identity を残す。cache の書き込みを commit に含める（同じ key は一度だけ）。
- 配線：`internal/application/ports.go`・`facade.go`・`facade_test.go`（fake）、`internal/phase3adapters/ports.go`（可用性と委譲）、`progress/api-redesign/p4-k5/new-operations.txt`（台帳）。
- fixture：`p4-k5-normalisation-preview-result.json`・`p4-k5-normalisation-preview-item.json`（Go で生成）。manifest・`tools/apigen/main.go`・`FixtureTests.swift`・`fixtures.ts` に登録。union 網羅のため `union-JobResult-23.json`・`union-JobItemResult-12.json` を末尾に追加（既存の番号は変えていない）。`api/fixtures/roundtrip_test.go` に二つの model を追加。

### 判断したこと（brief に無かった点）

- **進捗の総数**：loudness の runner には進捗の payload 種別が無く、Job の進捗は自分の commit でしか書けない。そこで総数（`itemsTotal`）は各バッチの commit に入れた。総数は Run の先頭で展開した後に決まるので、最初のバッチの commit から入る。最終状態でも残ることを `TestDirectoryGrantExpandsInRun` で確認した。
- **重複ファイル**：同じファイルを二つの grant（またはフォルダと file）で指定したとき、受付では弾けなくなった。該当する後ろの項目を `invalid_request` で失敗させる（同じファイルを二度書かない）。K5-2 の `samePath` の受付テストは、この実行時の振る舞いを確かめるテストに移した。
- **grant の二度の解決**：受付で解決し、Run でもう一度解決する。Run で解決できなければ、その grant の項目を失敗させる（要求全体は拒否しない）。grant の有効期限（12 時間）を過ぎた後に実行された場合がこれに当たる。
- **truePeak の扱い**：preview は truePeak を常に測る。測れなかったとき、normaliseAudio で音割れ防止に必要（可逆出力かつ preventClipping）なら項目は失敗（apply と同じ）。必要でなければ `truePeakDbtp` を省き、`clips` は false にする。
- **analyseLoudness**：従来どおり毎回測る（Track.loudness も読まない）。測った値はキャッシュに書くだけ。
- **失敗項目の値**：gain は 0、`clips` は false。`outputPath` は normaliseAudio と同じ規則（計画できていれば予定の出力先、なければ sourcePath）。
- **キャッシュの書き込み**：項目が後で失敗しても、測定値は元の内容のハッシュに対する正しい値なので書く。
- **テストの修正**：`preview_test.go` の grant 名を `out`→`grant` に直した（`grantRequest` の既定名に合わせた）。この修正は feat のコミット（`09825aba`）に含まれる（テストの初回コミットの後に直したため）。
- **x-response-schema**：最初は PreviewNormalisationResponse にしたため、応答検証で internal_error になった（`TestRegisteredOperations` が検出）。`Job` に直し、別コミット（`a8658b37`）にした。

### コミット

- `4f54ee3f` test: previewNormalisation・測定キャッシュ・フォルダ grant の実行時展開の受入テストを追加（Red。記録：`progress/api-redesign/p4-k5/red-preview.txt`、ビルド失敗）
- `09825aba` feat: previewNormalisation・測定キャッシュ・フォルダ grant の実行時展開を実装（契約・生成物・保存・実装・fixture）
- `a8658b37` fix: previewNormalisation の x-response-schema を Job に合わせる（契約・生成物）
- 本報告の docs コミット（この追記）

### テスト結果（末尾の出力）

- 追加のテスト（`preview_test.go`）：ソース形式（flac・wav・mp3・m4a）×モード（overwrite・separate）の表、profile 付きの二件、preview と normalise の一致（gain と出力先）、ファイルを書かないこと（フォルダの構造まで比較）、キャッシュ（二回目はゼロ、内容が変われば二件）、analyse 後の preview（ゼロ）、フォルダの実行時展開（受付で歩かない、進捗の総数）、存在しないフォルダ（受付は通り、項目が precondition_failed）、不正な body（normaliseAudio と同じ invalid_request）、失敗項目の identity、明示 gain（measuredValue は無い）、同じファイルの二重指定（実行時の invalid_request）。
- `go vet ./internal/... ./server ./cmd/...`：警告はリンカの重複ライブラリのみ（終了コード 0）。
- `go test -count=1 -race ./internal/loudnessjobs`：`ok  ux-music-sidecar/internal/loudnessjobs  103.974s`
- `go test -count=1 ./internal/...  ./api/fixtures`：`internal/contracttest ok 351.247s`、`internal/loudnessjobs ok 37.522s`、`internal/phase3adapters ok 30.445s`、`internal/platformservice ok`、`api/fixtures ok 0.695s`。`internal/application` は最初の実行で `TestRegisteredOperations` が失敗（x-response-schema の件）。a8658b37 の後に単独で再実行して成功（`ok ux-music-sidecar/internal/application 2.351s`）。`internal/playback` は今回は負荷による失敗は出なかった。
- `go test -count=1 ./server -run 'APIRuntime|Normal|Loudness'`：`ok ux-music-sidecar/server 5.126s`
- `go test -C tools/apigen -count=1 ./...`：`ok ux-music/tools/apigen 9.925s`（契約の網羅検査を含む）
- `go test -count=1 -race ./cmd/uxcore`：`ok ux-music-sidecar/cmd/uxcore 141.294s`
- 生成器を 2 回実行：二回目で差分なし（生成物のヘッダーの SHA-256 が一致）。
- `gofmt -l`：今回の変更範囲は整形済み。`internal/lyrics`・`internal/wailsapi`・`server` の一部に既存の未整形ファイルがあるが、今回の変更には含まれない。

### 生成物の変更（クライアントが従うこと）

- Go（`api/generated/go/types.gen.go`）
  - `PreviewNormalisationRequest{Body NormalisationCreate}`、`PreviewNormalisationResponse`（envelope、result は Job）。
  - `NormalisationPreviewResult{Kind, ItemsRef PageRef}`。
  - `NormalisationPreviewItemResult{Kind, TrackId *TrackId, GrantId *GrantId, SourcePath, OutputPath string, MeasuredValue *float64, TruePeakDbtp *float64, PlannedGainDb, AppliedGainDb float64, Clips, ReencodesLossy bool}`。
  - JobResult・JobItemResult の union に上記を追加。
  - `LoudnessMeasurementCacheRecord` は x-internal（クライアントは使わない）。
- TypeScript（`api/generated/ts/operations.ts`、`schema.d.ts`）：`previewNormalisation` を追加。入力は `normaliseAudio` と同じ JSON（`{"body": {...}}`）。
- Swift（`api/generated/swift/...`）：`Operations.swift`、各 `openapi.yaml` を更新。`FixtureTests.swift` に preview 結果・項目の二件を追加。
- 要求 ID は操作ごとに一意にすること（同じ ID で別内容は precondition_failed）。

### ホストで確認すること

- Mac：preview の結果と normalise の実際の出力を比べ、`appliedGainDb` と書き出した音量が一致すること（特に音割れ防止の有無）。
- Mac：`clips` の判定が旧 `clips` の計算と一致すること。`reencodesLossy` は mp3 と aac（overwrite のとき）が真になること（Mac は mp3 だけを警告していた）。
- Mac：目標値を変えて preview をやり直したとき、ffmpeg が走らずにすぐ返ること（キャッシュの効果）。
- Mac・Wails：大きなフォルダ（数千ファイル）を grant で渡したとき、受付が 5000 ms 内に返ること（展開は Run に移した）。進捗の総数が途中から見えること。
- 同じファイルを二つの grant で指定したとき、後ろの項目が invalid_request で失敗すること。
- grant の期限が切れた後に実行されたとき、その項目が失敗し、要求全体は受け付けられていること。
- キャッシュの取り扱い：Track の asset が更新されても、キャッシュは内容のハッシュで引くので古い値を返さないこと。

## K5-4：normaliseAudio・previewNormalisation の trackIds と grantIds の同時指定

### 変更内容

- 契約（`api/openapi.yaml`）：`NormalisationCreate` の説明文だけを変えた（スキーマ構造は変更なし）。trackIds・grantIds のどちらか少なくとも一方を要求する（両方可）。両方とも空、または両方省略は `invalid_request`。両者の合計は 5000 件まで。項目の順は trackIds の順、続いて grant の順。曲と grant、二つの grant、フォルダと file のいずれでも同じファイルを指すなら、後ろの項目は `invalid_request` で失敗する。separate + preserveRelativeHierarchy は、曲はライブラリの root、grant の項目は grant 項目の共通の親フォルダを基準にする。
- 実装（`internal/loudnessjobs`）
  - `service.go`：`normalisationPlan` の排他検査を外し、「どちらも空」と「合計 5000 超」を `invalid_request` にする（`itemCount`）。trackIds・grantIds を別々に計画に入れる。grant の重複検査と `checkGrants` は grant があるときだけ行う。
  - `runner.go`：`Run` は曲の項目を残し、展開した grant の項目を後ろに足す（従来は grant の項目で曲の項目を置き換えていた）。
  - `grants.go`：`expandGrants` は曲のファイルの実パス（`trackFiles`：FileLocator を読んで EvalSymlinks）を初期の既出集合に入れる。重複の比較は `filepath.Clean` から実パス（解決できないときは Clean）に変えた。展開の規則（再帰・ドット名・拡張子・パス順）は変えていない。
- 生成物：`api/generated/**` は再生成（説明文と SHA-256 ヘッダーだけが変わった）。スキーマ構造は不変。

### テストの変更（Red）

- `TestNormaliseRequestValidation`（normalise）：「both」（trackIds と grantIds の同時指定）を invalid の一覧から外した（新しい規則では有効）。代わりに「両方とも空」（`emptyBoth`）と「合計 5001 件」（`tooMany`、曲 3000 件と grant 2001 件）を invalid の一覧に入れた。「neither」「duplicate」「overwriteProfile」はそのまま。
- `TestPreviewRequestValidation`（preview）：同じく「both」を外し、「tooMany」を足した。
- 新規 `TestNormaliseMixedTracksAndGrants`：曲一件と grant 二件（file 一件、directory 一件）を同時に渡し、順序（曲、file、directory の展開）・項目の identity・書き出し先・ライブラリの原本が変わらないことを確かめる。
- 新規 `TestNormaliseTrackFileAlsoInGrantFailsItem`：曲のファイルを symlink 経由の grant で指す。曲の項目は成功、grant の項目は `invalid_request` で失敗（実パスの比較を確かめる）。
- 新規 `TestPreviewMixedTracksAndGrants`：preview で曲と grant を同時に計画し、順序と identity を確かめる。出力先に何も書かれないことも確かめる。

### コミット

- `ea8e7db6` test: 追跡曲と grant の同時指定・件数上限・曲と grant の同一ファイルの受入テストを追加（Red。記録：`progress/api-redesign/p4-k5/red-k5-4.txt`。失敗したのは新規の三件 `TestNormaliseMixedTracksAndGrants`・`TestNormaliseTrackFileAlsoInGrantFailsItem`・`TestPreviewMixedTracksAndGrants`。検証系の二件は、無効な要求が無効のままなので Red でも通る）
- `d7aae1c0` feat: normaliseAudio と previewNormalisation で追跡曲と grant を同一要求に指定できるようにする（説明文・実装・生成物）
- 本 docs コミット（この追記）

### テスト結果（末尾の出力）

- 受入の新規・変更テスト（Green 後）：`ok  ux-music-sidecar/internal/loudnessjobs` 内の `TestNormaliseRequestValidation`・`TestNormaliseMixedTracksAndGrants`・`TestNormaliseTrackFileAlsoInGrantFailsItem`・`TestPreviewRequestValidation`・`TestPreviewMixedTracksAndGrants` は全て PASS。
- `go vet ./internal/loudnessjobs`：終了コード 0（出力なし）。
- `go test -count=1 -race ./internal/loudnessjobs`：`ok  ux-music-sidecar/internal/loudnessjobs  113.664s`
- `go test -count=1 ./internal/... ./api/fixtures`：終了コード 0 の run ではないが、失敗は `internal/playback` の `TestQueueReplaceLarge`（`100000 entry replace: 5.624108541s`、負荷による既知の失敗）のみ。その他は全て `ok`。`internal/contracttest ok 357.069s`、`internal/loudnessjobs ok 44.470s`、`internal/application ok 2.413s`、`internal/phase3adapters ok 30.289s`、`api/fixtures ok 0.548s`。`TestQueueReplaceLarge` を単独で実行すると `ok ux-music-sidecar/internal/playback 0.875s`。
- `go test -C tools/apigen -count=1 ./...`：`ok  ux-music/tools/apigen  11.721s`
- 生成器を 2 回実行：二回目で `api/generated/**` と `api/openapi.yaml` の md5 に差分なし。
- `gofmt -l internal/loudnessjobs`：出力なし。

### 生成物の変更（クライアントが従うこと）

- 構造は変わらない。`NormalisationCreate` の説明文（`trackIds`・`grantIds` の規則）だけが変わった。Go の `TrackIds` と `GrantIds` はどちらも省略できる（K5-2 から変更なし）。
- 両方を同じ要求に入れてよい。項目の順は曲、続いて grant。
- Swift・TypeScript・Wails のクライアントは、排他だった制約を外せる。同じファイルを二重に指定すると後ろの項目が `invalid_request` で失敗するので、クライアントは重複を避けること。

### ホストで確認すること

- Mac・Wails：曲と grant を同時に渡し、結果の項目が「曲（trackIds 順）、続いて grant（grant 順）」になること。
- Mac・Wails：曲のファイルを grant として渡すと、その grant の項目だけが `invalid_request` で失敗し、曲の項目は成功すること。
- 件数上限：合計 5000 件（曲と grant の合計）を超えると `invalid_request` になること。
- preview：同じ要求を preview しても何も書かれないこと。
