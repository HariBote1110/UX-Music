# P3-11 platform サービスの引継ぎ

## 構築とポート

`platformservice.New(Options{Repository, LibraryRoots, AppDataDirs, Clock, Random, Headless, Dialogs, Dependencies, Runtime, Playback, Visualisation, Instance, Shutdown})` は `*Service` を返す。同じプロセスでは一つの Service を全 transport と grant 利用側で共有する。

- `Repository`: 共通の `repository.Repository`。diagnostics の曲数、instance の revision、shutdown の Receipt に使用する。寿命は bootstrap が管理する。
- `Clock`: `func() time.Time`。既定は `time.Now`。注入側で並行アクセスに対応させる。
- `Random`: `io.Reader`。既定は `crypto/rand.Reader`。サービス内の mutex で直列化する。
- `Dialogs`: `Select(context.Context, api.FileSelectionRequest) ([]string, error)`。空のパス一覧がユーザー取消しを表す。context の取消しに応答すること。
- `Dependencies`: `Probe(context.Context, string) (DependencyInfo, error)`。既定は `ExecDependencyProbe`。PATH 検索と最大2秒の version 照会を行う。
- `Runtime`: `Sample(context.Context) (RuntimeSample, error)`。既定の `GoRuntimeStats` は `runtime.ReadMemStats` と goroutine 数を返す。RSS と CPU は取得可能な実装を別途注入する。
- `Playback`: `PlaybackGainDiagnostics(context.Context, application.Caller) (PlaybackSample, error)`。`*loudnessjobs.Service` を直接渡せることをテストで型検査する。
- `Visualisation`: `Frame(context.Context, application.Caller, api.GetVisualisationRequest) (api.VisualisationFrame, error)`。プロセス内の現在値を返す。
- `Instance`: `Status(context.Context) (api.LocalInstanceStatus, error)`。repositoryRevision はサービスが snapshot から設定する。
- `Shutdown`: 後述の `ShutdownController`。

公開メソッドはすべて `ctx, application.Caller, api.<Operation>Request` を受け、生成 DTO と error を返す。

| メソッド | 結果 | 接続先 |
|---|---|---|
| `SelectLocalFiles` | `FileSelection` | 既存 PlatformService の該当メソッド |
| `ShutdownLocalInstance` | `MutationReceipt` | 既存 PlatformService の該当メソッド |
| `GetDependencies` | `DependencyStatus` | P3-16 が port を追加 |
| `GetDiagnostics` | `DiagnosticSnapshot` | P3-16 が port を追加 |
| `GetVisualisation` | `VisualisationFrame` | P3-16 が port を追加 |
| `GetLocalInstanceStatus` | `LocalInstanceStatus` | P3-16 が port を追加 |

既存 PlatformService には MTP/CD のメソッドもあるため、この型単体は port 全体を実装しない。全6操作は local principal のみ許可し、非 local は `permission_denied`。registry の bridge/Wails 制限と scope 検査は入口側が行う。visualisation と file selection は headless で `capability_unavailable`。

## grant と各利用側

```go
ResolveGrant(ctx context.Context, caller application.Caller, id api.GrantId) (paths []string, kind api.FileGrantKind, err error)
ContainsPath(id api.GrantId, path string) bool
```

`libraryjobs.GrantResolver`、`librarymetadata.GrantResolver`、`loudnessjobs.GrantResolver` への適合を外部 package テストで確認する。各 `Options.Grants` に同じ Service を渡す。

