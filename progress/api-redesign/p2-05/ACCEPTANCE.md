# P2-05 最終受入の実出力

全コマンドは repository root で `GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod` を設定した。以下の受入コマンドはすべて exit 0。build / test の linker warning は既存の Darwin cgo link によるもので、test failure / race report はない。

```text
$ go test ./internal/contracttest -count=1
# ux-music-sidecar/internal/contracttest.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  ux-music-sidecar/internal/contracttest 64.017s

$ go test ./internal/contracttest -run 'TestPhase2EndToEnd|TestDirectiveRecovery|TestSessionTargetLifecycle|TestHostRestartRecovery|TestLargeQueueSelection|TestOutputReadModelIsolation|TestOfflineToOnline' -count=1 -race
# ux-music-sidecar/internal/contracttest.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ld: warning: '/private/var/folders/6p/lqsdh9814kg7g1wggpf9h6lw0000gn/T/go-link-1614268731/000037.o' has malformed LC_DYSYMTAB, expected 98 undefined symbols to start at index 1626, found 95 undefined symbols starting at index 1626
ok  ux-music-sidecar/internal/contracttest 196.825s

$ go test ./internal/offline ./internal/playback ./internal/application ./internal/media -count=1 -race
ok  ux-music-sidecar/internal/offline 11.850s
ok  ux-music-sidecar/internal/playback 17.124s
ok  ux-music-sidecar/internal/application 8.791s
ok  ux-music-sidecar/internal/media 9.376s

$ go test ./server -run 'TestRuntimePlaybackWiring|TestHostEngineDirectives|TestRecoverOnBoot|TestDeviceRevocation|TestRepositoryBoundary|TestFacadeWiring|TestNoLegacyWritesOutsideCommit|TestRuntime' -count=1 -race
# ux-music-sidecar/server.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ld: warning: '/private/var/folders/6p/lqsdh9814kg7g1wggpf9h6lw0000gn/T/go-link-1407138944/000037.o' has malformed LC_DYSYMTAB, expected 98 undefined symbols to start at index 1626, found 95 undefined symbols starting at index 1626
ok  ux-music-sidecar/server 153.460s

$ go test ./cmd/uxcore -count=1
# ux-music-sidecar/cmd/uxcore.test
ld: warning: ignoring duplicate libraries: '-lobjc'
ok  ux-music-sidecar/cmd/uxcore 13.301s

$ go build ./...
# ux-music-sidecar/cmd/spike-processtap
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/cmd/synctest
ld: warning: ignoring duplicate libraries: '-lobjc'
# ux-music-sidecar/cmd/uxcore
ld: warning: ignoring duplicate libraries: '-lobjc'

$ go vet ./server ./internal/offline ./internal/playback ./internal/contracttest
```

vet は出力なし。`git diff --check` も出力なし・exit 0。

C ABI ハーネスは Python の tempfile で repository 内に `.p2-05-cdata-*` を作り、UXM_USER_DATA_PATH に設定して実行した。subprocess の終了後、finally で削除する。git commit は実行していない。API・生成物・go.mod / go.sum は変更していない。

```text
$ cmd/uxcore/ctest_v2/run.sh
ABI symbols: legacy=14 v2=15 OK
C layout: all sizeof/alignof/offsetof match layout.golden.json
C harness: N=1200 accepted=72 completed=72 rejected=1128; cancel/late-result/exactly-once/barrier OK
```

最後の確認でも C ABI 用一時データディレクトリは0件、`git diff --check` は exit 0 だった。
