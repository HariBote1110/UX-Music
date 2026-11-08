# P4-K6-M7：Mac の YouTube の追加・取り込みと For You を契約へ

返ってきた報告を、親がまとめた。

## コミット

d6d9a037（test）、a0df63cd（test）、a15df5ae（feat。旧 channel の削除もこのコミットに含む）。

## 変えたこと

- YouTube の追加：`resolveYouTube`（URL だけを送る）→ job を待つ → `registerYouTube`（resolutionJobId）。
  - 字幕を選ぶ UI は消した。
  - すでにある曲を追加すると、「既にライブラリにあります」と出す。
- プレイリストの取り込み：`importYouTubePlaylist` の結果から、件数・スキップの理由・playlistId を読む。トーストに「プレイリストを開く」を付けた。
- For You：
  - `listPlaylistRecommendations` を、Go が返す順のまま並べる。表題と説明も Go のものを使う。
  - 再生するときは、`replaceQueue` に QueueSource の `recommendation` を渡す。id と、revision として selectionVersion を付ける。
- 旧 channel を消した：GetYouTubeInfo・AddYouTubeLink・ImportYouTubePlaylist・GetSituationPlaylists。
- 読み直しの合図から外した event：`scan-complete`・`playlists-updated`・`song-metadata-changed`。
- まだ旧経路に残っているもの：アルバムの画像の変更（`SelectAndChangeAlbumArtwork`）と、その event（`artwork-changed`）。

## テスト

全体で 1000 件が通った。古いテストを消したので、前回より数が減っている。

## 実機で確かめること

- YouTube の追加。新しい曲と、すでにある曲の両方。
- 一部が取り込めないプレイリストを取り込む。
- For You の表題と再生。
- プレイリストを消した・作ったあと、シャッフルの表示が新しくなること。