- grant は local file selection と内部 IssueGrant が同じ store に発行する。選択した各パスに一つ、24バイト乱数の `grant_` ID を発行する。file/files は `file`、folder は `directory`。
- 格納するパスは絶対・clean 済み。所有者は principal kind と device ID。credential generation は grant 所有権には含めず、要求の冪等キーには含める。
- 期限は発行時刻の12時間後。境界時刻から期限切れとする。
- 未知 ID と所有者不一致は `not_found`。所有者からの期限切れ参照は `precondition_failed`。返却 slice はコピーする。
- grant と selection の再送記録はプロセス内だけに保持する。再起動で消失し、shutdown 受理時に全件失効する。repository の entity、collection は追加しない。
- `ContainsPath` は存続中の grant に対し、絶対パスの clean、`EvalSymlinks`、相対パスによる境界検査を行う。directory の外への `..`、外向き symlink、同じ接頭辞だけの別ディレクトリを拒否する。実在しないパスは false。
- `ContainsPath` は Caller を受けない補助関数なので、認可には先に `ResolveGrant` が必要。ファイルを開く瞬間の競合までは防がない。出力を作る利用側は `os.Root` 等で I/O 時にも境界を保つこと。
- libraryjobs は操作に必要な kind を検査する。librarymetadata は artwork 等の file grant を解決する。loudnessjobs は separate 出力に1パスの directory grant を要求する。用途別の制限は本決定の grant モデルにないため、kind と操作の適合は利用側が担う。
- librarycatalog の既存 `Options.ResolveGrant` は単一 string を返す別シグネチャ。P3-16 でこのメソッドを呼ぶ closure を渡し、`directory` かつ1パスを検査して返す。lyricsservice の FileReader にも同様に認可済み解決を接続する。

select の RequestID は必須。同じ principal kind/device/generation・operation・RequestID と同じ入力は保存済み結果を返す。異なる入力は `precondition_failed`。完了した取消しも再送可能。ダイアログは同時に一つだけで、別要求は `resource_busy`。最大5分、要求で短縮でき、親 context の取消しにも応答する。context を無視する presenter が残る場合は、戻るまで排他を保つ。shutdown 後に到着した選択結果から grant は発行しない。

## P3-RF2b GrantIssuer と P3-09 / P3-10 の切替先

```go
type GrantIssuer interface {
    IssueGrant(ctx context.Context, kind api.FileGrantKind, path string) (api.FileGrant, error)
}
```

`*platformservice.Service` が実装する。P3-16 は MTP download と CD rip / artwork の旧 IssueFileGrant adapter をこの正式な署名へ切り替える。複数ファイルは各パスに一回ずつ発行し、返却 FileGrant.GrantId を使う。P3-09 / P3-10 は今回の編集範囲外。

- `Options.LibraryRoots` はプラットフォームが把握するライブラリルート、`AppDataDirs` はアプリデータディレクトリ。起動時に双方を注入し、slice は New でコピーする。未設定ではすべて拒否する。公開要求から許可ルートを受け取らない。
- kind は file / directory。絶対パス、clean 後の字句境界と symlink 解決後の境界を両方検証する。許可外・外向き／dangling symlink は permission_denied。まだ存在しない出力は最寄りの既存祖先を解決して検査する。ルート自体は存在する必要がある。
- 署名に Caller がないため発行所有者は local / 空 DeviceID。P3-09 / P3-10 は local principal で後続 import を行う。任意 device Caller 用の所有者委譲はこの署名では表現できないため、将来必要なら契約を追補する。
- selection と同じ12時間の期限、乱数、mutex、shutdown 失効を使用する。内部APIなので RequestID を捏造せず、呼出しごとに発行する。公開 mutation の Receipt 規則は変更しない。grant の公開 DTO にパスは入れない。
- ResolveGrant の認可と ContainsPath の境界検査を引き続き使う。発行後・I/O 前のファイル差替えは防げないため、利用側は os.Root 等で書込み時にも境界を維持する。

## shutdown と P3-16 の責務

```go
type ShutdownController interface { Drain(context.Context) error }
```

P3-16 は、新規受付停止、Jobs の完了待ちまたは中断、runtime 終了、instance lock 解放を行う実装を注入する。Drain はプロセスを直接 exit させずに戻ること。transport の成功応答配送と callback barrier を終えてから、bootstrap がプロセス終了を行う。

