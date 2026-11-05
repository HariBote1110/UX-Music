# P4-K3 実装報告

## 実装した動作

到達可能なホストへ `reviseOfflinePlaybackPlan` を送ることで、オフライン計画の「次に再生・末尾追加・移動・削除」を改訂できる。新計画は別の planId と次の planRevision を持ち、sessionId・既存 entryId・指定された現在の entry と位置を保持する。端末上のキュー編集規則は追加していない。

- `POST /v1/offline-playback-plans/{id}/revisions`。既存 offline 操作の `{id}` というパス引数名に合わせた。LAN / bridge / Wails、scope は create と同一、call class は command。
- 編集は順番に評価し、計画・ページ・受領情報・後継情報・request-id の応答を同じ repository transaction で保存する。現在 entry の削除や未知の entry は `invalid_request` と validation details、期限切れ・退役済み・revision 不一致・改訂済みのベースは `precondition_failed`。
- 不変のベース計画は書き換えず、永続 receipt に後継を記録する。同じ revision への異なる要求は一方だけ成功する。同じ要求の同時実行と再起動後の再試行は、同じ結果を返す。
- 受領確認済みの asset receipt は新計画へ継承する。`transferState.missingAssetIds` と entries の `downloadRequirement` で不足資産を示し、不足したまま activate できない。
- 新計画の activate は、manifest からホストのキューと現在位置を反映し、旧計画と未 activation の中間計画を同じ transaction で退役させる。未 activation の計画をさらに改訂することもできる。
- 旧計画の退役までは、実行中の旧計画と準備中の後継計画の記録を reconcile できる。退役直前に永続化できた最終報告は履歴を確定するが、新しい実行の位置やモードは変えない。退役より後に保存しようとした未受理の報告は拒否する。退役前に保存済みのバッチの再送には、元の receipt を返す。
- `OfflineState.entryId` は必須。遷移行にも必須 `entryId` と状態の `shuffle` / `repeat` を持たせ、`nextStateId` の行から遷移先を特定できる。select も同じモードと entryId の行を参照する。状態 ID の解析・添字計算はクライアントに不要。
- Go は `previousRestartThresholdMs = 3000` を宣言する。位置が閾値以下なら `previous`、超えたら `restart`。両方とも再生位置 0 から play し、restart は同じ entry を維持する。

## 判断した詳細

| 項目 | 採用した規則 |
|---|---|
| 改訂後の shuffle | 編集対象となった再生順を新しい基準順とする。その計画では shuffle の両モードが同じ順を保持する。後の toggle でも現在 entry と編集順を保持する。 |
| 端末で変更したモード | 任意の `currentStateId` を追加した。端末が保持する不透明な状態 ID を Go が検証し、その shuffle / repeat の順を編集する。省略時はベースの initialState のモード。currentEntryId と矛盾する状態は拒否する。 |
| 新計画の期限 | ベースの validUntil を継承し、改訂によってオフライン有効期間を延長しない。 |
| 同時要求 | principal と requestId に結び付いた応答 receipt を永続化する。JSON のオブジェクトのキー順を正規化して照合し、リストの順序は維持する。同一 requestId の入力変更は precondition_failed。後継 receipt と同じ transaction で競合を検出する。 |
| 未 activation の改訂連鎖 | planRevision と executionEpoch を後継ごとに増やし、途中を飛ばして最新を activate できる。後継がある未実行計画の activate は拒否する。ベースの activate が改訂 commit より先に勝った場合は、commit 時点の queueRevision を保存して後継を有効に保つ。 |
| 既存 asset | SHA-256 と byteSize まで一致する受領情報だけを継承する。同じ資産を指す新 entry は再ダウンロード不要。受領済みなら新計画を verified にできる。 |
| 空の編集・自分自身の直前への move | 有効な改訂として扱う。move の beforeEntryId が null なら末尾。insertNext を複数回指定した場合もリスト順で評価し、各挿入はその時点の現在曲の直後。 |
| 上限 | 既存の 1000 entries・総バイト上限を維持。編集は最大 200 件。collection は既存 QueueSource の revision 検査と resolver を再利用する。 |
| 追加の型情報 | 遷移先のモードや select の行を ID 解析なしに特定するため、transition の shuffle / repeat を必須にした。行はモード・repeat・再生順で返す。basePlanId は lineage を明示する任意項目。 |

## TDD の記録

コミットは依頼に従って実行していない。以下はコミットに分ける場合の提案である。

### Red

