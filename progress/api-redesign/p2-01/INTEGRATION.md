# P2-01 の引継ぎ

## 現状（2026-11-03、二回目の実行後）

`internal/playback` の core を実装済み。受入テスト（TestDirectiveRecovery・TestSessionTargetLifecycle・TestQueueReplace・TestNextDecisions・TestObservationDedup とその派生）は -race で通る。置換の所要時間は、5000 件 inline が 11 ms、10 万件が 100 ms（親の環境で計測）。

一回目の実行で挙がった契約の不足 4 点は、`api/OVERRIDES.md`「Phase 2 追補（P2-01 の要求）」で解消した。未 ack の directive は全件を core のメモリに持ち、保存する session には先頭 200 件と watermark だけを置く。

P2-04 が実装・接続する port は、`playback.Options`（`internal/playback/core.go`）にある。

| port | signature |
|---|---|
| `MediaResolver` | `Resolve(ctx, Caller, TrackId, target DeviceId, EngineProfile) (MediaResolution, error)` |
| `DirectiveSink` | `Publish(ctx, []PlaybackDirective)` / `Drop(ctx, []DirectiveId)` |
| `InvalidationSink` | `Invalidate(ctx, []Invalidation{Topic, Kind, ResourceID})` |
| `LoudnessSource` | `IntegratedLoudness(ctx, TrackId) (float64, bool, error)` |
| `CollectionResolver` | `ResolveCollection(ctx, Caller, CollectionRef) ([]TrackId, error)` |
| その他 | `IDs`、`Clock`、`HostDeviceID`、`BootEpoch`、`HostOutputAvailable` |

起動順は下記「起動順序」のとおり（`Recover` を受付開始の前に一度だけ呼ぶ）。以下の節は一回目の実行時点の記録で、「未実装」とある箇所は上記で置き換わっている。

---


2026-11-03。application の Phase 2 port・route は実装済み。再生 core、`New`、`Options`、`Recover`、core の受入テストは未実装であり、P2-01 全体の受入は未達である。

編集許可が `internal/playback/**` と `internal/application/**` に限定され、「許可範囲外を編集しない」と指定されているため、この文書を許可範囲内に置いた。統括側で `progress/api-redesign/p2-01/INTEGRATION.md` へ移設する。

## 先に必要な契約追補（P1-01・P2-00）

指定どおり契約・生成物・storage は変更していない。次の不足を独自フィールドや新 collection で回避すると、保存値を契約スキーマに統一する決定に反する。

| 要件 | 現在の契約と不足 | 必要な追補 |
|---|---|---|
| 201 件以上の pending directive を commit し、同じ保存レコードからページング | `api/openapi.yaml:11841` の `PlaybackSession.pendingDirectives` は `maxItems: 200`。`PlaybackRuntimeRecord`（23980行）、`PlaybackQueueRecord`（23943行）、`EngineAttachmentRecord`（24022行）にも全件を保持するフィールドがない | 公開 session の上限200を維持したまま、全 pending directive を保持できる x-internal 保存形を定義する。非連続 ack の保持方法も明示する。runtime 等へ保持するなら「session と同じ record」という作業指示との整合も統括で確定する |
| online report ごとの stale 拒否結果 | `ReportAck`（12443行）のフィールドは kind / acceptedThrough / directiveWatermark / observationReceipts のみ。既存の `ReportReceipt` は `ReconcileResult` の側にしかない | online ack に report ごとの `ReportReceipt` を追加する等、sequence と rejected/error を返せる契約を用意する |
| session / executionEpoch / entryId / entryOccurrence による真正な履歴の重複排除 | `PlayObservation`（13011行）に `entryOccurrence` がない。runtime の現在値からは、遅れて届いた過去の repeat-one 再生の occurrence を復元できない。directive にも occurrence がない | executor が occurrence を受け取り、観測に保持して報告できる型付きフィールドを定義する |
| Go が計算した normalisation gain と契約の上下限 | `PlaybackProcessing`（10962行）は equaliser / normalisation / liveCorrection / targetLufs のみ。`PlaybackDirective`（12310行）にも計算済み normalisation gain のフィールドがない。契約に存在する `EqualiserBand.gainDb` と `NormalisationItemResult.gainDb` は別用途で、上下限もない | 指示へ載せる gain のフィールド名と単位・上下限を契約へ定義する。runtime に現在の processing を保存する必要もある |

`repository.Outbox` へ directive を逃がす方式は、再起動をまたぐ永続 outbox を採らない決定、および指定された同一レコードからの取得と異なるため採用していない。任意 JSON の receipt を directive 保存の代替にする方法も採らない。

旧実装の previous には3秒の分岐が存在しない。`server/app_queue.go:436-448` はそのまま `q.Previous()` を呼び、`pkg/playqueue/queue.go:297-310` は先頭で末尾へ wrap するだけである。「旧 Go 実装の閾値に合わせる」という説明とは不一致。実装再開時は明示要件の「3秒超で現在曲を再開」を採用し、境界をテストする。

