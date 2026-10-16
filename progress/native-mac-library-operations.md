# ネイティブ Mac 版: ライブラリ操作の移植（第 1 波）

## Decision

- 2026-10-16: Web UI の「ライブラリ操作」をネイティブ SwiftUI 版へ移した。Go は触っていない（CoreClient の呼び出し・ストア・ビューだけ）。状態の正本は Go のままで、操作後の一覧は Go が出すイベント（`playlists-updated`・`songs-deleted`・`album-order-saved`・`artwork-changed`）で読み直す。ローカルでの推測更新はしない。
- 基盤: トースト（`ToastCentre`/`ToastState`、既定 4 秒・1 件を入れ替え・`nil` は消えない）と、汎用の入力/確認モーダル（`ModalCentre`、Web の `showModalAdvanced` 相当）。これまで握りつぶしていた `PlayerStore.lastError`（`errorReporter` 経由）と起動失敗（`startupError`、消えないトースト）をトーストにした。`CoreError` に `LocalizedError` を付け、Go のメッセージが出るようにした（付けないと「CoreError エラー1」と出る）。
- プレイリスト: 「+ 新規作成」（入力モーダル）、右クリックで 名前を変更 / 既定のシャッフル ▸ / 削除（確認モーダル）。名前変更で開いている詳細ページは新しい名前へ張り替える。
- 曲行（曲一覧と全詳細一覧）: 右クリックで 再生 / プレイリストに追加 ▸（プレイリストがあるときだけ）/ ライブラリから削除 (N曲)。選択に含まれる行なら選択全体、そうでなければその行だけ（`SongActionTargets`）。Delete/Backspace は確認後に選択を削除、⌘C は選択を覚え、⌘V は開いているプレイリストへ追加。**削除は Web と同じく `DeleteSongs(paths, false)`（ライブラリから外すだけでファイルは消さない）。** 確認文言も Web の 2 通り（メニュー＝モーダル「曲を削除」、キー＝`window.confirm` の文）をそのまま使う。
- アルバム: 右クリックで プレイリストに追加 ▸（`AddAlbumToPlaylist`）/ 曲順を編集... / 既定のシャッフル ▸ / アートワークを変更...（`SelectAndChangeAlbumArtwork`。選択ダイアログは Go がブリッジ経由で出す）。曲順エディタは番号を入力して「確定」で `SaveAlbumSongOrder`（同じ番号は一覧順、不正入力は無視、リセット付き。`AlbumOrderEditor`）。
- 既定のシャッフル: 詳細ヘッダーの丸い「≡」は Web と同じく押すと 3 択メニュー（未設定（通常の設定に従う）/ シャッフル / 順番通り、現在値にチェック）を開く。アイコンは 未設定=三本線・グレー、シャッフル=矢印・ピンク、順番通り=三本線＋山形・白。値は `Get/SetCollectionShufflePreference` で Go に保存し、プレイリストの更新イベントのたびに読み直す（名前変更・削除で Go がキーを移す／消すため）。「すべて再生」は `QueuePlaySongIDs(kind, key)` を渡せば Go の `QueueStartCollection` が既定を適用する（Web の `resolveEffectiveShuffle` と同じ）ので、Swift 側に判定は持たない。旧「≡ ＝ シャッフル再生」の代用品（`PlayerStore.shufflePlay`）は削除した。
- ファイル/フォルダのドロップ: ウインドウ全体で受け、Web と同じ `ScanLibrary(paths)`（`startScanPaths`）へ渡す。歌詞ファイル（.lrc/.txt）は Web では `HandleLyricsDrop` に回すが、歌詞は範囲外なので「まだ対応していません」とトーストするだけにした（`DroppedPaths`）。ドラッグ中は Web の `#drop-zone.drag-over` の 2px 点線ピンクの枠を出す。
- 見た目の判断: トースト・汎用モーダルのパネルは macOS 26 で `liquidGlass`（14/15 は Web の `--bg-light` 塗り）、「+ 新規作成」も他のヘッダー部品に合わせてガラス。曲順エディタ（リスト入りの大きなパネル）は読みやすさのため Web どおり不透明な `--bg-medium`。コンテキストメニューは SwiftUI の `.contextMenu`（OS 任せ）。
- 純ロジックは `Sources/Core/LibraryOperations/`（`SongActionTargets`・`PlaylistOperations`・`ShufflePreference`・`AlbumOrderEditor`・`DroppedPaths`・`ToastState`）に置き、Swift Testing で Red→Green（テスト 137 件が通る）。

## Alternatives considered

- 「≡」を押すたびに 3 状態を巡回させる案: 依頼文は「cycle」と書いていたが、Web の実装（`collection-shuffle-control.ts`）はクリックで 3 択メニューを開く。Web を正本とする方針なのでメニューにした。
- 削除後に `LoadLibrary` を呼ぶ（Web の方法）: `songs-deleted` を直接受けて読み直せば足りるので呼ばない。
- Web の `⌘V`（`add-songs-to-playlist` に `songIds` を渡す）の再現: Go の `AddSongsToPlaylist` は `songs`（path/duration/artist/title）を必須とし、`songIds` では型アサーションで失敗する。つまり Web 側の呼び出しは実質動かない。意図（コピーした曲を開いているプレイリストへ貼る）を正しい形で実装した。
- Web の新規/名前変更モーダルに出る説明文: `index.html` の既定文「ネットワーク共有フォルダのパスを入力してください。」が `message` なしだとそのまま出る（Web 側の不具合）。ネイティブでは出さない。

## Constraints / Gotchas

- Web の `#drop-zone` 要素は `index.html` に無く（`elements.dropZone` は未定義）、実際の取り込みは Wails の `OnFileDrop` だけで画面上の枠は出ていない。枠の見た目は CSS（`views.css`）の意図に合わせて作った。
- `ScanLibrary` は `libraryPath` が未設定だと Go が「ライブラリとして使用するフォルダ」の選択ダイアログを開き、取り込む曲を `libraryPath/アーティスト/アルバム/` へコピーする（元ファイルは動かさない）。検証データでは `fixture-data/settings.json` に `libraryPath` を設定しておく。
- `AddAlbumToPlaylist`（`song["duration"].(float64)` など）・`AddSongsToPlaylist`・`RenamePlaylist` は型アサーションで受けるので、ペイロードは全項目を必ず付ける（`PlaylistAddPayload`）。重複名の作成は Go が「playlist already exists」を返す（トーストに出る）。
- 検証（`UX-Music-Mac` の DEBUG ハーネス）: 合成 `NSEvent` を自アプリにだけ渡す。テキストフィールドの `mouseDown` は mouse-up が来るまで自前の追跡ループで待つので、ハーネスは mouse-up を先にキューへ積んでから mouse-down を渡す（積まないとスクリプトが止まる）。コンテキストメニュー項目は `performActionForItem`（ハンドラ呼び出し）で、サブメニューは `A > B`。メニューのウインドウは背面起動だと `screencapture -l` で空白になるので、メニューの見た目は撮れず、項目名のログで確認した。全画面の `screencapture` は他アプリの画面を写すので使わない。
- 変更系（`type`・`drop`・`menu-pick`・Return/Delete キー・`--debug-scan`）は `UXM_USER_DATA_PATH` に `fixture-data` を含むときだけ動く（`DebugSafety`）。実データには触れない。
- 未実施: アートワーク変更の実行（OS のファイル選択パネルを開くため。メニュー項目と `SelectAndChangeAlbumArtwork` の呼び出しまでは実装・ビルド済みだが、実際の差し替えは未確認）。
