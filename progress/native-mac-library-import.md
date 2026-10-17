# ネイティブ Mac 版 ライブラリ追加の入口（第 4 弾 4-A）

## Decision
- ライブラリのポップアップは Web と同じ並びで、ネイティブで動くものだけを出す（ネットワークフォルダ／YouTube リンク／YouTube プレイリスト／ライブラリ場所設定）。ノーマライズと CD はそれぞれの移植まで出さない。
- ネットワークフォルダ: macOS に UNC パスはないので、入力欄の例は `/Volumes/共有名/フォルダ` にし、「選択…」でフォルダ選択パネルも使えるようにした。存在しないパスは `ScanLibrary` を呼ぶ前に弾く。
- YouTube はネイティブでは公式 embed 再生のみ（2026-10-17 ユーザー決定）。単体リンクは `AddYouTubeLink` に `"registrationMode": "embed"` を付けて送り、保存設定が download でもダウンロードしない。設定画面からストリーミング／ダウンロードの選択肢と YouTube カテゴリを外した（保存値は変えない。Wails 版と設定を共有しているため）。
- YouTube プレイリストの取り込みは Go に新設した `ImportYouTubePlaylist({"url"})`（`server/app_youtube_playlist.go`）。kkdai の `GetPlaylistContext` で曲目のメタデータだけを読み、各曲を embed 用の曲として登録し、YouTube のプレイリスト名で UX Music のプレイリストを作る（既存なら追記・重複なし）。進捗は `youtube-playlist-import-progress`、終了時に `scan-complete`（1 回）・`playlists-updated`・`show-notification`。同時実行は Go がエラーで拒否する。

## Alternatives considered
- Electron 版の取り込み（ytpl＋ytdl で各動画をダウンロード）をそのまま移す: グレーな取得とダウンロードに依存するため不採用。
- 単体リンクの登録モードをネイティブ側で設定値を書き換えて強制する: Wails 版と設定を共有しているので、Wails 版の挙動まで変わる。呼び出しごとの指定にした。

## Constraints / Gotchas
- Swift 側は `show-notification` をこの段で初めて購読した。プレイリスト取り込み中は、進捗表示と最終サマリーが Go の通知で上書きされないよう抑えている。
- `ScanLibrary` は曲をライブラリフォルダへコピーする。検証では作業用ライブラリ（`scratchpad/fixture-data`）の場所が scratchpad 内であることを確かめてから実行した。
- 実際の取り込みは 6 曲で 1 秒未満で終わるため、進捗表示は DEBUG の偽イベント（`call fake-import`）で確認した。
- Go の保存はライブラリとプレイリストで別処理なので、プレイリスト側の保存に失敗するとライブラリだけ更新される可能性がある（既存仕様のまま）。
