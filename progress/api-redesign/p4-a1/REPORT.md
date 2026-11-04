# P4-A1 新経路の製品配信

## 実装結果

- GUI と `--serve` の既存 LAN listener に新旧 handler の振分けを追加した。generated registry の LAN operation の method と path が一致した場合だけ新 router に渡す。パラメータ付き path に対応し、GET に対する暗黙の HEAD は除外する。
- `/v1/identity` と `/v1/pairing/redeem` は契約が優先する。旧 remote・sync・pairing start/confirm・loopback shutdown は残した。新 router は旧 token middleware を経由しない。未知 path は認証情報なしでも 404 とする。
- GUI と `--serve` で local IPC を開始する。app context の取消し、または runtime の Close で listener と socket を閉じる。既存 localipc の権限設定と同一 UID 検査を利用する。
- main は旧 App・実際の `wailsapi.Facade`・context を補う `server.WailsAPI` の3つを Bind する。renderer の実呼出しには `window.go.server.WailsAPI` の Invoke/InvokeUpload/Subscribe/Unsubscribe/CancelRequest を使える。
- 配布 c-archive は旧14・v2の15、合計29シンボルを含む。旧関数の名前と引数を維持し、衝突する v2 の9関数だけ `uxm_v2_*` に分離した。
- GUI 引継ぎの identity probe を envelope に対応させた。契約の `roles:["host"]` だけでは GUI/headless を判別せず、headless の instance lock が確認できた場合だけ引継ぎの対象にする。

APIRuntime と host player の担当ファイル、契約・生成物・renderer・go.mod/go.sum は編集していない。新規 `server/apiruntime_serving.go` は起動と Bind の接続を持ち、APIRuntime の accessor は追加していない。git commit は実施していない。

## 着手時の検証

`phase4-plan.md`・`p4-00/survey.md`・SSoT の README を読んだ。依頼の4点は現コードと一致した。

1. StartLANServer は NewLANHTTPHandler の旧 mux だけを配信していた。
2. LANHandler / ServeLocalIPC の製品側 caller はなかった。
3. main の Bind は旧 App だけだった。
4. native の v2 は build tag のときだけ入り、配布スクリプトは tag を付けていなかった。

追加で、LAN は現在 `http.Server.Serve` の平文 HTTP だった。TLSConfig は存在するが、その listener には接続されていない。現行構成の維持という依頼に従い、ポート候補・listener・Serve・mDNS は変更していない。SSoT の TLS 必須方針との既存の差は、ホスト側の統合確認事項に残る。

## TDD: Red

変更ファイル: `server/lan_routing_test.go`、`server/apiruntime_serving_test.go`。成功 envelope の期待値は同じ APIRuntime の handler の実行結果から取得し、旧応答も旧 handler の実行結果と比較した。

実行: `go test -count=1 ./server -run '^TestProductionLAN'`。旧 identity と新 envelope の相違、tracks が新 router に届かないことを確認した。

全ログ: [red-lan.txt](red-lan.txt)。

```text
    --- FAIL: TestProductionLANContractAndLegacy//v1/tracks (0.00s)
        lan_routing_test.go:32: invalid character 'p' after top-level value
FAIL
FAIL	ux-music-sidecar/server	7.301s
FAIL
```

実行: `bash scripts/build-uxcore.sh progress/api-redesign/p4-a1/native-build` の後、生成ヘッダの uxm_invoke 存在検査。旧スクリプトは成功するが v2 がないことを確認した。

全ログ: [red-native.txt](red-native.txt)。

```text
uxcore ABI verified: 14 symbols and snapshot fields
Traceback (most recent call last):
  File "<stdin>", line 4, in <module>
AssertionError: shipped header has no uxm_invoke
```

IPC / Wails 接続の未実装も確認した。`red-serving.txt` には、並行作業中の A2 の未定義シンボルによる一時的な compile error も混在する。担当外のファイルは変更せず、揃った状態で再実行した。

