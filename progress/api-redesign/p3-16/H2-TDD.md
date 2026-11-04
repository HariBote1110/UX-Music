# H2 の TDD・受入報告

git commit は行っていない。以下は orchestrator 向けの日本語コミット案。progress/INDEX.md は今回の編集対象外なので変更していない。API・生成物・go.mod/go.sum も変更していない。ビルドが更新する追跡済み実行ファイルは、検証後に HEAD の内容へ戻す。

## テストを先に追加した変更

| package | テスト・目的 | コミット案 |
|---|---|---|
| contracttest | phase3_*：実 runtime、library/playlist/lyrics/upload、pairing、sync、cache、relay、platform、YouTube、公開/私有 event、restart、移行、port override。registry から操作網羅を算出 | test: Phase 3 の実 runtime を各 transport で検証 |
| events | watermark_test：同一 commit の replay、restart、旧 directive でも cursor が後退しない | test: ChangeLog watermark と directive 再配送を検証 |
| playback | lifecycle_test：Commit 後・lock 外・Receipt 再送・解除後の callback | test: 再生 lifecycle 通知の確定順序を検証 |
| application | projections_test：FileLocator がなくても ready asset がある曲の localAudio | test: 共有 blob の可用性射影を検証 |
| apihttp | adapters_test：ローカル発行 media lease を読め、local 権限が渡らない | test: media lease の HTTP 権限境界を検証 |
| wailsapi | facade_test：InvokeUpload のメソッド表、runtime lifetime の取消し | test: Wails の本文転送と終了時取消しを検証 |
| server | apiruntime_lifecycle_test：共有 Repository は最後の runtime が閉じる | test: runtime と Repository の終了順序を検証 |

再開時点のライブラリ・playlist・歌詞・embed の既存 H2 差分を保持した。embed adapter は再開時点ですでに attach/report/detach へ接続されており、対象テストが通ったため、再実装していない。継承した Red の出力も保存する。

## Red と Green の証跡

以下のコマンドはすべて repository root から実行し、共通して `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod` を付ける。全文のログは同じディレクトリの txt。ログに含まれていた絶対パスや opaque 値は伏せる。

### contracttest・stream wiring

継承した Red：

```text
--- FAIL: TestPhase3UploadChunksAndCancel
error code = "invalid_request", want ""
FAIL ux-music-sidecar/internal/contracttest
```

継承した `TestTransportParity/nilPort` は、実 Library port への切替で成功するようになった。ケースを emptyTracks に変更し、成功応答・schema・transport parity・永続化不変の既存検査を維持した。server の metadata watermark は固定 0 から Broker の実値、downloadTracks/evictCache の availability は実サービスの true へ強めた。TestFacadeWiring も空の実 catalogue と registry から求めた全 bridge 操作の availability を検証するよう変更した。Wails の公開メソッド表には本文を別引数で運ぶ InvokeUpload を加えた。

追加 fixture の初回実行では、fake の schema 値・MTP eject の session ID・scanner の返却 file といったテスト構築の誤りも修正した。製品サービスの失敗を成功へ書き換えていない。HTTP readRelay は binary、native は直接 DTO のため、後者を registry.ResponseSchema で検証する。

`go test ./internal/contracttest -run TestPhase3StreamPortOverrides -count=1` の Red：

```text
--- FAIL: TestPhase3StreamPortOverrides
error code = "not_found", want ""
```

実装は server/apiruntime.go、apiruntime_streams.go の解決済み port を使う変更。通常の upload 本文は concrete Uploads、override があればその UploadService を使う。relay descriptor も Relay port を使う。

コミット案：`fix: upload と relay の本文経路にも port override を適用`

### 合成層・proposal cancellation

`go test ./internal/contracttest -run TestPhase3SyncProposal -count=1` の LAN Red：

```text
--- FAIL: TestPhase3SyncProposal/lan
error code = "precondition_failed", want ""
```

