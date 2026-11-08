# P4-K6-M6：Mac の「情報を編集」を契約へ

返ってきた報告を、親がまとめた。

## コミット

54a6636a（test）、b08d347a（feat）、874a8f76（refactor：ContractJobWaiter を共通にした）。

## 変えたこと

- 読む：`getTrackMetadata` を使う。曲名とアルバム名は、ライブラリの Song から取る。
- アルバム：`albumTitle` で送る。albumId は送らない。
- 年：`releaseDate` で送る。年だけ変えたときは、month・day・precision を元のまま残す。消したときは clear を送る。曲ごとに日付が違うときは、同じ日付の曲ごとに分けて送る。
- 画像：`selectLocalFiles`（またはドロップのとき `grantDroppedFiles`）→ `importLocalFiles`（artwork）→ artworkId を set する。削除するときは clear を送る。
- 結果：Job の項目から、updated・libraryOnly・failed に分ける。
- タグを読み直す：`reloadTrackTags`。
- 旧の GetSongMetadata・UpdateSongMetadata・ReloadSongTagsFromFile を削除した。

## テスト

全体で 1005 件が通った。

## 振る舞いの変化

- 保存中の「n / N」の進捗が消えた。
- 「場所」の行と「Finder で表示」が消えた。契約からはパスが取れない。
- 画像を削除できるかどうかの判定（artworkRemovable）がなくなった。失敗したときは、Go が項目のエラーとして返す。
- 画像のプレビューは、ファイル名の表示になった。

## 実機で確かめること

- FLAC・MP3・M4A でアルバム名を変える。
- 年だけを変える。
- 画像を選ぶ・ドロップする・削除する。
- libraryOnly の曲。
- 一部が失敗したあと、もう一度保存する。
- タグを読み直す。保存したあと、一覧が新しくなること。
