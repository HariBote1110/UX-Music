# 補足実験の事前仮説

## 目的／仮説

複数値 ARTIST が dhowden/tag で配列として復元できない場合、表示文字列 `歌手一 / 歌手二` を単一値で保存すると完全一致する、と予測する。1 形式でも不一致なら、その形式でこの回避策を棄却する。空配列で項目削除、nil 画像で表紙削除ができると予測し、削除後に値／画像が残れば棄却する。
ファイル名の拡張子を持たない一時コピーでも TagLib の内容判定で編集できると予測し、失敗なら一時コピーに元の拡張子を維持する。

## 環境

基本環境は `results/environment.txt`。ライブラリは protocol.md と同一。実コマンドは `python3 metadata_research/tools/supplement.py`。

## 手順

基礎実験後に各形式 6 回、先頭を除いた 5 回を比較。原本のコピーに単一の連名 ARTIST を保存、go-taglib・dhowden/tag・ffprobe で読む。その後 TITLE／COMPOSER と表紙を削除し、再読する。FS 到達試験は研究ディレクトリ内の離れた親フォルダ・相対パス・拡張子なしで実施する。

## 結果

実施前。`results/supplement.json` に記録する。

## 結論

採用／棄却済みの判断は補足実験後、roundtrip.md に記載。

## 次の一手／未検証

複数画像の一括削除は別問題。WriteImage(nil) は index 0 のみという API 契約も確認する。

## 番号マッピングの追加仮説（基礎実験後・補足実行前）

基礎実験で FLAC／Vorbis／Opus の TRACKNUMBER=3/12、DISCNUMBER=2/4 を dhowden/tag が 0 と読んだ。vorbis.go の Track／Disc は整数文字列と tracktotal／disctotal を別々に読む。従って TRACKNUMBER=3、TRACKTOTAL=12、DISCNUMBER=2、DISCTOTAL=4 にすると 3/12・2/4 を復元すると予測する。1 形式でも 5 回のうち不一致があればその形式の回避策を棄却する。`python3 metadata_research/tools/numbering.py` で既存試料のコピーに番号だけ変更する。

## 削除不具合の切り分け仮説（複合削除の結果確認後・分離実験前）

m4a の複合削除後に dhowden/tag が invalid encoding を返した。画像削除が空の covr atom を残すことが原因で、TITLE 又は COMPOSER 単独削除では失敗しないと予測する。各コピーで削除操作を 1 個に限定する。画像なしで同じエラー、又は画像単独削除で成功なら原因仮説を棄却。`python3 metadata_research/tools/deletion.py` を実行する。

## 実行後の参照

| 記録 | 結果 |
|---|---|
| 基礎・補足の実測 | [総合判定](go-taglib-verdict.md) と各結果ノートに集計済み |

結論: 事前の無条件互換仮説は棄却済み、制約付きの方式 A 採用。実行前の記述は上にそのまま残す。未検証事項は総合判定の末尾を参照。