Jobs.CancelAtRevision が終端 Job を拒否するため、合成側の適用済み proposal hook に到達していなかった。phase3adapters/hooks.go で owner/scope と expected revision を検査し、成功済み proposal を CancelAppliedProposal に渡す。その他の取消しは既存 Jobs.CancelAtRevision に委譲する。LAN fixture はタイトルの適用と cancelOutcome=tooLate の永続結果まで検証する。

コミット案：`fix: 適用済み sync proposal の取消し結果を保存`

### apihttp・media lease と race

`go test ./internal/apihttp -run TestLocalMediaLeaseUsesRestrictedDevicePrincipal -count=1`：

```text
--- FAIL: TestLocalMediaLeaseUsesRestrictedDevicePrincipal
local lease rejected
```

auth.go は有効な local media lease を media.read の device principal に限定して受け入れる。upload の context は cancellation goroutine を開始する前に確定する。継承差分の最初の race 検証で、router.go の ctx 読取りと WithUploadTransfer の代入の競合を検出した。

```text
WARNING: DATA RACE
Router.invoke.func2: ctx.Done の読取り
Router.invoke: WithUploadTransfer による ctx の代入
```

修正後：

```text
ok ux-music-sidecar/internal/apihttp 28.741s
ok ux-music-sidecar/internal/wailsapi 4.423s
```

コミット案：`fix: media lease の権限を限定し upload context の競合を除去`

### events・watermark

`go test ./internal/events -run TestDirectiveReplayDoesNotRegressChangeLogWatermark -count=1`：

```text
--- FAIL: TestDirectiveReplayDoesNotRegressChangeLogWatermark
cursor=1 watermark=2
```

broker.go、cursor.go、subscription.go、outbox.go、envelope.go で内部配送 position と公開 ChangeLog sequence を分離した。旧 directive の再配送には購読 cursor の sequence 下限を適用する。

`go test ./internal/events -count=1`：

```text
ok ux-music-sidecar/internal/events 1.182s
```

asset の event は参照先の track ID を使う。public/private fixture と restart fixture は実 Repository の ChangeLog から期待値を計算する。availability fixture の最初の実行には、normalise 済み occurredAt を時刻型へ戻したテストの不備もあったため、payload だけを読むよう修正した。IPC の Unix socket 長制限に合わせて長いテスト名を短縮した。

コミット案：`feat: 公開 event を allowlist で射影し ChangeLog watermark を接続`

### playback・runtime lifetime

継承した `go test ./internal/playback -run TestLifecycle -count=1`：

```text
ok ux-music-sidecar/internal/playback 17.234s
```

Core の lifecycleScope が Commit 後の通知を public mutation の lock 解放後へ送る。composition.Attach は登録解除と実行完了待ちを所有する。embed adapter は Core の engine API を使い、gain adapter は既存の gain 計算を使う。

Wails lifetime の Red は NewWithLifetime がない build failure、Green は上記 race 実行。メソッドを増やさず constructor と request context を追加して、runtime cancel を Invoke/InvokeUpload に伝える。

`go test ./server -run TestLastRuntimeClosesRepository -count=1` の Red：

```text
--- FAIL: TestLastRuntimeClosesRepository
last runtime retained repository
```

`go test ./server -run 'TestLastRuntimeClosesRepository|TestRepositoryBoundary|TestRecoverOnBootFailure' -count=1`：

```text
ok ux-music-sidecar/server 30.146s
```

共有 store は最後の runtime が閉じる。注入 Repository は独立 runtime が閉じる。構築失敗時に既存共有 store を勝手に閉じない。Core 停止、composition、media、Jobs、event、stream、Repository の順を維持する。

コミット案：`feat: Phase 3 composition と再生 lifecycle を runtime に接続`

### server・暗黙の相対 DataDir

TestAppHelpersUseTemporaryData の Red は4 helper すべての `test helper retained a relative data directory`。app_sync_test.go に既存 helper と同じ t.TempDir を使う小さな入口を追加し、app_queue_test.go、app_remote_play_song_test.go、app_park_test.go、app_remote_play_event_test.go で未設定/相対の場合だけ呼ぶ。新しく作った test store は cleanup で閉じる。

