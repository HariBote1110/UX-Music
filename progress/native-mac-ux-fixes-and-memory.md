# ネイティブ Mac 版の操作不具合修正と常駐メモリ削減（v1.0.0-Beta-93a）

## Decision
- **再生バーのクリック貫通**: Liquid Glass（`glassEffect`）の面と HStack の隙間にはクリック判定がなく、下の行・カードにクリックが届いていた。角丸 16 の面全体を `contentShape` ＋透明な面で受け止める。右クリックは SwiftUI だけでは下の行のコンテキストメニューに届いてしまうため、AppKit の入力面（`PlaybackBarInputSurface`）で受ける。バーの外側 20pt の余白は Web 版と同じく素通しのまま。
- **シャッフル／ループのアニメーション**: Web 版の `runShuffleAnimation` / `runLoopAnimation` を移植した。dashoffset は `trim(from: max(0, p-1), to: min(1, p))` と等価。経路の長さはコードで計算する（`ModeIconMotion`）。動かすのはフッターのボタンだけで、Web 版に合わせて全画面のボタンは動かさない。
- **全画面から戻ると一覧が先頭に飛ぶ**: 全画面の裏にページを残すとメモリと定期処理が残るため、残さない。代わりに、ページごとの先頭行 ID を `ScrollAnchorStore`（ディスクには保存しない）に覚えて復元する。
- **システムデフォルト出力への追従**: Go の `StartDeviceWatcher` は既定出力の変更を通知するだけで、どの画面も出力を切り替え直していなかった。`Player` に明示選択フラグを持たせ、「システムデフォルト」選択中に限り `FollowSystemDefault` で開き直す（位置は保持）。Wails 版にも効く。
- **グリッド密度の切り替え**: 3 つのボタンを、つまみが滑る操作部品に置き換えた（ドラッグで追従し、離すと近い区切りに吸着。macOS 26 ではつまみが interactive glass）。
- **常駐メモリ**: 詳細は `native_mac_memory_research/notes/`。要点は次の 3 つ。
  - アートワーク: 容量上限つきキャッシュ・実寸での展開・画面外のカードは画像を持たない。
  - 曲一覧・キュー・グリッド: 見えている行だけを生成する（行の高さが固定の手動ウィンドウ方式）。
  - AppKit の状態復元が撮るウィンドウ画像（約 19MB）を `disableSnapshotRestoration()` で止めた。

## Alternatives considered
- 全画面の裏にメインのレイアウトを残す: スクロール位置は保てるが、メモリと TimelineView 等の定期処理が残るため不採用。
- 曲一覧を SwiftUI `List`（NSTableView で行を再利用）にする: 見た目と操作感の差分が大きいため、手動ウィンドウ方式を採用。
- `NSWindow.isRestorable = false` ＋ `NSQuitAlwaysKeepsWindows = false` で状態復元ごと止める: **不採用（退行）**。保存状態が「ウィンドウなし」になり、次回の起動で SwiftUI の WindowGroup がウィンドウを 1 枚も開かなくなった。
- GOGC / GOMEMLIMIT: 過去に棄却済み（go_memory_research）。

## Constraints / Gotchas
- 状態復元の保存先はバンドル ID ごとで、検証用の Debug ビルドとユーザーの /Applications 版で共有される。macOS 26 では `~/Library/Saved Application State` が存在せず、直接は消せない。壊れたときは、そのビルドでウィンドウを開いた状態にしてから**パス指定の AppleScript で正常終了**させると書き直される（SIGTERM では書き直されない）。計測スクリプトもこの方法で終了させる。
- 検証用スクリプトの `scrollto` は AppKit 経由で位置を直接書き換えるので、`scrollPosition(id:)` の追跡に伝わらない。スクロール位置の復元を確かめるときは、ホイールイベントを送る `scroll` を使う。
- ステージマネージャが有効だと、`open -g` で開いたウィンドウはサムネイルになり、`screencapture -l` ではサムネイルしか撮れない。
- グリッド密度のドラッグと AppKit ツールチップの表示は、スクリプト入力では検証できない（実機で確認する）。
