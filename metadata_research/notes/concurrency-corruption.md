# 並行呼出しと破損ファイル

## 目的／仮説

別ファイル並行処理が混線せず、破損入力は有限時間でエラーとなる。

## 環境

- 実測ホスト: darwin/arm64、macOS 26.6.2 (25G83)、Go 1.25.5。CPU 製品名は取得していない。旧メモリ調査の M4／macOS 26.5.2 と同一環境とは仮定しない。
- go.senan.xyz/taglib v0.15.0（同梱 TagLib 2.1.1）、wazero v1.11.1-0.20260428013916-2bbd517b7633、x/sys v0.43.0。
- dhowden/tag v0.0.0-20240417053706-3d75831295e8（主 go.mod と一致）、ffmpeg／ffprobe 8.0.1。
- 環境変数・ツール情報は [environment.txt](../results/environment.txt)。基礎実験の全 argv／cwd は [commands.json](../results/commands.json)。各補足の正確な argv はリンク先 Python スクリプト内にある。

実行コマンド（リポジトリルート）:
```sh
python3 metadata_research/tools/run.py
```

## 手順

既存 TestConcurrent（taglib_test.go:225–247）は 250 goroutine の ReadTags のみと確認。研究プローブは 8 goroutine、各別 FLAC に 10 回 WriteTags＋ReadTags、個別の日本語文字列を比較。6 回の先頭除外、別途 go build -race。破損は各拡張子で 32 byte 切断・garbage 256 byte・空ファイルを作り、各 6 回。1 subprocess 30 秒 timeout。ReadTags→WriteTags→ReadImage→WriteImage→ReadProperties の順であり後段は書込後の状態。

## 結果

| 対象 | 結果 | 単位 |
|---|---|---|
| 別ファイル 8 並行、160 API call／回 | 5/5、失敗 0–0 | 回、件 |
| 同条件 race detector | 検出 0、160 call | 件、call |
| 全 7 形式×3 破損条件 | panic／timeout 0/105 | 件／試行（先頭除外） |
| FLAC／m4a／Vorbis／Opus の破損 | ReadTags=invalid file、WriteTags/WriteImage=can't save file | 各条件 5/5 |
| MP3／WAV の破損 | ReadTags と書込みが成功扱い、音声 properties は 0 等 | 各条件 5/5 |
| ReadImage／ReadProperties の破損扱い | nil error になる（空画像・ゼロ properties を許す） | 各条件 5/5 |

raw: [concurrent.json](../results/concurrent.json)、[race.json](../results/race.json)、[corrupt.json](../results/corrupt.json)。race detector 1 回は補助診断、並列正否の主集計は 5 回。

## 結論

**別ファイル並行の採用可。ただし Phase 1 は直列。破損が必ずエラーになる仮説は棄却済み。** API 成功を音声の正常性の証拠にしない。

## 次の一手／未検証

ReadProperties の duration／sample rate／channels と入力の既存音声を確かめる。panic recover を境界に置く。Context／deadline API がなく、goroutine select の timeout だけでは WASM 実行を停止できない。研究では親 subprocess を kill できる timeout guard を使用。任意破損への強制停止保証が必要なら worker process。共有ファイル同時書込・全破損入力に安全という保証はしていない。
