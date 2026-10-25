# 曲のメタデータ編集（第 4 弾 4-E Phase 1）

## Decision
- 設計は `markdown/metadata-edit-plan.md`、方式の検証は `metadata_research/notes/`。タグは go-taglib（TagLib の WebAssembly 版、wazero）で書く。ファイルが正本で、ライブラリをそれに合わせる。`id`・`path`・ファイルの場所は変えない。
- Go API: `UpdateSongMetadata`（変えた項目だけ。null＝そのまま、""＝消す）、`GetSongMetadata`（ライブラリの値とファイルのタグ・食い違い・ファイル情報・複数選択の mixed）、`ReloadSongTagsFromFile`。イベント `song-metadata-changed`／`song-metadata-progress`。曲に `metadataRevision`。
- 書き込みは一時コピー → go-taglib と dhowden/tag の両方で読み直して確認 → rename。ライブラリの保存に失敗したら元のファイルを戻す。CD 取り込み・ノーマライズ・MTP が書いている最中のパスは断る。
- 書き込み対象は mp3・FLAC・m4a（AAC／ALAC）・Ogg・Opus。WAV と YouTube はライブラリのみ（食い違いの判定も読み直しもしない）。リモート曲は編集不可。m4a のジャケット削除は未対応として断る。
- 番号: mp3／m4a は `3/12`、FLAC／Vorbis／Opus は TRACKTOTAL などを分ける。scanner の Song に composer・trackTotal・discTotal を追加。
- ライブラリ内のファイルは、再スキャン・取り込みでタグ由来の場所へコピーしない（アルバム名を変えると曲が 2 件になっていた）。
- go-taglib は最初の編集で初めて起動し、バッチの後に `debug.FreeOSMemory()`。常駐の増加は初回編集後 +6〜12 MiB（ユーザー了承済み）。
- ネイティブ画面: 曲・アルバムの右クリック、⌘I。「詳細」「ファイル」タブ、複数の値、変更の印、ジャケットのドロップ・選択・削除、部分失敗は曲ごとに表示して失敗分だけ再試行。

## Alternatives considered
- ffmpeg での remux、形式ごとの純 Go ライブラリ、TagLib の cgo 静的リンク（設計書 §3）。

## Constraints / Gotchas
- go-taglib は MIT ではなく LGPL-2.1（wasm に TagLib 2.1.1）。依存の wazero は Apache-2.0。ライセンス一覧に記載済み。
- 外部フォルダの原本のタグを書き換えてから取り込み直すと、別の曲として入ることがある（出どころを記録していないため）。
- ライブラリの `artwork` は `{full, thumbnail}` のオブジェクト。Swift のジャケット表示は `artworkId` を使う。
- 未確認: 実操作でのドロップ・右クリック・⌘I、再生中・シーク中の編集、長い実音源と大きな画像、同期先とスマホでの表示。
