# P2-04 再生ランタイムとホスト実行器

## 配線

`NewAPIRuntime` は既存 store の単一 repository を共有し、media.Service と playback.Core を生成する。`getIdentity` と同じ runtimeDevice で LocalIdentity を確定し、起動ごとに `boot_` と乱数から BootEpoch を作る。Jobs の回復に続いて `Core.Recover` を実行し、失敗した場合は runtime を返さない。dispatcher と router の構築、executor の開始は回復後である。

application.Deps の Playback / Media に接続し、既存 Ports によるテスト用差替えを維持した。media.Service は既に MediaService と Availability を実装しているため、cache 操作の欠落を埋める adapter は不要だった。DownloadTracks / EvictCache は missingService、Offline と CollectionResolver は未接続である。

- DirectiveSink は commit 後の snapshot を読み、session ID を ResourceID、session revision を envelope.Revision に設定する。`Enqueue` の依存 revision は repository revision を使う。両者は異なる revision 系列なので混同しない。同じ pending directive ID の再公開は冪等に扱う。
- outbox の公開削除 API はない。core の ack または fencing の保存後、Drop はローカル principal で `Broker.Ack` を呼ぶ。AckStore は保存済み通知の確認だけを受け持つ無書込み実装で、二度目の commit を行わない。公開 report は必ず core を通す。
- InvalidationSink は topic、kind、resource、revision、causationId、payload、時刻を invalidation lane に写す。
- MediaResolver は要求元ではなく TARGET の principal を使う。remote は CredentialRecord の scopes / generation を読み、失効・期限切れを拒否する。host は LocalPrincipal を使う。
- LoudnessSource は同じ snapshot の FileLocators と legacy/loudness を読み、既存の path 候補と旧数値形式・現在の loudness map 形式に対応する。書込みはしない。
- router の Bytes / Leases に media の port を接続した。facade に readMedia がないため、subscribeEvents と同じ runtime 所有 handler として登録し、capabilities にも反映した。既存の二段 dispatcher は維持した。
- `RevokeDevice` は media の対象 subject の lease を失効し、broker の対象 device の購読を閉じる。ResolveMedia と失効・終了は adapter の mutex で直列化する。

## ホスト実行器

`APIRuntimeOptions.HostPlayer` が指定された場合だけ開始する。HostOutputAvailable は Player の設定と GUI モードの両方が必要である。Player 自体の Close の所有権は引き取らない。

executor は bridge transport / LocalPrincipal で外側 dispatcher を呼び、fresh な `eng_` instance を attach する。起動時に session がない場合は idle attachment とし、playback invalidation で新しい host session を発見して公開 claimPlaybackTarget を呼ぶ。新しい attachment に奪われた場合は再取得しない。

engine の directive lane を購読し、session / authorityEpoch ごとに sequence 順に実行する。順序逆転は保留し、同じ tuple の再配送は実行しない。prepare は一つの repository snapshot の queue と FileLocators から原本 path を解決する。prefetch と再生対象を区別し、play の dependsOnSequence で対応する prepare を選ぶ。現在の queue が既に先へ進んでいても、別の曲を誤って選ばない。

prepare の gainDb と entryOccurrence を保持し、play / resume / pause / stop / seek / volume と正規化 gain を Player へ適用する。EQ は適用せず、setProcessing は対応範囲を applied として返す。未対応 action は capability_unavailable の failed ack にする。ack・position・ended はオンライン report として外側 dispatcher へ返す。deviceSequence は instance 内で1から単調増加する。再試行では同じ report sequence を使う。

Player の終了 callback は、その play の session / epoch / entryOccurrence と Snapshot をチャネルへ渡す。executor のループが ended observation を送り、次の曲は core が選ぶ。executor に next / repeat / shuffle の判断はない。古い callback は現在の entryOccurrence と照合する。進捗は再生中に毎秒送る。

状態は executor のループだけが変更し、購読読取り用の goroutine は frame を転送するだけである。Player callback から dispatcher は呼ばない。repository.Subscribe 内の Commit もない。終了は executor 停止と callback 解除、best effort detach、media lease 失効、従来の bridge / Job / broker / IPC の終了という順で行う。

## 資料との差異と補完した判断

