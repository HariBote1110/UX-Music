# P4-B4 desktop peer・CLI の新サービス移行

## 実施内容

- `server/app.go` と `server/app_serve.go` の `startSyncAutoLoop` 呼出しを削除した。旧クライアントのファイルと旧 HTTP route は残している。自動同期は `phase3adapters` の 15 分周期と peer 到達通知が担当する。
- `server/app_sync_cli.go` から旧 App の同期メソッド呼出しを外し、新しい `server/cli_services.go` から APIRuntime の dispatcher を bridge transport・`apicore.LocalPrincipal()` で呼ぶ。Job の終了を待ち、結果と転送ごとの件数を表示する。失敗・部分成功・取消・中断は error を返し、既存の main と synctest が終了コード 1 にする。
- `--serve`・`--sync-serve`・agent の導入／削除・テストデータ初期化の分岐は維持した。root binary を上書きしていない。synctest に新しい使用方法と `UXM_USER_DATA_PATH` の参照を加えた。
- テストは新規 `server/cli_services_test.go` に限定した。他担当のファイル・`internal/**`・`api/**`・`go.mod`・`go.sum` は変更していない。コミットは依頼に従い行っていない。

## 調査との照合

`phase4-plan.md` と `p4-00/survey.md` は Round A 前の「新 LAN route は未配信」という状態を記録している。現在は `server/lan_routing.go` が registry の LAN operation を APIRuntime へ振り分ける。旧ループの実稼働箇所、`internal/deviceservice` の PinningClient・MDNSDiscoverer、`internal/syncrunner` の peer client、15 分周期と peer 到達時の RunAuto は依頼内容どおりだった。

## 契約の制限と今回の選択

### PC 間のペアリング

`api/openapi.yaml` の `PeerPairingRequest` は address・SPKI fingerprint・invitationId・secret を要求する。`PairingInvitation` の説明では、invitation を表示した時点で一回の登録を承認する。`PairingSession` はコードや credential を公開しない。このため PC 側の credential 保存も担当する `pairPeer` を選んだ。URL だけからコードを取得して自動承認する旧動作は使わない。

- `--sync-pair https://host:port` は、相手で表示した SPKI fingerprint・invitation ID・コード／secret の 3 行を標準入力から受け取る。秘密を argv に載せない。IP の相手は直接 pairPeer、DNS 名は bounded discovery Job の後で pairPeer を呼ぶ。pin は接続先から自動承認しない。
- headless から invitation を発行する既存操作 `createPairingInvitation` を `--pairing-create` として公開した。コードの期限はサービスの 120 秒を使う。
- 新しい operation は足していない。既存の SyncPolicy の有効／無効や peer 設定をペアリング時に自動変更しない。

### 承認・拒否・保留セッション

**ホストが保留セッションを承認する operation は存在しない。** `confirmPairingSession` は候補端末が sessionId・code・replacementToken を送る操作であり、ホスト承認ではない。`--pairing-approve` は runtime を起動せず、その理由を示す error を返す。要求された承認 verb はここで実装を止めた。

- `--pairing-list` は `listPairingInvitations` の全ページを表示する。保留セッションを列挙する operation がないことも表示する。既知の session ID を引数で渡した場合だけ `getPairingSession` を呼ぶ。
- `--pairing-reject <invitation-id>` は `getPairingInvitation` の revision を使って `cancelPairingInvitation` を呼ぶ。その invitation の既存セッションも cancelled として読める。
- **session ID から invitation ID を求める操作と、session ID を直接拒否する操作は存在しない。** session ID の拒否は成功扱いにしない。
- セッションは `pairingservice.Service.sessions` にメモリ保持される。同じ runtime にある既知 ID の照会はテスト済みだが、新しい CLI プロセスから resident runtime のセッションを取り出すことはできない。保留一覧とホスト承認を完全に満たすには、契約／runtime 担当の追補が必要になる。

### 同期

- `--sync-auto-once` は `getNetworkStatus` の永続 peer 情報と `listDevices` を照合し、失効・期限切れ・sync.read/write がない端末を除く。scheduler の有効／無効や policy の peerIds によらず、登録済みの同期相手全体を手動実行する。方向・catalogueOnly・encoding は SyncPolicy に従う。
- `--sync-pull` は URL に一致する登録済み peer を `direction=pull` で実行し、catalogueOnly・encoding は SyncPolicy に従う。
- `--sync-pull-one` は同じ pull に対応させ、一曲の limit が契約にないことを一行で表示する。
- Phase 3 の既定構成では NetworkProbe が nil なので、CLI の構成に listener がないことを返す probe（port 0）を渡した。永続 peer・TLS identity は既存 DeviceService が加える。

## TDD と検証

最初の Red は、新しい CLI 呼出しと Job 待機関数が未実装であることによるコンパイル失敗を確認した。期待する ID・track・state・revision・pin は、テスト内で実サービスが作った値を利用した。起動確認は GUI を起動せず、起動関数の AST に旧ループ呼出しがないことと、NewTicker seam で 15 分の新 scheduler が作られ runtime Close で停止することを確認した。

検証コマンドと生ログ末尾は作業完了時の追記に示す。生ログはこのディレクトリの `.txt` のみへ保存する。

## ホストで確認すること

1. clean worktree で Go の race・vet・root build を再実行する。変更対象外の旧 CLI テスト 2 件は新契約を使う期待へ移す必要がある（全体実行の結果は下記追記参照）。
2. Xcode／native library／Wails GUI のビルドと起動を確認する。GUI・`--serve` が旧 10 秒後／毎分のループを始めず、SyncPolicy を有効化した新 scheduler と peer 到達通知で同期することを確認する。
3. 2 台で `--serve` を動かし、受信側の `--pairing-create` の表示を送信側の `--sync-pair` に入力する。双方の Device 登録・pin 固定・カタログ同期・実ファイルの転送・再起動後の継続を確認する。mDNS の DNS 名と IP アドレス双方も確認する。
4. headless の invitation 一覧／取消、取消後のコード拒否、誤った pin と期限切れコードのエラー終了を実プロセスで確認する。`--pairing-approve` と session ID の直接拒否は契約不足として失敗するのが今回の仕様である。
5. `--sync-serve` alias、agent 導入／削除、初期スキャン、SIGINT/SIGTERM、既存の初期化コマンドを確認する。

## 残るリスク

- `pairPeer` は発信側に PeerAuthorisationRecord と送信 token の secret reference を作る。受信側では pairing の consume が Device・Credential を登録するが、逆向きの接続先／secret reference は作らない。今回の統合テストは双方の listDevices と、発信側が起動する同期による A→B 転送を確認している。受信側自身からの自動同期まで同じ一回のペアリングで起動することは保証していない。
- CLI は依頼どおり独立した in-process APIRuntime を作る。NewAPIRuntime は Jobs.Recover を実行するため、同じ DataDir の resident host に実行中 Job がある状態で CLI を起動すると、非再開 Job が interrupted にされる可能性がある（`internal/jobs/service.go` の recoverJobs）。この共有 lifetime の対処は本担当の編集範囲外である。ホストでは resident Job 実行中の CLI 併用を重点確認する。
- GUI の実起動、Xcode、mDNS の実ネットワーク、実音声／実機は本作業では実行していない。

