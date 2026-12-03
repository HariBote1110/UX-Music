# コードレビュー（2026-11-28）残件対応記録（ユニット 7〜15 + N-10）

- **実施日:** 2026-12-02
- **対象リポジトリ / ブランチ:** `UX-Music-native-bridge` (`feature/native-mac-bridge`)
- **参照レビュー / 再検証表:**
  - `UX-Music/markdown/code-review-2026-11-28.md`
  - `UX-Music/markdown/gemini4-neon-reverification-2026-12-02.md`
  - `UX-Music/markdown/code-review-handover-20261202.md`

上位 6 ユニット（Critical / High）は引継ぎ時点で対応済みであったため、本作業では残る **ユニット 7〜15 および再検証表で残存していた N-10** をすべて TDD（Red テストコミット → Green 実装コミット）で完了し、`feature/native-mac-bridge` に統合した（ローカルコミットまで・未 push）。

---

## 実施内容と設計判断の根拠

### ユニット 7: Native ストアの `await` 後世代照合・横展開（N-03 / N-07 / N-08 / N-11）

* **N-03 (`LyricsStore.swift`, `AppModel+Lyrics.swift`)**
  * `start(_:)` で進める `loadGeneration` を導入し、`saveTranslation` の `await` 後に `mine == loadGeneration && self.songID == songID` を照合。一致時のみ `current`/`document`/`context` と `revision` を更新するようにした。
  * **採用理由:** `songID` 単独照合だと同一曲の再読み込み（`reload()`）と競合するケースを見落とすため、ロード世代を併用した。また `AppModel+Lyrics` 側も別曲へ切り替わっていた場合に `lyrics.reload()` を抑止し、新曲の再ロードを邪魔しないようにした。
* **N-07 (`SyncStore.swift`)**
  * `pairingGeneration` を導入し、`refreshPairing`・`refreshPairingSessions`・`approvePairingSession`・`rejectPairingSession` の各 `await` 後（正常系・`catch` 節および LAN 状態取得後）に世代と `pairingMode` を再照合。テスト容易性のため `transport` と `lanStatusReader` の DI をデフォルト引数付きで追加。
  * **採用理由:** モード切替連打時に古い招待応答やセッション一覧が新しいモードの画面状態を破壊するのを防ぐため。
* **N-08 (`CDRipStore.swift`)**
  * `searchText` / `searchVocaDB` にそれぞれ進行中タスクのキャンセルと検索世代（`textSearchGeneration` / `vocaSearchGeneration`）を導入し、`await` 後にディスク世代 `generation` と検索世代の双方を検証。`scanDisc` / `discDidDisappear` / `eject` で全検索タスクをキャンセルし状態を `.idle` に揃えた。
* **N-11 (`LibraryStore.swift`, `PlayerStore.swift`)**
  * `LibraryStore`: 既存の `generation` は `loadAlbumOrder` 自身も更新するため、別アルバムの並行ロードを互いに潰さないようライブラリ再読込専用の `libraryRevision` を新設し、`loadAlbumOrder` の `await` 後に照合した。
  * `PlayerStore`: `adopt(_:clearEntryWhenIdle:)` にて `stopped` フェーズ、非 `idle` からの `idle` 遷移、および `resync` / `restoreSession` 経由の `idle` 時に `currentEntryID` を `nil` クリアするようにした。
  * **採用理由:** `.transitioned` 直後の `refreshSession()` が既存の単体テスト（初期フェーズ `.idle` のまま遷移イベントを流すケース）を壊さずに、Go 側の停止・リシンク時の残留 `currentEntryID` を確実に消去するため。

### ユニット 8: Bridge 層の終了順序・レガシーハンドラ解除・コールバック順序（N-05 / N-06）

* **N-05 (`cmd/uxcore/abi_v2.go`, `UXCore.swift`)**
  * `uxm_v2_shutdown` で `v2HostClock.Store(nil)` / `v2HostFFT.Store(nil)` を `runtime.Close()` の**前**に移動し、60Hz 描画からの閉じかけランタイム参照を防止。
  * `UXCore.shutdown()` でレガシーの `uxm_set_event_handler(nil)` / `uxm_set_async_handler(nil)` / `uxm_set_dialog_handler(nil)` も明示解除。