実行: `go test -count=1 ./server -run '^TestProductionContractIdentityHandoff$'`。新 identity では resident の lock 引継ぎが成立しなかった。

全ログ: [red-handoff.txt](red-handoff.txt)。

```text
--- FAIL: TestProductionContractIdentityHandoff (2.59s)
    apiruntime_serving_test.go:128: contract handoff: bootedOut=false stopped=false err=user data directory is already in use by native (serve, pid 8062)
FAIL
FAIL	ux-music-sidecar/server	3.117s
FAIL
```

実行: `go test -count=1 ./server -run '^TestProductionLANUnknownPathWithoutCredentials$'`。未知 path で旧認証層が先に 401 を返すことを確認し、受入条件の 404 に修正した。

全ログ: [red-unknown.txt](red-unknown.txt)。

```text
--- FAIL: TestProductionLANUnknownPathWithoutCredentials (2.47s)
    lan_routing_test.go:121: unknown path: 401 {"error":{"code":"unauthorized","message":"Unauthorized"}}
FAIL
FAIL	ux-music-sidecar/server	3.005s
FAIL
```

## TDD: Green

変更ファイル: `server/app.go`・`app_remote.go`・`app_serve.go`・`app_handoff.go`、新規 `server/lan_routing.go`・`apiruntime_serving.go`、`main.go`、`cmd/uxcore/{main.go,abi_v2.go,main_test.go,abi_test.go,uxcore_v2.h,uxm_abi.h,ctest_v2/*}`、`scripts/build-uxcore.sh`。

実行: `go test -count=1 ./server -run '^TestProduction'`。

全ログ: [green-serving.txt](green-serving.txt)。

```text
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  	ux-music-sidecar/server	10.164s
```

実行: `bash scripts/build-uxcore.sh progress/api-redesign/p4-a1/native-build`。

全ログ: [green-native.txt](green-native.txt)。

```text
uxcore ABI verified: legacy=14 v2=15 union=29 symbols and snapshot fields
```

## TDD: Refactor・追加検証

変更ファイル: `server/lan_routing.go`・`lan_routing_test.go`・`apiruntime_serving_test.go`、native の C harness / ヘッダ検査。

- registry の LAN transport に絞り、local 専用の契約 shutdown が旧 loopback shutdown を奪わないようにした。
- method 不一致・パラメータ付き path・主要な旧 route を追加検証した。`red-routing-methods.txt` の初回失敗には、テストで誤って想定した未定義の PATCH path も含む。実際の registry の PUT lyrics に訂正した。
- 旧 manual header と cgo header の既存の const / anonymous struct の差を混在させず、manual+v2 と generated+v2 の2つの translation unit で型検査する。

実行: `go test -count=1 ./server -run '^(TestProduction|TestPerformGUIHandoff|TestAcquireGUIInstanceLock|TestNewLANHTTPHandler|TestStartLANServer|TestLocalShutdown)'`。

全ログ: [serving-final.txt](serving-final.txt)。

```text
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  	ux-music-sidecar/server	14.471s
```

実行: `go test -count=1 -v ./cmd/uxcore -timeout=20m`。

全ログ: [native-tests-final.txt](native-tests-final.txt)。

```text
uxcore instance lock: user data directory is already in use by wails (serve, pid 4774)
--- PASS: TestGUIHandoffTimeoutReturnsResidentHolder (0.00s)
PASS
ok  	ux-music-sidecar/cmd/uxcore	14.114s
```

C harness の実出力は [native-tests-final.txt](native-tests-final.txt) の ABI symbols / C layout / C harness 行に記録した。シンボル集合、全 struct の sizeof/alignof/offsetof、cancel、遅い dialog result、completion の一回配送、shutdown barrier を検査した。

実行: 生成 libuxcore.h の宣言検査、および `nm -g libuxcore.a`。以下はログ先頭の実出力。

全ログ: [native-symbols.txt](native-symbols.txt)。

