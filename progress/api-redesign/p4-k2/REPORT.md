# P4-K2 契約追補

## 最終結果（今回の再開後検証）

項目1〜5はすべて完了。apigen・生成物一致・全 internal・両台帳・vet・root build・uxcore build・contracttest 全件 race は成功。server 全件 race は528件成功、指定済みの `TestMetadataLibrarySaveFailureRestoresFiles` のみ失敗し、data race / panic はない。`server/repository.sqlite*` は残留なし。今回の再開では製品コードを追加変更していない。

G1 と K2 の所有境界は下表と [hostengine-k2-hunks.txt](hostengine-k2-hunks.txt) に確定した。全 `hostengine.go` hunk は G1。K2 は EQ 適用・duration 採取・nullable 比較と必須 preamp fixture の変更だけを持つ。コミットは行っていない。

実 operation は147件。依頼にある152件との差異は schema property 名 `operationId` の5箇所で、操作漏れではない。前回の結果と Red ログも以下に保全しており、最新の全受入結果は「再開後」の各節を参照する。

## 再開時の棚卸し（2026-11-05）

| 項目 | 状態 | 既存作業と残り |
|---|---|---|
| 1 preamp | 完了・再検証前 | 必須 schema・生成物・旧設定移行・host executor・テストあり。G1 と K2 の差分境界を明記し、全受入を再実行する。 |
| 2 embed session | 一部完了 | descriptor・session 限定 loopback 文書・無効化テストあり。transport ごとの接続経路と relay descriptor を確認する。 |
| 3 output / duration | 完了・再検証前 | nullable projection と host 実測 duration・fixture・transport テストあり。 |
| 4 playback event | 完了・再検証前 | 既存 invalidation の利用と回帰テストあり。既存実装が初回から成功した項目。 |
| 5 pairing | 完了・再検証前 | 承認待ち backoff・API error 保持・実 CLI 承認 E2E あり。B4 更新後の全受入を再実行する。 |

未着手の機能実装はない。全件受入の今回実行、接続経路の最終確認、所有 hunk の確定と最終報告が残る。前回のログ・G1 の未コミット変更・`cmd/uxcore/ctest_v2/run.sh` の一時データディレクトリ修正は保持する。

## 実装結果

1. `Equaliser.preampDb` を必須の double（−24〜+24 dB）にした。APIRuntime の構築時、保存済み Settings にこのフィールドがなければ `0` を永続化する。既存の値とその他の設定は保つ。host executor は `setProcessing` の preamp・enabled・band gain を既存の `audio.Player.SetEqualizer` に渡す。App の executor wrapper でも転送する。
2. `EmbedSessionDescriptor` に `engineInstanceId`・`authorityEpoch`・最初の `deviceSequence`・`documentUrl` を追加し、`localDocumentHandle` を削除した。URL は runtime 所有の `127.0.0.1` listener が配信する既存の公式プレイヤー文書で、32 byte の乱数を含む path を使う。終了・期限・engine 交換・runtime 終了で無効になる。動画 ID を指定して文書を取得する公開 route は新 listener に存在しない。Host 照合・no-store・origin のみの Referer を設定した。tap / unmute は追加 operation にしていない。
3. `PlaybackSession.outputId` と `PlaybackPositionAnchor.durationMs` を必須 nullable にした。output は claim 済みの論理 output（`hostAudio` または `receiver/<deviceId>`）を返し、未 claim・detach・closed は null。duration は host の実測値を優先し、未取得なら現在の Track の秒数を Go で ms に変換する。不明は null。
4. controller の pause・play（再開）・seek と host の anchor/rate 更新は、着手時点で既存 `playback.transitioned` の playback invalidation を発行していた。新 event は増やさず、契約の説明と core・transport 越しの回帰テストを追加した。`playback.transitioned` は曲変更だけの通知ではなく、entryId が同じでも revision の通知を受けて getPlaybackSession を再読込する必要がある。read 時のポーリングで event を生成しない。
5. `PinningClient` は code session 作成後、HTTP 409 `resource_busy` に限って 100 ms → 200 ms → … → 最大 1 秒の backoff で confirm を再試行する。session の期限または caller context で終了する。既知 API code と付随メタデータを保持し、不明 code・壊れた応答だけ dependency_unavailable にする。実 CLI を別プロセスで起動し、`--sync-pair` 待機中にホストの `--pairing-approve` を常駐 IPC 経由で実行して成功するテストを internal/contracttest に追加した。

