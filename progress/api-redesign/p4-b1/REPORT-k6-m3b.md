# P4-K6-M3b：Mac のプレイリスト・アルバムの曲順・既定のシャッフルを契約へ

担当者は報告ファイルを書けなかった（書き込みを拒まれた）。返ってきた報告を、親がまとめた。

## コミット

547263d3（test）、d4365707（feat）、ef6afa7a（refactor：旧 channel と path を使う payload を削除）。

## 移したもの

- プレイリストの作成・名前変更・削除：`createPlaylist`・`updatePlaylist`・`deletePlaylist`。どれも id と revision で送る。
- 曲を追加：`addPlaylistEntries`（inlineTrackIds）。アルバムを追加：CollectionRef（album）。
  - 追加した件数は、前後の `entryCount` の差から出す。
- アルバムの曲順：`setAlbumTrackOrder`。revision は `getAlbum` から取る。保存したあと、ライブラリを明示的に読み直す。
- 既定のシャッフル：`get`・`setCollectionPreferences`。鍵は collection id。未設定は inherit に当たる。

revision が衝突したとき：
- 名前変更・追加・削除は、一度だけ読み直して送り直す。
- 曲順とシャッフルは送り直さず、エラーを出す。

## テスト

全体で 966 件が通った。

## 確かめていない前提

- 項目がまだない collection に `setCollectionPreferences` で書くとき、expectedRevision に page の revision を使っている。初めて設定するときに通るかは、実機で確かめる。
- `playlists-updated` の event は、M7 まで読み直しの合図として残す。YouTube の取り込みがまだ旧経路なので。

## 実機で確かめること

- 同名のプレイリスト 2 件を、それぞれ名前変更・削除する。
- プレイリストに追加したときの件数のトースト。重複したとき。
- アルバムを追加する。
- 曲順を保存する。
- シャッフルの設定が再起動後も残る。未設定に戻せる。
- ⌘V で貼り付ける。
- 変換した旧のシャッフル設定。
