# ネイティブ Mac 版: 歌詞（編集・和訳・ドロップ）とフルスクリーン表示の移植（第 3 波）

## Decision

- 2026-10-16: Web の歌詞まわりとフルスクリーン表示をネイティブ SwiftUI 版へ移した。Go は触っていない。純ロジックは `Sources/Core/Lyrics/`・`Sources/Core/Fullscreen/` にあり、テスト済み（全体 317 件が通過）。ビューは薄い。
- 歌詞の右クリックメニュー: Web と同じく、使えない項目は灰色にせず省く（`LyricsMenu.items`）。「同期歌詞を編集.../作成...」「和訳用プロンプトをコピー」「和訳の貼り付けで保存...」。歌詞ペインとフルスクリーンの歌詞の両方で出る。歌詞が無いときの案内文と「歌詞はありません」も Web と同じ。
- 同期歌詞（LRC）エディタ: 右ペインではなくページの位置に出る（`model.lrcEditor` があると `ContentRouter` の代わりに表示）。打鍵（T）・間奏挿入（I）・元に戻す（⌘Z）・↑↓・Space・ヘルプ・タイムライン（クリップの移動と両端のリサイズ、倍率、未配置行、クリックでシーク）まで Web と同等。キーは `KeyCommandMonitor` から `LrcEditorShortcut.resolve` を通る。保存は Go の `SaveLrcFile`（未配置行があれば Web と同じ確認）で、保存後は歌詞ペインを Go から読み直す。
- 和訳: プロンプトは Web の `buildLyricsTranslationPrompt` と同じ文面を `NSPasteboard.general` に置く。貼り付けモーダルは Web の `parseNumberedLinesFromPastedText` と同じ規則（番号付きは欠番を空で埋める、番号なしは行数一致のみ）で、`.ja.lrc`（LRC）か `.ja.txt`（TXT）を `SaveLrcFile` で保存し、既存の `LyricsDocument` のマージ処理で表示する。
- ドロップ: `importDropped` が `.lrc/.txt` を `HandleLyricsDrop` に渡し、Go が出す `lyrics-added-notification` で「N個の歌詞ファイルが追加されました。」のトーストと歌詞の読み直しをする。
- フルスクリーン: 実際の macOS ウィンドウ全画面（`toggleFullScreen`）に Web の `.fs-*` レイアウトを出す。左にアートワーク・曲名・シークバー・操作、右に 歌詞/キュー のタブ。背景はアートワーク上位 2 色の 135° グラデーション（`getColorsFromArtwork` と `color-mix(30%, #0e0e1a)` を移植、1.2 秒で変化）。入口はアートワークの右クリック「このMacでフルスクリーン」（サイドカー系の項目は省く）とホバーで出るボタン。閉じるのは Esc・右上の閉じるボタン・アートワークの右クリック。ビューが入れた全画面だけビューを閉じるときに戻し、緑ボタンなどでウィンドウが全画面を出たらビューも閉じる（`FullscreenWindowPolicy`）。浮かぶ閉じるボタンは `liquidGlass`（macOS 26 で Liquid Glass、以前は半透明の円）。
- 右ペインの曲名の下に「🔗 公式リンクを開く」（`hubUrl` のある曲のみ、http/https だけ許可して `NSWorkspace` で開く）。

## 書き込み先（データ安全）

- `SaveLrcFile` と `HandleLyricsDrop` は、どちらも Go の `GetLyricsDir()` = `<ユーザーデータ>/Lyrics` にだけ書く（`internal/lyrics/lyrics.go`）。音楽フォルダには書かない。`SaveLrcFile` は `*.lrc` `*.ja.lrc` `*.ja.txt` 以外の名前を拒否し、`SanitizeFileName` を通す。検証はすべて `UXM_USER_DATA_PATH=…/fixture-data`（音量 0）で行い、実データには書いていない。

## Alternatives considered

