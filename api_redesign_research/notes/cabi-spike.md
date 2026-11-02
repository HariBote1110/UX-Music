# C ABI spike：取消・終了障壁・再生時計

## 目的／仮説

Phase 0 の使い捨て実験。既存 bridge は変更せず、Go c-archive ↔ C の境界で、Swift に渡す契約の成立条件を調べた。契約の唯一の編集元は引き続き `api/openapi.yaml`、binding は registry を呼ぶ薄い adapter とする（[確定方針 §2.1](../../progress/api-redesign/README.md)）。

|仮説|検証|
|---|---|
|H1：単一 invoke に取消と exactly-once completion を持たせられる|4000 handle の cancel/complete 競合、queued/running cancellation、C pthread 呼出し|
|H2：固定 worker と固定 queue で受理量を制限できる|8 worker を callback 内で止め、64 件を queue に入れ、73 件目を拒否|
|H3：shutdown は返却後 callback ゼロを保証できる|callback を故意に止め、timeout を越えても返却しないことと、返却後の counter 不変を確認|
|H4：seqlock／immutable pointer の両方式で複数フィールドを一時点として読める|各 10 万 publish、4 reader、race detector とフィールド間の関係式|
|H5：symbol 名以外の ABI drift を実行可能な検査で捕捉できる|両 header の同時 compile、export 集合、C layout と cgo layout の golden 比較|

## 環境

2026-11-02、macOS 26.6.2 (25G83)、darwin/arm64、Apple M4、Go 1.25.5、Apple clang 21.0.0 (clang-2100.1.1.101)。benchmark の既定 GOMAXPROCS は 10。外部依存・ネットワーク使用なし。Swift build／Xcode／simulator は実行していない。git write は行わず、コミット提案のみ記録する。

[実験コード](../cabi/) は独立 module `uxm-cabi-spike`、標準ライブラリのみ。`build/` と `.gocache/` は gitignore 対象。調査開始時から存在した `go.mod`・gitignore を利用した。他担当の Swift/TLS ファイルは編集していない。

## 現行資料との照合

指定された README §2.1、review §2.3／§4.1、現行の main.go／uxcore.h／envelope.go／dispatcher.go／UXCore.swift／build script／player snapshot を読んだ。

|事前説明|確認結果|
|---|---|
|Swift 取消は continuation を捨てるだけ|一致。UXCore.swift の cancel は pending を remove。Go への取消呼出しなし|
|async ごとに goroutine|一致。main.go の uxm_call_async が直接起動。dispatcher に context 引数なし|
|snapshot は generation の読後再検査なし|一致。generation とその他 atomic を順に読むが一時点の保証なし|
|ABI は symbol 名だけ比較|**差異あり**。build-uxcore.sh は snapshot のフィールド宣言も正規化比較する。ただし sizeof／alignment／offsetof や関数型の検査はない|
|CallRequest/CallResponse に新仕様をそのまま載せられる|**差異あり**。codegen/openapi.yaml に deadlineAt がなく、ErrorCode に cancelled／deadline_exceeded がない。SuccessResponse.result は TrackPage 固定。spike は共通 envelope を維持し、fake operation の result は payload とした。現スキーマへの完全準拠を示す実験ではない|

既存ファイルは変更していない。Phase 1 では deadline とエラー列挙、operation ごとの result の契約を SSoT へ先に反映する。

## ABI と所有権

手書き [uxm_spike.h](../cabi/uxm_spike.h) と [abi_types.h](../cabi/abi_types.h) を一緒に配る。型定義は abi_types.h を cgo preamble でも共有し、独立したフィールド定義の二重管理を避けた。生成 header と手書き header を同じ C translation unit に include し、const／整数幅／引数／callback 型の不一致を clang の error として検出する。生成側の `uxm_request_char *` は `typedef const char` なので、指定の `const char *` と同型。