対象は `tools/apigen/p4_k3_test.go`、`internal/offline/revisions_test.go`、追加の `internal/offline/revision_race_test.go`。新しい操作・必須フィールド・4 編集・位置・資産・競合・退役・前へ戻る閾値を先に検査した。さらに実装中に見つかった最終報告の競合、複数 service の同一 request-id、状態 ID の不透明性、端末のモード継承を、それぞれ失敗するテストで確認してから修正した。

提案: `test: オフライン計画改訂と状態遷移の受入テストを追加`

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -C tools/apigen -run TestP4K3Contract
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/offline -run 'TestRevision|TestPreviousRestart'
```

契約の Red（`red-contract.txt`）:

```text
--- FAIL: TestP4K3Contract (0.28s)
    p4_k3_test.go:11: missing reviseOfflinePlaybackPlan
    p4_k3_test.go:23: missing required OfflineState.entryId
    p4_k3_test.go:23: missing required OfflineTransition.entryId
    p4_k3_test.go:23: missing required OfflinePlaybackPlan.previousRestartThresholdMs
    p4_k3_test.go:23: missing required OfflinePlaybackPlan.transferState
    p4_k3_test.go:22: missing schema OfflinePlaybackPlanRevision
FAIL
exit status 1
FAIL	ux-music/tools/apigen	0.777s
```

保存後・activate 前の競合の Red（`red-activation-race.txt`）:

```text
--- FAIL: TestRevisionActivationRacesOldFinalReport (0.42s)
    --- FAIL: TestRevisionActivationRacesOldFinalReport/after_durable_report (0.15s)
        revision_race_test.go:74: old final reply={AuthorityEpoch: DirectiveWatermark: DurableThroughSequence: Kind: MissingRanges:[] ObservationReceipts:[] Phase: PositionDisposition: ReconcileId: ReportReceipts:[] SessionRevision: SnapshotRef:{Cursor: Resource: SnapshotRevision:}} error=precondition_failed: precondition failed
FAIL
FAIL	ux-music-sidecar/internal/offline	0.887s
FAIL
```

他の Red 生ログ: `red-offline.txt`、`red-concurrent-replay.txt`、`red-opaque-states.txt`、`red-device-modes.txt`、`red-pending-activation.txt`、`red-canonical-request.txt`、`red-durable-replay.txt`。

### Green

対象は `api/openapi.yaml` の offline 契約と OperationId の登録、`api/OVERRIDES.md`、`internal/offline/{plans,revisions,transitions,reconcile}.go`、`internal/playback/offline.go`、`internal/application/{ports,playback}.go`。application の fake と操作一覧テストも追加した。API の生成物はすべて `tools/apigen` から生成し、直接編集していない。

`internal/contracttest/p4_k3_test.go` で transport 経由の改訂・受領確認・activate・拒否を検査する。`ledger_test.go` に `p4-k3/new-operations.txt` を読ませることで、legacy coverage の追加操作を明示した。既存 legacy 行と client 判断台帳は変更していない。

提案: `feat: ホスト経由のオフライン計画改訂と前曲再開規則を実装`

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 -race ./internal/offline
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 ./internal/contracttest -run TestP4K3RevisionTransports
```

```text
ok  	ux-music-sidecar/internal/offline	15.478s
# ux-music-sidecar/internal/contracttest.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  	ux-music-sidecar/internal/contracttest	6.486s
```

### Refactor と共通 fixture

遷移生成を `transitionsFor` に分け、改訂後の基準順と通常計画で共有した。参照 executor の select は entryId / shuffle / repeat から行を探す形に変更し、不透明な ID で動くことをテストした。collection の解決は既存 playback transaction の source と track 検査を `OfflineSource` から再利用する。

`internal/offline/fixtures_test.go` の `TestWriteP4K3Fixtures` を明示的に有効にして、Go の実際の生成・改訂結果から 16 個の `p4-k3-*.json` を作成した。ハッシュ、entryId、遷移などの期待値は手作業で作っていない。manifest と Go decode、TS の型検査・round-trip、Swift の decode テストテンプレートと bundle コピーを追加した。

対象: `api/fixtures/**`、`tools/apigen/main.go`、`tools/apigen/templates/FixtureTests.swift`、`tools/apigen/ts/test/fixtures.ts`、再生成した `api/generated/**`。`helpers_test.go` と `server/apiruntime_test.go` で runtime 作成前に `UXM_USER_DATA_PATH` を t.TempDir() に向けた。CLI 子プロセスも自身の一時ディレクトリへ向けるため `p4_k2_cli_test.go` の環境変数を補った。

