# P4-K1 契約追補 作業報告

## 再開時の棚卸し

- 完了：不足する契約・サービスを検出する Red テストを追加し、失敗ログを保存済み（`red-contract.txt`、`red-runtime.txt`、`red-anchor.txt`）。OpenAPI の追補と生成物の初回更新済み。
- 途中：委譲マーカーの台帳判定。テストと実装の差分があり、再検証が必要。
- 未着手：Go サービスのセッション読取モデル・ホスト状態アンカー・再生順・collection shuffle・推薦曲一覧・ローカル承認の実装、操作カタログ追記、全受入確認。
- 他担当の `cmd/**`・`server/app*`・`server/cli_*`・`server/hostengine*` の差分は保持し、本単位では変更しない。
- ユーザー指示により commit は行わず、依存ファイル・バージョン・対象外 index は変更しない。

## 実装結果

1. `PlaybackSession` に `currentEntryId`（空なら null）・`volume`・`positionAnchor` を追加した。作成・コマンド・engine report・offline reconcile と同じ transaction で保存し、read だけでは時刻や revision を進めない。`listPlaybackSessions(query.target="host")` はホストを target にした open session を返す。
2. `listPlaylistRecommendationTracks` は `TrackPage` を返し、通常の `listTracks` と同じ共通 projection を通す。既存の `tracksPageRef.cursor` と `selectionVersion` を受け取り、選択順を維持してページングする。
3. `getQueue(query.order="original"|"play")` を追加した。省略は元順。どちらの表示でも `position` は元順、`playPosition` は Go が解決した再生順を表す。cursor は表示順に束縛する。
4. collection source の `replaceQueue` は `<kind>:<id>` の shuffle 設定を同じ repository snapshot から読む。on/off を優先し、inherit・未設定は `PlaybackSettings.defaultShuffle` を使う。inline はセッションの policy を保つ。開始位置は shuffle 前の occurrence を選ぶ。
5. `listPairingSessions`・`approvePairingSession`・`rejectPairingSession` を local IPC/bridge/Wails のみに追加した。`confirmPairingSession` は端末のコード確認であり、ホスト承認とは別なので維持した。承認前は `resource_busy`、拒否後は確認不可。candidate と invitationId は local の読取だけに投影する。
6. `P4-DELEGATED(<exact id>)` コメントで symbol を残した委譲を解消済みと扱う。別 ID・文字列リテラルは対象外とし、status 不一致の検査を残す。

`api/openapi.yaml` が唯一の編集元であり、生成物は `tools/apigen` で更新した。操作数は 143 → 147。Phase 4 計画・survey と依頼された既存状況に矛盾はない。AAC、native clock/FFT、dialog、lock は担当外のまま。

## Red

対象：`tools/apigen/p4_k1_test.go`、`internal/contracttest/p4_k1_test.go`、`internal/playback/position_anchor_test.go`、`internal/contracttest/client_decisions_test.go`。

- 前回の契約・runtime・host hook の失敗は元のログを保持した。
- 追加の境界確認で、同じ実測位置へのシーク時に表示推定位置が残ることを検出した。
- marker の判定を resolution に依存させない依頼の条件も失敗で確認してから修正した。

以下の Go コマンドはすべて `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod` を付けて実行した。環境の指示に従い commit は行っていない。

`go test -C tools/apigen -run TestP4K1Contract -count=1`（`red-contract.txt` 末尾）

```text
    p4_k1_test.go:19: missing ListPlaybackSessionsQuery.target
    p4_k1_test.go:19: missing PlaybackSession.currentEntryId
    p4_k1_test.go:19: missing PlaybackSession.volume
    p4_k1_test.go:19: missing PlaybackSession.positionAnchor
    p4_k1_test.go:18: missing schema PlaybackPositionAnchor
    p4_k1_test.go:29: missing operation listPlaylistRecommendationTracks
    p4_k1_test.go:29: missing operation listPairingSessions
    p4_k1_test.go:29: missing operation approvePairingSession
    p4_k1_test.go:29: missing operation rejectPairingSession
FAIL
FAIL	ux-music/tools/apigen	0.516s
FAIL
```

`go test ./internal/contracttest -run TestP4K1 -count=1`（`red-runtime.txt` 末尾）

