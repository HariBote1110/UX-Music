# 保存エンジンの測定と選定

## 目的

契約決定書 §3.2・§6 と README §2.2 に従い、同じ repository 契約を実装した JSON commit document と SQLite を測定し、数値から採用を決める。公開契約の変更は要求しない。

## 環境

- 実測日: 2026-11-02。host: YukinoMac-mini.local。CPU: Apple M4、darwin/arm64、論理 CPU 10。
- Go: go1.25.5。通常の最適化ありの `go test`。計測時は race/debug オプションなし。
- disk: /dev/disk3s5、APFS の Data volume。開始時 `df -h .` は容量 926 GiB、空き 103 GiB、使用率 89%。fixture は同一 volume 上の `t.TempDir()` / `b.TempDir()`。
- SQLite: modernc.org/sqlite v1.57.0、pure Go。接続ごとに WAL、synchronous=FULL、busy_timeout=5000、fullfsync=ON を設定。open 時に WAL/FULL を SQL で検査する。
- JSON: SHA-256 と generation 付きの全体 document。temp write → file fsync → rename → directory fsync。直前の検証済み document も同様に耐久保存する。保持は現在・直前の二世代。journal/segment は使用しない。

## 手順

repository root から以下を実行した。依存 module の取得・変更は不要。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod REPOSITORY_MEASURE=1 REPOSITORY_MEASURE_OUTPUT=$PWD/internal/repository/measurement-raw.jsonl go test -tags repository_bench_candidates ./internal/repository -run '^TestMeasurements$' -count=1 -v -timeout 90m > internal/repository/measurement-output.txt 2>&1
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -tags repository_bench_candidates ./internal/repository -run '^$' -bench '^BenchmarkCommit/json/tracks100k/durable$' -benchtime=5x -benchmem -count=1 > internal/repository/benchmark-control.txt 2>&1
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/repository -run '^$' -bench 'BenchmarkCommit|BenchmarkSnapshot' -benchmem > internal/repository/benchmark-output.txt 2>&1
```

tag 付きで通常 benchmark 全体を再現する場合は、最後のコマンドに `-tags repository_bench_candidates` を追加する。fixture の生成は benchmark の計時外、commit の fsync は計時内。

fixture は Track 1 万・10 万、history 100 万行、10 万 Track 上の 200 entity batch、10 万 ID を持つ単一 queue entity。Track は約 1 KiB の合成 JSON。history は 1,000 行ずつ 1,000 commit で準備する。queue は ID 配列。Track の計測は既存 entity の置換、batch は 200 entity の置換、history は 1,000 行の追記、queue は単一 entity の置換を行う。置換は setup と同じ値を使用するが、全 commit が revision を増やして耐久化する。history は測定中に初期 100 万行から 112 万行まで増加し、両候補で同じ件数になる。

候補・fixture ごとに fixture を一度準備し、20 commit と各 20 read を 6 回測る。run 0 を warm-up として除外し、run 1〜5 の各回 p95 / p99 の中央値を報告する。最近順位法を使うため、20 標本の p99 はその回の最大値であり、厳密な裾の推定には追加標本が必要。read は snapshot の取得・取得処理・Close を含む。Track の List は 100 件、history の Get/List 相当は ScanStream の 1/100 行、queue の List100 は単一 entity 全体を 1 件返す。

recovery は Close 後の Open 全体を計時する。OS cache の排除はしない。SQLite は clean close による checkpoint 後の reopen のため、未 checkpoint WAL の復旧自体は別の `TestCrashRecoveryWAL` で検証する。

追加メモリは fixture 準備前の GC 後 HeapInuse を基準とし、setup・計測・reopen 中の最大差分を報告する。10 ms 間隔と各 commit 後にサンプリングするため、ごく短い peak を取りこぼす可能性はある。各 raw 行の peak は fixture 内で累積し、判定には最大値を用いる。Darwin の RSS 補助値は getrusage の process 生涯最大 RSS の増分であり、fixture 単独の絶対 RSS ではない。先行 fixture より小さい場合は 0 となる。

## 結果

時間は ms、メモリは MiB。p95/p99/read/recovery は run 1〜5 の中央値、recovery 最大とメモリ peak は 5 回の最大。

|候補|fixture|commit p95 ms|commit p99 ms|Get p95 ms|List100 p95 ms|recovery 中央 ms|recovery 最大 ms|追加 Heap peak MiB|RSS peak 増分 MiB|
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|
|sqlite|tracks10k|5.980|9.838|0.290|0.593|1.042|2.215|3.820|12.672|
|sqlite|tracks100k|5.096|8.085|0.118|0.298|0.534|0.836|5.164|2.438|
|sqlite|history1m|8.618|10.830|0.159|0.140|0.545|0.857|2.070|0.703|
|sqlite|batch200|7.949|12.175|0.100|0.273|0.517|0.628|4.812|0.500|
|sqlite|queue100k|6.408|10.083|1.160|0.969|0.642|1.596|11.250|15.750|
|json|tracks10k|103.631|104.016|0.008|1.161|203.380|208.088|235.750|244.703|
|json|tracks100k|994.336|999.429|0.017|22.249|2055.313|2077.875|2215.000|2293.281|
|json|history1m|365.188|365.918|0.007|0.013|1099.191|1198.364|1121.891|0.000|
|json|batch200|826.364|914.452|0.011|12.069|2007.152|2023.166|2183.258|0.000|
|json|queue100k|30.865|31.804|0.121|0.273|23.387|24.211|20.664|0.000|

### 生データ表

全 60 回分。run 0 は warm-up。丸め前の値は [measurement-raw.jsonl](measurement-raw.jsonl)、実行全出力は [measurement-output.txt](measurement-output.txt) に保持する。

|候補|fixture|run|commit p95 ms|commit p99 ms|Get p95 ms|List100 p95 ms|recovery ms|追加 Heap peak MiB|RSS peak 増分 MiB|
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|
|sqlite|tracks10k|0|4.909|8.283|0.179|0.571|0.659|3.820|12.672|
|sqlite|tracks10k|1|5.536|9.223|0.240|0.430|2.215|3.820|12.672|
|sqlite|tracks10k|2|7.721|10.272|0.496|1.134|1.042|3.820|12.672|
|sqlite|tracks10k|3|7.773|10.219|0.367|0.690|0.755|3.820|12.672|
|sqlite|tracks10k|4|5.980|9.838|0.290|0.593|0.599|3.820|12.672|
|sqlite|tracks10k|5|5.171|9.546|0.211|0.388|1.538|3.820|12.672|
|sqlite|tracks100k|0|5.310|8.563|0.101|0.444|0.543|5.164|2.438|
|sqlite|tracks100k|1|5.375|8.401|0.118|0.783|0.836|5.164|2.438|
|sqlite|tracks100k|2|5.715|7.908|0.083|0.275|0.534|5.164|2.438|
|sqlite|tracks100k|3|5.066|8.085|0.170|0.268|0.509|5.164|2.438|
|sqlite|tracks100k|4|5.096|8.564|0.164|0.414|0.541|5.164|2.438|
|sqlite|tracks100k|5|4.870|8.022|0.075|0.298|0.516|5.164|2.438|
|sqlite|history1m|0|9.449|14.367|0.478|0.174|0.472|2.070|0.703|
|sqlite|history1m|1|9.756|11.871|0.218|0.140|0.857|2.070|0.703|
|sqlite|history1m|2|8.107|10.830|0.147|0.132|0.545|2.070|0.703|
|sqlite|history1m|3|9.045|11.733|0.085|0.064|0.525|2.070|0.703|
|sqlite|history1m|4|8.618|10.204|0.159|0.177|0.733|2.070|0.703|
|sqlite|history1m|5|8.549|10.254|0.199|0.155|0.496|2.070|0.703|
|sqlite|batch200|0|8.757|11.910|0.130|0.427|0.462|4.812|0.500|
|sqlite|batch200|1|7.949|12.440|0.057|0.228|0.517|4.812|0.500|
|sqlite|batch200|2|8.706|12.175|0.111|0.231|0.520|4.812|0.500|
|sqlite|batch200|3|9.402|12.044|0.100|0.273|0.628|4.812|0.500|
|sqlite|batch200|4|7.947|11.992|0.135|0.408|0.493|4.812|0.500|
|sqlite|batch200|5|7.914|12.840|0.084|0.311|0.493|4.812|0.500|
|sqlite|queue100k|0|5.981|6.839|0.840|0.599|0.552|11.250|15.750|
|sqlite|queue100k|1|6.408|11.957|0.884|0.969|1.088|11.250|15.750|
|sqlite|queue100k|2|6.459|9.761|1.421|1.914|1.596|11.250|15.750|
|sqlite|queue100k|3|6.421|10.191|1.034|1.063|0.543|11.250|15.750|
|sqlite|queue100k|4|6.265|10.083|1.160|0.876|0.464|11.250|15.750|
|sqlite|queue100k|5|5.886|9.923|1.271|0.899|0.642|11.250|15.750|
|json|tracks10k|0|99.724|107.933|0.010|1.427|207.468|175.641|175.750|
|json|tracks10k|1|103.631|104.016|0.010|1.708|203.380|196.586|191.453|
|json|tracks10k|2|103.451|103.707|0.008|1.161|208.088|212.516|221.750|
|json|tracks10k|3|127.187|149.401|0.012|1.868|204.624|212.516|221.750|
|json|tracks10k|4|100.984|102.144|0.008|1.128|201.688|235.750|244.688|
|json|tracks10k|5|104.927|128.318|0.007|1.029|201.424|235.750|244.703|
|json|tracks100k|0|881.282|1101.150|0.012|14.478|2179.215|2176.594|2293.281|
|json|tracks100k|1|928.190|962.698|0.017|25.698|2077.875|2176.594|2293.281|
|json|tracks100k|2|913.727|982.406|0.010|11.693|2073.527|2176.594|2293.281|
|json|tracks100k|3|994.336|999.429|0.014|12.286|2055.313|2176.594|2293.281|
|json|tracks100k|4|1539.779|1555.111|0.046|26.884|2053.782|2215.000|2293.281|
|json|tracks100k|5|1317.433|1629.359|0.028|22.249|2021.491|2215.000|2293.281|
|json|history1m|0|334.852|338.498|0.007|0.015|1033.573|966.344|0.000|
|json|history1m|1|337.378|354.552|0.008|0.016|1061.355|966.344|0.000|
|json|history1m|2|338.552|343.015|0.007|0.010|1092.579|1121.891|0.000|
|json|history1m|3|371.901|390.863|0.007|0.013|1099.191|1121.891|0.000|
|json|history1m|4|365.188|365.918|0.007|0.010|1172.479|1121.891|0.000|
|json|history1m|5|368.474|382.667|0.007|0.013|1198.364|1121.891|0.000|
|json|batch200|0|891.467|1014.004|0.009|13.018|2177.601|2183.258|0.000|
|json|batch200|1|797.530|928.466|0.011|11.604|2023.166|2183.258|0.000|
|json|batch200|2|903.359|940.461|0.015|12.069|2001.668|2183.258|0.000|
|json|batch200|3|800.804|811.380|0.008|11.572|2012.867|2183.258|0.000|
|json|batch200|4|873.087|914.452|0.009|12.401|2007.152|2183.258|0.000|
|json|batch200|5|826.364|835.414|0.011|12.177|2006.985|2183.258|0.000|
|json|queue100k|0|31.411|43.959|0.087|0.382|23.640|19.602|0.000|
|json|queue100k|1|30.011|31.804|0.119|0.341|23.170|19.602|0.000|
|json|queue100k|2|31.885|32.329|0.121|0.402|24.211|20.664|0.000|
|json|queue100k|3|38.196|39.758|0.104|0.241|23.299|20.664|0.000|
|json|queue100k|4|30.865|30.921|0.123|0.151|23.387|20.664|0.000|
|json|queue100k|5|30.080|30.761|0.180|0.273|23.465|20.664|0.000|

### サンプラーを外した対照測定

JSON 10 万 Track は通常 benchmark でも平均 798.801 ms、451,309,388 B/op。メモリ sampler の停止時間だけで閾値を超えたわけではない。通常の最適化あり build を使用し、SQLite の WAL/FULL 設定も開いた接続で確認済み。

```text
goos: darwin
goarch: arm64
pkg: ux-music-sidecar/internal/repository
cpu: Apple M4
BenchmarkCommit/json/tracks100k/durable-10 	       5	 798800733 ns/op	451309388 B/op	  200328 allocs/op
PASS
ok  	ux-music-sidecar/internal/repository	44.320s
```

### 指定の通常 benchmark 出力

```text
goos: darwin
goarch: arm64
pkg: ux-music-sidecar/internal/repository
cpu: Apple M4
BenchmarkCommit/sqlite/tracks10k/durable-10 	     276	   4300236 ns/op	    2079 B/op	      58 allocs/op
BenchmarkCommit/sqlite/tracks100k/durable-10         	     284	   4432559 ns/op	    2077 B/op	      59 allocs/op
BenchmarkCommit/sqlite/history1m/durable-10          	     172	   6716848 ns/op	  322228 B/op	   11065 allocs/op
BenchmarkCommit/sqlite/batch200/durable-10           	     163	   7096467 ns/op	   64164 B/op	    2248 allocs/op
BenchmarkCommit/sqlite/queue100k/durable-10          	     202	   6133644 ns/op	    2067 B/op	      58 allocs/op
BenchmarkSnapshot/sqlite/tracks10k/Get-10            	   63597	     19865 ns/op	    4969 B/op	      54 allocs/op
BenchmarkSnapshot/sqlite/tracks10k/List100-10        	    6502	    173599 ns/op	  237190 B/op	     664 allocs/op
BenchmarkSnapshot/sqlite/tracks100k/Get-10           	   55034	     22403 ns/op	    4969 B/op	      55 allocs/op
BenchmarkSnapshot/sqlite/tracks100k/List100-10       	    7018	    174619 ns/op	  237188 B/op	     665 allocs/op
BenchmarkSnapshot/sqlite/history1m/Get-10            	   72206	     17498 ns/op	    2273 B/op	      62 allocs/op
BenchmarkSnapshot/sqlite/history1m/List100-10        	   25359	     48585 ns/op	   25281 B/op	     566 allocs/op
BenchmarkSnapshot/sqlite/batch200/Get-10             	   55088	     22173 ns/op	    4968 B/op	      55 allocs/op
BenchmarkSnapshot/sqlite/batch200/List100-10         	    7000	    173208 ns/op	  237189 B/op	     665 allocs/op
BenchmarkSnapshot/sqlite/queue100k/Get-10            	    2084	    589420 ns/op	 3614742 B/op	      55 allocs/op
BenchmarkSnapshot/sqlite/queue100k/List100-10        	    2203	    577570 ns/op	 2410684 B/op	      57 allocs/op
PASS
ok  	ux-music-sidecar/internal/repository	54.296s
```

## 結論

**SQLite を採用、JSON を棄却する。** 閾値のいずれか一つでも超えれば JSON を採らないという規則に従う。

- SQLite: commit p95 最大 8.618 ms ≤ 100 ms、p99 最大 12.175 ms ≤ 500 ms。read p95 最大 1.160 ms ≤ 20 ms。recovery 最大と追加メモリは上表のとおり 5 秒・256 MiB 以内。ここで commit/read の「最大」は fixture ごとの中央値の最大。
- JSON **棄却**: 10 万 Track の commit p95 994.336 ms > 100 ms、p99 999.429 ms > 500 ms、List p95 22.249 ms > 20 ms、追加 Heap peak 2,215.000 MiB > 256 MiB。history と 200 件 batch も commit p95・追加メモリが超過する。queue の合格だけでは採用条件を満たさない。
- crash hook は SQLite の transaction 前・各書込み群後・commit 前後、JSON の temp write 前後・file fsync 後・rename 後・directory fsync 前を網羅する。tag 付きテストで混合 commit の部分反映ゼロと JSON 最新破損時の前世代回復を確認する。追加の WAL copy テストは clean close を経由しない復旧を検証する。
- JSON の独自 journal / segment 化による追試は行わない。候補コードは `repository_bench_candidates` tag の内側にのみ保持し、通常の `Open` は SQLite を選ぶ。

測定値はこの host・温まった OS cache・合成 fixture の結果であり、実機の電源断試験ではない。旧 store の巨大 JSON 一件保存は当面 blob 一件の commit となる。P1-10 の entity 単位への移行後に、実データと実際に値が変わる batch の負荷でも再確認する。
