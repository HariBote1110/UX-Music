# P2-05 TDD と検証記録

すべて repository root で `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod` を設定した。ネットワーク・追加 module・git commit・Swift / Xcode / Simulator は使用していない。以下の日本語コミットメッセージは統括向けの提案である。

## Red：契約追補と未配線を失敗で確認

変更ファイル：`internal/playback/gain_test.go`、`internal/offline/contract_additions_test.go`、`server/apiruntime_playback_test.go`。

コミット案：`test: Phase 2 のoffline配線とgain・phase・previousの契約を固定`

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/playback ./internal/offline ./server -run 'TestNormalisationGainDb|TestOfflineContractAdditions|TestRuntimePlaybackWiring$' -count=1
```

実出力（exit 1）：

```text
# ux-music-sidecar/internal/playback [ux-music-sidecar/internal/playback.test]
internal/playback/gain_test.go:12:10: undefined: NormalisationGainDb
internal/playback/gain_test.go:15:67: undefined: NormalisationGainDb
internal/playback/gain_test.go:16:5: undefined: NormalisationGainDb
internal/playback/gain_test.go:18:5: undefined: NormalisationGainDb
FAIL ux-music-sidecar/internal/playback [build failed]
--- FAIL: TestOfflineContractAdditions (0.24s)
    contract_additions_test.go:16: previous off: o/off/0002 play <nil>
    contract_additions_test.go:20: phase=playing want=paused
    contract_additions_test.go:20: phase=playing want=stopped
    contract_additions_test.go:20: phase=playing want=ended
    contract_additions_test.go:20: phase=playing want=failed
FAIL
FAIL ux-music-sidecar/internal/offline 0.742s
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
--- FAIL: TestRuntimePlaybackWiring (0.94s)
    apiruntime_playback_test.go:68: createOfflinePlaybackPlan unavailable
    apiruntime_playback_test.go:68: getOfflinePlaybackPlan unavailable
    apiruntime_playback_test.go:68: listOfflinePlanEntries unavailable
    apiruntime_playback_test.go:68: listOfflinePlanTransitions unavailable
    apiruntime_playback_test.go:68: ackOfflinePlaybackPlan unavailable
    apiruntime_playback_test.go:68: activateOfflinePlaybackPlan unavailable
    apiruntime_playback_test.go:68: retireOfflinePlaybackPlan unavailable
FAIL
FAIL ux-music-sidecar/server 1.516s
FAIL
```

構築後 baseline 修正前には、既存 `TestTransportParity|TestCrashCommitParity` も実行した。指定どおり、IPC / bridge / wails の fault が identity commit に当たり構築を失敗させ、settings revision 1対2、identity revisionDelta 1対0 の assertion が失敗することを確認した。

## Green：配線と契約消費

変更ファイル：`server/apiruntime.go`、`apiruntime_playback.go`、`hostengine_player.go`、`internal/playback/gain.go`、`queue.go`、`sessions.go`、`internal/offline/service.go`、`plans.go`、`transitions.go`、`reconcile.go`、上記テスト。`internal/application`・API・生成物・module は変更していない。

コミット案：`feat: offlineサービスを接続してGoの計算済みgainと最終phaseを反映`

上記と同じコマンドの実出力（exit 0）：

```text
ok  ux-music-sidecar/internal/playback 0.965s
ok  ux-music-sidecar/internal/offline 0.830s
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  ux-music-sidecar/server 1.462s
```

追加の Red：`TestOfflineFinalPhaseAuthority` と core / host の gain テストを先に追加した。session enum が terminal phase を持たないため、ended / failed の reconcile が失敗した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/offline ./internal/playback ./server -run 'TestOfflineFinalPhaseAuthority|TestSetProcessingGainDb|TestHostEngineDirectivesProcessingGainAuthority' -count=1
```

実出力（exit 1）：