## 実装済みの application 境界

- `PlaybackService` は指定の19操作を持つ。型はすべて生成済み Request / Result と `Caller` を使用する。
- `MediaService` に `ResolveMedia` と `InspectMedia` を追加した。既存の `DownloadTracks` / `EvictCache` は維持しているため、P2-02 のサービスを直接代入できない場合は P2-04 が adapter を用意する。
- `OfflineService` と `Deps.Offline` を追加した。plan の7操作と `ReconcileReport` を持ち、`CreateOfflinePlaybackPlan` は PlaybackService から移した。
- `reportPlaybackEngine` は `online` を PlaybackService、`offline` / `forwarded` を OfflineService に渡す。入力 DTO と Caller は変更しない。
- `getCapabilities` は report について「どちらか一方が利用可能なら available」とした。実際の要求では batch の担当 port が nil なら `missingService`、その port の `Availability` が否定した場合はその理由で拒否する。
- ほかの Phase 2 操作も port が nil なら `missingService`。relay は登録していない。
- facade は再生状態を裁定せず、commit も追加しない。

`TestPlaybackFacade` と追加テストは、`ValidateResponses: true` の dispatcher を通して19再生操作、media/offline の配線、nil port、capabilities、report の全3種の分岐、未知 kind、担当サービスの unavailable を検証する。現在は fake service を使用しており、core の動作や永続性を検証するものではない。

## P2-04 が接続する port の責務（未定義・未実装）

以下は元の決定に基づく必要な責務であり、今回 Go interface の確定や実装は行っていない。契約追補後、core と一緒に定義する必要がある。

| port / option | adapter の責務 |
|---|---|
| `DirectiveSink` | commit 成功後だけ directive を受け取り、progress と独立したメモリの配送レーンで再送する。ack の commit 後に該当指示を削除する。配送失敗で確定済みの状態を巻き戻さず、core の pending 一覧から再取得する |
| `InvalidationSink` | commit 後に `playback` / `queue` / `outputs` を契約のイベントへ変換する。履歴・統計の変更は台帳の `library / statisticsChanged` に対応させる。`Subscribe` callback 内から Commit しない |
| `MediaResolver` | target の EngineProfile に従って MediaResolution を返し、prepare の media を組み立てる。unavailable と preparing を区別する。core から `internal/media` を import しない |
| `LoudnessSource` | TrackId ごとの保存済みラウドネスと取得可否を提供する。gain の計算と clamp は core が担当する |
| `CollectionResolver` | recommendation / libraryQuery を参照 revision に固定して解決する。album / playlist は core が repository から読む。nil の場合は missingService |
| `HostOutputAvailable func() bool` | GUI の実際の出力可否を返す。headless では hostAudio を利用可能としない |
| Clock / IDs / HostDeviceID / BootEpoch | 時計・採番を注入し、同一起動の boot epoch とホスト identity を全 adapter で共有する |

## 起動順序（core 実装後）

1. repository、同一起動の BootEpoch、Clock、ID generator を用意する。
2. 媒体・collection・loudness・directive・invalidation の adapter と core を構築する。
3. `Core.Recover(ctx)` を serving 前に一度だけ実行する。失敗したまま受付を開始しない。
4. open session ごとに一回の commit で interrupted / hostRestart、epoch 増分、boot epoch 更新、pending 破棄、旧 attachment の detached を確定する。
5. facade の Playback / Media / Offline を接続し、dispatcher / transport の受付を開始する。engine は新しい instance として attach し、再開は明示要求による。

現在のコードにはこの core 起動経路は存在しない。server は今回の編集範囲外。

## P2-03 への引継ぎ

`application.OfflineService` の8メソッドを実装し、`Deps.Offline` に設定する。offline と forwarded の report は facade で `ReconcileReport` へ分岐済み。Online の実装を重複させない。

履歴の append / report / reconcile は、最終的に一つの観測受理経路へ統合しなければならない。現時点でその core API は未実装。origin-sequence の恒久 receipt と occurrence の扱いを P1-01 の契約追補後に共有する。P2-03 が session・queue・directive を独自裁定する実装で代替しない。

## 検証・残作業

TDD のコマンド、出力、変更ファイル、コミット案は `internal/application/P2-01-TDD.md` を参照。`go.mod` / `go.sum` の変更と追加 module の依頼はない。git commit は行っていない。並行担当の `internal/media/**` は編集していない。

application の race テスト・vet と `go build ./...` は成功した。core の指定テストと core を含む vet は Go ソース未実装のため失敗。5000 / 100000 entry のコマンド性能は未測定であり、数値を保証していない。

統括・ホスト側では、まず契約追補と core 本体・全受入テスト・性能測定を完了する必要がある。その後 P2-04 が GUI/headless の outputs、ホスト engine の attach、実際の ack、接続断・再起動と三 transport の回復を確認する。現段階の fake による facade テスト成功を再生縦切りの完成と扱わない。