```text
    --- FAIL: TestP4K1CollectionPreferenceAndPlayOrder/wails (1.36s)
        p4_k1_test.go:55: error code = "internal_error", want "": {"statusClass":5,"error":{"code":"internal_error","message":"internal error","retryable":false}}
--- FAIL: TestP4K1LocalPairingApproval (4.54s)
    --- FAIL: TestP4K1LocalPairingApproval/ipc (1.42s)
        p4_k1_test.go:83: unknown operation listPairingSessions
    --- FAIL: TestP4K1LocalPairingApproval/bridge (1.54s)
        p4_k1_test.go:83: error code = "not_found", want "": {"statusClass":4,"error":{"code":"not_found","message":"not found","retryable":false}}
    --- FAIL: TestP4K1LocalPairingApproval/wails (1.58s)
        p4_k1_test.go:83: error code = "not_found", want "": {"statusClass":4,"error":{"code":"not_found","message":"not found","retryable":false}}
FAIL
FAIL	ux-music-sidecar/internal/contracttest	22.599s
FAIL
```

`go test ./internal/playback -run TestHostStateAnchor -count=1`（`red-anchor.txt` 末尾）

```text
# ux-music-sidecar/internal/playback [ux-music-sidecar/internal/playback.test]
internal/playback/position_anchor_test.go:13:14: f.c.ObserveHostState undefined (type *Core has no field or method ObserveHostState)
internal/playback/position_anchor_test.go:21:14: f.c.ObserveHostState undefined (type *Core has no field or method ObserveHostState)
internal/playback/position_anchor_test.go:22:14: f.c.ObserveHostState undefined (type *Core has no field or method ObserveHostState)
FAIL	ux-music-sidecar/internal/playback [build failed]
FAIL
```

`go test ./internal/playback -run TestSeekReanchorsUnchangedEnginePosition -count=1`（`red-seek.txt` 末尾）

```text
--- FAIL: TestSeekReanchorsUnchangedEnginePosition (0.88s)
    position_anchor_test.go:33: seek anchor={AnchoredAt:2026-11-04 19:27:04 +0000 UTC Playing:true PositionMs:60000 Rate:1} want position 0
FAIL
FAIL	ux-music-sidecar/internal/playback	1.348s
FAIL
```

`go test ./internal/contracttest -run TestClientDecisionDelegation -count=1`（`red-marker.txt` 末尾）

```text
# ux-music-sidecar/internal/contracttest.test
ld: warning: ignoring duplicate libraries: '-lobjc'
--- FAIL: TestClientDecisionDelegation (0.00s)
    --- FAIL: TestClientDecisionDelegation/deleted_resolution (0.00s)
        client_decisions_test.go:184: unresolved=true want false
FAIL
FAIL	ux-music-sidecar/internal/contracttest	0.519s
FAIL
```

## Green・Refactor

対象：OpenAPI と全生成物、`internal/application/{ports,facade}.go` と fake port、`internal/phase3adapters/ports.go`、`internal/playback/{core,reads,queue,reports,offline,transactions,position_anchor,collection_preference}.go`、`internal/pairingservice/{approval,invitations,reads}.go`、`internal/playlistservice/recommendations.go`、関連テスト。

- projection を transaction の共通出口に集め、読み取りや表示推定が再生の進行判断を行わない形にした。
- シーク・停止・再生開始・report は、前回と同じ実測値でも明示的な位置サンプルとしてアンカーを更新する。
- 既存 pairing テストは、コード確認の前に明示的に承認し、path の sessionId も渡す形に移した。誤コード5回・rate limit・secret 非公開の検証は残した。
- recommendation の複数ページ、collection on/off/inherit/未設定、inline policy 維持、queue cursor の順序束縛、公開 session の情報制限も検証した。
- strict ledger は Phase 3 の元ファイルを変更せず、`p4-k1/new-operations.txt` を追補として読み込む。重複・未知 operation・旧 predecessor との重複・GAP の検査はそのまま適用する。
- `tools/apigen` の数値型検査で不足を検出し、追加した number はすべて `format: double` に揃えて再生成した。

`go -C tools/apigen run . generate` は成功（`generate.txt`、出力なし）。