1. output ID / kind は hostAudio だが、生成済み EngineProfile の kind は `host`。この契約値を採用した。
2. playback.Core と media.Service に Close はない。core に背景 goroutine はなく、runtime の media adapter が発行先 subject を記録し、終了時に全 subject の lease / timer を失効させる。
3. Player.StartProgressReporting には取消し・join API がない。終了時の回収を保証するため、executor 自身の停止可能な ticker を採用した。テストは非公開 hostTicks を差し替える。
4. SetProcessingDirectiveAction には計算済み gainDb がない。現在曲の正規化変更では保存済み loudness と analysed policy を読み、core と同じ -24〜+12 dB の clamp を適用する。Play の base gain に対する差分だけを SetNormalisationGain に渡し、二重適用を避ける。P1-01 は Phase 4 の他言語 executor への移行前に、setProcessing に計算済み gain を載せる契約追補を検討する必要がある。
5. Recover での epoch +1 と、その後の新しい engine attach / claim による epoch 更新は別である。回復テストでは executor なしで Recover 単独の +1 を検証し、続けて fake Player を設定しても自動再生しないことを検証した。
6. Report の deviceSequence は指定どおり instance ごとに1へ戻すが、observation receipt は origin device 単位で永続する。曲末 observation の deviceSequence は同じ origin の保存済み receipt の最大値+1を使い、再起動後の履歴衝突を防ぐ。追加の保存形式や module は導入しない。host origin は claim 済み executor が単独で書くことを前提とする。
7. 初回 identity 保存が受付開始前へ移る。既存 server テストは起動後を基準に settings の1 commit を検査し、App の155メソッド golden は維持する。

## 製品で無効にする理由と次の作業

App.Startup と serve が使う startAPIRuntime は HostPlayer を nil のまま渡す。旧 renderer と playqueue が同じ audio.Player を駆動し、その単一 SetOnFinished callback を所有しているためである。同居させると既存製品の曲末処理を壊す。根拠は [Phase 2 計画](../phase2-plan.md)。Phase 2 の executor はテストからのみ動かす。

P2-05 は offline service と core の additive hooks を接続し、三 transport / offline reconcile を統合する。今回 internal/offline、internal/playback、internal/media、api、cmd、module は変更していない。他担当の internal 変更はこの単位の差分に含めない。

Phase 4/5 では旧 renderer / playqueue の Player 操作と next 判断を移し、SetOnFinished の所有権を executor に一本化した後で `AudioHostPlayer{Player: player}` を渡す。旧 callback の登録を残したまま有効化しない。GUI / headless、実音声、曲末・停止・seek、終了時の device 解放を実機で確認する。

## TDD と検証

全 Go コマンドは repository root で `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod` を設定した。git commit は実行していない。指定されたこの文書以外の progress ファイルや INDEX は所有範囲外のため変更していない。

### Red

変更: server/apiruntime_playback_test.go、server/hostengine_test.go。

```text
$ go test ./server -run 'TestRuntimePlaybackWiring|TestHostEngineDirectives|TestRecoverOnBoot|TestDeviceRevocation' -count=1
server/apiruntime_playback_test.go:45:4: r.RevokeDevice undefined (type *APIRuntime has no field or method RevokeDevice)
server/hostengine_test.go:57:7: r.host undefined (type *APIRuntime has no field or method host)
server/hostengine_test.go:66:59: unknown field HostPlayer in struct literal of type APIRuntimeOptions
server/hostengine_test.go:66:72: unknown field hostTicks in struct literal of type APIRuntimeOptions
server/hostengine_test.go:66:141: r.hostDeviceID undefined (type *APIRuntime has no field or method hostDeviceID)
server/hostengine_test.go:93:81: unknown field HostPlayer in struct literal of type APIRuntimeOptions
FAIL ux-music-sidecar/server [build failed]
FAIL
```

コミット案: `test: 再生ランタイム配線とホスト実行器の受入テストを追加`

### Green

変更: server/apiruntime.go、apiruntime_dispatcher.go、新規 apiruntime_playback.go、hostengine.go、上記新規テスト。既存 apiruntime_test.go と apiruntime_integration_test.go の起動時 identity 保存に伴う期待値も更新した。

```text
$ go test ./server -run 'TestRuntimePlaybackWiring|TestHostEngineDirectives|TestRecoverOnBoot|TestDeviceRevocation|TestRepositoryBoundary|TestFacadeWiring|TestNoLegacyWritesOutsideCommit|TestRuntime' -count=1 -race
ok  ux-music-sidecar/server  123.599s
```

コミット案: `feat: 再生・媒体サービスとホスト音声実行器を接続`

追加の Red → Green: hostengine_test.go に順序逆転・重複配送・fencing のテストを追加し、hostengine.go の順序保留と dependsOnSequence による prepare 選択を実装した。

```text
$ go test ./server -run TestHostEngineDirectivesOrderAndFencing -count=1
--- FAIL: TestHostEngineDirectivesOrderAndFencing (0.78s)
    hostengine_test.go:279: deduplicated plays=0
FAIL ux-music-sidecar/server 1.311s
FAIL
$ go test ./server -run 'TestHostEngineDirectives|TestRecoverOnBoot|TestRuntimePlaybackWiring|TestDeviceRevocation' -count=1 -race
ok  ux-music-sidecar/server 39.656s
```