## コミットメッセージ案

1. `test: CLI の新契約ペアリングと TLS 同期を検証`
2. `feat: desktop peer の自動同期と CLI を新サービスへ移行`
3. `docs: P4-B4 の検証結果とペアリング契約の不足を記録`

## 検証コマンドと出力末尾

各 Go コマンドの先頭には `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod` を指定した。

### Red：新 CLI の入口と Job 待機がないことを確認

対象：server/cli_services_test.go。コマンド：`go test ./server -run '^TestServiceCLI' -count=1`。生ログ：[red.txt](red.txt)。

```text
# ux-music-sidecar/server [ux-music-sidecar/server.test]
server/cli_services_test.go:45:9: undefined: runServiceCLI
server/cli_services_test.go:96:12: undefined: waitCLIJob
FAIL	ux-music-sidecar/server [build failed]
FAIL
```

### Green：新サービスによるペアリングとカタログ転送

対象：server/app_sync_cli.go、server/cli_services.go、server/app.go、server/app_serve.go、cmd/synctest/main.go。コマンド：`go test ./server -run '^TestServiceCLI' -count=1 -timeout=5m`。生ログ：[green.txt](green.txt)。

```text
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  	ux-music-sidecar/server	14.783s
```

### Refactor：承認エラーを共通化し、pull・pin 不一致・空の相手・到達不能時を追加検証

対象：server/app_sync_cli.go、server/cli_services.go、server/cli_services_test.go。コマンド：`go test ./server -run '^TestServiceCLI' -count=1 -timeout=5m`。生ログ：[refactor.txt](refactor.txt)。

```text
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  	ux-music-sidecar/server	29.660s
```

### 追加 Red：SyncPolicy が push の場合に pull まで実行されることを検出

対象：server/cli_services_test.go。コマンド：`go test ./server -run '^TestServiceCLIPairAndAutoSyncPinnedTLS$' -count=1 -timeout=5m`。生ログ：[red-policy.txt](red-policy.txt)。

```text
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
--- FAIL: TestServiceCLIPairAndAutoSyncPinnedTLS (3.43s)
    cli_services_test.go:148: manual auto-sync must use the policy direction for every authorised peer, even when scheduling is disabled: runSync job 405a485a-85c8-4302-9d0e-fbc32ad3e109: succeeded, completed items: 0
        Resumable: false
        Peer dev_7e7f099a-c608-4cbd-b91c-37e495483bf5 pull: succeeded, imported 0, deferred 0, rejected 0
        Peer dev_7e7f099a-c608-4cbd-b91c-37e495483bf5 push: succeeded, imported 0, deferred 0, rejected 0
         <nil>
FAIL
FAIL	ux-music-sidecar/server	3.969s
FAIL
```

### 追加 Green と最終 race：policy 方向を適用し、headless・scheduler の seam も確認

対象：server/cli_services.go、server/cli_services_test.go。コマンド：`go test -count=1 -race ./server -run '^TestServiceCLI' -timeout=10m`。生ログ：[final-race.txt](final-race.txt)。

```text
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ld: warning: '/private/var/folders/6p/lqsdh9814kg7g1wggpf9h6lw0000gn/T/go-link-2213547458/000037.o' has malformed LC_DYSYMTAB, expected 98 undefined symbols to start at index 1626, found 95 undefined symbols starting at index 1626
ok  	ux-music-sidecar/server	105.276s
```

### 変更対象外の旧 CLI テストの確認

対象：変更なし（server/app_sync_cli_test.go は担当外）。コマンド：`go test ./server -run '^(TestRunSyncCLIPairStoresTokenAndKnownPeer|TestRunSyncCLIAutoOnceRunsAutoSyncPairedDevices)$' -count=1 -timeout=5m`。生ログ：[legacy-cli-tests.txt](legacy-cli-tests.txt)。

```text
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
--- FAIL: TestRunSyncCLIPairStoresTokenAndKnownPeer (2.20s)
    app_sync_cli_test.go:65: sync pair cli: peer URL must be an HTTPS origin
No authorised sync peers.
--- FAIL: TestRunSyncCLIAutoOnceRunsAutoSyncPairedDevices (1.69s)
    app_sync_cli_test.go:145: expected one pushed play event, got []uxsync.PlayEvent(nil)
FAIL
FAIL	ux-music-sidecar/server	4.515s
FAIL
```

### 静的解析

対象：実装全体。コマンド：`go vet ./server ./cmd/...`。生ログ：[vet.txt](vet.txt)。

```text
（出力なし、終了コード 0）
```

### root package の build

対象：実装全体。コマンド：`go build -o /dev/null .`。生ログ：[build.txt](build.txt)。

```text
# ux-music-sidecar
ld: warning: ignoring duplicate libraries: '-lobjc'
```

追加 Green の途中では、変更のない push が相手へ接続しないため、切断確認テストが失敗した。実行結果に合わせて切断前に pull policy を設定するようテストを直し、最終 race で通過した。途中の出力も [green-policy-initial.txt](green-policy-initial.txt) に残した。

### 全体 race の結果

対象：server と cmd 全体。コマンド：`GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 -race ./server ./cmd/... -timeout=60m`。生ログ：[race.txt](race.txt)。server は 953.033 秒で終了し、失敗は次の 3 件だった。data race の報告はない。

```text
--- FAIL: TestMetadataLibrarySaveFailureRestoresFiles (0.17s)
--- FAIL: TestRunSyncCLIPairStoresTokenAndKnownPeer (13.14s)
--- FAIL: TestRunSyncCLIAutoOnceRunsAutoSyncPairedDevices (13.05s)
```

`TestMetadataLibrarySaveFailureRestoresFiles` は依頼で既知とされた赤テスト。残り 2 件は変更許可対象外の `server/app_sync_cli_test.go` で、旧 HTTP の自動コード取得と旧イベント push を期待している。旧経路を新 CLI の条件分岐で復活させることや、対象外のテストを書き換えることは行っていない。**既知の赤テストだけが失敗する、という受入条件はこの 2 件により未達である。** 新契約の期待へのテスト移行を担当範囲に追加する必要がある。