最初の要求は snapshot の revision と RequestID を検査し、Receipt だけを1回の成功 Commit で保存してから Drain を呼ぶ。業務 entity の変更がないため Entities と ChangeLog は空。競合時は fresh snapshot から最大8回再試行し、上限は `resource_busy`。保存前の失敗では Drain しない。

受理後は grant を全失効し、開いている dialog の context を取り消す。Drain は呼出元の切断とは独立した context を使い、要求の drainDeadlineMilliseconds を上限とする。並行要求は同じ barrier を待ち、同じ Receipt または同じ Drain エラーを得る。同じ RequestID の異なる入力は `precondition_failed`。Drain は失敗しても同じ Service では再実行しない。

再起動後に永続 Receipt が見つかった場合は、乱数生成・Commit・Drain をせず保存済み結果を返す。古い shutdown の再送で新しいプロセスを停止させない。Receipt は drain 完了証明ではなく受付記録であり、保存後に crash した場合の実際の終了状態は bootstrap 側で扱う。

## 診断と契約の差分

diagnostics は1要求で一つの repository snapshot を使い Tracks を最大200件ずつ数える。runtime、playback、visualisation の失敗は他の section を壊さず、`unavailableSources` に記録する。runtime/playback の取得失敗は該当 section を省略する。既存の必須 cpuPercent/memoryBytes/rms は、取得不可時にはゼロと unavailableSources の組合せになる。任意項目の gain/RSS 欠落も個別に記録する。diagnostics の非ページ query は拒否し、snapshotRevision があれば照合する。

依存一覧は旧コードの ffmpeg、ffprobe、cdparanoia、cd-paranoia、drutil、dns-sd、launchctl、ps、cp。非公式 YouTube の抽出器は加えない。probe 失敗はその entry に留める。パスが見つかったが version 取得だけ失敗した場合は available=true、version 省略、problem=probeFailed とする。notFound / notExecutable は PATH と実行権限から分類する。versionUnsupported は製品の version policy を持つ注入 Probe が DependencyInfo.Problem に設定する。共通の最低 version は指定されていないため推測しない。実際の同梱バイナリ探索方針は P3-16 が DependencyProbe に注入できる。

読み始めの説明と現行 schema の相違は次のとおり。契約と生成コードを独自に変更せず、現行 DTO を使用した。

- `Dependencies` ではなく `DependencyStatus`。P3-C3 の problem を採用し、probe の失敗を4値へ正規化した。生エラーと Path は返さず、失敗時の version も省略する。未知の私有 problem は probeFailed に正規化する。
- `FileFilter` schema はなく、filters は string 配列。`NativeDialogs{Broker}` が文字列を DisplayName/Pattern に変換して公開 `nativebridge.DialogBroker` に渡す。
- P3-C3 の FileSelection.status を採用し、deadline は timedOut、明示取消しは cancelled を返す。完了結果はいずれも再送可能。旧 cancelled boolean は使わない。
- `LocalInstanceStatus` の mode は gui/headless（serve ではない）。process start time はなく、instanceId/bootEpoch/state/activeRequests/repositoryRevision を返す。
- `internal/diagnostics` の公開処理は crash/pprof 管理であり、runtime snapshot の取得 API はない。既定 adapter では runtime 標準 API を直接使用した。

P3-C3 で依存 problem と timeout 区別は解決した。process start time の任意項目は未追加。現在の DTO に収まる動作は実装済みで、新 module と collection の要求はない。P3-11 内の追加作業はない。P3-16 は port 合成、製品用 Runtime/Instance/Visualisation/Shutdown の注入、librarycatalog/lyrics の grant adapter を接続する。

## TDD と検証記録

再開時は `git status --short` と既存6ファイルを読み、部分実装を保持した。再開前の Red の実行記録は引き継がれていないため、ここには今回実際に確認した結果を記す。共有ファイルや go.mod/go.sum は編集せず、commit は実行していない。

### Red

