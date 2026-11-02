# P1-03 実装報告

原子的 repository と store アダプターを実装し、実測に従って SQLite を採用した。JSON 候補は build tag の内側に保持する。変更は `internal/repository/**` と `internal/store/**` に限定した。`go.mod`・`go.sum`・既存 `store_test.go` の最終差分はない。git commit は実行していない。

## Red

追加したファイル: `repository_test.go`、`candidates_default_test.go`、`candidates_tagged_test.go`、`../store/adapter_test.go`。混合 commit、revision 競合、snapshot のコピーと世代固定、crash、並行処理、一括 import、Save の永続化を先に定義した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/repository ./internal/store -run 'TestAtomicCommit|TestCrashRecovery|TestImmutableRead|TestStoreAdapter' -count=1
```

終了コード 1。出力:

```text
ux-music-sidecar/internal/repository: build constraints exclude all Go files in /Users/yuki/GitHub/UX-Music-native-bridge/internal/repository
# ux-music-sidecar/internal/repository [ux-music-sidecar/internal/repository.test]
internal/repository/repository_test.go:13:57: undefined: Options
internal/repository/repository_test.go:13:67: undefined: Repository
internal/repository/repository_test.go:13:96: undefined: CrashPoint
internal/repository/repository_test.go:14:69: undefined: OpenSQLite
internal/repository/repository_test.go:15:57: undefined: Options
internal/repository/repository_test.go:15:66: undefined: Repository
internal/repository/repository_test.go:16:34: undefined: Repository
internal/repository/repository_test.go:16:46: undefined: Snapshot
internal/repository/repository_test.go:17:26: undefined: CommitRequest
internal/repository/repository_test.go:24:33: undefined: Snapshot
internal/repository/repository_test.go:14:69: too many errors
FAIL	ux-music-sidecar/internal/repository [build failed]
FAIL	ux-music-sidecar/internal/store [build failed]
FAIL
```

コミット案: `test: repository の原子性と既存 store 互換性を検証`

SecretStore の追加 Red は `secrets_test.go`。コマンド:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/repository -run TestSecretStore -count=1
```

終了コード 1。出力:

```text
# ux-music-sidecar/internal/repository [ux-music-sidecar/internal/repository.test]
internal/repository/secrets_test.go:11:60: undefined: OpenFileSecretStore
internal/repository/secrets_test.go:11: undefined: SecretRef
FAIL	ux-music-sidecar/internal/repository [build failed]
FAIL
```

コミット案: `test: ファイル SecretStore の保存権限と参照を検証`

## Green

実装したファイル: `repository.go`、`sqlite.go`、`json_candidate.go`、`files.go`、`secrets.go`、`../store/store.go`。`benchmark_test.go` と RSS 計測用の `rss_darwin_test.go` / `rss_other_test.go` を追加した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -tags repository_bench_candidates ./internal/repository ./internal/store -count=1
```

終了コード 0。SecretStore を含む実装後の出力:

```text
ok  	ux-music-sidecar/internal/repository	3.559s
ok  	ux-music-sidecar/internal/store	1.160s
```

コミット案: `feat: 原子的な repository と既存 store アダプターを実装`

## Refactor と回帰修正

`sqlite_snapshot.go`、`json_snapshot_candidate.go` に読み取り実装を分離し、全 Go ファイルを gofmt した。`../store/store.go` は互換コピー更新を補助関数へ分離し、コピー失敗時のエラーに確定済み revision を明示した。`store_test.go` は変更していない。benchmark の fixture 準備は親 sub-benchmark に置き、絞り込み時に対象外 fixture を作らず、準備時間が子 benchmark の ns/op に入らないようにした。

`repository_test.go` に最大 int の Limit に関する回帰テスト、`../store/adapter_test.go` に import 失敗時の原子性とパス切替・読み取りの分離、`sqlite_recovery_test.go` に未 checkpoint WAL の復旧テストを追加した。

回帰修正の Red コマンド:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -tags repository_bench_candidates ./internal/repository -run '^TestAtomicCommitLargePageLimit$' -count=1
```

