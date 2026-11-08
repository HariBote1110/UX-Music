# P4-K6-M8：Mac のアルバムの画像の変更を契約へ

返ってきた報告を、親がまとめた。

## コミット

f09ec8ff（test）、640d7e14（feat）、ff270017・4862299c（refactor）。

## 変えたこと

- 画像の変更は次の順に呼ぶ。revision が衝突したら、一度読み直して送り直す。
  1. `selectLocalFiles`（artwork）
  2. `importLocalFiles`（artwork）
  3. `getAlbum`
  4. `setAlbumArtwork`
- 成功したら、元の画像を ArtworkStore から外し、ライブラリを読み直す。
- 画像を取り込んで完了を待つ処理は、`ContractJobWaiter` にまとめた。M6 と同じものを使う。
- 旧 SelectAndChangeAlbumArtwork と、`artwork-changed` の合図を消した。カタログからも、使われていない 18 項目を消した。
- `load-library` は残す。旧 Sync とキューの開始が、まだこの event を出す。

## テスト

全体で 1007 件が通った。

## 実機で確かめること

- 画像を変更する。
- 途中で取り消す。
- 取り込みに失敗する。
- M6 の画像の差し替え。