```text
[Wails] LoadLibrary current
[Wails] LoadLibrary current
[Wails] LoadLibrary current
--- FAIL: TestRunSyncCLIPairStoresTokenAndKnownPeer (13.14s)
    app_sync_cli_test.go:65: sync pair cli: peer URL must be an HTTPS origin
No authorised sync peers.
--- FAIL: TestRunSyncCLIAutoOnceRunsAutoSyncPairedDevices (13.05s)
    app_sync_cli_test.go:145: expected one pushed play event, got []uxsync.PlayEvent(nil)
[YouTube][App] AddYouTubeLink url="https://youtu.be/abcdefghijk" captionMode=auto captionLanguage="" captionVssId=""
[YouTube][App] lyrics not generated
[YouTube][App] AddYouTubeLink url="https://youtu.be/abcdefghijk" captionMode=auto captionLanguage="" captionVssId=""
[YouTube][App] AddYouTubeLink url="https://youtu.be/abcdefghijk" captionMode=auto captionLanguage="" captionVssId=""
[YouTube][App] AddYouTubeLink url="https://youtu.be/abcdefghijk" captionMode=auto captionLanguage="" captionVssId=""
[YouTube][App] AddYouTubeLink url="https://youtu.be/abcdefghijk" captionMode=auto captionLanguage="" captionVssId=""
[YouTube][App] download failed: download sentinel
[YouTube][App] AddYouTubeLink url="https://youtu.be/abcdefghijk" captionMode=auto captionLanguage="" captionVssId=""
[YouTube][App] download failed: download sentinel
[API] runtime unavailable; serving legacy API only
[API] runtime unavailable; serving legacy API only
[API] runtime unavailable; serving legacy API only
FAIL
FAIL	ux-music-sidecar/server	953.033s
?   	ux-music-sidecar/cmd/cdrip-compare	[no test files]
?   	ux-music-sidecar/cmd/measure-app-memory	[no test files]
?   	ux-music-sidecar/cmd/spike-processtap	[no test files]
?   	ux-music-sidecar/cmd/spike-tapplayer	[no test files]
?   	ux-music-sidecar/cmd/synctest	[no test files]
ok  	ux-music-sidecar/cmd/uxcore	79.376s
?   	ux-music-sidecar/cmd/webkit-helpers	[no test files]
FAIL
```

全体 race の開始後に追加した policy 方向のテストと headless 条件は、最終 [final-race.txt](final-race.txt) の限定 race で再検証済み。最終実装の vet・root build も終了コード 0。終了後に `server/repository.sqlite*` が 0 件であること、担当ファイルの `git diff --check` が通ること、`go.mod`・`go.sum` に差分がないことを確認した。

文書段階の変更は、この REPORT.md と本ディレクトリの検証ログだけである。共有の進捗 index は編集許可対象外のため変更していない。


## 修正 1

### 再開時点の棚卸し（2026-11-05）

- 完了：旧 CLI テスト 2 件の置換、常駐ホストへの認証付き IPC、単独 runtime のロック保持、IPC の Job・ページング・エラー検証。前回の Red／Green／Refactor ログを保持した。
- 途中：`cmd/synctest/main_test.go` に `--serve`／`--sync-serve` のロック検証があるが、入口の `runCLI` は未実装。実ホストを起動せず、先にこのテストの Red を確認する。
- 未着手：synctest のロック実装後の全受け入れ（server／synctest 全体 race、指定範囲 vet、root build、SQLite 残留・依存ファイルの差分確認）、および最終報告の追記。
- 他単位の変更は保持し、編集対象を依頼の許可ファイルに限定する。コミット・ホスト GUI／Xcode／実音声の実行は行わない。


### 修正内容と旧テストの扱い

前回の未コミット変更を保持したまま、CLI の接続先選択と旧期待のテストを修正した。以下は、前段の「独立 runtime による Job 回復の危険」「resident の session を新 CLI から取得できない」「旧 CLI テスト 2 件が失敗する」という記述を更新する。

- `TestRunSyncCLIPairStoresTokenAndKnownPeer` と `TestRunSyncCLIAutoOnceRunsAutoSyncPairedDevices` は置き換えた。旧 settings の token 保存・旧 HTTP のコード自動取得・旧 play event push は新契約の期待ではない。新契約のペアリングと登録・資格情報を使う TLS 同期・policy 方向は既存の `TestServiceCLIPairAndAutoSyncPinnedTLS` に統合済みであり、同じ検証を重複追加しない。今回の `app_sync_cli_test.go` は実際の `RunSyncCLI` 入口から接続先とロックを検証する。
- `openCLITransport` が既存 `internal/instancelock.Acquire` で先に所有権を取得する。取得できた場合だけ in-process runtime を生成し、runtime の `Close` が完了してからロックを解放する。生成失敗でもロックを解放する。
- 競合 holder が `gui`・`serve`・`headless` の場合、`<userDataPath>/ipc/api.sock` の resident runtime を呼ぶ。GUI の handoff とは異なりホストを終了・排除しないため、`AcquireGUIInstanceLock` は使わず、その土台と同じ lock helper を直接使う。`app_handoff.go` の変更は不要だった。
- `internal/localipc` に client はないため、`server/cli_ipc_client.go` と OS 別の `cli_ipc_client_{darwin,linux,unsupported}.go` を追加した。registry の method/path と `path`・`query`・`body` を HTTP に写し、`X-Request-Id` と契約の response envelope を使用する。Darwin は `LOCAL_PEERCRED`、Linux は `SO_PEERCRED` で接続先 UID を検査する。サーバー側の同 UID 認証もそのまま適用される。
- CLI の操作選択と Job 待機は共通の `cliTransport` を使う。IPC 側でも Job の result・items・契約エラーを読める。`--pairing-approve` と session ID の直接拒否は契約不足として失敗する。

### Red：問題を再現

変更ファイル：`server/app_sync_cli_test.go`。期待する Job の status/revision・invitation/session ID は、テスト内で実サービスが生成・取得した値を使った。実行中 Job をホストで作り、GUI・serve・headless の各ロック所有中に CLI を起動する。単独実行は pairing の標準入力待ちで停止させ、その間に競合ホストが lock を取得できるか調べた。

コマンド：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./server -run '^TestRunSyncCLI(Resident|Standalone)' -count=1 -timeout=3m
```

生ログ：[correction1-red.txt](correction1-red.txt)。出力末尾：

```text
    --- FAIL: TestRunSyncCLIResidentUsesIPCWithoutRecoveringHostJobs/headless (2.60s)
        app_sync_cli_test.go:80: resident job changed: before={CancelOutcome:<nil> Error:<nil> ItemsPageRef:<nil> JobId:cb77819e-d4b0-4d5e-be01-cf6171299641 OperationId:scanLibrary OwnerDeviceId:dev_cb085245-f439-4e3c-bc0d-1eae7276d87b Progress:{BytesDone:<nil> BytesTotal:<nil> ItemsDone:0 ItemsTotal:<nil> Stage:queued} Result:<nil> ResultKind:<nil> ResumeCapability:none Revision:2 Status:running} after={CancelOutcome:<nil> Error:<nil> ItemsPageRef:<nil> JobId:cb77819e-d4b0-4d5e-be01-cf6171299641 OperationId:scanLibrary OwnerDeviceId:dev_cb085245-f439-4e3c-bc0d-1eae7276d87b Progress:{BytesDone:<nil> BytesTotal:<nil> ItemsDone:0 ItemsTotal:<nil> Stage:queued} Result:<nil> ResultKind:<nil> ResumeCapability:none Revision:3 Status:interrupted}
        app_sync_cli_test.go:83: resident CLI: not_found: not found
            Invitation invite_JhLHJGeNEE_al7DHzJrbk18jKOvsR5tm: awaitingCandidate, expires 2026-11-04T14:16:46Z
            The contract cannot enumerate pending sessions; provide known session IDs after --pairing-list.
