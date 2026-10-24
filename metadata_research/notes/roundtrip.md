# 形式別タグ・画像往復と既存タグ保持

## 目的／仮説

事前仮説は protocol.md と supplement-protocol.md。全形式で現行 reader と一致する、という無条件の仮説を検証する。

## 環境

- 実測ホスト: darwin/arm64、macOS 26.6.2 (25G83)、Go 1.25.5。CPU 製品名は取得していない。旧メモリ調査の M4／macOS 26.5.2 と同一環境とは仮定しない。
- go.senan.xyz/taglib v0.15.0（同梱 TagLib 2.1.1）、wazero v1.11.1-0.20260428013916-2bbd517b7633、x/sys v0.43.0。
- dhowden/tag v0.0.0-20240417053706-3d75831295e8（主 go.mod と一致）、ffmpeg／ffprobe 8.0.1。
- 環境変数・ツール情報は [environment.txt](../results/environment.txt)。基礎実験の全 argv／cwd は [commands.json](../results/commands.json)。各補足の正確な argv はリンク先 Python スクリプト内にある。

実行コマンド（リポジトリルート）:
```sh
python3 metadata_research/tools/run.py
python3 metadata_research/tools/supplement.py
python3 metadata_research/tools/numbering.py
python3 metadata_research/tools/deletion.py
```

## 手順

48000 Hz・mono・0.4 秒の正弦波を ffmpeg で生成。各形式 6 回、先頭除外。別コピーで補足条件だけを変更する。音声 MD5 は `ffmpeg -v error -i <path> -map 0:a:0 -f md5 -` の書込み前後。これはデコード PCM の一致でありコンテナ全体の一致ではない。

## 結果

| 形式 | 曲名 | Artist 複数値 | Album | AlbumArtist | 年 | Genre | Track n/total | Disc n/total | Composer | 表紙 |
|---|---|---|---|---|---|---|---|---|---|---|
| mp3 | ○ | × | ○ | ○ | ○ | ○ | ○ | ○ | ○ | ○ |
| flac | ○ | × | ○ | ○ | ○ | ○ | × (0/0) | × (0/0) | ○ | ○ |
| aac | ○ | × | ○ | ○ | ○ | ○ | ○ | ○ | ○ | ○ |
| alac | ○ | × | ○ | ○ | ○ | ○ | ○ | ○ | ○ | ○ |
| vorbis | ○ | × | ○ | ○ | ○ | ○ | × (0/0) | × (0/0) | ○ | ○ |
| opus | ○ | × | ○ | ○ | ○ | ○ | × (0/0) | × (0/0) | ○ | ○ |
| wav | × | × | × | × | × | × | × | × | × | × |

| 形式 | 既存タグ保持 回/回 | デコード MD5 一致 回/回 | 表紙 go-taglib byte | 表紙 dhowden/tag byte |
|---|---:|---:|---:|---:|
| mp3 | 5/5 | 5/5 | 121 | 121 |
| flac | 5/5 | 5/5 | 121 | 121 |
| aac | 5/5 | 5/5 | 121 | 121 |
| alac | 5/5 | 5/5 | 121 | 121 |
| vorbis | 5/5 | 5/5 | 121 | 121 |
| opus | 5/5 | 5/5 | 121 | 121 |
| wav | 5/5 | 5/5 | 121 | 読取不可 |

○／× は基礎実験の入力との完全一致。年は DATE=2024、Track=3/12、Disc=2/4、Artist は配列「歌手一」「歌手二」。各セル 5 回とも同一（ばらつき 0 回）。他の文字列は tagged.go の fields に固定した日本語。画像は 32×32 px PNG、121 byte、go-taglib と dhowden/tag の画像 SHA-256 も一致（WAV を除く）。

- go-taglib 自身は 7 形式すべてで全入力配列を完全に復元した。
- dhowden/tag の Artist は MP3 で `歌手一歌手二`、FLAC／Vorbis／Opus で `歌手二`、m4a で 2 番目の data atom のバイナリまで文字列に混入した。
- ffprobe は全形式でその他の文字列・年・3/12・2/4 と既存カスタムタグを取得。Artist は MP3／m4a／WAV で先頭値のみ、FLAC／Vorbis／Opus で `歌手一;歌手二`。表紙ストリームも確認（詳細 raw JSON）。
- 既存タグは先に WriteTags(opts=0) で REPLAYGAIN_TRACK_GAIN と UX_CUSTOM を追加してから編集した。MP3 の raw で ID3 TXXX、m4a の raw とバイト列で `----/mean=com.apple.iTunes/name=UX_CUSTOM` を確認。任意の未知フレーム全部の保持を証明したわけではない。

| 補足条件 | 成功 回/回 | 結果 |
|---|---:|---|
| 連名を ARTIST 単一値 `歌手一 / 歌手二` に保存 | 各 5/5（WAV 除く） | dhowden/tag で完全一致 |
| FLAC／Vorbis／Opus の番号を整数、総数を TRACKTOTAL／DISCTOTAL に分離 | 各 5/5 | 3/12、2/4 を正しく取得 |
| TITLE 単独削除 | 各 5/5（WAV 除く） | 空文字で取得 |
| COMPOSER 単独削除 | ファイル上は全形式 5/5 | Vorbis 系 Composer() は Artist へフォールバック |
| 表紙単独削除 | ファイル上は全形式 5/5 | m4a は dhowden/tag 全体が読取エラー（各 5/5） |

画像削除と項目削除を同時にした最初の補足に続き、削除操作を 1 個ずつ分離した。m4a のエラーは表紙単独削除で再現、TITLE／COMPOSER 単独削除では発生しない。`invalid encoding: expected at least 8 bytes, got 0`。原因候補は空 covr atom と dhowden/tag の扱いであり、atom を修正する実装実験はしていない。

原データ: [roundtrip.json](../results/roundtrip.json)、[supplement.json](../results/supplement.json)、[numbers.json](../results/numbers.json)、[deletion.json](../results/deletion.json)。


## 結論

**制約付き採用。** MP3、FLAC、m4a AAC／ALAC、Ogg Vorbis、Opus はマッピングを合わせればタグ書込可能。WAV のファイル編集は棄却済み、ライブラリのみ。配列 Artist の scanner 完全互換という仮説、m4a の無制限な画像削除、Composer() だけによる空値確認は棄却済み。

## 次の一手／未検証

Phase 1 では単一値の連名、Vorbis 系の分離番号、go-taglib/raw による削除検証を必須にする。m4a 画像削除は reader 対応を検証するまで failed として原本を維持。複数表紙の全消去は ReadProperties().Images で枚数確認後、末尾 index から削除する別テストが必要。ReadImage/WriteImage(nil) は先頭 1 枚のみ。大画像・長時間音源・既存の実ファイル群は未検証。