|入口|意味|
|---|---|
|uxm_abi_version|1。JSON apiMajor と別の C ABI の版|
|uxm_start|8 worker＋1 drain waiter を起動。起動済みは成功、drain 中は拒否。終了完了後に再起動可|
|uxm_invoke|JSON を同期コピー。0 なら callback 必須、負なら callback なし。callback は invoke が戻る前にも実行され得る|
|uxm_cancel|同じ handle の context を cancel。完了済み／不明 handle は no-op|
|uxm_shutdown|受理停止 → 全 context 取消 → queue 含め全 completion が戻るまで待機|
|uxm_read_clock|seqlock から読み、呼出側の out へ値コピー。NULL は invalid。未 publish 時は abi_version=1、他フィールド 0 の停止値|

同期戻り値：0 accepted/success、-1 not started、-2 shutting down、-3 rate limited、-4 invalid、-5 timeout。completion status：0 ok、1 failed、2 cancelled。deadline は failed＋error.code=deadline_exceeded、取消は cancelled＋failure envelope。fail は internal_error。cancel と完了の競合では、処理側が結果を確定した後の cancel は成功結果を覆さない。

handle は Swift が発行する単調増加 UInt64、requestId は wire の UUID。進行中の同じ handle は invalid、callback が戻るまで table に残す。遅れた cancel が次の要求を取り消さないよう、アプリの lifetime 中は handle を再利用しない。requestId による dedup はこの spike の範囲外。

受理上限は active 8＋queue 64（worker の取出し状況により、それ未満でも queue full を返し得る）。callback 実行も worker 枠に含む。要求ごとの goroutine は作らず、deadline timer も受理済み要求に限る。入力は最大 1 MiB、sleep は payload.ms=0〜60000。JSON 不正、未知 operation、不正 UUID、payload 非 object、期限形式不正等は同期 invalid。pointer が指定長の有効領域を指すことは caller の責務。

callback の json は C heap に作り、callback 復帰直後に free。長さ len の byte 列として復帰前にコピーする。ctx は caller 所有で全 callback の復帰まで存続させ、Go pointer を渡さない。callback は Go 所有 thread 上で並行実行され、Swift の actor/thread を保証しない。callback 内で shutdown を同期呼出ししてはならない（自分自身の復帰待ちで deadlock）。

### shutdown timeout の意味と限界

**本実験は soft timeout を選んだ。** timeout_ms を越えて drain が未完なら -5 を記録するが、返却自体は全 callback 復帰まで遅らせる。したがって 0／-5 のどちらでも返却後、その起動世代の callback はない。-5 を受けた caller は、その時点では ctx を解放できるが、終了遅延を診断に残す。負の timeout は -4 で、終了処理を開始しない。lifecycle の start／shutdown は caller の単一所有者で直列化する。

「期限内に必ず返す」「未完の全 accepted handle に exactly-once callback」「返却後 callback ゼロ」の三つは、処理や callback が停止すると同時には保証できない。Go context は強制停止ではない。今回の選択は厳密な返却障壁を優先するため、timeout_ms は最大待機時間ではない。callback が戻らなければ終了も戻らない。

製品で hard timeout が必須なら、timeout 返却は障壁未成立と明示し、caller が ctx／continuation table を保持したまま別 thread で再 drain する API に改定する必要がある。この意味では今回指定の timeout を「未完のまま返却する」と解釈した仕様は成立しない。黙って late callback を許す実装にはしていない。

## 手順と TDD 証拠

以下は `api_redesign_research/cabi` から実行する。

