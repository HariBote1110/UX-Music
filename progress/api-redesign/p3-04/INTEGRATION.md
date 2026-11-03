# P3-04 loudness・normalise 統合報告

P3-RF更新済み。今回の変更・Red/Green・受入結果は [P3-RFレポート](../p3-rf/REPORT.md) を参照。以下の初回TDD出力は過去の記録として保持する。


変更範囲は `internal/loudnessjobs/**` と本書のみ。コミット、依存追加、go.mod/go.sum、契約、storage、server の変更は行っていない。他 worker の変更は対象外として扱った。スキルの progress/INDEX.md 更新規則は今回の所有範囲制限に従い、本書で代替した。

## コンストラクターとポート

`loudnessjobs.New(Options{Repository, Clock, Jobs, Analyser, Encoder, Grants, Playback})` で生成する。Clock は省略時 time.Now。Service は並行呼出しに対応し、Job のファイル操作は Service 内で直列化する。P3-16 は同一 repository に Service を1つ作り、共有すること。

- `AnalyseLoudness(ctx, application.Caller, api.AnalyseLoudnessRequest) (api.Job, error)`
- `NormaliseAudio(ctx, application.Caller, api.NormaliseAudioRequest) (api.Job, error)`

引数・戻り値は application.LibraryService の該当メソッドに一致する。他の LibraryService メソッドは実装していないため、P3-16 の合成サービスから直接委譲する。

Jobs は `AcceptInCommit(context.Context, jobs.AcceptRequest, jobs.CommitExtras) (api.Job, error)` と `Start(string, jobs.Runner) error`。既存 `*jobs.Service` を直接渡せる。受理後は Jobs 所有の context を使用する。終了順は Jobs.Close、Repository.Close とする。

Analyser は `Measure(context.Context, string, api.LoudnessMeasurementMetric) (float64, error)`、Encoder は `Encode(context.Context, string, string, float64, api.DiscEncoding) error`。Encoder のパス引数は入力・一時出力の順で、一時出力だけを書き換えること。入力の変更、原本の置換、backup は Service が管理する。

製品アダプターは `FFmpegAdapter{Normalizer: normalize.NewNormalizer(ffmpegPath, ffprobePath)}`。Analyser と Encoder の両方を満たす。meanDbfs/samplePeakDbfs は既存 pkg/normalize の volumedetect、integratedLufs/truePeakDbtp は同 package の実行ファイル解決を再利用した ffmpeg loudnorm。既存 internal/analyzer は mean_volume のみで context を受け取らず、DiscEncoding に対応する既存 encoder もないため、その部分は専用の ffmpeg 呼出しとした。sample peak を true peak として扱わない。

## grant とファイル出力

P3-11 は次の interface を構造的に満たす型を渡す。

```go
type GrantResolver interface {
    ResolveGrant(ctx context.Context, caller application.Caller, id api.GrantId) (paths []string, kind api.FileGrantKind, err error)
}
```

normaliseAudio は local のみ許可する。separate は絶対パスを1つ返す directory grant に限定する。不明・期限切れなどの APIError はそのまま返す。P3-11 が所有者、期限、用途と認可を検査する。grant は受理時に解決し、その時点の権限で Job を実行する。

- separate は指定 profile の拡張子で出力する。aac/alac は m4a。階層保持時は LibraryRootLocators の中で原本を含む最長の root を選ぶ。該当 root がなければその item を失敗にする。
- 出力先と既存 backup の衝突は上書きせず、その item を失敗にする。階層作成には os.Root を使い grant 外への symlink 経由の作成を拒否する。
- overwrite は原本と同じディレクトリに生成し、原本のアクセス権を保持して rename で置換する。backup は `<original>.bak`。退避と backup は同一ファイルシステム内の hard link を使うため、その機能が必要。
- 原本と locator のパスは維持し、Asset.Sha256、ByteSize、ContentType と Track.Availability.AssetId を新しい出力に更新する。FileLocator schema は Path のみで hash 欄がない。hash は Asset に置く。
- overwrite 後の Track.Loudness はクリアする。separate は原本の locator・Track・測定値を変更せず、新出力の Asset を保存する。新たな Track の登録は行わない。出力パスは grant/root と命名規則で決まるが、現在の NormalisationItemResult に出力パス欄はない。
- profile は overwrite にも適用するため、原本の拡張子と新しい codec が異なる場合がある。locator を変えずに指定 profile を優先する判断とした。

## 測定、gain、保存、取消し

4 metric は Track.Loudness に metric ごとに保存する。AssetHash は実ファイルの SHA-256、AlgorithmVersion は実装識別子 `loudnessjobs-v1`。解析直前と確定前の hash を照合し、途中で原本が変わった item は失敗にする。他 metric は同じ asset hash の値だけ保持する。

explicitGainDb と targetMetric＋targetValue は排他的。片方だけの target、両指定、両未指定は同期的に invalid_request。同一要求内の重複 TrackId も invalid_request。明示 gain はそのまま使用し、target は保存済みの同 metric・同 hash の測定値を再利用し、なければ測定する。gain の算出は `playback.NormalisationGainDb` に一元化し、同関数の −24〜12 dB 制限も適用する。