`go test -race ./server -run 'TestAppHelpersUseTemporaryData|Test.*Queue|Test.*Park|TestRemotePlay' -count=1`：

```text
ok ux-music-sidecar/server 6.438s
```

コミット案：`test: legacy App helper の保存先を一時ディレクトリへ隔離`

### fixture の追加確認

library の artwork は clear の呼出だけでなく、PNG の local grant → artwork import job → album への set → getAlbum で一致 → clear まで検査する。cache は実 upload で共有 blob を作り、FileLocator を削除して localAudio と readMedia を照合し、lease 中の eviction 後も本文が残ることを検査する。

MTP close と CD eject は Job の terminal commit 後にも worker の解放が残るため、resource_busy の場合だけ deadline 付きで再試行する。それ以外の失敗を許容しない。Core の同じ entry を previous で再選択する確認も追加し、既存 epoch 判定で source callback が正しく発火することを確認した。ここには製品コードの追加修正は不要だった。

### contracttest・実 TLS の追加検証

`phase3_tls_test.go` は実 runtime 二個、別々の DataDir、production TLSConfig・credential verifier・pinning client・sync/media peer client を使う。外部 credential のみ seed し、HTTP 応答を既存 OpenAPI 検査へ渡す。`phase3_library_test.go` の既存 helper に Options を渡せる入口を抽出した。

初回の非 race 実行では、fixture 自体が media-resolutions/assets の URL を誤判定して失敗した。製品コードは変更せず、registry の実 URL に合わせた。

```text
--- FAIL: TestPhase3SyncPinnedTLS
unexpected peer operation
pinned TLS media download missing
```

`go test -race ./internal/contracttest -run 'TestPhase3SyncPinnedTLS|TestPhase3LibraryJobs' -count=1 -v -timeout=10m`：

```text
--- PASS: TestPhase3LibraryJobs (59.75s)
--- PASS: TestPhase3SyncPinnedTLS (84.72s)
ok ux-music-sidecar/internal/contracttest 146.098s
```

両 fixture とも許可された全 transport で実行した。全体 race 起動後に追加したため、全体検証とこの補完検証の二つのログを証跡とする。製品ソースは全体 race 起動後に変更していない。最新テストを含む vet も成功した。

コミット案：`test: 実 runtime 間の pinned TLS 同期と媒体取得を検証`

## 実装ファイルとコミット案

| package | 実装ファイル | コミット案 |
|---|---|---|
| server | apiruntime.go、apiruntime_dispatcher.go、apiruntime_ports.go、apiruntime_streams.go、apiruntime_events.go、apiruntime_playback.go、apiruntime_phase3_playback.go | feat: Phase 3 composition を server runtime に接続 |
| apihttp | auth.go、router.go、transfer.go | fix: 本文転送と lease の認証境界を接続 |
| application / librarycatalog | projections.go、catalog.go | fix: 共有 blob を持つ曲の localAudio を射影 |
| events | broker.go、cursor.go、envelope.go、outbox.go、subscription.go | feat: 配送順と ChangeLog watermark を分離 |
| playback | lifecycle.go、core.go、sessions.go、queue.go、reports.go、offline.go | feat: 再生確定後の lifecycle callback を追加 |
| phase3adapters | composition.go、hooks.go | fix: blob inventory と適用済み取消しの hook を接続 |
| nativebridge / wailsapi | core.go、facade.go | feat: upload bytes と runtime lifetime を transport に接続 |

TrackStatistics は公開 record であるため allowlist に残す。追加した public collection fixture の Red は `no event for trackStatistics`。従来どおり汎用 library.changed を出し、sync による Core 外の統計変更も通知する。Core の詳細な statisticsChanged は保持する。public/private fixture と Phase 2 end-to-end を再検証した。

## Refactor と文書

公開 contract と依存関係は保持し、旧 runtimeDevice を削除した。runtimeJobs は共有 jobs.Service に facade の型を合わせる薄い adapter とし、独自の状態を持たせない。port override は一箇所で解決する。新規・変更箇所に gofmt を適用し、既存の無関係な整形差分は残さない。

