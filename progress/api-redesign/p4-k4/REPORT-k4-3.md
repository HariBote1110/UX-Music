# P4-K4-3: `playback.transitioned` の reason を固定し、ack の期限は見送る

## A. reason を列挙型にした

`PlaybackTransitioned.reason` を、Go が実際に発行している 16 値の enum にした。

- 発行箇所は `internal/playback/delivery.go` の 1 か所だけ。値は操作名か、再生できる曲がないときの `no_playable_entries`。
- 値の一覧:
  - セッション: createPlaybackSession・closePlaybackSession
  - 操作・キュー: commandPlayback・replaceQueue・editQueue・setQueuePolicy・setPlaybackProcessing
  - エンジンと再生先: attachPlaybackEngine・detachPlaybackEngine・claimPlaybackTarget・setPlaybackOutput・reportPlaybackEngine
  - ホスト状態・オフライン・復旧: observeHostState・activateOffline・completeOfflineReconcile・recover
  - その他: no_playable_entries
- 前回の途中版にあった 13 値は、すべて実際に発行されていた。ほかに次の 4 値も発行されていたので加えた: detachPlaybackEngine・claimPlaybackTarget・reportPlaybackEngine・setPlaybackOutput。
- reason への変換は `transitionReason(operation) (PlaybackTransitionedReason, bool)` の 1 か所にまとめた。途中版は未知の操作を黙って no_playable_entries に変えていたので、この形は採らなかった。
- `TestEveryTransactionOperationIsClassified` は go/ast で操作名を走査する。分類が漏れている値も、もう使われていない値も検出する。
- fixture は 2 件（`p4-k4-transitioned-*.json`）。既存の `union-EventPayload-10.json` は reason が `"x"` だったので、`"commandPlayback"` に直した。

## B. ackDeadlineMs は足さない

Go は directive の ack に期限を設けていない。だからフィールドも追加しなかった。根拠は次のとおり。

- `internal/events/outbox.go:16-50`: pending を持つだけで、期限・失効・再送はない。上限は件数だけ。
- `internal/events/broker.go`: ReplayLifetime（24h）は履歴を残す期間で、ack の期限ではない。
- `server/hostengine.go:286-313`: 送信に失敗しても、期限で打ち切る処理はない。
- `internal/playback/reports.go:160-190`: acknowledge が見るのは watermark の順序だけで、時刻は見ない。

stop の後に ack が来ない場合の扱いは、契約でもまだ決まっていない。決めるなら新しい仕様になるので、別の単位で扱う。

## コミット

- d1e5b51f（test）
- 8f26c293（feat）
- 55e3fcbc（test: fixture）

## 受入

すべて exit 0 だった。

- vet
- playback・offline・fixtures のテスト
- playback の race
- server の Playback・HostEngine・APIRuntime
- contracttest
- apigen
- 生成器を 2 回実行し、2 回目で差分なし
- internal 全体

## クライアント側で直すこと

- **Swift**: `PlaybackTransitioned.reason` が enum になった。未知の値の扱いを確認する。
- **TS**: 文字列リテラルの union になった。reason を比べている箇所は型エラーになりうる。
- **新しく加わった 4 値**: これらで分岐している箇所があれば処理を足す。