変更: `internal/platformservice/service_test.go` に `TestShutdownStoredReceiptReplay` を追加。保存済み応答の再送は新しい乱数と Drain を必要としないことを検証する。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/platformservice -run TestShutdownStoredReceiptReplay -count=1
```

実出力（exit 1）:

```text
--- FAIL: TestShutdownStoredReceiptReplay (0.08s)
    service_test.go:503: receipt replay: {AcceptedRevision: CommitId: RequestId:} internal_error: internal error; want {AcceptedRevision:1 CommitId:commit_2aa7b4992d51fdc0db1cb5a69086343c734835c3d513f384 RequestId:request-1}
FAIL
FAIL ux-music-sidecar/internal/platformservice 0.469s
FAIL
```

コミット案: `test: shutdownの永続Receipt再送と副作用抑止を検証`

### Green

変更: `internal/platformservice/shutdown.go`。Receipt の読取りを乱数生成より先に行い、保存済み Receipt の再送では Drain を開始しない。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/platformservice -count=1 -race
```

実出力（exit 0）:

```text
ok  ux-music-sidecar/internal/platformservice 3.488s
```

コミット案: `fix: shutdownの再送で新しいインスタンスを停止しない`

### Refactor・受入

変更: `internal/platformservice/service.go` の interface 契約コメント、対象 Go ファイルの gofmt、本書。正しい既存実装は保持し、追加の動作変更は行わない。

必須の TestGrantLifecycle、TestGrantPathEscape、TestDialogOutcomes、TestShutdownBarrier、TestDiagnosticsSources を含み、全6操作の成功 DTO と APIError を OpenAPI schema で検証する。実 repository、注入時計、t.TempDir と os.Symlink、並行 expiry、遅延 dialog、shutdown 失敗、競合再試行も検証する。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/platformservice -count=1 -race
```

```text
ok  ux-music-sidecar/internal/platformservice 5.321s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/platformservice
```

出力なし（exit 0）。追加検証もすべて exit 0:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go build ./...
```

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

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/libraryjobs ./internal/librarymetadata ./internal/loudnessjobs -count=1
```

```text
ok  ux-music-sidecar/internal/libraryjobs 7.928s
ok  ux-music-sidecar/internal/librarymetadata 9.199s
ok  ux-music-sidecar/internal/loudnessjobs 8.953s
```

コミット案: `docs: platformの注入契約とgrant利用方法を整理`

## 統合時に確認すること・残るリスク

- 実 GUI の単一/複数/フォルダー選択、filters、取消し、5分の timeout、実 callback の終了順。NativeDialogs が使う公開 DialogBroker は既存コード上 Deprecated なので、Phase 5 で削除する際は adapter も置き換える。
- 実 bootstrap で受付停止、Job 終了、repository/runtime close、lock 解放、応答配送後の exit。ここでは fake Controller の順序と barrier を検証した。Controller が context を無視すれば Drain の完了は待ち続ける。
- 製品の RSS/CPU、FFT/RMS、instance 状態と同梱ツールの探索。既定 GoRuntimeStats は RSS/CPU を推測しない。
- grant の path 検査と I/O の間のファイル差替え、Job 受付後の権限スナップショットは各利用側でも検証する。grant/selection のメモリ記録は終了まで保持し、期限切れの自動掃除は行わない。
- 全 unit の合成後に全体 test/race と strict ledger を実施する。既知の server の赤テストは変更も実行もしていない。Swift/Xcode/Simulator、実機は今回検証していない。

## P3-RF2b の検証

TestFileSelectionTimeout、TestDependencyProblem、TestDependencyProblemExec、TestIssueGrant、TestIssueGrantConcurrent を追加した。既存 TestDialogOutcomes/timeout の期待値を cancelled から timedOut へ変更し、取消し等の既存 assertion は維持した。TDD・受入出力とコミット案は [RF2-REPORT.md](../p3-17/RF2-REPORT.md)。