編集：H2.md、H2-TDD.md、INTEGRATION.md の H2 リスト、検証ログ txt。

コミット案：`docs: H2 の runtime 配線と受入結果を記録`

## 最終受入結果

対象9 package の全体 race は終了コード0。製品ソースを確定して実行し、起動後に追加した TLS fixture/helper 抽出は別の race 検証で補完した。race 検出はなく、skip は下記の既存サービス不一致6件だけ。

| コマンド（共通環境変数は上記） | 終了コード・結果 | 証跡 |
|---|---|---|
| go test -race -count=1 ./internal/contracttest ./internal/apihttp ./internal/events ./internal/playback ./internal/phase3adapters ./internal/application ./internal/librarycatalog ./internal/nativebridge ./internal/wailsapi -timeout=60m -v | 0、9 package 成功、6 skip | [全体 race](h2-race-final.txt) |
| go test -race ./internal/contracttest -run 'TestPhase3SyncPinnedTLS\|TestPhase3LibraryJobs' -count=1 -v -timeout=10m | 0、追加 TLS と helper 抽出を含む全許可 transport 成功 | [TLS 補完](h2-tls-race.txt) |
| go test ./server -count=1 -race -timeout=60m | 1、既知の TestMetadataLibrarySaveFailureRestoresFiles だけ失敗、509.607s。sqlite 非生成 | [server](h2-server-final.txt) |
| go test -count=1 ./internal/... -timeout=30m | 1、contracttest は成功。lyrics/MTP の既存固定時計 fixture だけ失敗（下記） | [全 internal](h2-internal-final.txt) |
| UXM_LEDGER_STRICT=1 go test ./internal/contracttest -run TestLegacyCoverageLedger -count=1 | 0 | [strict ledger](h2-ledger-final.txt) |
| go build $(go list ./... \| grep -v -E '^ux-music-sidecar$\|/api/fixtures\|/internal/contracttest$') と go build . | 両方0 | [packages](h2-build-packages.txt)、[root](h2-build-root.txt) |
| go vet ./server ./internal/contracttest ./internal/apihttp ./internal/events ./internal/playback ./internal/phase3adapters ./internal/application ./internal/librarycatalog ./internal/nativebridge ./internal/wailsapi | 0、出力なし | [vet](h2-vet-final.txt) |
| git diff --stat go.mod go.sum | 空 | 最終確認 |

表内のパイプ記号はコマンドの一部。全体検証には大型 schema の繰返し構築に備えて `-timeout=60m`（全 internal は30m）を加えた。race 検出は有効なまま。

```text
ok ux-music-sidecar/internal/contracttest 2518.479s
ok ux-music-sidecar/internal/apihttp 49.253s
ok ux-music-sidecar/internal/events 15.142s
ok ux-music-sidecar/internal/playback 44.463s
ok ux-music-sidecar/internal/phase3adapters 226.438s
ok ux-music-sidecar/internal/application 16.329s
ok ux-music-sidecar/internal/librarycatalog 90.224s
ok ux-music-sidecar/internal/nativebridge 12.724s
ok ux-music-sidecar/internal/wailsapi 7.861s
operation coverage: 143/143; missing=[]
```

registry と実呼出の記録から出力した操作別一覧は [h2-operation-coverage.txt](h2-operation-coverage.txt)。固定の手書き一覧は使っていない。root の .h2-*.log は保持分をこのディレクトリの txt へ移し、全て削除した。ビルドが変更した実行ファイルも復元し、go.mod/go.sum とともに差分がない。

## skip とサービス側の不一致

- TestPhase3SyncProposal/ipc、/bridge、/wails：`service bug: syncrunner.ProposeSyncMutation rejects the local principal used by registered bridge and Wails transports`
- TestPhase3Relay/ipc/descriptor、/bridge/descriptor、/wails/descriptor：`service bug: relayservice.ReadRelay requires a device principal despite registered bridge and Wails transports`

