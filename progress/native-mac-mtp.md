# ネイティブ Mac 版 MTP デバイス転送（第 4 弾 4-D）

## Decision
- 配置は Web と同じ: 再生バー右の 📱 ボタン＋ポップアップ（デバイス名・容量バー・ストレージを参照・キューを転送・デバイスを取り外す）、サイドバーの「デバイス」→「MTPデバイス」（転送画面＋未転送の検出）、ストレージブラウザ（MTPWalk・パンくず・戻る/進む・ダウンロード・確認付き削除）。どれも接続中だけ出す。起動時は `GetMTPDevices` で状態を復元（Web の `MTPGetStatus` は Go に存在しない死んだ呼び出し）。
- 転送先は Web と同じ `/Music/{artist}/{album}/`（`\/:*?"<>|` を `_`）。リモート（UX Sync）曲はパスがないので転送対象と未転送検出から除く（Go 側でも除外）。
- 進捗は `mtp-upload-progress`／`mtp-download-progress` を表示（Web は DOM があるのに未配線）。「すべて転送」も Web では隠れたままなので見える形で出した。転送後は自動で再検出する。
- 「キューを転送」は再生キューのローカル曲だけを対象にして転送画面を開く（Web は画面を開くだけ）。
- Go: `MTPUploadFilesWithStructure` は入力を検証して panic しない（`errors` 最大 20 件を返す）。新設 `MTPEject()`: 転送中は拒否、成功で `mtp-device-disconnected`、抜き差しするまで自動再接続と転送を止める（hotplug は離脱イベント、ポーリングは接続失敗 1 回で解除）。
- ダウンロード先は NSOpenPanel で選ぶ（`SelectMTPDownloadFolder` は Wails のダイアログで、ネイティブでは ctx がない）。

## Alternatives considered
- `MTPDispose` を取り外しに使う: モニターがすぐ再接続するので不採用。

## Constraints / Gotchas
- libusb は third_party に同梱して静的リンク済み。Homebrew は不要（計画書の「libusb（Homebrew）」は古い記述）。
- フォルダを含むダウンロードは事前にファイル数が分からず、進捗は不定表示。
- 目視確認は DEBUG の `--debug-mtp`（Swift のストアに偽デバイスを入れる。Go には触れない）。実機での転送・取り外しは未確認。