--- FAIL: TestRunSyncCLIStandaloneHoldsInstanceLock (4.06s)
    app_sync_cli_test.go:147: CLI runtime did not hold the instance lock: <nil>
FAIL
FAIL	ux-music-sidecar/server	12.769s
FAIL
```

全 3 モードで `running` の Job が `interrupted` に変わり revision が進んだ。別 runtime ではホストのメモリ内 session も読めず `not_found` になった。単独 CLI の入力待ち中にも競合 lock が取得できた。

### Green：接続先と lifetime を修正

変更ファイル：`server/app_sync_cli.go`、`server/cli_services.go`、`server/cli_ipc_client.go`、`server/cli_ipc_client_darwin.go`、`server/cli_ipc_client_linux.go`、`server/cli_ipc_client_unsupported.go`。

コマンド：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./server -run '^TestRunSyncCLI(Resident|Standalone)' -count=1 -timeout=3m
```

生ログ：[correction1-green.txt](correction1-green.txt)。出力末尾：

```text
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  	ux-music-sidecar/server	8.517s
```

resident の session が CLI から読め、Job の status/revision は変わらない。単独 CLI は入力待ち中に lock を保持し、異常終了後には解放する。続く単独 `--pairing-create` の保存結果も新 runtime から確認した。

### Refactor：IPC の共通動作を追加確認

変更ファイル：`server/app_sync_cli_test.go`、`server/cli_services_test.go`、`server/cli_ipc_client_test.go`。既存テスト helper を共通 transport に対応させた。

- 実際の `ServeLocalIPC` を経由し、TLS の `pairPeer` と同期 Job・items を読む。
- invitation の 1 件ページングと cursor/revision の引継ぎ、取消の body/path、既知 session の取消反映、context cancellation を確認する。
- resident socket を閉じた後に CLI を実行し、IPC エラーで終了して Job が変わらないことを確認する。独立 runtime への fallback は行わない。
- `--pairing-approve` と session ID 拒否が失敗すること、および NetworkProbe がないホストのエラーが CLI にそのまま返ることも確認する。

コマンド：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./server -run '^(TestRunSyncCLI|TestServiceCLI)' -count=1 -timeout=5m
```

生ログ：[correction1-refactor.txt](correction1-refactor.txt)。出力末尾：

```text
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  	ux-music-sidecar/server	20.620s
```

### 今回選んだ事項と残るリスク

- holder 情報が不明・CLI 実行中・未知の mode の場合は lock conflict を返す。ホストの起動途中／終了途中で socket がまだ使えない場合も、別 runtime を作らずエラーを返す。利用者はホストの起動完了後に再実行する。ホストの切替や再起動を CLI が自動で行うことはない。
- IPC は各 HTTP request に 30 秒の上限を置き、Job 全体は既存の SIGINT/SIGTERM context と polling に従う。redirect は追わない。対応 OS 以外は UID 検証を省略せず接続を拒否する。
- 製品の `App.startAPIRuntime` は現在 `Phase3.Network` を渡していない。従って resident ホストに対する `getNetworkStatus`、ひいては `--sync-auto-once`／pull は既存ホストの `dependency_unavailable` を返す。今回、独立 CLI の probe をホストに流用したり runtime を増やしたりする変更は行っていない。同期まで製品ホスト経由で成功させるには、ホスト runtime 担当が実 listener の NetworkProbe を提供する必要がある。NetworkProbe を注入した fixture では IPC 経由の同期まで通過している。
- `--sync-reset-test-data`、agent 操作、serve 本体の分岐は前回同様であり、今回の新サービス transport の選択対象ではない。
- `internal/localipc`、`internal/instancelock`、契約、依存ファイル、tracked binary、他担当の変更には手を加えていない。ユーザー指示に従い commit・バージョン更新・対象外の index 更新は行わない。

### ホストで確認すること

1. clean worktree で下記の Go race・vet・build を再実行する。
2. GUI と `--serve` のそれぞれで実行中 Job を残し、別プロセスの CLI から invitation 作成・一覧・既知 session 照会・取消を行う。Job が中断されず、ホスト内の session が読めることを確認する。
3. ホストの NetworkProbe 構成を確認し、実 listener の probe が設定された状態で resident 経由の同期を 2 台間で確認する。未設定時の `dependency_unavailable` を成功として扱わない。
4. ホスト不在時は単独 CLI 実行中に GUI／serve を起動し、lock conflict になること、CLI 終了後はホストが開始できることを実プロセスで確認する。socket 不通時の CLI がホストを終了したり別 runtime を起動したりしないことも確認する。
5. Xcode/native library/Wails のビルド、実ネットワークの mDNS・TLS 同期・ファイル転送・実機確認は前回の確認事項と合わせてホストで実施する。

### コミットメッセージ案（テスト → 実装 → 文書）

1. `test: CLI の常駐 IPC 利用と単独実行中のロック保持を検証`
2. `fix: CLI が常駐ホストの runtime を IPC 経由で再利用するよう修正`
3. `docs: P4-B4 修正 1 の回帰検証とホスト確認事項を記録`

### 全体 race：初回と最終版の区別

変更ファイル：追加変更なし。コマンド：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 -race ./server ./cmd/synctest -timeout=60m
```

初回は token fixture 修正前のテストコードで開始していた。失敗は既知の `TestMetadataLibrarySaveFailureRestoresFiles` と、修正済み fixture の `TestServiceCLIPairingSessions` の 2 件で、G1 テストの失敗や data race の報告はなかった。生ログ：[fix2-accept-race.txt](fix2-accept-race.txt)。出力末尾：

```text
--- FAIL: TestServiceCLIPairingSessions (19.91s)
    cli_services_test.go:292: confirmPairingSession: invalid_request: invalid request
[API] runtime unavailable; serving legacy API only
[API] runtime unavailable; serving legacy API only
[API] runtime unavailable; serving legacy API only
FAIL
FAIL	ux-music-sidecar/server	1379.841s
ok  	ux-music-sidecar/cmd/synctest	1.392s
FAIL
```

最終版（token fixture 修正後）の同じ全体コマンドは、**既知の `TestMetadataLibrarySaveFailureRestoresFiles` だけが失敗**した。CLI・IPC・synctest・G1 のテストに追加失敗はなく、data race の報告もない。server は 1398.334 秒、synctest は 1.561 秒。既知の失敗があるためコマンドの終了値は 1 である。生ログ：[fix2-accept-race-final.txt](fix2-accept-race-final.txt)。失敗箇所の抜粋：

