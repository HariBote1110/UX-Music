# P4-K6-M2b：Mac の artwork を契約（resolveMedia → uxm_read_media）へ

返ってきた報告を、親がまとめた。

## コミット

2738e762（test）、0d34fd19（feat）、f47ba42b（refactor：GetArtworkFilePath を削除）。

## 変えたこと

- `ContractArtworkBackend` を置いた。流れは次のとおり。
  - `resolveMedia`（ArtworkRef、artwork）で lease を受け取る。lease は `MediaLease.url` の `lease` クエリから取り出す。
  - `uxm_read_media` で bytes を読む。呼び出しは `Task.detached` で行う。
- `not_found`・`unavailable` は placeholder にする。キャッシュはしない。
- それ以外の失敗は投げる。次に表示するときに、もう一度試す。
- `NativeBuffer.reply` と `NativeMediaReader` を足した。バッファが足りないときは、一度だけやり直す。
- `LegacyArtworkBackend` を削除した。Mac に `LEGACY(P4-K6-*)` の印は一つも残っていない（sync の M5 を除く）。

## テスト

全体で 995 件が通った。

## 実機で確かめること

- 一覧・曲・再生中の画面に artwork が出ること。スクロールして戻ったときも出ること。
- 初めて表示するときの待ち時間。往復が一回増えた。
- artwork がない曲は placeholder になること。
- core が起動する前に artwork を求めても、落ちないこと。