```sh
UXM_UPDATE_FIXTURES=1 GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/offline -run TestWriteP4K3Fixtures -count=1
npm_config_offline=true npm_config_cache=$PWD/.gocache/npm GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go run -C tools/apigen . generate
```

提案: `docs: 計画改訂の契約差分と検証結果を記録`

## iOS 担当向けの生成型変更

| 生成型・操作 | 差分と利用方法 |
|---|---|
| `reviseOfflinePlaybackPlan` | Path.id と body を送って新しい OfflinePlaybackPlan を受け取る command。ホスト到達時だけ呼び、以後は既存の entries / transitions / ack / activate を使う。 |
| `OfflinePlaybackPlanRevision` | 必須 planRevision / currentEntryId / positionMs / edits、任意 currentStateId。端末がローカルでモード遷移した場合は stateId も送る。 |
| `OfflinePlanEdit` | insertNext / append / move / remove の discriminator union。追加は QueueSource、move は entryId と必須 nullable beforeEntryId、remove は entryId。 |
| `OfflinePlaybackPlan` | 必須 previousRestartThresholdMs / transferState、任意 basePlanId を追加。transferState.missingAssetIds を取得して不足資産を準備する。 |
| `OfflineState` | entryId が任意から必須へ変更。 |
| `OfflineTransition` | 必須 entryId / shuffle / repeat を追加。stateId は行のキーとしてだけ扱い、nextStateId の行から entry とモードを読む。 |
| `OfflineAction` | restart を追加。端末の位置が計画の閾値を超えるときに選び、同じ entry の位置 0 から再生する。3000 ms ちょうどは previous。 |
| `OperationId` / `UXMOperation` / TS OperationMap | 新しい操作を登録。 |
| Swift FixtureTests | 新しい型・union 4 種・request / response / path / state / transition / action / operation の共通 JSON を decode するテストを追加。Swift のビルド・実行はホストで確認する。 |

## 受入検証

各 Go コマンドには `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod` を付けた。npm は `npm_config_offline=true`、作業木内の cache を使った。runtime の検証プロセスにも作業木の一時パスを指定し、各 runtime fixture は t.TempDir() を使用する。

| 検査 | 結果 | 生ログ |
|---|---|---|
| apigen 全テスト・Go/TS fixture | 成功 | apigen-tests.txt / go-fixtures.txt |
| internal 全テスト（通常） | 成功 | internal-final.txt |
| contracttest / offline の全 race テスト | 成功（operation coverage 148/148） | race-complete.txt |
| 最終の offline 全 race / K3 transport race | 成功 | offline-final.txt / k3-contract-final.txt / reconcile-regression-final.txt |
| server 全 race | 既知の TestMetadataLibrarySaveFailureRestoresFiles 1 件のみ失敗（exit 1、他に失敗なし） | server-race-complete.txt |
| go vet | 成功 | vet.txt |
| root build | renderer dist を overlay で参照して成功 | build.txt / build-overlay.txt |
| strict legacy / client 判断台帳 | 成功 | legacy-ledger.txt / client-ledger.txt |
| 再生成 2 回目 | 全生成ファイルの SHA-256 と git diff --stat が一致 | regenerate-idempotence.txt |
| scope / go.mod・go.sum・追跡 binary | 変更なし・diff check 成功 | scope-check.txt |

```sh
go test -C tools/apigen -count=1 ./...
go test -count=1 -timeout=20m ./internal/...
GOMAXPROCS=2 GOGC=400 go test -race -count=1 -timeout=2h -v ./internal/contracttest ./internal/offline/...
go test -count=1 -race -timeout=30m -v ./server
go vet ./internal/... ./server ./cmd/...
go build -overlay=$PWD/.gocache/k3-build-overlay.json -o /dev/null .
UXM_LEDGER_STRICT=1 go test ./internal/contracttest -run TestLegacyCoverageLedger
go test ./internal/contracttest -run TestClientDecisionLedger
```

全件 race の最終集計:

```text
operation coverage: 148/148; missing=[]
ok  	ux-music-sidecar/internal/contracttest	3382.532s
ok  	ux-music-sidecar/internal/offline	11.538s
```