```text
extern char* uxm_call(char* method, char* argsJSON);
extern int32_t uxm_invoke(uxm_input_byte* p, uint64_t n, uint64_t handle);
```

実行: `printf '#include "libuxcore.h"\n' | cc -std=c11 -Wall -Wextra -Werror -Iprogress/api-redesign/p4-a1/native-build -x c -fsyntax-only -`。リポジトリの include path を渡さず、配布ディレクトリだけでヘッダを解決できることを確認した。

全ログ: [native-header-standalone.txt](native-header-standalone.txt)。

```text
（出力なし、終了コード 0）
```

全 Go コマンドは `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod` を指定した。スクリプト内の Go にも同じ環境を引き継いだ。

## 最終検証

最終ソースで `go test -count=1 -race ./server -timeout=60m` を実行した。終了コードは 1、失敗は既知の TestMetadataLibrarySaveFailureRestoresFiles の1件のみ。DATA RACE / panic はない。全ログは [server-race-verified.txt](server-race-verified.txt)。

```text
--- FAIL: TestMetadataLibrarySaveFailureRestoresFiles (0.16s)
FAIL
FAIL	ux-music-sidecar/server	681.306s
FAIL
exit_code=1
```

server/repository.sqlite* の残留はなく、go.mod/go.sum の変更もない（[final-checks.txt](final-checks.txt)）。

途中の全体実行でも既知の1件だけの失敗だった。途中のログは [server-race.txt](server-race.txt) と [server-race-final.txt](server-race-final.txt)。

`go vet ./server ./cmd/...` は終了コード 0、出力なし（[vet-final.txt](vet-final.txt)）。

`go build .` の最終ソースでの実行:

```text
# ux-music-sidecar
ld: warning: ignoring duplicate libraries: '-lobjc'
exit_code=0
```

Wails の bindings 用 build tag の compile も確認した。`go build -tags bindings -o progress/api-redesign/p4-a1/wails-bindings-build .`:

```text
# ux-music-sidecar
ld: warning: ignoring duplicate libraries: '-lobjc'
exit_code=0
```

追加の handoff / 未認証の未知 path の race 検査（全ログ [handoff-unknown-race.txt](handoff-unknown-race.txt)）:

```text
ld: warning: '/private/var/folders/6p/lqsdh9814kg7g1wggpf9h6lw0000gn/T/go-link-27978026/000037.o' has malformed LC_DYSYMTAB, expected 98 undefined symbols to start at index 1626, found 95 undefined symbols starting at index 1626
ok  	ux-music-sidecar/server	35.334s
exit_code=0
```

最終ソースでの配布用 archive ビルド:

```text
uxcore ABI verified: legacy=14 v2=15 union=29 symbols and snapshot fields
exit_code=0
```


## 指定外の選択と理由

- **IPC path**: localipc package は既定 path を持たないため、`<userDataPath>/ipc/api.sock` を採用した。directory は 0700、socket は 0600、peer は同一 UID を検査する。stale socket の無条件削除は行わない。
- **Wails context**: 利用中の fork の `internal/binding/reflect.go` / `boundMethod.go` を読み、context の自動注入がないことを確認した。要求どおり実 facade を Bind したうえで、context を引数に取らない server.WailsAPI を追加した。App の公開 method 集合は変えていない。
- **native の同名衝突**: C は同名の異なる引数を overload できない。旧ヘッダ・旧クライアントを維持するため、v2 の衝突名だけを下表に分離した。契約や生成された `api/**` は変更していない。新クライアントは uxcore_v2.h を include し、下表の名前を利用する。型・callback・status は既存 ABI のまま。
- **配布ヘッダ**: libuxcore.h に加えて uxcore_v2.h と契約の uxm_abi.h を同じ output directory にコピーする。スクリプトは legacy と alias 適用後の v2 の union を検査し、旧 audio snapshot の field 検査も残す。
- **CORS**: 同じ listener から新 operation の PUT/PATCH/DELETE と X-Request-Id を利用できるよう、許可ヘッダと method を追加した。
- **未知 path**: 登録のない旧 path は token 検査前に 404 にする。登録済みの旧 endpoint の token 認証は維持する。