```text
--- FAIL: TestMetadataLibrarySaveFailureRestoresFiles (0.23s)
    app_song_metadata_test.go:621: cache changed [map[fileSize:7818 id:one metadataRevision:1 path:/var/folders/6p/lqsdh9814kg7g1wggpf9h6lw0000gn/T/TestMetadataLibrarySaveFailureRestoresFiles2617360279/001/sample.flac title:changed]]
```

出力末尾：

```text
[YouTube][App] download failed: download sentinel
[API] runtime unavailable; serving legacy API only
[API] runtime unavailable; serving legacy API only
[API] runtime unavailable; serving legacy API only
FAIL
FAIL	ux-music-sidecar/server	1398.334s
ok  	ux-music-sidecar/cmd/synctest	1.561s
FAIL
```

検証後の追加変更は本 REPORT.md と検証ログのみ。文書段階の確認では `git diff --check`、`git diff --exit-code -- go.mod go.sum ux-music-sidecar`、担当 Go ファイルの `gofmt -l` を実行し、SQLite の残留数と全体ログの失敗一覧も照合した。生ログ：[fix2-hygiene.txt](fix2-hygiene.txt)。出力末尾：

```text
最終 race の失敗一覧:
--- FAIL: TestMetadataLibrarySaveFailureRestoresFiles (0.23s)
data race の報告: なし
server/repository.sqlite* の残留: 0 件
差分の空白検査: 終了値 0
依存ファイル・tracked binary の差分: 終了値 0
Go 整形: 終了値 0
```

### 静的解析と root build

変更ファイル：追加変更なし（最終コードの確認）。生ログ：[correction1-vet.txt](correction1-vet.txt)、[correction1-build.txt](correction1-build.txt)。いずれも終了コード 0。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./server ./cmd/...
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go build -o /dev/null .
```

vet の出力は空。build の出力末尾：

```text
# ux-music-sidecar
ld: warning: ignoring duplicate libraries: '-lobjc'
```


### 再開後の Red：synctest の serve 入口にロックがない

変更ファイル：前回から保持した `cmd/synctest/main_test.go`。実ホストを起動する関数の代わりに callback を渡し、ロックの取得前に起動処理へ入らないことを検証する。コマンド：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./cmd/synctest -run '^TestResidentCLIRequiresInstanceLock$' -count=1 -timeout=3m
```

生ログ：[correction1-synctest-red.txt](correction1-synctest-red.txt)。出力末尾：

```text
# ux-music-sidecar/cmd/synctest [ux-music-sidecar/cmd/synctest.test]
cmd/synctest/main_test.go:23:13: undefined: runCLI
cmd/synctest/main_test.go:29:13: undefined: runCLI
FAIL	ux-music-sidecar/cmd/synctest [build failed]
FAIL
```

### 再開後の Green：synctest の起動前ロック

変更ファイル：`cmd/synctest/main.go`。`main` から呼ぶ `runCLI` が `--serve` と `--sync-serve` の場合だけ `Mode: "serve"` の instance lock を取り、起動 callback の終了まで保持する。競合時は handled=true と lock conflict を返し、main は終了コード 1 にする。通常の CLI verb は引き続き `RunSyncCLI` が接続先を選ぶため、二重取得しない。既存 `instancelock.Acquire` を直接使用でき、`app_handoff.go` の helper 追加は不要だった。

コマンドは上の Red と同じ。生ログ：[correction1-synctest-green.txt](correction1-synctest-green.txt)。出力末尾：

```text
# ux-music-sidecar/cmd/synctest.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  	ux-music-sidecar/cmd/synctest	0.544s
```

### 再開後の Refactor：所有者別の競合を確認

変更ファイル：`cmd/synctest/main_test.go`。競合する所有者を gui・serve・headless・cli の表にまとめ、両方の serve 引数を検証した。起動 callback 内での競合、および終了後の再取得も確認する。実音声や実ホストは起動しない。

コマンド：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./server ./cmd/synctest -run '^(TestRunSyncCLI|TestServiceCLI|TestResidentCLI)' -count=1 -timeout=5m
```

生ログ：[correction1-resumed-focused.txt](correction1-resumed-focused.txt)。出力末尾：

```text
# ux-music-sidecar/cmd/synctest.test
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  	ux-music-sidecar/server	24.032s
ok  	ux-music-sidecar/cmd/synctest	0.924s
```

### 再開後の全体検証：並行編集によるコンパイル失敗と再試行

変更ファイル：追加変更なし。最初の全体 race・vet・build は、他単位の変更途中の `internal/playback` と `internal/playlistservice`／生成型の不整合で失敗した。対象外のファイルを修正せず、全体 race を foreground loop で30秒ごと、最大30分再試行する。初回ログ：[correction1-resumed-race.txt](correction1-resumed-race.txt)、[correction1-resumed-vet.txt](correction1-resumed-vet.txt)、[correction1-resumed-build.txt](correction1-resumed-build.txt)。各再試行は `correction1-resumed-race-retry-*.txt` に保存する。

コマンド：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 -race ./server ./cmd/synctest -timeout=60m
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./server ./cmd/synctest
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go build -o /dev/null .
```

初回 race の出力末尾：

```text
# ux-music-sidecar/internal/playback
internal/playback/core.go:248:4: t.projectController undefined (type *transaction has no field or method projectController)
internal/playback/core.go:311:6: t.advancePositionAnchor undefined (type *transaction has no field or method advancePositionAnchor)
internal/playback/queue.go:155:58: track.ArtistIds undefined (type apitypes.Track has no field or method ArtistIds)
internal/playback/queue.go:235:16: t.applyCollectionShuffle undefined (type *transaction has no field or method applyCollectionShuffle)
# ux-music-sidecar/internal/playlistservice
internal/playlistservice/service.go:38:37: cannot use (*Service)(nil) (value of type *Service) as application.PlaylistService value in variable declaration: *Service does not implement application.PlaylistService (missing method ListPlaylistRecommendationTracks)
FAIL	ux-music-sidecar/server [build failed]
FAIL	ux-music-sidecar/cmd/synctest [build failed]
FAIL
```

再開後のコミットメッセージ案（既存の修正 1 と一体で、テスト → 実装 → 文書）：

1. `test: CLI の常駐 IPC 利用と synctest の起動前ロックを検証`
2. `fix: CLI の runtime 所有権をロックと常駐 IPC で保護`
3. `docs: P4-B4 修正 1 の再開作業と最終検証結果を記録`

ホスト確認には、既存の項目に加え、実プロセスの `synctest --serve`／`--sync-serve` が GUI・serve・単独 CLI のロック所有中に終了コード 1 で拒否されること、起動途中も二つ目のホストが入らないこと、終了後に起動できることを含める。


### 再開後の静的解析と root build：再試行で成功