`phase4-plan.md`・`p4-00/survey.md`、B1b・B3b・K1・B4 修正 2 を読んだ。計画冒頭と survey の 143 operation は移行前の記録で、実 operation は147件（生成 registry と coverage も147件）。依頼と B4 報告の152件は `operationId:` の単純検索に schema property 5箇所が混ざった件数であり、件数表記に差異がある。K1 報告の147件と一致する。今回 operation 数は増やしていない。計画末尾の不足表と依頼の機能範囲は一致する。

## G1 と K2 の所有 hunk（再開時に確定）

G1 の `p4-g1/REPORT.md` 冒頭「修正1」と照合した。`git diff` は HEAD からなので、G1 の未コミット新規ファイルも一緒に見えている。K2 所有分だけの抽出は [hostengine-k2-hunks.txt](hostengine-k2-hunks.txt)。observer の新規ファイルについては、K2 が追加した duration・比較変更を取り除いた G1 の内容を比較元としている。

| ファイル | K2 所有の正確な変更 | G1 として保持するもの |
|---|---|---|
| `server/hostengine.go` | なし | nativebridge / playback import、nativeClock / nativeFFT / spectrum / observer field、constructor の初期化、run / finish / tick / discover / fence / directive の全 hunk。observer hook 接続も G1 修正1。 |
| `server/hostengine_player.go` | `execute` の `setProcessing` 内の `hostEqualiserPlayer` 判定から `CapabilityUnavailable` まで。末尾の `hostEqualiserPlayer` interface と `(*appHostPlayer).SetEqualizer` 全体。 | 既存コードを保持。現在のこのファイルの HEAD 差分はすべて K2。 |
| `server/hostengine_test.go` | `TestHostEngineDirectives` の入力 equaliser に `"preampDb": 0` を追加した1行だけ。 | その他は保持。 |
| `server/hostengine_observer.go`（G1 新規） | `snapshot.Duration > 0` から nullable ms を作る `var duration` の5行と、anchor の `DurationMs: duration` 1行。 | helper 本体・playing / rate 計算・ObserveHostState 呼出しは G1。 |
| `server/hostengine_observer_test.go`（G1 新規） | `reflect` import、`TestHostEngineObserverWriterPath` の anchor 比較を `reflect.DeepEqual` に変更、`TestHostEngineObservesActualState` の期待 anchor に実 snapshot の duration を入れる4行と比較を `reflect.DeepEqual` に変更。 | その他の recorder・writer / swap / actual state / error テスト全体は G1。 |
| `server/hostengine_preamp_test.go`（K2 新規） | 全体。 | なし。 |
| `server/hostengine_buffers.go` / `server/hostengine_buffers_test.go` | なし。 | 全体 G1。 |

`cmd/uxcore/**` は一切変更せず、orchestrator の `ctest_v2/run.sh` の一時 `UXM_USER_DATA_PATH` 修正も保持した。G1 を先に分離する場合は observer の duration と比較変更だけを K2 側へ残す。必須 preamp fixture と全生成物は K2 と同時に適用する。

## 生成型の変更（クライアント担当への引継ぎ）

| 型 | 変更 |
|---|---|
| Equaliser | `preampDb: number/double` 必須追加、−24〜+24 dB |
| EmbedSessionDescriptor | `engineInstanceId: EngineInstanceId`・`authorityEpoch: Sequence`・`deviceSequence: Sequence`・`documentUrl: string(uri)` を必須追加 |
| EmbedSessionDescriptor | `localDocumentHandle` を削除 |
| PlaybackSession | `outputId: string \| null` を必須追加 |
| PlaybackPositionAnchor | `durationMs: number/double \| null` を必須追加 |
| PlaybackTransitioned | 型の形は維持し、pause・resume・seek・anchor/rate 変更時の invalidation であることを明記 |

これらを内包する Settings / PlaybackSettings / PlaybackProcessing / SetProcessingDirectiveAction、各 response、event、永続レコードにも型変更が伝播する。OpenAPI のみを編集元にして Go・C・registry・Swift・TS を tools/apigen で再生成した。C の ABI layout は形を変えず fingerprint のみ変わる。Swift/TS 製品クライアントは変更していない。新 field の null/値ありと embed descriptor の fixture を Go・TS・生成 Swift FixtureTests に追加した。

## TDD

### Red