```text
--- FAIL: TestOfflineFinalPhaseAuthority (0.81s)
    --- FAIL: TestOfflineFinalPhaseAuthority/ended (0.12s)
        contract_additions_test.go:42: invalid_request: invalid request
    --- FAIL: TestOfflineFinalPhaseAuthority/failed (0.11s)
        contract_additions_test.go:42: invalid_request: invalid request
FAIL
FAIL ux-music-sidecar/internal/offline 1.682s
ok  ux-music-sidecar/internal/playback 0.679s
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  ux-music-sidecar/server 0.551s
FAIL
```

offline の完了処理で terminal phase を stopped に対応させた後、5 phase はすべて成功した。gain fixture は実行してから期待 hash を固定した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/offline -run 'TestOfflineFinalPhaseAuthority|TestOfflineManifestGainFixture' -count=1 -v
```

実出力（exit 0）：

```text
=== RUN   TestOfflineFinalPhaseAuthority
=== RUN   TestOfflineFinalPhaseAuthority/playing
=== RUN   TestOfflineFinalPhaseAuthority/paused
=== RUN   TestOfflineFinalPhaseAuthority/stopped
=== RUN   TestOfflineFinalPhaseAuthority/ended
=== RUN   TestOfflineFinalPhaseAuthority/failed
--- PASS: TestOfflineFinalPhaseAuthority (0.71s)
    --- PASS: TestOfflineFinalPhaseAuthority/playing (0.23s)
    --- PASS: TestOfflineFinalPhaseAuthority/paused (0.11s)
    --- PASS: TestOfflineFinalPhaseAuthority/stopped (0.13s)
    --- PASS: TestOfflineFinalPhaseAuthority/ended (0.12s)
    --- PASS: TestOfflineFinalPhaseAuthority/failed (0.12s)
=== RUN   TestOfflineManifestGainFixture
    contract_additions_test.go:81: gain fixture hash=02cc28a1675b68e5cf0b9d854c9e6169e190213be2355e43613db5a934bcfd3f
--- PASS: TestOfflineManifestGainFixture (0.10s)
PASS
ok  ux-music-sidecar/internal/offline 1.247s
```

## Refactor：全transportの統合と回復

変更ファイル：`internal/contracttest/{helpers,fault,parity,exposure,phase2_helpers,phase2}_test.go`、`server/hostengine.go`、`hostengine_test.go`、`apiruntime_playback_view.go`、`apiruntime_offline_test.go`、`internal/offline/offline_test.go`、前段のテスト補強、P2-03 / P2-05 の統合記録。

コミット案：`test: 全transportでPhase 2の回復・隔離・offline照合を検証`

7シナリオを書いて実行し、実行時 schema 検証で core の旧 executionMode `offline` を検出した。`TestSessionTargetLifecycle` は LAN / IPC の target 復帰待ちで `state did not converge` になり、旧 epoch が live な host attachment を永久 fencing する不具合を検出した。検証を有効に保ち、公開 read model の enum 変換と host の idle / detach 区別を実装した。保存 enum 自体の修正は [統合記録](INTEGRATION.md) の P2-01 引継ぎ事項である。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/contracttest -run 'TestPhase2EndToEnd|TestSessionTargetLifecycle|TestOfflineToOnline' -count=1
```

修正後の実出力（exit 0）：

```text
# ux-music-sidecar/internal/contracttest.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  ux-music-sidecar/internal/contracttest 8.067s
```

購読を各 transport へ通し、初回配送を読んでから再接続する形に補強した。native stream の開始応答は公開 JSON operation の body ではなく transport 固有 handle なので、handle の形式を検査する。stream の各 EventEnvelope は公開 schema で検証する。成功 operation envelope と ApiError の schema 検証はすべての transport で有効である。

## 最終受入

コマンドと全実出力は [ACCEPTANCE.md](ACCEPTANCE.md)。contracttest 全体、全7シナリオの race、offline / playback / application / media の race、指定 server race、uxcore、C ABI、全体 build、指定 vet を実行した。