それぞれ syncrunner/proposal.go の proposalAccess/ProposeSyncMutation、relayservice/stream.go の ReadRelay が device principal のみを許可し、registry の bridge/Wails 登録と一致しない。所有サービスは編集禁止なので変更していない。native の OS-local principal を製品用 bypass で device へ偽装しない。relay の control/lease stream/終了 hook の fixture は skip の後も実行する。

## ホスト確認・選択・残るリスク

- 実行していないもの：Swift build、Xcode、Simulator、GUI、実音声、MTP/CD 実機。ホストでは公式 embed document と engine report、PCM tap、native ABI での bytes 引渡し、実 LAN の接続・証明書更新、遅い stream の revoke、実プロセス強制終了からの復旧を確認する。
- SyncPinnedTLS を追加し、二つの実 runtime/独立 DataDir と production TLSConfig・credential verifier・SPKI pinning・peer clients を loopback HTTPS で接続した。catalogue-first 時は media read がなく、downloadTracks 後に ready blob が公開されることを検証した。compaction 回復 fixture は引き続き fake peer 境界を使う。
- snapshot recovery は peer が一度 cursor_expired を返す compaction 境界の模擬。実 snapshot の生成/読取り/import は製品サービス。物理 DB の compaction 実行はこの fixture では行わない。
- operation 網羅は実呼出の記録で計算する。exposure fixture の不正入力や型付き拒否も含むため、全143操作の成功を保証する集計として扱わない。成功機能の証明は H2.md の fixture 行列。
- public asset が Track に未参照なら library.changed、参照済みなら対応 Track の availability.changed を出す。asset ID を trackId に流す不整合を避ける選択。
- Phase 3 plan の internal/jobs ChangeLog 追加は今回の編集禁止と競合するため実施しない。Notifier による公開 Job event は接続済み。PCM、transcoding、playlist entry sync、upload 再作成、relay registry/Receipt 保持上限、legacy App 撤去は対象外。
- 未設定 DataDir が暗黙の相対パスだった。queue/remoteCommand/park/remotePlayEvent の helper に絶対パスがなければ t.TempDir を割り当て、store の cleanup を追加した。既存 test の有効な保存先と assertions は保持する。
- 受入の最初の実行は既定/短い timeout に達した。大型 OpenAPI を繰返し構築する race fixture のため timeout を延長して再実行した。対象外 service の schema cache 化は加えていない。

## 全 internal 検証で見つかった固定時計の問題

変更していない lyricsservice/mtpservice の unit test が、service の Clock を 2026-11-03 00:00 UTC に固定し、Receipt の ExpiresAt をその24時間後に設定する。一方 Repository は snapshot 時の実時計で Receipt を除外する。実行時刻 2026-11-04 01時台 UTC では、作成直後の Receipt が期限切れとして見えなくなる。

- lyricsservice.TestAtomicMutations：同一 PutLyrics の再送が revision_conflict。
- mtpservice.TestAtomicAcceptanceAndIdempotency：同一 planning の再送が resource_busy。
- mtpservice.TestCommandIdempotency：同一 mkdir の再送が追加 commit。
- mtpservice.TestEndCommandReceiptReplay/false、/true：新 Service での close/eject Receipt 再送が not_found。

同じ対象だけの通常再実行でも再現した。診断用 Go overlay で**テスト内の固定日時だけ**を time.Now().UTC() に替えると、assertions を変えずに両 package の該当テストは成功した。元の service/test ファイルは変更せず、overlay は削除した。この診断実行は指定の通常受入の成功として数えない。

```text
ok ux-music-sidecar/internal/lyricsservice 0.881s
ok ux-music-sidecar/internal/mtpservice 2.097s
```

Repository/service/test の時計設計の整合は今回の編集範囲外。したがって通常の `go test -count=1 ./internal/...` の終了コードはこの既存 fixture 問題のため 1 のままである。環境制約による未実行ではなく、実行して再現・切分けた失敗として引き継ぐ。