* **N-06 (`UXCore.swift`)**
  * `eventCallback` / `asyncCallback` / `dialogCallback` の `Task { @MainActor in ... }` を `DispatchQueue.main.async { MainActor.assumeIsolated { ... } }` に変更し、`ContractBridge.dialogCallback` と同様に FIFO 順序を保証した。

### ユニット 9: `TVRelayStreamPlayer` 残件（M-06）

* `fail(reason:expectedGeneration:)` と `beginRenderingIfNeeded(force:expectedGeneration:)` のメインキュー dispatch 後に `expectedGeneration == player.generation` を再照合。
* `task` への全アクセス（`start` / `stop` / `fail`）を専用ロック `taskLock` で保護。
* `invalidate()`（`TVSongStreamController` / `TVRelayPlaybackController` の teardown からも呼び出し）および `deinit` で `session.invalidateAndCancel()` を一度だけ実行するよう統一。
* **採用理由:** テストや再接続で同一インスタンスに対し `stop()` → `start()` を行うユースケースを壊さないよう、`stop()` 自体はセッションを維持しつつ、ライフサイクル終了時に `invalidate()` / `deinit` で確実に `URLSession` を破棄する二段構成にした。

### ユニット 10: `TVPlaybackController` 残件（M-13）

* `play()` の `catch` 冒頭および `await player.play(...)` 後に `guard myToken == playToken else { return }` を追加。
* キャッシュ経路の `loudnessTask` を `(try? await loudnessTask) ?? player.loudnessMap` に変更し、ストリーミング経路と非対称だったラウドネス取得失敗によるローカル再生中断を解消。

### ユニット 11: `TVRemoteControlServer` 受信上限・タイムアウト（M-15）

* `TVRemoteHTTPRequest.evaluateBuffer(_:maxBytes:)`（既定 64 KB = 65,536 バイト）と `TVRemoteHTTPResponse.payloadTooLarge()`（`413 Payload Too Large`）を導入。
* `TVRemoteControlServer` に `chunkLimit` 制限と 10 秒の受信タイムアウトタスク（正常完了・エラー・上限超過時に確実にキャンセル）を実装。テスト容易性のため `TVRemoteClientConnection` プロトコルを抽出。

### ユニット 12: `ProgressDownloadSession` の `Task` キャンセル対応（M-10）

* `DownloadCancellationHandle` を導入し、`withTaskCancellationHandler` でラップ。`onCancel` が continuation 内のタスク登録より先に走る競合もロック付きフラグで安全に検出し、事前キャンセル時は `URLSessionDownloadTask` を開始せず即座に `CancellationError` で resume するようにした。

### ユニット 13: `applyShuffle` の順列検証（M-12 残件）

* `PlaybackShuffleLogic.applyShuffle` で件数だけでなく `Set(shuffledIndices).count == queue.count && shuffledIndices.allSatisfy { queue.indices.contains($0) }` を検証し、重複や範囲外インデックス時は元の `queue` を返すようにした。

### ユニット 14: Native 残件（N-02 / N-04 / N-09）

* **N-02 (`YouTubeEmbedSession.swift`):** `try await deviceID()` を `machine.beginSucceeded(info)` の前に移動し、待機中の曲切替で古いセッションが状態機械や reporter を乗っ取る競合を解消。失敗時・空アクション時の Go セッション終了（`api.end`）も維持。
* **N-04 (`SettingsStore.swift`):** `watchContractChanges` のループ先頭・`for await` 内・`for await` 後に `guard !Task.isCancelled, self != nil else { return }` を追加し、Swift 6 厳格並行性下でも `deinit` から安全にキャンセルできるよう `OSAllocatedUnfairLock<Task<Void, Never>?>` で保持。
* **N-09 (`MTPStore.swift`):** `isEjecting` フラグを `isBusy` に組み込み、`eject()` / `uploadSongs` / `download` / `delete` の各 `do/catch` 内で `say(...)` トーストを出す前に `guard token == generation else { return }` を確認。

### ユニット 15: Mobile / Watch 雑件まとめ（M-16）

