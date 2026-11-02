# P1-06 Job 基礎の実装報告

変更範囲は `internal/jobs` のみ。コミット、依存追加、`go.mod` / `go.sum` の編集は行っていない。共有の `progress/` へ書くスキル規約は、今回のディレクトリ所有制限に従い本書で代替する。

## 公開ポートと接続方法

- `New(repository.Repository, Notifier) (*Service, error)` で生成する。repository の寿命は呼出側が管理する。
- 起動時は runner を開始する前に `Recover(ctx)` を呼ぶ。既にこの Service が runner を動かしている場合は拒否する。
- facade は操作固有の入力検証を済ませて `Accept(ctx, AcceptRequest)` を呼ぶ。入力 JSON・所有者・元 scope を Job と同一 commit で保存する。registry の元 scope は省略されても自動追加する。`OperationID` は registry の Job 操作に限定する。
- 受理後に adapter が `Start(jobID, Runner)` を呼ぶ。Start は running の commit 後、Service 所有の context で goroutine を開始する。リクエストの context は引き継がない。Accept と Start は明示的に分離した。
- runner は `JobHandle.Input`、`ReportProgress`、`AppendItems`、`SetResult`、`Finish` を使う。型付き union は生成 DTO の `FromDiscRipResult` などで作る。`ReportProgress` の revision は runner ごとの厳密増加十進文字列で、Job 全体の revision とは別に保存する。
- Run が明示的な Finish をせず戻った場合、nil は succeeded、error は failed にする。`*apicore.APIError` は DTO に変換し、通常の error の本文は公開せず internal_error にする。既に終端状態なら変更しない。
- `Get`、`List`、`Cancel`、`ListJobItems` は principal を必ず受ける。local は全 Job にアクセスできる。device は所有者一致と元 scope の全保持が必要で、不一致は not_found または一覧からの除外になる。
- `Close()` は runner context を取消して終了を待つ。耐久 status は変更せず、次回 Recover に委ねる。先に Service、次に repository を閉じる。

## 保存配置と他担当への依頼

| 保存先 | キー | 保存形式 |
|---|---|---|
| `repository.JobRecord` | JobId | 生成 DTO `Job` の JSON |
| `JobItemsCollection = "jobItems"` | `JobId/20桁のページ番号` | 生成 DTO `JobItemPage` の JSON、最大200件 |
| `JobDefinitionsCollection = "jobDefinitions"` | JobId | 内部定義の JSON |

storage 担当には両定数と schema 対応表の追加を依頼する。repository に Job 一覧 API がないため、jobDefinitions は一覧・回復の索引も兼ねる。Job の状態を二重保存しない。

P1-01 には内部保存 schema `JobDefinition`（`x-internal`）の追加を依頼する。現契約に scope・入力・型付き進捗を保持する保存 DTO がないため、この補助レコードだけは現在 package 内部の型を使っている。追加希望フィールドは `ownerKind`（device/local）、`scopes`（文字列配列）、任意の `input`（JSON 値）、`progressRevision`（Revision）、任意の `progress`（JobProgressPayload）、`itemPages`（非負整数）。型の生成後に内部型を置き換えられる。公開 Job / result / item の契約変更は不要。

P1-05 は request cancel と Cancel を別経路で接続し、`JobCancel.expectedRevision` を公開 API 境界で扱うこと。今回指定の Cancel ポートには expectedRevision 引数がないため、公開クライアントの条件付き取消しはこの Service だけでは検証しない。

P1-07 は `Notifier.Notify(Notification)` をイベント基盤に接続する。terminal は invalidation、進捗は progress。すべて commit 後に通知する。並行呼出しで通知順が前後し得るため `Job.Revision` を比較する。通知コールバックは短く保ち、runner 内の通知から Service.Close を同期呼出ししないこと。

追加 module の依頼はない。

## 判断した細部と制約