最後の変更後、offline パッケージ全件の race と、既存の offline → online フロー・K3 transport を再実行した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -race -count=1 ./internal/offline/...
GOMAXPROCS=2 GOGC=400 GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -race -count=1 -timeout=10m ./internal/contracttest -run 'TestP4K3RevisionTransports|TestOfflineToOnline'
```

```text
ok  	ux-music-sidecar/internal/offline	12.799s
# ux-music-sidecar/internal/contracttest.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ld: warning: '/private/var/folders/6p/lqsdh9814kg7g1wggpf9h6lw0000gn/T/go-link-641237430/000037.o' has malformed LC_DYSYMTAB, expected 98 undefined symbols to start at index 1626, found 95 undefined symbols starting at index 1626
ok  	ux-music-sidecar/internal/contracttest	119.706s
```

apigen:

```text
ok  	ux-music/tools/apigen	10.890s
```

internal 全体の出力末尾:

```text
ok  	ux-music-sidecar/internal/playlistservice	3.422s
ok  	ux-music-sidecar/internal/relayservice	8.167s
ok  	ux-music-sidecar/internal/repository	10.542s
ok  	ux-music-sidecar/internal/scanner	0.391s
?   	ux-music-sidecar/internal/storage	[no test files]
ok  	ux-music-sidecar/internal/store	6.085s
ok  	ux-music-sidecar/internal/syncprotocol	27.831s
ok  	ux-music-sidecar/internal/syncrunner	61.519s
ok  	ux-music-sidecar/internal/uploadservice	22.625s
ok  	ux-music-sidecar/internal/uxsync	0.966s
ok  	ux-music-sidecar/internal/wailsapi	0.693s
ok  	ux-music-sidecar/internal/youtube	0.384s
```

全体実行の contracttest は次のとおり:

```text
ok  	ux-music-sidecar/internal/contracttest	608.602s
```

server 全体の最終結果（529 テスト、既知の 1 件だけ失敗）:

```text
=== RUN   TestMetadataLibrarySaveFailureRestoresFiles
    app_song_metadata_test.go:621: cache changed [map[fileSize:7818 id:one metadataRevision:1 path:/var/folders/6p/lqsdh9814kg7g1wggpf9h6lw0000gn/T/TestMetadataLibrarySaveFailureRestoresFiles1063617633/001/sample.flac title:changed]]
--- FAIL: TestMetadataLibrarySaveFailureRestoresFiles (0.17s)
FAIL
FAIL	ux-music-sidecar/server	1426.643s
FAIL
```

最終 offline 検証:

```text
ok  	ux-music-sidecar/internal/offline	12.799s
```

vet と root build:

```text
$ go vet ./internal/... ./server ./cmd/...

exit=0
$ go build -overlay=/Users/yuki/GitHub/UX-Music-native-bridge-oe/.gocache/k3-build-overlay.json -o /dev/null .
# ux-music-sidecar
ld: warning: ignoring duplicate libraries: '-lobjc'

exit=0
```

台帳:

```text
$ go test ./internal/contracttest -run TestLegacyCoverageLedger
# ux-music-sidecar/internal/contracttest.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  	ux-music-sidecar/internal/contracttest	0.886s

exit=0
$ go test ./internal/contracttest -run TestClientDecisionLedger
# ux-music-sidecar/internal/contracttest.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  	ux-music-sidecar/internal/contracttest	0.701s

