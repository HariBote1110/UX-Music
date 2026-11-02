# P2-01 facade の TDD 記録

2026-11-03。再生 core は契約不足のため未実装。根拠と他 unit への引継ぎは `internal/playback/INTEGRATION.md` を参照。以下は完成した application 境界の記録である。

## Red

変更ファイル: `internal/application/playback_test.go` のみ。既存 fixture と fakePorts を再利用して、19再生操作と media/offline の nil port を dispatcher から検証した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/application -run '^TestPlaybackFacade$' -count=1 -race
```

出力の抜粋（未配線の全再生操作と nil port の未登録操作で同様に失敗）:

```text
--- FAIL: TestPlaybackFacade (1.20s)
    --- FAIL: TestPlaybackFacade/operations (1.12s)
        --- FAIL: TestPlaybackFacade/operations/createPlaybackSession (0.00s)
            playback_test.go:228: createPlaybackSession: capability_unavailable: capability unavailable
    --- FAIL: TestPlaybackFacade/missing_services (0.08s)
        --- FAIL: TestPlaybackFacade/missing_services/createPlaybackSession (0.00s)
            playback_test.go:245: availability=false, reason="notImplemented"
FAIL
FAIL ux-music-sidecar/internal/application 2.795s
FAIL
```

コミット案: `test: Phase 2 の facade 配線と未提供サービスの検証を追加`

## Green

変更ファイル: `ports.go`、`facade.go`、新規 `playback.go`、`playback_test.go`、`facade_test.go`、`projections_test.go`（すべて `internal/application/`）。

port・route を接続し、offline を専用 port に移した。可用性テストにおける「未実装操作」の代表を今回実装した getQueue から listRelays に変更した。検証内容の弱化や削除は行っていない。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/application -count=1 -race
```

```text
ok  ux-music-sidecar/internal/application 5.377s
```

コミット案: `feat: Phase 2 の再生・媒体・オフライン操作を facade に接続`

## 追加の Red と Green

変更ファイル: `playback_test.go`。report の片方のサービスが利用可能でも、要求された batch の担当サービスが unavailable なら呼んではならないことを検証した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/application -run '^TestPlaybackFacadeReportServiceAvailability$' -count=1 -race
```

```text
--- FAIL: TestPlaybackFacadeReportServiceAvailability (1.05s)
    --- FAIL: TestPlaybackFacadeReportServiceAvailability/online (0.00s)
        playback_test.go:513: error=<nil>
    --- FAIL: TestPlaybackFacadeReportServiceAvailability/offline (0.00s)
        playback_test.go:513: error=<nil>
    --- FAIL: TestPlaybackFacadeReportServiceAvailability/forwarded (0.00s)
        playback_test.go:513: error=<nil>
FAIL
FAIL ux-music-sidecar/internal/application 2.699s
FAIL
```

`playback.go` を修正して batch の担当サービスの可用性を確認し、`facade.go` の既存判定を `serviceAvailability` へ抽出した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/application -count=1 -race
```

```text
ok  ux-music-sidecar/internal/application 5.575s
```

コミット案: `fix: report の batch 種別ごとに担当サービスの可用性を検査`

repository と両 report port がともに nil の場合も、ほかの操作と同じく missingService を優先する追加テストを実行した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/application -run '^TestPlaybackFacade/missing_report_service_without_repository$' -count=1 -race
```

```text
--- FAIL: TestPlaybackFacade (0.00s)
    --- FAIL: TestPlaybackFacade/missing_report_service_without_repository (0.00s)
        playback_test.go:276: availability=false, reason="missingRepository"
FAIL
FAIL ux-music-sidecar/internal/application 2.974s
FAIL
```

`playback.go` で両 port が nil の route は nil の port として登録し、既存のエラー優先順位を維持した。下記の最終 application テストで Green を確認した。

## Refactor と最終検証

変更ファイル: `facade.go` / `playback.go` でサービスの可用性判定を共通化。`playback_test.go` で capabilities の unavailable reason と relay の未提供を明示検査した。文書2件を許可範囲内に追加した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/application -count=1 -race
```

```text
ok  ux-music-sidecar/internal/application 5.589s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/application
```

出力なし、終了コード0。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go build ./...
```

```text
# ux-music-sidecar/cmd/spike-processtap
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/cmd/synctest
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/cmd/uxcore
ld: warning: ignoring duplicate libraries: '-lobjc'
```

終了コード0。fallback の部分 build は不要だった。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/playback -run 'TestDirectiveRecovery|TestSessionTargetLifecycle|TestQueueReplace|TestNextDecisions|TestObservationDedup' -count=1 -race
```

```text
FAIL ./internal/playback [setup failed]
# ./internal/playback
no Go files in /Users/yuki/GitHub/UX-Music-native-bridge/internal/playback
FAIL
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/playback ./internal/application
```

```text
no Go files in /Users/yuki/GitHub/UX-Music-native-bridge/internal/playback
```

両方とも終了コード1。再生 core の未実装による失敗であり、環境制約を理由とした失敗ではない。5000 / 100000 entry の実行時間は未測定。

コミット案: `refactor: facade のサービス可用性判定を共通化`

## 選択・残るリスク

- report の操作全体は Playback / Offline のどちらかが利用可能なら available とした。batch 単位の missingService 判定は要求時に行う。
- `getQueue` の配線追加に伴い、既存の未実装操作の回帰テストは listRelays を使う。
- 指定された progress 配下の文書パスは編集許可に含まれないため、引継ぎを `internal/playback/INTEGRATION.md` に置いた。統括側で移設する。
- core の状態遷移、target 競合、ack、観測の恒久 dedup、再起動 fencing、directive の秘匿 projection、性能は未実装・未検証。ここでの schema 検証は fake service の応答を対象とする。
- ホストでの確認と P1-01 / P2-00 / P2-03 / P2-04 への依頼は引継ぎ文書に記載。module の追加依頼はない。

コミットは一度も実行していない。