- 項目 1〜3 の契約：`tools/apigen/p4_k2_test.go`。必須 field・nullable・range・旧 handle 削除を検査。
- 項目 1 の実装：`server/hostengine_preamp_test.go`、`server/apiruntime_preamp_test.go`。前者は executor が EQ を適用しないこと、後者は保存済み Settings が補完されないことを検出。
- 項目 2・3 の transport：`internal/contracttest/p4_k2_test.go`。URL と読取 field の欠落を検出。
- listener 終了境界：`server/apiruntime_embed_document_test.go` で close 後に listener が再起動できることを Red にし、closed flag で防いだ。
- 項目 5：`internal/deviceservice/client_k2_test.go`、`internal/contracttest/p4_k2_test.go`。承認前の即時失敗・code の一律変換を検出。追加境界テストは 409 以外の resource_busy を再試行してしまう問題を検出。
- 項目 4：`internal/playback/p4_k2_test.go` は変更前から Green だった（`red-events-audit.txt`）。不足しているという仮説を否定したため、意図的に失敗させる実装変更は行っていない。

### Green・Refactor

- 契約・fixture：`api/openapi.yaml`、`api/fixtures/**`、`api/generated/**`、`tools/apigen/{main.go,p4_k2_test.go,templates/FixtureTests.swift,ts/test/fixtures.ts}`。
- playback projection：`internal/playback/{core.go,transactions.go,position_anchor.go,p4_k2_test.go}`。保存の共通出口で duration/output を投影し、読み取りは状態を進めない。projection の repository error は握りつぶさず mutation に返す。
- embed：`server/apiruntime{,_phase3_playback,_embed_document}.go`、`internal/officialyoutube/{embed,service}.go` と既存 fake。生成した descriptor の engine と epoch を report で照合する。listener は runtime 終了・構築失敗時に閉じる。
- EQ：`server/apiruntime_settings_migration.go`、`server/hostengine_player.go` と preamp テスト。
- G1 hook：`server/hostengine_observer.go` に duration 実測を追加。`server/hostengine_observer_test.go` は nullable pointer 追加に合わせ、既存比較を値の比較にした。G1 の他の変更は保持した。`server/hostengine_test.go` の setPlaybackProcessing 入力にも必須 preampDb=0 を加えた（全件 race で欠落を検出してから更新）。
- pairing：`internal/deviceservice/{client.go,client_k2_test.go}`。HTTP status は private wrapper に保持し、API error の復元と再試行条件を分離した。省略された error details が typed nil 経由で details:null に変わる問題も Red で検出して修正した。
- 既存テスト：`internal/playback/facade_test.go` の必須 preamp を補い、`internal/offline/{offline_test,contract_additions_test}.go` の manifest hash を実行結果から更新した。hash の変化は manifest 内の Equaliser JSON に `preampDb:0` が追加されたためで、順序・遷移・gain の既存検査は維持した。
- transport / CLI：`internal/contracttest/p4_k2{,_cli}_test.go`、`server/apiruntime_embed_document_test.go`。server/cli_* と cmd/** は編集していない。

ID・revision・pin・並び順・ack・状態などの期待値は実サービスが返す値から取った。帯域 gain と preamp の値はテスト入力を実行して得る processing と照合する。

## 検証コマンドと出力

すべての Go コマンドに `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod` を付けた。Swift build・Xcode・GUI・実音声は実行していない。以下に実行ログの末尾を記録する。

### Red: 契約

`go -C tools/apigen test -count=1 -run TestP4K2Contract ./...`（`red-contract.txt` 末尾）

```text
--- FAIL: TestP4K2Contract (0.13s)
    p4_k2_test.go:18: missing required Equaliser.preampDb
    p4_k2_test.go:18: missing required EmbedSessionDescriptor.engineInstanceId
    p4_k2_test.go:18: missing required EmbedSessionDescriptor.authorityEpoch
    p4_k2_test.go:18: missing required EmbedSessionDescriptor.deviceSequence
    p4_k2_test.go:18: missing required EmbedSessionDescriptor.documentUrl
    p4_k2_test.go:18: missing required PlaybackSession.outputId
    p4_k2_test.go:18: missing required PlaybackPositionAnchor.durationMs
    p4_k2_test.go:23: obsolete document handle
FAIL
FAIL	ux-music/tools/apigen	0.511s
FAIL
```

### Red: preamp executor

`go test -count=1 ./server -run TestP4K2HostPreamp`（`red-preamp.txt` 末尾）

```text
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
--- FAIL: TestP4K2HostPreamp (0.00s)
    hostengine_preamp_test.go:27: equaliser={Active:false Preamp:0 Bands:[]} contract={"bands":[{"frequencyHz":1000,"gainDb":2,"q":1}],"enabled":true}
FAIL
FAIL	ux-music-sidecar/server	0.534s
FAIL
```

### Red: 保存済み設定

`go test -count=1 ./server -run TestP4K2StoredPreampMigration`（`red-migration.txt` 末尾）

```text
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
--- FAIL: TestP4K2StoredPreampMigration (4.12s)
    apiruntime_preamp_test.go:23: stored settings not migrated: {"cache":{"evictionPolicy":"manual","minimumFreeBytes":"0","preferredProfile":"original","quotaBytes":"0"},"import":{"cdRipMode":"secure","discEncoding":{"format":"flac"}},"library":{"importPolicy":"copy","scanPolicy":"manual"},"platform":{"hiddenOutputIds":[]},"playback":{"defaultRepeat":"off","defaultShuffle":false,"defaultVolume":1,"equaliser":{"bands":[],"enabled":false},"liveCorrection":false,"normalisation":false,"selectionPolicy":"normal","targetLufs":-18},"revision":"0"}
FAIL
FAIL	ux-music-sidecar/server	4.650s
FAIL
```

### Red: 承認待ちのサービス経路

`go test -count=1 ./internal/contracttest -run TestP4K2CodePairPeerAfterHostApproval`（`red-pairing-e2e.txt` 末尾）

```text
# ux-music-sidecar/internal/contracttest.test
ld: warning: ignoring duplicate libraries: '-lobjc'
--- FAIL: TestP4K2CodePairPeerAfterHostApproval (3.21s)
    p4_k2_test.go:84: pairPeer failed before host approval: &{Code:dependency_unavailable CurrentRevision:<nil> Details:<nil> Message:dependency unavailable RequiredCapability:<nil> ResourceId:<nil> RetryAfterMilliseconds:<nil> Retryable:false}
FAIL
FAIL	ux-music-sidecar/internal/contracttest	3.720s
FAIL
```

### Red: API error code

`go test -count=1 ./internal/deviceservice -run TestP4K2`（`red-pairing.txt` 末尾）

```text
        client_k2_test.go:38: error=dependency_unavailable: dependency unavailable want method_not_allowed
    --- FAIL: TestP4K2PairingErrors/not_found (0.00s)
        client_k2_test.go:38: error=dependency_unavailable: dependency unavailable want not_found
    --- FAIL: TestP4K2PairingErrors/payload_too_large (0.00s)
        client_k2_test.go:38: error=dependency_unavailable: dependency unavailable want payload_too_large
FAIL
FAIL	ux-music-sidecar/internal/deviceservice	0.453s
FAIL
```

### Red: confirm の HTTP status

`go test -count=1 ./internal/deviceservice -run TestP4K2PairingWaitEnds/wrongStatus`（`red-confirm-status.txt` 末尾）

```text
--- FAIL: TestP4K2PairingWaitEnds (0.16s)
    --- FAIL: TestP4K2PairingWaitEnds/wrongStatus (0.16s)
        client_k2_test.go:82: error=deadline_exceeded: deadline exceeded want resource_busy
FAIL
FAIL	ux-music-sidecar/internal/deviceservice	0.551s
FAIL
```

### Red: error details の省略

`go test -count=1 ./internal/deviceservice -run TestP4K2PairingErrors`（`red-error-details.txt` 末尾）

```text
    --- FAIL: TestP4K2PairingErrors/not_found (0.00s)
        client_k2_test.go:53: absent error details became present
    --- FAIL: TestP4K2PairingErrors/capability_unavailable (0.00s)
        client_k2_test.go:53: absent error details became present
FAIL
FAIL	ux-music-sidecar/internal/deviceservice	0.471s
FAIL
```

### Red: listener の終了

`go test -count=1 ./server -run ^TestP4K2DocumentCannotRestartAfterClose$`（`red-document-close.txt` 末尾）

```text
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
--- FAIL: TestP4K2DocumentCannotRestartAfterClose (0.00s)
    apiruntime_embed_document_test.go:85: closed runtime restarted the document listener
FAIL
FAIL	ux-music-sidecar/server	0.530s
FAIL
```

### 項目 4 の既存動作（変更前から成功）

`go test -count=1 ./internal/playback -run TestP4K2`（`red-events-audit.txt` 末尾）

```text
ok  	ux-music-sidecar/internal/playback	0.689s
```

### Green: K2 の全 transport と実 CLI

`go test -count=1 -v ./internal/contracttest -run ^TestP4K2 -timeout=3m`（`green-k2-final.txt` 末尾）

```text
=== RUN   TestP4K2PreampContract/lan
    p4_k2_test.go:175: LAN GET /v1/identity: {"apiMajor":1,"requestId":"p2_1029","operation":"getIdentity","result":{"apiMajor":1,"contractFingerprint":"4bc86b95bb30c724305deddebd7ee39808d96985d7cdc3929addbc4620c05868","contractVersion":"1.0.0","deviceId":"dev_4a4b776c-99ea-4fb8-b937-e7daa2bd2b67","displayName":"YukinoMac-mini.local","roles":["host"]},"snapshotCursor":"cjE6Mg","eventWatermark":"1"}
=== RUN   TestP4K2PreampContract/ipc
=== RUN   TestP4K2PreampContract/bridge
=== RUN   TestP4K2PreampContract/wails
--- PASS: TestP4K2PreampContract (7.18s)
    --- PASS: TestP4K2PreampContract/lan (1.81s)
    --- PASS: TestP4K2PreampContract/ipc (1.88s)
    --- PASS: TestP4K2PreampContract/bridge (1.76s)
    --- PASS: TestP4K2PreampContract/wails (1.73s)
PASS
ok  	ux-music-sidecar/internal/contracttest	35.342s
```

### Green: server の K2

`go test -count=1 ./server -run TestP4K2`（`green-server-final.txt` 末尾）

```text
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  	ux-music-sidecar/server	5.335s
```

### 受入: apigen

`go -C tools/apigen test -count=1 ./...`（`accept-apigen.txt` 末尾）

```text
ok  	ux-music/tools/apigen	21.326s
```

### 受入: 生成差分なし

`go -C tools/apigen run . check`（`accept-generated.txt` 末尾）

```text
Generated files match the contract.
```

### 受入: 両台帳

`UXM_LEDGER_STRICT=1 go test -count=1 ./internal/contracttest -run 'TestLegacyCoverageLedger|TestClientDecisionLedger'`（`accept-ledgers-final.txt` 末尾）

```text
# ux-music-sidecar/internal/contracttest.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  	ux-music-sidecar/internal/contracttest	0.920s
```

### 受入: vet

`go vet ./internal/... ./server ./cmd/...`（`accept-vet-final.txt` 末尾）

```text
（出力なし、終了値 0）
```

### 受入: root build

`go build -o /dev/null .`（`accept-build-final.txt` 末尾）

```text
# ux-music-sidecar
ld: warning: ignoring duplicate libraries: '-lobjc'
```

### 既存 B4 診断テスト（除外不要）

`go test -race -count=1 ./server -run ^TestServiceCLICodePairRequiresLocalApproval$ -timeout=60s`（`b4-diagnostic-final.txt` 末尾）

```text
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ld: warning: '/private/var/folders/6p/lqsdh9814kg7g1wggpf9h6lw0000gn/T/go-link-426060853/000037.o' has malformed LC_DYSYMTAB, expected 98 undefined symbols to start at index 1626, found 95 undefined symbols starting at index 1626
ok  	ux-music-sidecar/server	45.368s
```

全 internal と race の最終結果は末尾に追記する。race は runtime 構築に時間がかかるため `-timeout=60m -v` を追加した。CLI subprocess テストの起動待ちは 15 秒から 60 秒、子テストの上限は 30 秒から 2 分にした。製品 session の 120 秒の期限と、承認前に終了しないこと・承認後の成功という期待は変更していない。

## ホストでの確認

- clean worktree で Go の全受入を再実行し、生成 Swift package の FixtureTests と Mac/iOS/TV/Watch、Wails の TS build を確認する。
- EQ の preamp ±24 dB、無効化、再起動後の旧 Settings 補完、実音声への適用を確認する。
- WebView は documentUrl をそのまま load し、descriptor の engineInstanceId / authorityEpoch / deviceSequence で report する。終了後・5 分経過後・engine 交換後の再 load が失敗することを確認する。tap と unmute は native executor で結線する。
- Mac と Wails を同時に接続し、pause・resume・seek の反映を playback event で行う。rate の通知も既存 HostStateObserver から受ける。現契約には再生速度を変更する controller operation 自体はないため、追加していない。
- 2 台の CLI で code invitation → sync-pair 待機 → pairing-list → pairing-approve → 成功、拒否・誤コード・期限切れ・SIGINT の終了を確認する。

## 追加判断とリスク

- outputId は listOutputs の論理 output。OS の物理 audio device ID ではない。setPlaybackOutput が現在公開している単位と揃えた。
- host 実測の duration が正のときに使用し、0 は未取得として Track に fallback する。曲変更時は以前の duration を破棄する。
- preamp は EQ 有効時だけ DSP に適用し、normalisation gain と混ぜない。native の帯域処理は既存エンジンの帯域順を使う。
- embed URL は bearer capability なので、クライアントでログや永続設定に保存しない。終了済みの再 begin（同一 request ID）の replay は precondition_failed とする。文書は既存プレイヤーテンプレートを使うため、クライアント側の message と WebView/tap 統合はホストで確認が必要。
- 期限到達時に URL/report は拒否する。文書の既読キャッシュは no-store、runtime shutdown で listener を閉じる。既存設計同様、embed/session の情報はメモリ保持で再起動をまたがない。
- 既存 `server/cli_services_test.go` の `TestServiceCLICodePairRequiresLocalApproval` は confirm を一度だけ観測する構造で、再試行時は観測チャネルによって応答が保留される。8 秒の診断は runtime 構築中に時間切れだったが、60 秒の実行では通信期限で終了してテスト自体は成功した（45.368 秒）。ファイルは保持し、最終 server race で除外しない。承認後に成功する動作は internal の実 CLI subprocess テストで保証する。
- 既知の `TestMetadataLibrarySaveFailureRestoresFiles` の失敗は修正対象外。
- go.mod / go.sum・tracked ux-music-sidecar binary・クライアント製品コード・B4 所有ファイルは変更していない。コミットと共有 index / version の更新は依頼の編集範囲に従って行っていない。

## コミット案（テスト → 実装 → 文書）

1. `test: preamp と embed セッションおよび承認待ちペアリングの契約を検証`
2. `feat: 再生契約の追補とホスト実装およびペアリング承認待ちを追加`
3. `docs: P4-K2 の生成型変更と受入結果および実機確認項目を記録`


### 受入: 全 internal

`go test -count=1 ./internal/...`（`accept-internal-final.txt` 末尾）

```text
ok  	ux-music-sidecar/internal/playlistservice	3.763s
ok  	ux-music-sidecar/internal/relayservice	7.214s
ok  	ux-music-sidecar/internal/repository	8.133s
ok  	ux-music-sidecar/internal/scanner	0.368s
?   	ux-music-sidecar/internal/storage	[no test files]
ok  	ux-music-sidecar/internal/store	4.897s
ok  	ux-music-sidecar/internal/syncprotocol	25.902s
ok  	ux-music-sidecar/internal/syncrunner	41.767s
ok  	ux-music-sidecar/internal/uploadservice	20.908s
ok  	ux-music-sidecar/internal/uxsync	0.703s
ok  	ux-music-sidecar/internal/wailsapi	0.579s
ok  	ux-music-sidecar/internal/youtube	0.380s
```


### 受入: uxcore build

`bash scripts/build-uxcore.sh "$(mktemp -d)"`（`accept-uxcore-final.txt` 末尾）

```text
uxcore ABI verified: legacy=14 v2=15 union=29 symbols and snapshot fields
```


### Green: 実 CLI の race

`go test -race -count=1 -v ./internal/contracttest -run ^TestP4K2CLIApprovalEndToEnd$ -timeout=3m`（`green-cli-race-final.txt` 末尾）

```text
ld: warning: '/private/var/folders/6p/lqsdh9814kg7g1wggpf9h6lw0000gn/T/go-link-2045733037/000037.o' has malformed LC_DYSYMTAB, expected 98 undefined symbols to start at index 1626, found 95 undefined symbols starting at index 1626
=== RUN   TestP4K2CLIApprovalEndToEnd
--- PASS: TestP4K2CLIApprovalEndToEnd (34.62s)
PASS
ok  	ux-music-sidecar/internal/contracttest	36.284s
```


### Green: 既存 host directive fixture

`go test -race -count=1 -v ./server -run ^TestHostEngineDirectives$ -timeout=3m`（`green-host-directives-race.txt` 末尾）

```text
ld: warning: '/private/var/folders/6p/lqsdh9814kg7g1wggpf9h6lw0000gn/T/go-link-1687987498/000037.o' has malformed LC_DYSYMTAB, expected 98 undefined symbols to start at index 1626, found 95 undefined symbols starting at index 1626
=== RUN   TestHostEngineDirectives
--- PASS: TestHostEngineDirectives (17.47s)
PASS
ok  	ux-music-sidecar/server	19.151s
```

server の初回全件 race（1217.536 秒）は、既知の metadata 失敗とこの必須 field の fixture 欠落だけだった。修正後の全件結果を次に記録する。


### 受入: server 全件 race（最終版）

`go test -race -count=1 -v ./server -timeout=60m`（`accept-server-race-final.txt`）

528 件成功、失敗は指定済みの TestMetadataLibrarySaveFailureRestoresFiles のみ。race 検出なし。

```text
--- FAIL: TestMetadataLibrarySaveFailureRestoresFiles (0.16s)
=== RUN   TestSanitiseTargetLoudness/正の値は既定値
=== RUN   TestSanitiseTargetLoudness/下限より小さい値は既定値
--- PASS: TestSanitiseTargetLoudness (0.00s)
    --- PASS: TestSanitiseTargetLoudness/通常の設定値 (0.00s)
    --- PASS: TestSanitiseTargetLoudness/NaN_は既定値 (0.00s)
    --- PASS: TestSanitiseTargetLoudness/Inf_は既定値 (0.00s)
    --- PASS: TestSanitiseTargetLoudness/ゼロは既定値（未設定とみなす） (0.00s)
    --- PASS: TestSanitiseTargetLoudness/正の値は既定値 (0.00s)
    --- PASS: TestSanitiseTargetLoudness/下限より小さい値は既定値 (0.00s)
FAIL
FAIL	ux-music-sidecar/server	1201.646s
FAIL
```


## 再開後の確認（2026-11-05）

再開後は既存実装を読み直し、追加の製品コード変更は行っていない。項目2の接続経路は、local IPC・bridge・Wails が同じ `runtimeEmbed.Begin` から descriptor を受け取り、HTTP transport の media / relay stream 処理を経由せず、runtime 専有 listener の `documentUrl` に直接接続する。`beginEmbedSession` は local 専用であり LAN では公開しない。既存 transport テストは各 URL へ実際に GET し、その descriptor の engine / epoch / sequence を使った report と、end 後の404まで検査する。従って media / relay の port 置換処理には今回の変更を加えない。

G1 修正1との所有境界は上表と抽出 hunk に記録した。生成 Swift / TS の製品側移行と実音声の確認は orchestrator 側で行う。

### 再開後: apigen（Go・TS fixture・生成再現性）

`GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go -C tools/apigen test -count=1 ./...`。終了値0。[resume-apigen.txt](resume-apigen.txt) の末尾:

```text
ok  	ux-music/tools/apigen	24.320s
```

### 再開後: 生成物の一致

`GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go -C tools/apigen run . check`。終了値0。別ディレクトリへ再生成した内容と全生成物を比較する。[resume-generated.txt](resume-generated.txt) の末尾:

```text
Generated files match the contract.
```

### 再開後: strict legacy / client decision 台帳

`GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod UXM_LEDGER_STRICT=1 go test -count=1 ./internal/contracttest -run 'TestLegacyCoverageLedger|TestClientDecisionLedger'`。終了値0。[resume-ledgers.txt](resume-ledgers.txt) の末尾:

```text
# ux-music-sidecar/internal/contracttest.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  	ux-music-sidecar/internal/contracttest	0.721s
```

### 再開後: vet / root build / uxcore build

- `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/... ./server ./cmd/...`。終了値0。[resume-vet.txt](resume-vet.txt) は出力なし。
- `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go build -o /dev/null .`。終了値0。[resume-build.txt](resume-build.txt) の末尾:

```text
# ux-music-sidecar
ld: warning: ignoring duplicate libraries: '-lobjc'
```

`GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod bash scripts/build-uxcore.sh "$(mktemp -d "$PWD/.gocache/k2-uxcore.XXXXXX")"`。終了値0。出力先は依頼の書込制限に合わせリポジトリ内の一時ディレクトリとした。[resume-uxcore.txt](resume-uxcore.txt) の末尾:

```text
uxcore ABI verified: legacy=14 v2=15 union=29 symbols and snapshot fields
```

全 internal・contracttest 全件 race・server 全件 race は foreground で終了まで確認した。結果は以下の「再開後」の各節に記録した。


### 件数記述の差異

`api/openapi.yaml` の `^      operationId: ` と生成 registry の `^\t\{ID: ` をそれぞれ数えた。実 operation は147件、`operationId` という schema property が5箇所で、単純検索は152箇所になる。依頼文・B4 報告の152 operation とはこの点だけ差異があり、K1 報告と contract coverage の147/147は一致する。機能の追加漏れを示す差異ではない。[resume-operation-count.txt](resume-operation-count.txt):

```text
OpenAPI の実 operation: 147
生成 registry の operation: 147
operationId という schema property: 5
単純検索の合計: 152
```


### 再開後: 全 internal

`GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 ./internal/...`。終了値0。[resume-internal.txt](resume-internal.txt) の末尾:

```text
ok  	ux-music-sidecar/internal/playlistservice	3.195s
ok  	ux-music-sidecar/internal/relayservice	7.106s
ok  	ux-music-sidecar/internal/repository	8.951s
ok  	ux-music-sidecar/internal/scanner	0.348s
?   	ux-music-sidecar/internal/storage	[no test files]
ok  	ux-music-sidecar/internal/store	5.329s
ok  	ux-music-sidecar/internal/syncprotocol	28.340s
ok  	ux-music-sidecar/internal/syncrunner	43.942s
ok  	ux-music-sidecar/internal/uploadservice	22.063s
ok  	ux-music-sidecar/internal/uxsync	0.473s
ok  	ux-music-sidecar/internal/wailsapi	0.532s
ok  	ux-music-sidecar/internal/youtube	0.612s
```


### 再開後: K2 の全 contracttest（全件 race 内）

`GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -race -count=1 -v ./internal/contracttest -timeout=60m` の実行中、K2 の全ケースが成功した。URL の各接続経路と実 CLI の承認 E2E を含む。機能項目1〜5と接続経路の確認は完了、既存回帰を含む全件もその後成功した。[resume-contract-race.txt](resume-contract-race.txt) の該当出力:

```text
--- PASS: TestP4K2CLIProcess (0.00s)
--- PASS: TestP4K2CLIApprovalEndToEnd (30.84s)
--- PASS: TestP4K2ReadModel (53.48s)
--- PASS: TestP4K2EmbedDocument (40.10s)
--- PASS: TestP4K2CodePairPeerAfterHostApproval (27.00s)
--- PASS: TestP4K2ControllerInvalidations (54.03s)
--- PASS: TestP4K2PreampContract (53.60s)
```


### 再開後: server 全件 race

`GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -race -count=1 -v ./server -timeout=60m`。終了値1、成功528件。失敗は指定済みの `TestMetadataLibrarySaveFailureRestoresFiles` だけで、data race / panic はない。[resume-server-race.txt](resume-server-race.txt) の失敗名と末尾:

```text
--- FAIL: TestMetadataLibrarySaveFailureRestoresFiles (0.22s)
    --- PASS: TestSanitiseTargetLoudness/正の値は既定値 (0.00s)
    --- PASS: TestSanitiseTargetLoudness/下限より小さい値は既定値 (0.00s)
FAIL
FAIL	ux-music-sidecar/server	1237.571s
FAIL
```

終了後の `server/repository.sqlite*` 残留はない（Python の `Path('server').glob('repository.sqlite*')` で確認、空配列）。


### 再開後: contracttest 全件 race（最終）

`GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -race -count=1 -v ./internal/contracttest -timeout=60m`。終了値0、49ケース成功、失敗0、data race / panic なし。`-v` は進捗と個別結果確認用、timeout は全件の実行時間に合わせた。除外したテストはない。stream port 差し替え・relay descriptor / 接続・K2 の全 transport・CLI 承認 E2E をすべて含む。[resume-contract-race.txt](resume-contract-race.txt) の末尾:

```text
operation invocation: transferMtpFiles map[bridge:2 ipc:1 wails:2]
operation invocation: updateDevice map[bridge:2 ipc:1 wails:2]
operation invocation: updatePlaylist map[bridge:2 ipc:1 lan:1 wails:2]
operation invocation: updateSettings map[bridge:15 ipc:14 wails:15]
operation invocation: updateTrackMetadata map[bridge:2 ipc:1 lan:1 wails:2]
operation invocation: writeUpload map[bridge:7 ipc:6 lan:4 wails:7]
operation coverage: 147/147; missing=[]
ok  	ux-music-sidecar/internal/contracttest	3152.971s
```

### 再開後: Refactor・保全確認

再開後は追加の Refactor を行っていない。最終の `git diff --check`、変更対象 Go ファイルの `gofmt -l` は出力なし・終了値0。`git diff --exit-code -- go.mod go.sum ux-music-sidecar` も出力なし・終了値0。`server/repository.sqlite*` の残留は空配列。[resume-final-checks.txt](resume-final-checks.txt) にコマンド・出力を保存した。

```text
server/repository.sqlite* の残留: []
依存ファイルと tracked binary: HEAD 差分なし
```

今回の再開で残っていた「項目2の接続経路」「G1 / K2 所有 hunk」「全件受入」「最終報告」はすべて完了した。Swift / TS 製品クライアントの移行・実機の WebView / tap / unmute・実音声は上記「ホストでの確認」に引き継ぐ。B4 の実同期で使う NetworkProbe の注入や mDNS は別件であり、今回の承認 E2E 成功はそれらを検証したものではない。