- 全 Job は初期値 `resumeCapability: none`。回復時には none の非終端状態を一括で interrupted にする。offset/restart の実際の再開 runner は Phase 3 以降。
- local principal の DeviceID が空の場合、保存上の所有者 ID は `local`。device と local の区別も別途保存する。
- Cancel は cancelling を commit して runner context を取消し、その後 cancelled を別 commit で確定する。後半は caller の context が終了しても完了させる。runner の終了待ちを Cancel 応答の条件にしない。取消し確定後の進捗・結果・項目・Finish は拒否する。
- 全変更は明示的な ExpectedRevision を持ち、repository の revision 競合だけを snapshot から再試行する。Job revision と progress revision は uint64 の上限を検証する。
- item は追加専用で、同一 Job 内の ItemId 重複は拒否する。型付き payload と Job 本文を契約 schema で検証する。
- 一覧は ID 順、operationId/status の絞込みに対応する。自由形式 filter/sort は invalid_request にする。
- 継続 cursor は15分間のメモリ内 snapshot 参照で、principal・scope・credential generation・resource・query に紐付ける。Service 再生成後は cursor_expired。返却値を変更しても cached snapshot は変わらない。
- `ItemsPageRef` の初期 cursor は JobId で、元 Job revision を条件に最初のページを読む参照として扱う。継続 cursor はランダムな別トークン。Job が更新されると ItemsPageRef の snapshotRevision も更新する。初期参照からの再読込みでは現在の所有者と scope を再検証する。
- 現在の item 追加時の重複検証とページ snapshot 生成は全 item を読む。15分以内のページ cache と合わせ、大規模 Job 向けのメモリ上限・削除・保持期限は今後の課題。
- runner が context を無視した場合、cancelled 確定後も外部 I/O の副作用は続き得る。各 adapter で協調取消しを実装する。Close もその runner の終了を待つ。
- commit と Notifier 呼出しの間でプロセスが落ちた場合のイベント配送は本 unit では永続化しない。再取得では確定状態を読める。

## TDD の証拠

### Red

変更: `service_test.go` を追加。実 repository と fake runner のみを使用した。

コマンド:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/jobs -run 'TestJobLifecycle|TestJobCancellation|TestTypedResults|TestJobRestart' -count=1
```

出力（exit 1）:

```text
# ux-music-sidecar/internal/jobs [ux-music-sidecar/internal/jobs.test]
internal/jobs/service_test.go:18:39: undefined: JobHandle
internal/jobs/service_test.go:19:48: undefined: JobHandle
internal/jobs/service_test.go:21:47: undefined: Notification
internal/jobs/service_test.go:22:28: undefined: Notification
internal/jobs/service_test.go:24:30: undefined: Service
internal/jobs/service_test.go:27:12: undefined: New
internal/jobs/service_test.go:31:30: undefined: Service
internal/jobs/service_test.go:32:55: undefined: AcceptRequest
internal/jobs/service_test.go:40:34: undefined: Service
internal/jobs/service_test.go:52:67: undefined: JobHandle
internal/jobs/service_test.go:52:67: too many errors
FAIL ux-music-sidecar/internal/jobs [build failed]
FAIL
```

コミット案: `test: Job の受理・取消し・型付き結果・再起動回復の仕様を追加`

### Green

変更: `service.go`、`runner.go`、`pages.go` を追加し、`service_test.go` を整形した。

Red と同じコマンドの出力（exit 0）:

```text
ok  	ux-music-sidecar/internal/jobs	3.273s
```

コミット案: `feat: repository に永続化する Job 基盤を実装`

### Refactor と検証補強

変更: `service.go`、`runner.go`、`pages.go`、`service_test.go` を更新し、本書を追加。revision 更新を共通化し、回復通知を lock 外へ移動した。cache の返却コピー、registry scope 補完、初期 item 参照も整理した。

テストは205件の item、cursor の権限紐付け、同時受理と競合再試行、scope の省略耐性、取消済み context での受理拒否、cancelling の回復、回復の単一 commit、再開可能 Job と終端 Job の保持まで補強した。

Red と同じコマンドの出力（exit 0）:

```text
ok  	ux-music-sidecar/internal/jobs	4.516s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -race ./internal/jobs -run 'TestJobLifecycle|TestJobCancellation|TestTypedResults|TestJobRestart' -count=1
```

出力（exit 0）:

```text
ok  	ux-music-sidecar/internal/jobs	34.617s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/jobs
```

出力なし（exit 0）。

コミット案: `refactor: Job の revision 更新とページ参照を整理し競合検証を補強`

## ホスト側で検証すること

- 全 unit の統合後に全体の build/test と上記 acceptance を再実行する。
- facade から durable Accept → adapter の Start を接続し、受理応答後の HTTP/bridge 切断で runner が止まらないことを確認する。
- 実プロセスを queued/running/cancelling の各地点で終了し、再起動の Recover を runner 起動前に実行して interrupted を確認する。
- CD/MTP/normalise adapter の context 対応と外部 I/O の協調取消しを確認する。artworkWarning/libraryOnly を生成 DTO union に載せて返す。
- P1-07 の progress と terminal invalidation 配送、revision による古い通知の排除、再接続後の確定結果の再取得を確認する。
- JobCancel.expectedRevision の条件検査を公開 API に統合する。repository 全体の ExpectedRevision とクライアントの Job revision は別の値として扱う。