- メニュー項目を灰色にする案: Web は項目を作らないので省く方式に合わせた。
- フルスクリーンを CSS 的な全画面（ウィンドウ内オーバーレイ）にする案: 要件が実ウィンドウ全画面なので `toggleFullScreen` にした。デバッグ用に `staysInWindow`（`fs-inwindow`）を残している。
- フルスクリーン中も下の画面を残す案: 4 Hz のポーリングと歌詞の `followPlayback` が二重に動くので、開いている間は通常レイアウトを外す（`RootView`）。戻ったときに一覧のスクロール位置は戻らない。
- 歌詞の描画を別実装にする案: `SyncedLyricsView` に `LyricsStyle`（サイドバー/フルスクリーン）を渡す形にして、表示範囲だけを描く `LyricsLayout.visibleIndices` と 4 Hz の更新を共有した。
- エディタの歌詞取得を Web の `GetLyrics(title)` にする案: `GetSongLyrics`（曲 ID）を使う。ファイル名候補が合うので同じものを読める。

## Constraints / Gotchas

- エディタの保存ファイル名は `lrcFileName(path:title:)`（パスのファイル名の拡張子を除いたもの、`_` は空白に読み替え）。Web は読み替え前の名前で書くため、`_` を含む曲名では Go の検索（`_`→空白）と合わず保存した歌詞が見つからない Web 側の不具合がある。ネイティブは読み替えてから保存する（意図的な差）。
- `GetSongLyrics` の `lyricsFileBase` は Go が試した生の候補。`.ja.*` の保存名は `_`→空白とサニタイズをかけた値を使う。
- メニュー/型判定は Web 準拠の厳密な `parseLRC`、歌詞ペインは Mobile のパーサーを使うため、ゆるいタグだけの LRC では表示が分かれうる。
- T/I は ⌘/⌃ を押しているとネイティブでは無視する（Web は受け付ける）。ヘルプのポップアップは Esc でも閉じる（Web には無い）。ヘルプの `kbd` は枠なしの背景色のみ。
- 最初の「和訳を貼り付けて保存」で行数が足りない番号付きの貼り付けは、Web と同じく欠番を空で埋めて保存する（エラーにならない）。行数不一致のエラーは番号なしの貼り付けのときだけ。
- フルスクリーンの色はアートワーク 480px のバケットから取る（Web は等化器の色変数）。
- `open -g` で起動したアプリでも、実ウィンドウ全画面を `screencapture -l<id>` で撮影できた。全画面状態は次回起動時に復元されるため、検証スクリプトの先頭で `window-normal` を呼ぶ。全画面への遷移アニメーション中（約 1〜2 秒）に開閉を重ねると効かないことがある。
- ネイティブのコンテキストメニューは `screencapture -l` で内容が撮れない（追跡中のウィンドウは作成できない）。項目はハーネスが記録するログで確認した。
- 検証ハーネス（DEBUG のみ）: `key t/i/z/up/down`（このアプリへの合成キー）、`call lrc-open/lrc-dump/lrc-save/lrc-help`、`call lyrics-go`（Go が返す歌詞）、`call lyrics-files`、`call copy-prompt`（クリップボードは元に戻す）、`call paste-open/paste-save`、`call fs-open/fs-close/fs-inwindow/fs-dump/window-normal`。
- CPU（Debug ビルド、`top` 1 秒×20 回、音量 0、fixture の同期歌詞付きの曲を再生、各 2 回）: 通常ウィンドウ＋歌詞タブ 18.4% / 20.1%、フルスクリーン（ウィンドウ内表示）9.6% / 10.2%、フルスクリーン（実ウィンドウ全画面）9.7% / 9.9%。通常ウィンドウは再生バーのビジュアライザーや曲一覧も動くぶん高く、フルスクリーンの追加負荷は +5 ポイントの上限に収まった（むしろ約 9 ポイント低い）。