終了コード 1。出力:

```text
--- FAIL: TestAtomicCommitLargePageLimit (0.11s)
    --- FAIL: TestAtomicCommitLargePageLimit/json (0.03s)
panic: runtime error: index out of range [9223372036854775807] with length 2 [recovered, repanicked]

goroutine 81 [running]:
testing.tRunner.func1.2({0x101459de0, 0x14000018708})
	/usr/local/go/src/testing/testing.go:1872 +0x190
testing.tRunner.func1()
	/usr/local/go/src/testing/testing.go:1875 +0x31c
panic({0x101459de0?, 0x14000018708?})
	/usr/local/go/src/runtime/panic.go:783 +0x120
ux-music-sidecar/internal/repository.(*jsonSnapshot).ScanStream(0x140000fe9c0, {0x10137140c, 0x7}, {0x1013fb8d0?, 0x1?}, 0x7fffffffffffffff)
	/Users/yuki/GitHub/UX-Music-native-bridge/internal/repository/json_candidate.go:67 +0x4d4
ux-music-sidecar/internal/repository.TestAtomicCommitLargePageLimit.func1(0x14000503a40)
	/Users/yuki/GitHub/UX-Music-native-bridge/internal/repository/repository_test.go:37 +0x1f4
testing.tRunner(0x14000503a40, 0x140000fe500)
	/usr/local/go/src/testing/testing.go:1934 +0xc8
created by testing.(*T).Run in goroutine 13
	/usr/local/go/src/testing/testing.go:1997 +0x364
FAIL	ux-music-sidecar/internal/repository	0.459s
FAIL
```

ページ上限の加算がオーバーフローしないように修正した。並行テストは各 commit に異なる値を与え、entity・receipt・outbox・job・log・history と revision の世代がそろい、通知が 60 回とも commit 順であることまで検証した。検査関数は error を返し、並行処理内では testing.T.Error で報告する。SQLite と JSON のテストは同じ期待値を維持した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -tags repository_bench_candidates ./internal/repository ./internal/store -count=1
```

終了コード 0。回帰修正後:

```text
ok  	ux-music-sidecar/internal/repository	4.196s
ok  	ux-music-sidecar/internal/store	1.546s
```

同じコマンドによるファイル分割・整理後の最終出力:

```text
ok  	ux-music-sidecar/internal/repository	3.776s
ok  	ux-music-sidecar/internal/store	1.886s
```

コミット案: `refactor: snapshot の責務を分離しページ境界と WAL 復旧を検証`

## 最終検証

以下はすべて repository root で実行し、終了コード 0。

### 通常の受入テスト

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/repository ./internal/store -run 'TestAtomicCommit|TestCrashRecovery|TestImmutableRead|TestStoreAdapter' -count=1
```

```text
ok  	ux-music-sidecar/internal/repository	7.960s
ok  	ux-music-sidecar/internal/store	3.512s
```

### 同じ対象の race

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -race ./internal/repository ./internal/store -run 'TestAtomicCommit|TestCrashRecovery|TestImmutableRead|TestStoreAdapter' -count=1
```

```text
ok  	ux-music-sidecar/internal/repository	10.568s
ok  	ux-music-sidecar/internal/store	6.204s
```

### 候補を含む受入テスト

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -tags repository_bench_candidates ./internal/repository -run 'TestAtomicCommit|TestCrashRecovery' -count=1
```

```text
ok  	ux-music-sidecar/internal/repository	10.322s
```

### vet

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/repository ./internal/store
```

出力なし、終了コード 0。

### cgo 無効の全テスト

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod CGO_ENABLED=0 go test ./internal/repository ./internal/store -count=1
```

```text
ok  	ux-music-sidecar/internal/repository	5.875s
ok  	ux-music-sidecar/internal/store	3.476s
```

### 両候補・既存 store テストを含む全 race

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -race -tags repository_bench_candidates ./internal/repository ./internal/store -count=1
```

```text
ok  	ux-music-sidecar/internal/repository	12.359s
ok  	ux-music-sidecar/internal/store	7.554s
```

### 指定 benchmark

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/repository -run '^$' -bench 'BenchmarkCommit|BenchmarkSnapshot' -benchmem
```

