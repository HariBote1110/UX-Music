# P1-07 TDD 実行記録

コミットは依頼に従って実行していない。編集対象は `internal/events` のみ。スキルの progress 記録は所有範囲制限を優先し、このディレクトリに置いた。go.mod / go.sum の変更と追加 module はない。

## Red

変更: `broker_test.go`。

実行:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -race ./internal/events -count=1
```

出力:

```text
# ux-music-sidecar/internal/events [ux-music-sidecar/internal/events.test]
internal/events/broker_test.go:20:32: undefined: Options
internal/events/broker_test.go:20:42: undefined: Broker
internal/events/broker_test.go:22:32: undefined: Broker
internal/events/broker_test.go:22:41: undefined: SubscribeRequest
internal/events/broker_test.go:22:60: undefined: Subscription
internal/events/broker_test.go:23:16: undefined: SubscribeRequest
internal/events/broker_test.go:24:16: undefined: Envelope
internal/events/broker_test.go:25:22: undefined: Envelope
internal/events/broker_test.go:26:27: undefined: Envelope
internal/events/broker_test.go:27:30: undefined: Broker
internal/events/broker_test.go:27:30: too many errors
FAIL	ux-music-sidecar/internal/events [build failed]
FAIL
```

コミット案: `test: イベントの三レーン・回復・権限・カーソルの失敗テストを追加`

## Green

変更: `envelope.go`, `broker.go`, `subscription.go`, `outbox.go`, `cursor.go`, `broker_test.go`。テストの端末IDも契約の dev_ 形式へ修正した。

実行:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -race ./internal/events -count=1
```

出力:

```text
ok  	ux-music-sidecar/internal/events	5.460s
```

コミット案: `feat: 権限付きイベント配信とメモリ内directive回復を実装`

## Refactor

変更: 上記6ファイル、`README.md`, `TDD.md`。

ack の保存ポートをロック外で呼び出し、repository callback の再入を検証した。cursor watermark を独立して保持し、プロセス共通鍵、保持期間、正規の base64url 表現、scope・lane・credential の結合を検証した。Job の動的 scope 判定、配送失敗の可視化、遅い購読者と並行 Publish の回帰テストを追加した。

実行:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -race ./internal/events -count=1
```

出力:

```text
ok  	ux-music-sidecar/internal/events	6.149s
```

コミット案: `refactor: ack保存とカーソル管理を整理し並行配送を検証`

## 再配送順の追加 Red

変更: `broker_test.go`。古い未 ack directive が cursor より前にあり、新しい directive が後にある場合を追加した。

実行:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -race ./internal/events -run TestDirectiveReplayOrder -count=1
```

出力:

```text
--- FAIL: TestDirectiveReplayOrder (1.78s)
    broker_test.go:605: want old: got new, <nil>
FAIL
FAIL	ux-music-sidecar/internal/events	2.230s
FAIL
```

コミット案: `test: カーソル前後にまたがるdirectiveの再配送順を検証`

修正: `broker.go`。directive の replay 元を outbox 一つに統一し、未 ack 分だけを sequence 順に再配送する。これにより ack 済みの再配送防止も同じ経路で扱う。

コミット案: `fix: 未ackのdirectiveを古い順に再配送`

## 最終 Green・受入検証

全テスト（再配送順の回帰テストを含む）:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -race ./internal/events -count=1
```

```text
ok  	ux-music-sidecar/internal/events	6.098s
```

指定受入コマンド:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/events -run 'TestLaneIsolation|TestOverflowRecovery|TestDirectiveOutbox|TestCursorBindingsAndDecimals' -count=1
```

```text
ok  	ux-music-sidecar/internal/events	0.656s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test -race ./internal/events -run 'TestLaneIsolation|TestOverflowRecovery|TestDirectiveOutbox|TestCursorBindingsAndDecimals' -count=1
```

```text
ok  	ux-music-sidecar/internal/events	4.406s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/events
```

出力なし、終了コード0。

パッケージ単位の `go build ./internal/events` も同じ環境変数で成功した。全 module のビルドは本担当の受入範囲に含めず、兄弟 unit のファイルには触れていない。ホスト確認、補足判断、リスク、他 unit への引継ぎは [README.md](README.md) を参照。