`go test ./internal/playback ./internal/playlistservice ./internal/pairingservice -count=1`（`green-services-final.txt` 末尾）

```text
ok  	ux-music-sidecar/internal/playback	8.599s
ok  	ux-music-sidecar/internal/playlistservice	2.176s
ok  	ux-music-sidecar/internal/pairingservice	5.229s
```

`go test -count=1 -v ./internal/contracttest -run ^TestP4K1 -timeout=5m`（`green-contract-final.txt` 末尾）

```text
=== RUN   TestP4K1AnchorReport/ipc
=== RUN   TestP4K1AnchorReport/bridge
=== RUN   TestP4K1AnchorReport/wails
--- PASS: TestP4K1AnchorReport (8.02s)
    --- PASS: TestP4K1AnchorReport/lan (2.06s)
    --- PASS: TestP4K1AnchorReport/ipc (2.08s)
    --- PASS: TestP4K1AnchorReport/bridge (1.95s)
    --- PASS: TestP4K1AnchorReport/wails (1.94s)
PASS
ok  	ux-music-sidecar/internal/contracttest	37.216s
```

`go test -C tools/apigen -count=1 ./...`（`accept-apigen.txt` 末尾）

```text
ok  	ux-music/tools/apigen	34.469s
```

`UXM_LEDGER_STRICT=1 go test ./internal/contracttest -run TestLegacyCoverageLedger -count=1`（`accept-ledger.txt` 末尾）

```text
# ux-music-sidecar/internal/contracttest.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  	ux-music-sidecar/internal/contracttest	0.653s
```

## 全受入（実行中）

全 internal・contracttest race・server race は完了結果を追記する。`go vet ./internal/... ./server` は終了値 0（`accept-vet.txt`、出力なし）、`go build -o /dev/null .` も終了値 0（`accept-build.txt`）。

## ホストでの確認と引継ぎ

- G1 は `r.Playback` を `playback.HostStateObserver` として利用し、状態変化ごとに `ObserveHostState(ctx, sessionID, engineInstanceID, authorityEpoch, api.PlaybackPositionAnchor{PositionMs: 実測秒*1000, AnchoredAt: 採取時刻, Playing: 再生中か, Rate: 再生速度})` を呼ぶ。ポーリングや read のたびに更新しない。古い engine・epoch・採取時刻を拒否する。
- G1 の `server/hostengine*.go` は変更していないため、実機で再生開始・一時停止・再開・シーク・終了・次曲・engine 交換の hook 接続を確認する。Go のコマンドと engine report 経由のアンカー更新は検証済み。
- B4 の CLI は resident runtime の IPC 経由で保留一覧・承認・拒否を呼び、端末のコード確認をその後に行う。QR の invitation redemption は従来どおり表示時点の承認とする。
- clean worktree で Go の全受入を再実行し、Xcode/Swift の生成クライアント、GUI、実音声を確認する。Mac・iOS・TV・Wails の controller が host filter・nullable entry・volume・anchor・playPosition を読むこと、collection source を送ることを確認する。
- `go.mod`・`go.sum`・`tools/apigen/go.mod`・`tools/apigen/go.sum` は差分なし。他担当の変更には触れていない。

## 追加判断と残るリスク

- 拒否は対象 session だけを cancelled にする。invitation 全体は取り消さず、別の候補が新しい session を作ることは可能だが再承認が必要。
- pending 一覧は `awaitingCode` のみ。承認済み session は公開 get で確認できる。既存同様メモリ上の session はホスト再起動で消える。
- cursor は主体・snapshot・一覧内容と束縛し、期限経過だけで pending 集合が変わっても以前のページ続きを拒否する。
- `update-contract.py` と `implement.py` は中断前後の作業記録であり、再実行用の移行ツールではない。
- native clock/FFT・実際の host hook と CLI の UI 接続、SwiftPM のビルドはそれぞれの担当・ホスト側で統合確認が必要。

## コミット案（テスト → 実装 → 文書）

1. `test: クライアント移行で不足した契約と各 transport の動作を検証`
2. `feat: 再生読取モデルと推薦曲一覧およびローカルペアリング承認を追加`
3. `docs: Phase 4 の契約追補と委譲マーカーの受入規則を記録`
