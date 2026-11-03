# P3-14 TDD・受入検証記録

## 引継ぎ時点

前回の未コミット成果を削除せず引き継いだ。対象は `internal/relayservice/` の service.go、stream.go、reads.go、secrets.go、ffmpeg.go、service_test.go、ffmpeg_test.go と、INTEGRATION.md の下書き。前回実行の Red 出力は保存されていなかったため、ここには再開後に実行した結果だけを記録する。

再開時の確認コマンド:

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/relayservice -count=1 -race
```

出力（exit 0）:

```text
ok  	ux-music-sidecar/internal/relayservice	4.628s
```

## Red

変更ファイル: `internal/relayservice/service_test.go`。

`TestRelayInactiveLeaseReleasesTap` を先に追加した。期限切れ／失効の両方について、受信側が再び Next を呼ばなくても購読が解除され、偽時計で Grace が経過したときに tap が閉じることを検証する。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/relayservice -run TestRelayInactiveLeaseReleasesTap -count=1
```

出力（exit 1）:

```text
--- FAIL: TestRelayInactiveLeaseReleasesTap (0.32s)
    --- FAIL: TestRelayInactiveLeaseReleasesTap/expired (0.25s)
        service_test.go:594: inactive lease retained 1 subscribers
    --- FAIL: TestRelayInactiveLeaseReleasesTap/revoked (0.07s)
        service_test.go:594: inactive lease retained 1 subscribers
FAIL
FAIL	ux-music-sidecar/internal/relayservice	0.741s
FAIL
```

コミット案: `test: relayのlease失効後の購読解放を検証`

## Green

変更ファイル: `internal/relayservice/service.go`、`internal/relayservice/stream.go`。

期限切れ・失効した lease の購読を解除する共通処理を追加し、Sweep と失効 hook に接続した。最後の購読者が除去された場合だけ Grace を開始する。購読キューへの送信は引き続き registry mutex の外で行う。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/relayservice -run TestRelayInactiveLeaseReleasesTap -count=1
```

出力（exit 0）:

```text
ok  	ux-music-sidecar/internal/relayservice	1.074s
```

コミット案: `fix: relayの期限切れと失効で購読を解除しtapを解放`

## Refactor・最終受入

変更ファイル: `internal/relayservice/service_test.go`、`progress/api-redesign/p3-14/INTEGRATION.md`、本書。Go ファイルに gofmt を適用し、テストの import を整理した。Grace 後の再開についても descriptor の generation=2 と OpenAPI 適合を確認するようにした。

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go test ./internal/relayservice -count=1 -race
```

出力（exit 0）:

```text
ok  	ux-music-sidecar/internal/relayservice	4.718s
```

```sh
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go vet ./internal/relayservice
GOCACHE=$PWD/.gocache GOPROXY=off GOFLAGS=-mod=mod go build ./internal/relayservice
```

いずれも出力なし、exit 0。

必須の TestRelayFrames、TestRelayRangeRejected、TestRelaySlowSubscriber、TestRelayGeneration、TestRelayGrace、TestRelayHeadless、TestRelayLifecycle、TestRelayList をすべて含む。実 repository、seed、偽時計、偽 tap／encoder とプロセス内 pipe を使い、返却 DTO と型付きエラーを api/openapi.yaml で検証する。各 fixture の cleanup が Service.Close を呼び、pump の WaitGroup の終了後に repository を閉じる。実 ffmpeg・音声装置・外部通信は使用していない。

コミット案: `refactor: relayの再開検証と統合手順を整理`

## 未検証・引渡し

- 実 ffmpeg と AAC デコーダー、録音権限、GUI の公式音声 tap、headless、受信端末の再接続、TLS と実 HTTP／native bridge／Wails の接続、Swift／Xcode／Simulator は統合担当が実機で確認する。
- 受信端末自身による lease 更新経路、Snapshot の ChangeLog.Sequence とイベント基盤 watermark の対応は P3-C／P3-16 への確認事項。現行の選択と残るリスクは INTEGRATION.md に記載した。
- registry と Receipt の保持期間、adapter の再入禁止も INTEGRATION.md に記載した。任意の LeaseTTL を契約の固定値300秒より優先していない。
- 他担当の package、server、api、go.mod／go.sum、共通 INDEX、git の書込みは行っていない。全体の試験はオーケストレーターが実施する。指定された受入には他担当 package の失敗はなかった。
- `git diff --check -- internal/relayservice progress/api-redesign/p3-14` は出力なし、exit 0。ただし納品ファイルは未追跡なので、このコマンドを新規ファイル内容の検査の代用にはしていない。