* `WatchResumeLogic.finitePosition(_:)` を追加し、`WatchAudioPlayerService` の定期位置更新と `saveResumeState` で `NaN` / `±Infinity` / 負値を安全にガード。
* `WatchAudioPlayerService` のリモート `pauseCommand` で `saveResumeState()` を呼び出すよう追加。
* `MusicPlayerService`: `handleRemoteTogglePlayPauseCommand()` を切り出して再生タスク起動後に `.success` を返すように修正し、`LifecycleResources` + `deinit` で `Timer` と全 `NotificationCenter` オブザーバを確実に解放。
* ※ `UXMusicMobileApp.swift` の環境変数ゲート付きデバッグフックは再検証表の通り意図的残置のため変更なし。

### N-10: `LyricsTranslationMerger`（Mac 側）

* `mergeTimedWithJaLRC` の `byTime` を `[Double: [String]]` と消費インデックス管理に変更し、同一タイムスタンプ複数行の 2 行目以降の和訳を保持・空行時は `fromIndex` へフォールバック。
* `mergePlainWithJaTxt` の出力行数を `primaryRows.count` 上限に制限し、末尾空白行の増殖を解消。

---

## 検証結果サマリー

* **Go (`cmd/uxcore`):** `go test -count=1 ./cmd/uxcore/...` 全通過
* **macOS (`UXMusicMacTests`):** マージ後に `xcodegen generate` および関連テストスイート実行・全通過
* **iOS (`UX-Music-MobileTests`):** Watch embed 除外検証プロジェクト（iOS Simulator）にて `RemoteAPIClientTests` / `WatchPlaybackLogicTests` / `MusicPlayerServiceQueueTests` / `PlaybackControlStateTests` 計 4 スイート 88 テスト全通過
* **watchOS / tvOS（SDK 制約下の検証）:**
  * Xcode 26.5 環境に watchOS 26.5 / tvOS 26.5 ランタイム未導入のため実スキームの `xcodebuild test` は未実行。
  * 代替として `watchsimulator` / `appletvsimulator` / `iphonesimulator` 向け `swiftc -typecheck`（エラー 0）および macOS 実行バイナリでの TV 単体テスト（M-06: 6本 / M-13: 4本 / M-15: 19本、計 29 本すべて Red→Green 確認）を実施。

---

## 追補（2026-12-03）: main 統合後の監査と最終残件

main（ビジュアライザー再設計・バグ一覧 2026-11-15 修正）統合（497be2ce）後に、27 件すべての修正方針が現行コードに残っているかを静的監査した。統合で失われた修正はなかった。残っていた 2 点を対応した（版 1.0.0-Beta-102c）。

* **M-14 残件（再読込の合流）:** `WatchReloadCoalescer`（`UX-Music-Mobile/Core/WatchPlaybackLogic.swift`、iOS テスト対象に含まれるためここに置いた）を追加し、`WatchLocalLibrary.reloadAndWait()` を合流経由にした。重なった呼び出しは進行中の再読込を待つだけで、2 本目の読み込みが 1 本目の完了処理（保留変更のクリア）と競合して変更を取りこぼすことがなくなった。テスト 53ca86d4 → 実装 f8505fd9。
* **N-10 のテスト追従:** 行数上限を主歌詞の行数にした N-10 の決定に、Mac の `LyricsContextTests.plainLyricsWithATranslationUseTheMergedRows` の期待値が追従していなかったため修正（aa0da5ca）。

検証: Mac フルスイート 1167/1167 通過。iOS は Watch 埋め込み除外コピーで `WatchPlaybackLogicTests` 通過（新規 3 件含む）。Watch ターゲットは watchOS ランタイム未導入のため `swiftc -typecheck` で新規エラーなしを確認したのみ。

監査で見つかったがレビュー対象外として据え置いたもの:
* `pkg/audio/processtap_darwin.go` の `uxGoProcessTapSamples`（C から呼ばれる Go コールバック）に `recover` がない。
* `DownloadManager` の `replaceItemAt` にはボリュームをまたぐ場合のフォールバックがない（`RemoteAPIClient` にはある）。iOS のダウンロード一時ファイルは同一ボリュームなので実害は低い。