| 契約の v2 名 | Phase 4 の配布名 |
|---|---|
| uxm_start_gui | uxm_v2_start_gui |
| uxm_run_headless | uxm_v2_run_headless |
| uxm_instance_lock_holder | uxm_v2_instance_lock_holder |
| uxm_set_event_handler | uxm_v2_set_event_handler |
| uxm_set_dialog_handler | uxm_v2_set_dialog_handler |
| uxm_dialog_result | uxm_v2_dialog_result |
| uxm_shutdown | uxm_v2_shutdown |
| uxm_catalogue | uxm_v2_catalogue |
| uxm_free | uxm_v2_free |

uxm_invoke・uxm_cancel・uxm_set_completion_handler・uxm_abi_version・uxm_read_clock・uxm_read_fft は契約名をそのまま export する。旧 uxm_* はすべて残る。build tag は不要になった。

## ホスト側での確認

1. clean worktree で本単位と A2 の差分を合わせ、Go 検証を再実行する。既知の TestMetadataLibrarySaveFailureRestoresFiles 以外を通し、server/repository.sqlite* が残らないことを確認する。
2. renderer の担当側で、リポジトリルートから次の正規の Wails 生成コマンドを実行する。この worker は renderer を所有しないため実行していない。手書き生成物は作っていない。

```sh
UXM_USER_DATA_PATH="$PWD/progress/api-redesign/p4-a1/wails-generation-data" GOCACHE="$PWD/.gocache" GOPROXY=off GOFLAGS=-mod=mod wails generate module
```

生成用 user data を分け、実データを変更しない。生成後は wailsjs/go/wailsapi/Facade と wailsjs/go/server/WailsAPI を確認し、renderer の実呼出しには context 引数のない後者を使う。Invoke・Subscribe の event 配信・Unsubscribe・CancelRequest を GUI で確認する。

3. GUI / `--serve` / 旧 alias `--sync-serve` をそれぞれ起動し、同じ1つの LAN port で新 envelope と旧 remote/sync を確認する。IPC の権限・同一 UID アクセス・正常終了時の socket 削除も確認する。
4. resident `--serve` → GUI → 終了後の resident 復帰を launchd と手動起動の両方で確認する。新 identity でも headless lock を根拠に引継ぐ。
5. Xcode で旧 Mac クライアントのリンクと、v2 の header / symbol 解決を確認する。実音声の確認はホスト側で行う。

## 残る統合上の注意

- **A2 との起動順**: Wails は Bind を Startup 前に反映するため、WailsBindings が runtime を先に構築する。A2 が音声 executor を初期化時の player 有無で選ぶ場合、後から player が作られても既存 runtime は再構築されない。UXM_HOST_EXECUTOR=1 を製品の Wails GUI で有効にする際は、この起動順を A2 と統合する必要がある。本単位から host player / APIRuntime の内部は変更していない。
- native は両 ABI のリンク・C 型・invoke/cancel の harness を確認した。同一プロセスで旧と新の起動関数を二重に呼ぶ lifecycle は統合していない。移行時は起動・終了の所有者を1つにする。
- 強制終了で残る socket は既存 localipc に従い、次回起動でエラーをログに出す。正常終了での削除はテスト済み。Windows の localipc は既存どおり未対応で、起動を止めずログを出す。
- LAN の TLS 必須方針と実 listener の既存の差は上記のとおり。新 pairing / identity の response shape に依存する旧クライアントの移行は後続単位で扱う。

## 提案コミット（テスト → 実装 → 文書）

1. `test: 新旧APIのLAN振分けとIPC・Wails接続を検証する`
2. `feat: 新契約の製品配信とnative両ABIの同梱を実装する`
3. `docs: P4-A1の検証結果とホスト統合手順を記録する`