|段階|ファイル|コマンドと実出力|提案コミットメッセージ|
|---|---|---|---|
|Red|core_test.go、abi_test.go、ctest/main.c、ctest/headers.c|下記 race command → undefined: newPool / rateLimited / cLayout、FAIL uxm-cabi-spike [build failed]、exit 1|research: C ABIの取消・終了障壁・時計整合性の失敗試験を追加|
|Green|core.go、clock.go、main.go、abi_types.h、uxm_spike.h、layout.golden.json、run.sh|race → ok uxm-cabi-spike 4.461s、vet → 出力なし、run.sh → exit 0。header 検査で発見した abi_types.h の include path 不足を -I. で修正|research: 固定workerと取消可能invokeおよび時計公開を実装|
|整理|Go ファイルの gofmt、header の export 集合照合、上限72件・queue内取消・実行中deadlineの追加検証、ノートと索引|race → ok uxm-cabi-spike 4.515s、vet → 出力なし、run.sh → 下記、すべて exit 0|research: ABI実測と終了期限の制約を記録して検証を整理|

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -race -count=1 ./...
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./...
./run.sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -run '^$' -bench BenchmarkClock -benchmem -count=5 -benchtime=200ms
```

race binary のリンク時に以下の warning が出たが、リンクと試験は成功した。archive／C harness は正常に build／実行できたため、ホストへ残した Go/C 検証はない。

```text
ld: warning: '.../go-link-2100853108/000012.o' has malformed LC_DYSYMTAB, expected 98 undefined symbols to start at index 1626, found 95 undefined symbols starting at index 1626
```

## 結果

### C harness と layout golden

4 pthread × 300 invoke。受理数はスケジューリングで変わる。成功した整理後の実出力：

```text
C harness: accepted=82 completed=82 rejected=1118 cancelled=82; exactly-once/barrier OK
{"size":56,"alignment":8,"abi_version":0,"state":4,"generation":8,"sequence":16,"position_seconds":24,"duration_seconds":32,"rate":40,"observed_at_unix_nanos":48}
```

[golden JSON](../cabi/layout.golden.json) は `build/ctest --layout > layout.golden.json` の出力そのもの。数値の手入力なし。run.sh は毎回生成して cmp、Go test は cgo type の unsafe.Sizeof／Alignof／Offsetof と照合する。

|フィールド|offset (bytes)|幅 (bytes)|
|---|---:|---:|
|abi_version|0|4|
|state|4|4|
|generation|8|8|
|sequence|16|8|
|position_seconds|24|8|
|duration_seconds|32|8|
|rate|40|8|
|observed_at_unix_nanos|48|8|
|struct 全体|size 56、alignment 8|内部／末尾 padding とも 0|

これは darwin/arm64 の証拠。別 architecture でも数値が同じと推測して golden を編集してはならず、その target の C／Swift 実測で確認する。

### 時計の整合性と benchmark

seqlock は single writer が sequence を奇数化 → 全フィールドを atomic store → 偶数化。reader は前後で同じ偶数 sequence を見た場合のみ採用する。通常の Go フィールドを併用すると race になるため、double も Float64bits 経由の atomic.Uint64 とした。reader は mutex を取らず、writer は reader の完了を待たない。ただし reader は連続 publish や writer の中断中に spin し、待機時間の上限はない。

immutable pointer は公開後の struct を変更せず、atomic.Pointer を一度 load して値コピーする。両方式で torn read は検出されず、race detector も成功。generation=位置、duration=2×位置、rate=3×位置、timestamp/state も同じ世代、sequence=2×世代という関係式を検査した。実運用の generation は track/seek timeline、sequence は publish revision として区別する必要があり、実験では検出用に同じカウンタ由来にした。

5 回、各 200 ms の Go microbenchmark。中央値と最小〜最大、単位 ns/op。測定は race 無効。C／Swift 呼出し・JSON・実音声処理の費用を含まない。

|方式|read 中央値 [範囲]|write 中央値 [範囲]|同時 writer 下 read 中央値 [範囲]|write の割当て|
|---|---:|---:|---:|---|
|seqlock|5.200 [5.184–5.290]|5.276 [5.261–5.605]|20.770 [18.270–29.260]|0 B/op、0 allocs/op|
|immutable pointer|4.312 [4.275–4.343]|13.950 [13.810–14.760]|12.870 [12.390–17.290]|64 B/op、1 alloc/op|

同時 writer の benchmark は上限速度で publish する負荷試験で、実際の音声周期ではない。各読取り値は global sink に保存して最適化による除去を防止。並行 writer の allocation が Go benchmark 全体に加算されるため、contended の B/op は純粋な reader の allocation として解釈していない。write の 64 B は Go allocator のサイズクラスであり、C struct size 56 との不一致ではない。

## 結論

|仮説|判定|理由|
|---|---|---|
|H1|採用|context を queue 待ちから completion まで所有させる。cancel は結果確定と競合し得るが completion は一度のみ|
|H2|採用|8 worker＋64 queue。callback が遅ければ受理率が落ちるが goroutine は増えない|
|H3|条件付き採用|soft timeout なら厳密な障壁が成立。hard timeout と exactly-once／厳密障壁の同時保証は棄却|
|H4 seqlock|採用|reader 5.200 ns、write 5.276 ns、writer 割当てゼロ。音声 writer へ推奨|
|H4 immutable pointer|音声 writer への採用を棄却|read は速く reader の retry もないが、publish 毎の allocation／GC が音声 thread の目的と合わない。低頻度の制御 snapshot には有力|
|H5|採用|関数型の compile 照合と実 layout golden を組合せる。symbol 名だけでは不足|

README §2.1 の単一契約／明示 registry／薄い wrapper という骨格に、今回成立しない点は見つからなかった。ただし SSoT に deadline と error code／result 型を追加せず、現在の fixture schema をそのまま新 bridge の全契約と呼ぶことはできない。hard timeout の不可能条件は README の矛盾ではなく、今回の ABI lifecycle 条件の明文化が必要な点。

本実験は JSON の fake operation、合成時計、Go↔C の境界まで。実 player の writer 全経路の統合、Swift importer／actor／Task cancellation、Go runtime のリアルタイム性能は未検証。`uxm_read_clock` の C harness は初期停止値を検査し、並行 publish の試験は Go の両 clock store に対して行った。mutex や allocation をこの clock writer が導入しないことと、Go runtime 全体の停止がないことは別の性質である。

## 次の一手：Swift／ホストでの検証

1. Swift continuation table を handle で索引し、invoke 前に登録する。0 以外なら同期的に削除して一度だけ resume。callback が invoke 復帰前に到着してもよい設計にする。requestId と handle は別管理。
2. Task cancellation を uxm_cancel(handle) に伝播する。登録前／invoke 前に cancellation が発生して no-op になる競合を、取消フラグと受理後の再チェックで処理する。cancel 自体は completion ではない。原則 callback で table を取り出して一度だけ resume し、即時に Task を resume する設計なら late completion の tombstone を保持する。
3. callback で `Data(bytes: json, count: len)` を作ってから戻る。pointer を Task に持ち越さない。コピー後に自分の executor／MainActor へ hop する。ctx は Swift の安定した所有物を Unmanaged 等で管理し、C に Go pointer を渡さない。
4. 終了は Swift 側の新規要求停止 → executor を塞がない専用 thread で uxm_shutdown → コピー済み callback が executor に投函した処理を消化 → continuation table／ctx を解放、の順。Go の barrier は callback の復帰までであり、既に投函した Swift Task の実行完了までは待たない。callback は MainActor の同期実行を待ってはならない。
5. -5 は「障壁成立済みだが予算超過」として診断する。hard timeout が必要なら ABI の失敗時 lifetime 契約を先に改定する。callback 内から shutdown しない。start／shutdown は単一 lifecycle owner が直列化。
6. ホストで Swift の C importer が const pointer／size_t／UInt64／struct を期待どおり扱うこと、MemoryLayout の size=56／alignment=8 と各 offset、Task 取消・early callback・終了時の actor 投函を検証する。必要なら Intel Mac target も実測する。Go/C 再実行は上記 4 コマンド。
7. 実 player では writer を一つに集約し、track/seek・state・position 更新を同じ publish に含める。generation と sequence の意味、state enum、observed_at_unix_nanos の取得費用を確定する。今回のコストは store/read のみなので、timestamp 取得と C／Swift 呼出しを含めた音声周期で再計測する。