最大200曲のバッチで、Track、Asset、FileLocator、JobItemPage、JobDefinition、JobRecord、対応 ChangeLog、batch Receipt を1回の Commit に入れる。ExpectedRevision を用い、競合時は新しい Snapshot から最大8回試し、その後は resource_busy。JobItem は型付き LoudnessAnalysisItemResult または NormalisationItemResult。失敗には ApiError を持つ failed item を残し、他の曲は続行する。全件失敗は failed、一部失敗は partiallySucceeded。

バッチの commit は durable Job が running であることを条件とする。曲の間と commit 前で取消しを検査し、cancel の revision が先なら原本・backup・separate の出力を戻す。確定済みバッチは残す。通常の commit 失敗・競合時にも原本を復元し、一時ファイルを削除する。復元自体に失敗した場合は最後の復旧用ファイルを削除しない。

JobResult の PageRef はその Job の items を指す。各 item の型付き result から測定値・更新対象曲・失敗を取得する。専用の結果 collection は追加していない。PageRef は SetResult と Finish の2回の revision 更新を考慮した終端 revision を指し、既存 ListJobItems で追跡できることを検証した。進捗は保存済み Job.Progress に反映するが、独立した progress 通知は発行しない。ChangeLog と最終 Job 通知をイベントに接続する。なお現 server/apiruntime_events.go は ChangeLog 消費ではなく collection の snapshot 差分を監視し、そのリストに JobItems はない。Track の library.changed は得られるが、jobs.itemChanged は P3-16 で JobItems の監視・認可付き通知を追加する必要がある。

### 受理の冪等性と Jobs 基盤への依頼

空の RequestID は invalid_request。キーは principal kind/device/generation・operation・RequestID に束縛し、要求 hash を比較する。同じ入力は保存済み応答を返し commit しない。異なる入力は precondition_failed。Service 内の並行受理も直列化する。

受付は `AcceptInCommit(ctx, AcceptRequest, CommitExtras)` で Job・JobDefinition・要求 Receipt を1回の commit に保存し、同じ Snapshot の revision を ExpectedRevision に渡す。競合時は新しい Snapshot から認可・入力・冪等性を再検査し、最大8回で `resource_busy`。成功後だけ `Start` する。Receipt は principal kind/device/generation・operation・RequestID と入力 hash に束縛し、同一入力の再送は JobDefinition と JobRecord から初回 queued 応答を復元する。異なる入力は `precondition_failed`、空の RequestID は `invalid_request`。

旧Receipt単独commitは削除した。受付Receiptは期限なしに統一した。Start失敗後のqueued Jobを同じJobIdで開始し直す既存保証は維持する。この再送に限りStartのlifecycle commitが発生し、受付commitは増えない。running・終端Jobの再送は無commit。

## playback と診断の接続

`loudnessjobs.RepositoryLoudness{Repository: repo}` が playback.LoudnessSource を満たす。P3-16 は playback.Options.Loudness にこれを渡す。現 server.runtimeLoudness は storage.Legacy の loudness map を読むため、そのままでは今回の Track.Loudness 更新を認識しない。legacy map への二重保存は行っていない。提供した source は1 Snapshot から Track と locator を読み、現在のファイル hash と一致する integratedLufs を返す。毎回のファイル hash 計算が必要なので、大きなファイルでの負荷は統合時に確認する。

診断用の Reader は次の署名である。

```go
type PlaybackGainReader interface {
    CurrentGain(ctx context.Context) (sessionId string, gainDb *float64, measured *float64, ok bool, err error)
}
```

P3-16 は playback core の現在 session に対する、適用済み gain と元の測定値を返すアダプターを作る。session 選択は composition 側が担う。コピーした値を返し、並行更新中の内部ポインターを公開しないこと。未測定は ok=false／nil で表現し、推測値を返さない。

`PlaybackGainDiagnostics(ctx, Caller) (PlaybackDiagnostics, error)` を公開する。生成 DTO の playback 部分は無名 struct なので、同一構造の型 alias を使用し、`snapshot.Playback = &result` で代入できる。

getDiagnostics は `MergePlaybackGainDiagnostics(ctx, caller, snapshot)` で統合する。normalisationGainDb が未取得なら省略し、unavailableSources に `playback.normalisationGainDb` を明示する。既存の他診断と liveCorrectionGainLinear を保持する。Reader の署名では独立した live correction multiplier を取得できないため、それが別ソースから渡されない場合は `playback.liveCorrectionGainLinear` も unavailable とする。P3-16 は必要なら audio 側から実際の multiplier を先に snapshot へ入れる。dB gain から架空の live correction を合成しない。

P3-C への追加 schema／collection 依頼はない。無名診断型は alias、hash は既存 Asset、unavailable は既存 unavailableSources で対応した。結果の出力パスを公開する必要があれば、NormalisationItemResult の任意フィールド追加を別途検討する。

## 初回実装時のTDD記録（P3-RFの検証は別レポート）

全コマンドは repository root で実行した。コミットの代わりに日本語メッセージを提案する。

### Red