exit=0
```

再生成:

```text
exit=0
generated file hashes unchanged: True
git diff --stat api/generated unchanged: True
```

最初の全体実行のログも残した。初回は module 境界、null 配列だった作成テスト用の engine profile、追加操作の legacy coverage 登録で失敗した。fixture の配列を実際の空配列に修正し、ledger へ新操作を登録した後の通常テストは成功している。race の初回は全 suite の既定 10 分で時間切れだったため、コードのスタックを確認して読み込み処理が進行中であることを確認し、上限を延ばして再実行した。contracttest の全体実行は 20 分でも時間切れになったため、最終実行は GOMAXPROCS=2 / GOGC=400、上限 2 時間にした。テストの無効化や既知以外の失敗の除外は行っていない。全体実行の開始後に追加した pending activation、JSON キー順、保存済み報告の再送の境界は、offline パッケージ全件の race を改めて実行して確認した。


## 受入条件とテストの対応

| 条件 | 検証するテスト |
|---|---|
| 4 種の編集・shuffle 順・既存 entryId・現在位置 | TestRevisionEdits |
| リスト順の原子性・現在曲の削除・期限切れ・退役済み | TestRevisionAtomicityAndPreconditions |
| 複数 service で競合する改訂と同一要求の再送 | TestRevisionConcurrentServices / TestRevisionReplayIgnoresObjectKeyOrder |
| CollectionRef・不足資産・ack 前の activate 拒否 | TestRevisionDownloadsCollectionAndReplay |
| 未 activation の改訂連鎖・旧計画退役・両 planId の記録 | TestRevisionReconcileAndPendingChain / TestRevisionRetiredPlanReplaysDurableReports |
| activate と旧最終報告の commit 前後の競合 | TestRevisionActivationRacesOldFinalReport |
| 連続改訂した未実行計画の activate 順序 | TestRevisionSupersededPendingPlanCannotActivate / TestRevisionBaseActivatesBeforeRevisionCommit |
| 全遷移の entryId・repeat 3 種・shuffle 2 種・閾値境界 | TestPreviousRestartAndEntryIDs |
| 不透明な状態 ID による実行 | TestPlanExecutionUsesOpaqueStateIDs |
| 端末で変更した shuffle / repeat の保持 | TestRevisionPreservesDeviceModes |
| LAN / IPC / bridge / Wails の実配線 | TestP4K3RevisionTransports |
| 必須型・scope・call class と JSON decode | TestP4K3Contract / TestGeneratedFixtureRoundTrip / TestFixtureRoundTrip |

## 元の指定と実際の構成の差

- `OfflineState.entryId` は未存在ではなく任意フィールドだったため、必須化した。transition に entryId はなかった。
- 通常の操作ポートと配線は `server/apiruntime*.go` ではなく `internal/application` にある。追加許可を受け、通常の経路に実装した。
- 既存共通エラーに invalid_argument はない。訂正指示に従い既存の invalid_request だけを使用した。
- `tools/apigen/README.md` は存在しない。生成器・既存テストにある `go run -C tools/apigen . generate` を使用した。
- tools/apigen は別 module。ルートから `go test ./tools/apigen/... ./internal/...` を一度に実行すると module 境界で失敗するため、同じ対象を `go test -C tools/apigen ./...` と `go test ./internal/...` に分けた。go.mod / go.sum は変更していない。
- この worktree の renderer dist は存在しない。通常のルート build は既存の go:embed で失敗する。renderer に書き込まず、既存 worktree の生成済み bundle を指す Go overlay を `.gocache/k3-build-overlay.json` に作り、ルート package の build を確認した。ホストで通常の renderer build 後に正規の `go build -o /dev/null .` を再確認する。
- node_modules もなかったため、既存 worktree の tools/apigen/ts/node_modules を作業木内へ複製して使用した。ローカルの既存依存を使い、依存パッケージの取得・更新は行っていない。
- 追加が必要だった範囲は application のポート・配線・テストと OVERRIDES（許可済み）、既存 contracttest の ledger 読取と CLI 子プロセス環境、必須 entryId に追従する既存 phase2 テスト。クライアント実装、legacy App、決定台帳、バイナリは変更していない。

## ホストで確認することと残るリスク

1. transcoding 側の offline と無関係な schema 差分をマージし、apigen を再生成する。OperationId の追加行だけは共通の登録箇所である。
2. 生成 Swift package と FixtureTests、iOS client をビルドする。新しい必須 entryId / transition モード、restart enum、nullable beforeEntryId に追従する。
3. iPhone の UI を新 operation へ接続する。ホスト不通時は読み取り専用を維持し、ローカルで現在のモードを変えた場合は currentStateId を添える。
4. 新 entry のダウンロード・size / SHA-256 検証・ack 後に activate する。新計画を activate する前に旧ジャーナルを `isFinal=false` で送信する。旧 C1 の「旧計画を先に final 確定する」流れは改訂時には使わない（ベースの退役と権限更新で新計画が stale になる）。既に保存された旧記録と未受理の退役後の報告を区別する。
5. 実機で shuffle on/off、repeat off/all/one、前へ戻る 2999 / 3000 / 3001 ms、現在曲を移動したときの位置保持、追加資産の未取得時に activate されないことを確認する。
6. 元の計画と同じ期限を保ち、改訂しても期限切れを延命しないこと、ホスト再起動後の request-id 再試行が同じ計画になることを確認する。

旧 C1 の保存済み計画との互換処理は追加していないため、クライアント更新時にはホストから計画を作り直す。transferState は計画準備時の不足資産であり、以後の転送状況は ack の応答を使う。現在モードを currentStateId で送らない呼出しは initialState のモードを継承する。初回計画は従来の Go の shuffle、改訂計画は編集順固定という違いがある。既存の永久 receipt の保持量や、最大規模の計画の資産解決時間を整理する作業は今回追加していない。端末側の接続実装と実機での音声動作はこの単位の変更範囲に含まない。