終了コード 0。全出力:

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

通常ビルドの `go list -f '{{.GoFiles}}' ./internal/repository` は次のとおり。JSON 候補を含まない。

```text
[files.go repository.go secrets.go sqlite.go sqlite_snapshot.go]
```

`git diff --check` も終了コード 0。計測のコマンド・全 60 回の表・閾値判定は [BENCHMARK.md](BENCHMARK.md)。コミット案: `perf: 保存方式の実測を記録し SQLite を採用`

## 追加で決めた事項

- snapshot に `Err()` と `Close()` を追加した。値のみ返す読み取り API の I/O エラーを伝え、SQLite read transaction を確実に解放するため。List の既定 Limit は 100、cursor は排他的。連番は stream 単位で 1 始まりの十進文字列。
- receipt の期限は snapshot 取得時で固定し、期限ゼロは無期限とした。期限切れ行の物理削除は後続対応。
- callback は同期・commit 順に呼ぶ。Snapshot は callback から取得可能。callback 内の Commit / Close は再入できない。
- SQLite では Apple の耐久性を考慮して fullfsync=ON も設定した。上限 revision は SQLite の符号付き 64 bit の範囲とし、上限ではエラーにする。
- 空の旧 JSON は従来の欠損相当として import 対象から外す。不正 JSON があれば一括 import 全体を止める。
- 既存テストの旧パス生成要件を維持するため、Save の確定後に JSON の互換コピーを atomic rename で更新する。Load は repository を参照する。この要件は新 repository への保存だけでは満たせないため、仕様と既存テストの接点として明示した。
- 計測の p99 は 20 標本の最大値。結果と棄却判断に必要な標本数の制約、RSS の解釈、同値置換 fixture、clean reopen の条件を測定ノートに記載した。

## ホストで確認すること

- 所有者による diff review、上記受入コマンドの再実行と commit。
- 実際の Go c-archive へのリンクとアプリ起動。pure Go の全テストは CGO_ENABLED=0 でも通過済み。
- user data の複製で初回 import → 再起動 → Save / Load を確認する。P1-04 の移行処理との競合、残存 JSON の扱いを確認する。
- 実データ、実際に値が変わる 200 件 batch、長時間保持する snapshot で性能と WAL サイズを確認する。
- 実機の電源断・OS 強制終了を伴う耐久性。今回の hook はプロセスを kill せず abort / reopen する指定方式であり、実際の電源断とは異なる。

## 残るリスク

互換 JSON コピーの更新が失敗しても repository は既に commit 済みである。エラーにはその revision を含める。二つの保存先をまたぐ原子性は保証しない。

長い snapshot は WAL の回収を遅らせる。遅い subscriber は次の commit を待たせ、callback の再入 Commit はデッドロックするため、利用側は通知を短く保つ。

legacy library などは暫定的に JSON blob 一件のままであり、Track entity 単位の性能と同じとは限らない。SecretStore と repository をまたぐ transaction や未参照 secret の回収、既存平文 secret の変換は提供しない。

測定は合成 fixture・温まった OS cache の結果。メモリはサンプリング値で、ごく短い peak の取りこぼしはあり得る。実データによる再測定と電源断試験は必要。

## 他 unit への連絡

P1-01 への公開契約変更要求、orchestrator への追加 module 要求はない。`go.mod` / `go.sum` の最終差分はゼロ。RSS 補助計測は標準の syscall のみ使用する。初期の RSS 補助計測で x/sys を直接 import した際、Go が既存の間接依存を直接依存へ一時的に分類変更したため、標準 syscall へ切り替えて、その go.mod の自動変更を元に戻した。最終差分はない。

P1-04: 旧ファイルは削除せず、repository の revision が正となる。旧ファイルとの整合性と secret の移行を担当してほしい。

P1-10: request 単位の Commit への移行、snapshot の Close / Err、Subscribe の再入制約を取り込んでほしい。詳細は [INTEGRATION.md](INTEGRATION.md)。