変更ファイル：追加変更なし。共有コードのコンパイルが成立した後に同じコマンドを再実行した。いずれも終了コード 0。生ログ：[correction1-resumed-vet-final.txt](correction1-resumed-vet-final.txt)、[correction1-resumed-build-final.txt](correction1-resumed-build-final.txt)。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./server ./cmd/synctest
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go build -o /dev/null .
```

vet は出力なし。build の出力末尾：

```text
# ux-music-sidecar
ld: warning: ignoring duplicate libraries: '-lobjc'
```

全体 race は試行 5（再試行 4 回）のコマンドでコンパイルが通り、テスト実行に進んだ。各試行のログは保持する。


### 再開後の安全性限定 race：成功

変更ファイル：追加変更なし。契約担当の共有コード更新後に、常駐ホストの Job 非中断・独立 runtime のロック保持・synctest の競合拒否を race 付きで確認した。終了コード 0。生ログ：[correction1-resumed-safety-race.txt](correction1-resumed-safety-race.txt)。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -race ./server ./cmd/synctest -run '^(TestRunSyncCLI|TestResidentCLI)' -count=1 -timeout=5m
```

出力末尾：

```text
# ux-music-sidecar/cmd/synctest.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ld: warning: '/private/var/folders/6p/lqsdh9814kg7g1wggpf9h6lw0000gn/T/go-link-1526166911/000037.o' has malformed LC_DYSYMTAB, expected 98 undefined symbols to start at index 1626, found 95 undefined symbols starting at index 1626
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ld: warning: '/private/var/folders/6p/lqsdh9814kg7g1wggpf9h6lw0000gn/T/go-link-514827013/000037.o' has malformed LC_DYSYMTAB, expected 98 undefined symbols to start at index 1626, found 95 undefined symbols starting at index 1626
ok  	ux-music-sidecar/server	136.706s
ok  	ux-music-sidecar/cmd/synctest	2.457s
```


## 修正 2：K1 完了後のペアリング契約への接続

この節が、前節の「承認・session 拒否は契約不足」という扱いを更新する。修正 1 の未コミット変更は保持した。今回編集したのは `server/cli_services.go`、`server/cli_services_test.go`、`server/cli_ipc_client_test.go`、`server/app_sync_cli.go`、`server/app_sync_cli_test.go`、`cmd/synctest/main.go` と本ディレクトリだけである。

指定の `phase4-plan.md` と `p4-00/survey.md` を先に読んだ。移行方針・B4 の範囲は依頼と一致する。ただし計画の不足表にはまだ B4 の保留 session 操作が契約不足という旧記述があり、調査の 143 operation も当時の数である。現時点の `api/openapi.yaml` は 152 operation で、K1 の一覧・承認・拒否が存在する。共有の計画書は編集範囲外なので変更していない。

### 原因調査：新しい依存サービスの不足ではない

変更前に指定の失敗 2 件を race 付きで再現した。さらに担当テスト内で実 TLS の confirm 応答を採取し、原因を特定した。

1. 従来の成功 fixture は `mode: code` の invitation を使い、ホストの承認を行っていなかった。
2. K1 の契約では `confirmPairingSession` の前に local `approvePairingSession` が必要であり、未承認時は HTTP 409 `resource_busy` を返す。`internal/pairingservice/invitations.go` はこの契約どおり動作する。
3. 既存の `internal/deviceservice/client.go` の `PinningClient.Redeem` は session 作成直後に confirm を一度送る。同ファイルの `request` は非 2xx を一律 `dependency_unavailable` に変換するため、CLI からは承認待ちという理由が見えなかった。
4. 診断テストでは保留 session が残り、両ホストとも端末が登録されていないことまで確認した。K1 の承認制御に不具合は認められず、成功 fixture が旧前提のままだった。

成功 fixture は、表示時点で承認される `mode: qr` と、その実サービスが生成した secret に変更した。固定資格情報や承認の自動回避は追加していない。コード方式は session 作成 → CLI 承認 → confirm の実サービス経路で別に検証する。

変更ファイル：`server/cli_services_test.go`、`server/cli_ipc_client_test.go`。コマンド：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 -race ./server -run 'TestServiceCLIIPCJobAndPagination|TestServiceCLIPairAndAutoSyncPinnedTLS'
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 -race ./server -run '^TestServiceCLICodePairRequiresLocalApproval$' -v -timeout=5m
```

生ログ：[fix2-diagnose.txt](fix2-diagnose.txt)。出力末尾：

```text
ld: warning: '/private/var/folders/6p/lqsdh9814kg7g1wggpf9h6lw0000gn/T/go-link-3605771293/000037.o' has malformed LC_DYSYMTAB, expected 98 undefined symbols to start at index 1626, found 95 undefined symbols starting at index 1626
--- FAIL: TestServiceCLIIPCJobAndPagination (38.35s)
    cli_ipc_client_test.go:44: IPC pairing job: dependency_unavailable: dependency unavailable
        Peer SPKI fingerprint: Invitation ID: Invitation code or secret: pairPeer job 45c8b0ef-17c6-476b-a28f-ab4b4720bd5b: failed, completed items: 0
--- FAIL: TestServiceCLIPairAndAutoSyncPinnedTLS (27.96s)
    cli_services_test.go:97: pair: dependency_unavailable: dependency unavailable
        Peer SPKI fingerprint: Invitation ID: Invitation code or secret: pairPeer job 5ab67bfe-18a5-46e8-9680-249d9efee5d1: failed, completed items: 0
FAIL
FAIL	ux-music-sidecar/server	66.869s
FAIL
```

生ログ：[fix2-cause.txt](fix2-cause.txt)。出力末尾：

```text
ld: warning: '/private/var/folders/6p/lqsdh9814kg7g1wggpf9h6lw0000gn/T/go-link-3754730417/000037.o' has malformed LC_DYSYMTAB, expected 98 undefined symbols to start at index 1626, found 95 undefined symbols starting at index 1626
=== RUN   TestServiceCLICodePairRequiresLocalApproval
    cli_services_test.go:121: unapproved confirm: HTTP 409, API resource_busy; pairPeer exposes dependency_unavailable: dependency unavailable
--- PASS: TestServiceCLICodePairRequiresLocalApproval (40.40s)
PASS
ok  	ux-music-sidecar/server	42.053s
```

### Red：一覧・承認・拒否を先に検証

変更ファイル：`server/cli_services_test.go`、`server/app_sync_cli_test.go`。一覧に既知 ID を渡さず candidate 名・端末 ID・session ID を取得すること、承認と拒否が session に到達することを要求した。承認後の confirm、拒否で invitation の state/revision が変わらないこと、拒否後の承認拒否、引数検証も含めた。期待する ID・状態・revision・資格情報は実サービスの生成・取得結果と比較する。

resident の gui・serve・headless 各モードでも `RunSyncCLI` の入口を通し、一覧・承認・拒否と実行中 Job の非中断を検証する。コマンド：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 -race ./server -run 'TestServiceCLIPairingSessions|TestRunSyncCLIResidentUsesIPCWithoutRecoveringHostJobs' -timeout=5m
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 -race ./server -run '^TestServiceCLIPairingDecisions$' -timeout=5m
```

