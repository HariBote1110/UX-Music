# P4-K5：normalise の契約追補（D003〜D007）

## 決めたこと

ユーザーの決定（2026-11-08）：ノーマライズ画面は、ライブラリ外のファイルも今までどおり扱う。

- **ドロップしたパスの grant**：`grantDroppedFiles` を足す（bridge・wails、local scope、`platform.gui`）。ホストがドロップで受けたパスを渡すと、Go が `selectLocalFiles` と同じ検査をして grant を発行する。応答は `FileSelection`（status は常に `selected`）。ライブラリへのドロップ取り込みも、この grant を `importLocalFiles` に渡せば契約経路に移れる。
- **入力**：`NormalisationCreate` に `grantIds` を足し、`trackIds` を必須から外す。どちらか一方だけを空でなく渡す。directory の grant は Go が再帰的に展開する。対象の拡張子は旧 `SelectFolderForNormalize` と同じ（mp3・flac・wav・m4a・ogg）で、ドットで始まる名前は飛ばし、パス順に並べる。
- **profile**：任意にする。省くと各ファイルは元の形式のまま書き出す。codec は旧 `pkg/normalize` と同じ（flac→flac、wav→pcm_s16le、mp3→libmp3lame `-q:a 2`、m4a/mp4→aac 256k、ogg は ffmpeg の既定）。添付画像も旧処理と同じく残す。`overwrite` で profile を渡したら `invalid_request`。`separate` で profile を省くと、旧処理と同じく m4a/mp4 は flac にする。
- **音割れ防止**：`preventClipping`（任意、既定 false）を足す。true で出力が可逆（flac・wav・alac、profile を省いたときは元が flac/wav）なら、gain を `min(gain, -truePeakDbtp)` に抑える。Mac の `clippingSafeGain` と同じ。
- **事前確認**：job の `previewNormalisation` を足す（body は `NormalisationCreate` と同じ）。項目ごとに、測った値・true peak・予定の gain・実際に使う gain・音割れするか・不可逆の再エンコードになるかを返す。画面は数値と警告をこの結果から出し、自分で計算しない（D003〜D007 を Go に移す）。
  - 「音割れする」は、可逆出力で `truePeak + gainDb > 0` のとき（Mac の `clips`）。
  - 「不可逆の再エンコード」は、`overwrite` で出力 codec が mp3・aac のとき。Mac は mp3 の上書きだけを警告していたが、aac も同じ損失があるので広げる。
- **測定の再利用**：測定値は、ファイルの sha256 と metric をキーにした新しい storage collection に置く。preview・analyse・normalise の三つがこれを読み書きする。目標値を変えて preview をやり直しても、ffmpeg を走らせずにすぐ返る。
- **項目の結果**：`NormalisationItemResult` の `trackId` を任意にし、`grantId`・`sourcePath`・`outputPath` を足す。`trackId` か `grantId` のどちらか一方を必ず持つ。
- **フォルダ構成を保つ**：grant の項目は、全項目に共通する親フォルダを基準にする（Mac の `NormalizeBasePath.common` と同じ）。ライブラリの曲は今までどおりライブラリの root を基準にする。

## 実装の単位（Haiku、一回に一項目）

1. K5-1：`grantDroppedFiles`
2. K5-2：`normaliseAudio` の grant 入力・profile 省略・`preventClipping`・項目の結果
3. K5-3：`previewNormalisation` と測定の再利用
4. Mac・Wails を契約経路に移す（`NormalizeStartJob` などの旧経路を外す）

## 見送ったこと

- 上書きした grant のファイルがライブラリの曲でもあるとき、その Track の asset は更新しない。次のライブラリ走査で拾われる。
