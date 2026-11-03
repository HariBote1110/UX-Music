# P3-18 TDD実行記録

設計・統合事項は[INTEGRATION.md](INTEGRATION.md)に記す。

## TDDの証拠

すべてrepository rootから以下の環境変数で実行した。コミットはユーザー指示により省略し、日本語案を記す。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod
```

### Red

対象: `internal/syncprotocol/protocol_test.go`。必須10シナリオとspool権限・起動時清掃テストを先に追加した。fixtureの生成型field名を修正してから、未実装による失敗を確認した。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/syncprotocol -count=1 -race
```

出力、exit 1:

```text
# ux-music-sidecar/internal/syncprotocol [ux-music-sidecar/internal/syncprotocol.test]
internal/syncprotocol/protocol_test.go:41:73: undefined: Service
internal/syncprotocol/protocol_test.go:41:106: undefined: SnapshotSpool
internal/syncprotocol/protocol_test.go:44:11: undefined: NewFileSnapshotSpool
internal/syncprotocol/protocol_test.go:48:66: undefined: Service
internal/syncprotocol/protocol_test.go:48:80: undefined: New
internal/syncprotocol/protocol_test.go:48:84: undefined: Options
internal/syncprotocol/protocol_test.go:61: undefined: PayloadHash
internal/syncprotocol/protocol_test.go:86:97: undefined: numeric
internal/syncprotocol/protocol_test.go:108:235: undefined: CanonicalJSON
internal/syncprotocol/protocol_test.go:109:136: undefined: CanonicalJSON
internal/syncprotocol/protocol_test.go:109:136: too many errors
FAIL    ux-music-sidecar/internal/syncprotocol [build failed]
FAIL
```

コミット案: `test: Syncの固定snapshot・認可・連続ack・原子性の仕様を追加`

### Green

対象: `service.go`, `jcs.go`, `spool.go`, `entities.go`, `snapshots.go`, `changes.go`, `ranges.go`, `import.go`, `ack.go` とfixture。OpenAPI検証で検出したfixtureのenum・必須配列・technical metadataを正規の値に修正した。恒久拒否sequenceの認可変更後の再送を「適用」と期待しないよう、正当relayには別sequenceを使った。

同じpackage全体raceテストの出力、exit 0:

```text
ok      ux-music-sidecar/internal/syncprotocol     7.832s
```

コミット案: `feat: Syncのsnapshot・差分転送・原子的import・ackを実装`

### 追加RedとRefactor

対象: `protocol_test.go`, `import.go`, `entities.go`, `service.go`, `snapshots.go`, `snapshot_entities.go`, `changes.go`, 本書。重複候補にもhash検査を通し、不要なhash再計算とlive provenanceからの過去版復元を除いた。さらにkey衝突での所有権移転を拒否し、delta headをページ列へ結合した。snapshot iteratorを分離し、読取りと清掃をRWMutexで同期した。

次の回帰テストを先に失敗させてから修正した。出力の失敗行を抜粋する。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/syncprotocol -run 'TestResendChecksPayloadHash|TestSnapshotRestartAndLimits|TestDeltaKeepsEveryImportedVersion|TestAllStoredValuesMatchContract|TestCommitReceiptAndConflicts|TestConcurrentImports' -count=1 -race
```

```text
--- FAIL: TestResendChecksPayloadHash (1.01s)
    protocol_test.go:643: statuses=[duplicate] want=[rejected]
FAIL
FAIL    ux-music-sidecar/internal/syncprotocol     3.246s
FAIL
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/syncprotocol -run 'TestObservationUpdatesSharedHistory|TestStorageFailureDoesNotAck|TestObservationScopeAndEnvelope' -count=1 -race
```

```text
--- FAIL: TestObservationUpdatesSharedHistory (1.00s)
    protocol_test.go:826: shared observation receipt missing
FAIL
FAIL    ux-music-sidecar/internal/syncprotocol     1.617s
FAIL
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/syncprotocol -run 'TestSnapshotIncludesRetainedTombstones|TestPlaylistWithoutEntriesDefers' -count=1 -race
```

```text
--- FAIL: TestSnapshotIncludesRetainedTombstones (1.00s)
--- FAIL: TestPlaylistWithoutEntriesDefers (0.08s)
FAIL
FAIL    ux-music-sidecar/internal/syncprotocol     1.574s
FAIL
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/syncprotocol -run TestHostTombstoneOwnership -count=1 -race
```

```text
--- FAIL: TestHostTombstoneOwnership (1.02s)
    protocol_test.go:913: statuses=[applied] want=[rejected]
FAIL
FAIL    ux-music-sidecar/internal/syncprotocol     1.469s
FAIL
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/syncprotocol -run TestProvenanceKeyCannotTransferOwnership -count=1 -race
```

```text
--- FAIL: TestProvenanceKeyCannotTransferOwnership (1.13s)
    protocol_test.go:941: statuses=[applied] want=[rejected]
FAIL
FAIL    ux-music-sidecar/internal/syncprotocol     1.584s
FAIL
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/syncprotocol -run TestChangePagingFixesHead -count=1 -race
```

```text
--- FAIL: TestChangePagingFixesHead (2.41s)
    protocol_test.go:943: fixed delta head: 3
FAIL
FAIL	ux-music-sidecar/internal/syncprotocol	2.848s
FAIL
```

修正後の最終受入:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/syncprotocol -count=1 -race
```

```text
ok  	ux-music-sidecar/internal/syncprotocol	13.516s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/syncprotocol
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go build ./internal/syncprotocol
```

両方とも出力なし、exit 0。

コミット案: `refactor: Syncのhash検査・墓標・共有履歴とspool同期を整理`