生ログ：[fix2-red.txt](fix2-red.txt)。出力末尾：

```text
        app_sync_cli_test.go:87: resident CLI: <nil>
            Invitation invite_x8pAt4Pznz4sSWtN0bFVFjMUJPWGj8qn: awaitingCandidate, expires 2026-11-04T20:57:30Z
            The contract cannot enumerate pending sessions; provide known session IDs after --pairing-list.
--- FAIL: TestServiceCLIPairingSessions (16.88s)
    cli_services_test.go:201: pending list: Invitation invite_0Y6Xezo18heOyPVYFGDfq1VOJ1r-1RNw: awaitingCandidate, expires 2026-11-04T20:57:47Z
        The contract cannot enumerate pending sessions; provide known session IDs after --pairing-list.
         <nil>
FAIL
FAIL	ux-music-sidecar/server	61.842s
FAIL
```

生ログ：[fix2-decisions-red.txt](fix2-decisions-red.txt)。出力末尾：

```text
ld: warning: '/private/var/folders/6p/lqsdh9814kg7g1wggpf9h6lw0000gn/T/go-link-4071299438/000037.o' has malformed LC_DYSYMTAB, expected 98 undefined symbols to start at index 1626, found 95 undefined symbols starting at index 1626
--- FAIL: TestServiceCLIPairingDecisions (36.18s)
    --- FAIL: TestServiceCLIPairingDecisions/--pairing-approve (22.55s)
        cli_services_test.go:266: decision did not reach session: before={Candidate:<nil> ExpiresAt:2026-11-04 20:58:10.541514 +0000 UTC InvitationId:<nil> SessionId:pair_yHg1OU8fx1tmpZOeYue2ZyryTC45CkJy State:awaitingCode} after={Candidate:0xc0061bce18 ExpiresAt:2026-11-04 20:58:10.541514 +0000 UTC InvitationId:0xc0061bce08 SessionId:pair_yHg1OU8fx1tmpZOeYue2ZyryTC45CkJy State:awaitingCode} output= err=--pairing-approve is unavailable: the contract has no host approval operation; confirmPairingSession requires the candidate's code and replacementToken. Display an invitation with --pairing-create instead
    --- FAIL: TestServiceCLIPairingDecisions/--pairing-reject (13.63s)
        cli_services_test.go:266: decision did not reach session: before={Candidate:<nil> ExpiresAt:2026-11-04 20:58:24.167819 +0000 UTC InvitationId:<nil> SessionId:pair_hT4XLZM2mcz7u3Ul-PCl5RpX8TIPDiO- State:awaitingCode} after={Candidate:0xc0051a19f8 ExpiresAt:2026-11-04 20:58:24.167819 +0000 UTC InvitationId:0xc0051a19e8 SessionId:pair_hT4XLZM2mcz7u3Ul-PCl5RpX8TIPDiO- State:awaitingCode} output= err=cannot reject invitation: not_found: not found; the contract cannot cancel a session by session ID
FAIL
FAIL	ux-music-sidecar/server	36.862s
FAIL
```

### Green：K1 の操作へ接続

変更ファイル：`server/cli_services.go`、`server/app_sync_cli.go`、`cmd/synctest/main.go`。承認・拒否を型付き request で呼び、承認の入口も共通 transport に載せた。一覧は新しい保留 session 操作を呼び、表示処理を共通化した。usage と code invitation の表示案内を新しい意味へ合わせた。

コマンド：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 -race ./server ./cmd/synctest -run '^(TestServiceCLI|TestRunSyncCLI|TestResidentCLI)' -timeout=10m
```

第1回は承認後の confirm 用に追加したテスト token が strict base64url として不正だった。サービス側を緩めず、`server/cli_services_test.go` の fixture を `crypto/rand` の 32 byte と `base64.RawURLEncoding` で生成するよう修正した。生ログ：[fix2-green.txt](fix2-green.txt)。出力末尾：

```text
ld: warning: '/private/var/folders/6p/lqsdh9814kg7g1wggpf9h6lw0000gn/T/go-link-1767576172/000037.o' has malformed LC_DYSYMTAB, expected 98 undefined symbols to start at index 1626, found 95 undefined symbols starting at index 1626
--- FAIL: TestServiceCLIPairingSessions (14.23s)
    cli_services_test.go:292: confirmPairingSession: invalid_request: invalid request
FAIL
FAIL	ux-music-sidecar/server	293.343s
ok  	ux-music-sidecar/cmd/synctest	2.169s
FAIL
```

修正後は承認後の confirm と、最終版の IPC ページングを race 付きで再検証して成功した。変更ファイル：`server/cli_services_test.go`、`server/cli_ipc_client_test.go`。コマンド：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 -race ./server -run 'TestServiceCLIPairingSessions|TestServiceCLIIPCJobAndPagination' -timeout=10m
```

生ログ：[fix2-green-final.txt](fix2-green-final.txt)。出力末尾：

```text
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ld: warning: '/private/var/folders/6p/lqsdh9814kg7g1wggpf9h6lw0000gn/T/go-link-605148948/000037.o' has malformed LC_DYSYMTAB, expected 98 undefined symbols to start at index 1626, found 95 undefined symbols starting at index 1626
ok  	ux-music-sidecar/server	64.003s
```

### Refactor：実 IPC のページングと pin 検証

変更ファイル：`server/cli_ipc_client_test.go`、`server/cli_services_test.go`。実際の IPC request の page size だけを 1 に制限するテスト用 transport を使い、invitation と保留 session の両方について cursor/revision を渡して次ページを取得すること、重複・欠落・code の出力がないことを確認する。応答は fake ではなく実サービスが返す。

pin 不一致の fixture も QR 方式へ揃えた。未承認 code の拒否によって pin 検証が通ったように見えないようにするためである。コマンド：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 -race ./server -run '^TestServiceCLIPinMismatchDoesNotAuthorise$' -timeout=5m
```

生ログ：[fix2-refactor-pin.txt](fix2-refactor-pin.txt)。出力末尾：

```text
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ld: warning: '/private/var/folders/6p/lqsdh9814kg7g1wggpf9h6lw0000gn/T/go-link-3105997524/000037.o' has malformed LC_DYSYMTAB, expected 98 undefined symbols to start at index 1626, found 95 undefined symbols starting at index 1626
ok  	ux-music-sidecar/server	37.255s
```

### 全体 race：初回と最終版の区別

変更ファイル：追加変更なし。コマンド：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -count=1 -race ./server ./cmd/synctest -timeout=60m
```

初回は token fixture 修正前のテストコードで開始していた。失敗は既知の `TestMetadataLibrarySaveFailureRestoresFiles` と、修正済み fixture の `TestServiceCLIPairingSessions` の 2 件で、G1 テストの失敗や data race の報告はなかった。生ログ：[fix2-accept-race.txt](fix2-accept-race.txt)。出力末尾：