対象: `internal/loudnessjobs/service_test.go`。必須6テストを先に作成した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/loudnessjobs -count=1
```

出力（exit 1）:

```text
# ux-music-sidecar/internal/loudnessjobs [ux-music-sidecar/internal/loudnessjobs.test]
internal/loudnessjobs/service_test.go:43:55: undefined: Service
internal/loudnessjobs/service_test.go:44: undefined: New
internal/loudnessjobs/service_test.go:44: undefined: Options
FAIL ux-music-sidecar/internal/loudnessjobs [build failed]
FAIL
```

コミット案: `test: ラウドネスJobと出力復元・取消し・gain診断の仕様を追加`

### Green

対象: `service.go`、`files.go`、`runner.go`、`adapters.go` とテスト。

実装後のコマンドと出力（exit 0）:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/loudnessjobs -count=1
```

```text
ok  ux-music-sidecar/internal/loudnessjobs 3.365s
```

追加の回帰テストでも Red を確認した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/loudnessjobs -run TestAnalysisRejectsChangedFile -count=1
```

```text
--- FAIL: TestAnalysisRejectsChangedFile (0.45s)
    service_test.go:431: stale measurement committed [{<nil> loudness_00000000000000000000 0x140023d2210 succeeded}]
FAIL
FAIL ux-music-sidecar/internal/loudnessjobs 0.847s
FAIL
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/loudnessjobs -run TestRetryQueuedAcceptance -count=1
```

```text
--- FAIL: TestRetryQueuedAcceptance (0.33s)
    service_test.go:582: accepted retry did not start runner
FAIL
FAIL ux-music-sidecar/internal/loudnessjobs 0.700s
FAIL
```

それぞれ確定前 hash 照合、保存済み queued Job の再開を実装した後の全体テスト:

```text
ok  ux-music-sidecar/internal/loudnessjobs 4.835s
```

コミット案: `feat: ラウドネス解析と原本復元付き正規化Jobを実装`

### Refactor・受入検証

対象: `files.go`、`runner.go`、`service.go`、`loudness.go`、`service_test.go` と本書。ファイル hash をストリーム計算にし、再試行をループへ整理。生成 DTO の保存形式、既存 loudness source と診断 merge を検証した。

実 repository、固定時計、fake Analyser/Encoder/Grants/Playback、既存 jobs.Service を使用する。返却 Job・診断、および Track／Asset／FileLocator／JobDefinition／JobItemPage を OpenAPI で検証する。gain の期待値は playback.NormalisationGainDb を呼んで計算する。200件確定後の取消し、部分失敗、競合時の復元と上限、並行再送、原本変更も検証する。

追加回帰では `TestAllItemsFailedRetainsReason` の全件失敗理由の消失と、`TestResultRefsFollowable` の古い revision を検出してから修正した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/loudnessjobs -run TestResultRefsFollowable -count=1
```

```text
--- FAIL: TestResultRefsFollowable (0.45s)
    service_test.go:715: revision_conflict: revision conflict
FAIL
FAIL ux-music-sidecar/internal/loudnessjobs 0.850s
FAIL
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/loudnessjobs -run 'TestAllItemsFailedRetainsReason|TestResultRefsFollowable' -count=1
```

```text
ok  ux-music-sidecar/internal/loudnessjobs 1.108s
```

最終受入コマンドと出力（いずれも exit 0）:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/loudnessjobs -count=1 -race
```

```text
ok  ux-music-sidecar/internal/loudnessjobs 43.803s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/loudnessjobs
```

出力なし。

コミット案: `refactor: ラウドネスJobの競合復元と再生診断の接続を整理`

## 統合担当での検証と残るリスク

- 実音声処理はテストしていない。ffmpeg の各 codec、bitrate、metadata、4 metric、cancel 時のプロセス終了と出力形式を確認する。アダプターの引数生成と loudnorm 出力解析は外部実行なしでテストした。internal/analyzer の実行も ffmpeg が必要なので実行していない。
- P3-16 の Library 合成、HTTP／bridge／Wails、scope、JobItem／Track 変更イベント、再生 source の切替、適用済み gain の Reader と live correction ソースを接続して確認する。
- P3-11 の実 grant、期限／認可、読取専用ディレクトリ、symlink、hard link 非対応の出力先を確認する。
- ファイルと DB に跨るプロセスクラッシュの原子性までは保証しない。通常の失敗・取消し・競合は復元するが、置換後・DB確定前の電源断や、commit 成否自体が不明な障害には別途 recovery journal が必要。今回の frozen storage へ独自 schema は追加していない。
- 復元自体が I/O エラーになった場合は `.loudness-*` を残し、手動復旧可能な元データを保持する。その障害、ディレクトリの同時差替え、外部アプリによる原本の同時書換えは実機で確認する。
- Job は resumeCapability none。再起動後は jobs.Recover の interrupted に従い、未確定作業の自動再開はしない。受理の一括保存は前述の Jobs 追加依頼が残る。
- 全 worker の統合後に root module の build／test／race を実施する。既知の server/TestMetadataLibrarySaveFailureRestoresFiles は本変更の検証対象に含めていない。Swift／Xcode／Simulator の検証は行っていない。