コミット案: `fix: 指示の順序逆転を保留して重複実行を防止`

### Refactor

変更: server/hostengine_player.go に Player port と操作を分離し、apiruntime_playback.go に構築処理を集約した。新規テストを補強し、target credential の lease subject / scopes / generation、終了時 lease 失効、Recover 失敗時の起動拒否を検証する。

コミット案: `refactor: ホストPlayer操作と再生ランタイム構築を分離`

再起動をまたぐ履歴の Red → Green: hostengine_test.go / 新規 hostengine_reports.go。Report と observation の sequence を分離した。

```text
$ go test ./server -run TestHostEngineDirectivesAcrossInstances -count=1
--- FAIL: TestHostEngineDirectivesAcrossInstances (6.22s)
    hostengine_test.go:326: host engine did not converge
FAIL ux-music-sidecar/server 6.767s
FAIL
$ go test ./server -run TestHostEngineDirectivesAcrossInstances -count=1 -race
ok  ux-music-sidecar/server 12.630s
```

コミット案: `fix: 再起動後のホスト再生履歴のsequence衝突を防止`

最終検証の出力は末尾に記録する。

## contracttest の引継ぎと残るリスク

`go test ./internal/contracttest -count=1` は失敗し、指定に従いファイルは変更していない。P2-05 が起動時 identity 確定を踏まえて fixture / fault injection の基準を更新する必要がある。

```text
--- FAIL: TestCrashCommitParity
    ipc/bridge/wails の beforeCommit / afterCommit:
    fault_test.go:56: simulated interruption before response
--- FAIL: TestTransportParity
    updateSettings: revision / settings event revision は従来1、現在2
    staleSettings: currentRevision は従来1、現在2
    getIdentity: 起動後の revisionDelta は従来1、現在0
FAIL ux-music-sidecar/internal/contracttest 28.381s
FAIL
```

起動時の identity 作成が crash hook で拒否される場合、runtime は正しく構築に失敗する。これを握り潰して受付を開始する回避策は採らなかった。

ホストでは GUI / serve の実起動・終了、旧再生経路と単一 callback の維持、LAN 未公開の維持、実ファイルと旧 loudness 保存値、低速 LAN での失効、実機の Range 再開を確認する。Phase 3 の pairing は RevokeDevice、credential rotation は RevokeGeneration を呼ぶ必要がある。既存の bridge byte transfer には LAN 同等の socket 書込み停止保証がないことも P2-02 からの継続事項である。

残る制約: subscription overflow 時は executor が停止して古い音声を継続しないが、自動再attach は行わない。再接続戦略と大量 session / origin receipt の snapshot 走査は後続統合で評価する。EQ は対象外。追加 module は不要であり、go.mod / go.sum の変更もない。

## 最終検証結果

```text
$ go test ./cmd/uxcore -count=1
# ux-music-sidecar/cmd/uxcore.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  ux-music-sidecar/cmd/uxcore 11.281s

$ cmd/uxcore/ctest_v2/run.sh
ABI symbols: legacy=14 v2=15 OK
C layout: all sizeof/alignof/offsetof match layout.golden.json
C harness: N=1200 accepted=72 completed=72 rejected=1128; cancel/late-result/exactly-once/barrier OK

$ go build ./...
# ux-music-sidecar/cmd/spike-processtap
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/cmd/synctest
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/cmd/uxcore
ld: warning: ignoring duplicate libraries: '-lobjc'

$ go vet ./server
（出力なし、終了コード0）
```

C ハーネスには repository 内の一時ディレクトリを UXM_USER_DATA_PATH として渡し、終了後に削除した。

```text
$ go test ./server -run 'TestRuntimePlaybackWiring|TestHostEngineDirectives|TestRecoverOnBoot|TestDeviceRevocation|TestRepositoryBoundary|TestFacadeWiring|TestNoLegacyWritesOutsideCommit|TestRuntime' -count=1 -race
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ld: warning: '/private/var/folders/6p/lqsdh9814kg7g1wggpf9h6lw0000gn/T/go-link-2929779025/000037.o' has malformed LC_DYSYMTAB, expected 98 undefined symbols to start at index 1626, found 95 undefined symbols starting at index 1626
ok  ux-music-sidecar/server 137.044s
```

上記成功コマンドの終了コードはすべて0。App メソッド golden は TestFacadeWiring に含まれる。contracttest の未達は上記引継ぎのとおりであり、受入全体の成功とは報告しない。