```text
--- FAIL: TestServiceCLIPairingSessions (19.91s)
    cli_services_test.go:292: confirmPairingSession: invalid_request: invalid request
[API] runtime unavailable; serving legacy API only
[API] runtime unavailable; serving legacy API only
[API] runtime unavailable; serving legacy API only
FAIL
FAIL	ux-music-sidecar/server	1379.841s
ok  	ux-music-sidecar/cmd/synctest	1.392s
FAIL
```

最終版（token fixture 修正後）の同じ全体コマンドは、**既知の `TestMetadataLibrarySaveFailureRestoresFiles` だけが失敗**した。CLI・IPC・synctest・G1 のテストに追加失敗はなく、data race の報告もない。server は 1398.334 秒、synctest は 1.561 秒。既知の失敗があるためコマンドの終了値は 1 である。生ログ：[fix2-accept-race-final.txt](fix2-accept-race-final.txt)。失敗箇所の抜粋：

```text
--- FAIL: TestMetadataLibrarySaveFailureRestoresFiles (0.23s)
    app_song_metadata_test.go:621: cache changed [map[fileSize:7818 id:one metadataRevision:1 path:/var/folders/6p/lqsdh9814kg7g1wggpf9h6lw0000gn/T/TestMetadataLibrarySaveFailureRestoresFiles2617360279/001/sample.flac title:changed]]
```

出力末尾：

```text
[YouTube][App] download failed: download sentinel
[API] runtime unavailable; serving legacy API only
[API] runtime unavailable; serving legacy API only
[API] runtime unavailable; serving legacy API only
FAIL
FAIL	ux-music-sidecar/server	1398.334s
ok  	ux-music-sidecar/cmd/synctest	1.561s
FAIL
```

検証後の追加変更は本 REPORT.md と検証ログのみ。文書段階の確認では `git diff --check`、`git diff --exit-code -- go.mod go.sum ux-music-sidecar`、担当 Go ファイルの `gofmt -l` を実行し、SQLite の残留数と全体ログの失敗一覧も照合した。生ログ：[fix2-hygiene.txt](fix2-hygiene.txt)。出力末尾：

```text
最終 race の失敗一覧:
--- FAIL: TestMetadataLibrarySaveFailureRestoresFiles (0.23s)
data race の報告: なし
server/repository.sqlite* の残留: 0 件
差分の空白検査: 終了値 0
依存ファイル・tracked binary の差分: 終了値 0
Go 整形: 終了値 0
```

### 静的解析と root build

変更ファイル：追加変更なし。最終テストコードを含む vet は終了値 0、production code の root build も終了値 0。コマンド：

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./server ./cmd/synctest
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go build -o /dev/null .
```

生ログ：[fix2-vet-final.txt](fix2-vet-final.txt)、[fix2-build.txt](fix2-build.txt)。vet は出力なし。build の出力末尾：

```text
# ux-music-sidecar
ld: warning: ignoring duplicate libraries: '-lobjc'
```

### 実装の判断と残るリスク

- `--pairing-list` は invitation 一覧の後に `listPairingSessions` の保留一覧を全ページ表示する。session ID・状態・期限に加え、local projection にある invitation ID と candidate の表示名・端末 ID を表示し、承認する相手を識別できるようにした。任意の `[session-id ...]` による明示照会も保持する。
- `--pairing-approve <session-id>` は `approvePairingSession`、`--pairing-reject <session-id>` は `rejectPairingSession` に直接接続する。後方互換不要という方針に従い、以前の invitation ID による取消への fallback は残さない。誤った ID や不正な状態はサービスのエラーになる。拒否で invitation 全体を取り消さない。
- 保留一覧のページングは K1 の cursor/revision をそのまま使う。一覧途中に集合が変わった場合の契約エラーもそのまま返し、CLI 内で別の snapshot を継ぎ足さない。
- コード invitation の表示文は「表示だけで承認済み」から、session の local 承認が必要という案内へ修正した。session の表示処理は一覧・明示照会・承認・拒否で共用する。
- `RunSyncCLI` の承認だけが接続選択前に失敗していた特別分岐を除去し、他の CLI verb と同じ transport に通した。`openCLITransport`、IPC の UID 検証、lock の取得・解放順序には変更を加えていない。resident の gui・serve・headless は IPC、ホスト不在時だけ lock を保持した in-process runtime という修正 1 の規則を維持する。
- **担当外への引継ぎ**：既存の `PinningClient.Redeem` には承認待ちや同一 session の confirm 再試行がない。従って今回の変更でコード入力の `--sync-pair` まで成功するとは扱わない。新規 session の即時 confirm が拒否され、後から承認して CLI を再実行しても新しい nonce で session を作ろうとする。このクライアントを承認待ち対応にするかは `internal/deviceservice/client.go` の担当へ回す必要がある。K1 の一覧・承認・拒否サービスは契約どおりであり、担当外コードの修正や既知不具合を正当化する成功 assertion は加えていない。
- 修正 1 で記録した resident の NetworkProbe 未注入は今回も変更していない。実ホストの同期がこのため `dependency_unavailable` になる問題は、今回特定した pairing confirm のエラー変換とは別である。
- session はホストのメモリ内にある。ホスト終了後に単独 runtime を作っても、その session を承認・拒否できるようにはならない。ホスト稼働中の IPC で操作する。

### ホストで確認すること

1. 全担当分を載せた clean worktree で指定の Go race・vet・`go build -o /dev/null .` を再実行する。SQLite の残留も確認する。
2. GUI／`synctest --serve` を常駐させ、候補端末が code session を開始した後、別プロセスの `--pairing-list` に候補名・端末 ID・session ID が出ること、`--pairing-approve` 後の端末 confirm が成功することを確認する。
3. 別の候補 session を `--pairing-reject` で拒否し、端末が confirm できないこと、invitation 全体が取消にならないこと、処理中の Job が中断されないことを確認する。
4. resident の socket が使えない場合は IPC エラーで終了し、独立 runtime へ切り替わらないこと、ホスト不在時の CLI が instance lock を保持することを実プロセスで確認する。
5. QR secret と固定した SPKI を使う peer pairing・同期を実際の 2 台で確認する。コード方式の `pairPeer` の待機対応、実 listener の NetworkProbe、mDNS・ファイル転送・GUI／native／Wails の実機検証は担当側で確認する。

### コミットメッセージ案（テスト → 実装 → 文書）

1. `test: CLI のペアリング承認・拒否と IPC 保留一覧を検証`
2. `feat: CLI のペアリング操作を K1 の session 契約へ接続`
3. `docs: P4-B4 修正 2 の失敗原因と受入結果を記録`

ユーザー指示に従いコミットは行わない。契約・生成物・`internal/**`・`server/apiruntime*.go`・G1 の `server/hostengine*.go`・依存ファイル・tracked binary は編集していない。共有 index とバージョン更新も編集範囲外のため行わない。
