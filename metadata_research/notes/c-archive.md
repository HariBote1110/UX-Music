# darwin arm64 c-archive と C main

## 目的／仮説

TagLib を含む c-archive が現行 frameworks でリンク・実行できる。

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

CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 go build -buildmode=c-archive -o tools/bin/libprobe.a .（cwd=metadata_research/tools、正確な絶対 argv は commands.json）。cc -arch arm64 で cmain.c.txt をコンパイル、生成 header と archive をリンク。project.yml の CoreAudio/CoreFoundation/Foundation/AppKit/MediaPlayer/AudioToolbox/AudioUnit/CoreServices/IOKit/Security と -lresolv を付与。C→export Probe→ReadTags を 6 回、先頭除外。

## 結果

| 対象 | 結果 | 単位 |
|---|---|---|
| c-archive build | 成功 | 1 build |
| archive サイズ | 16,377,960 | byte |
| C main link | 成功、追加 linker 指定不要 | 1 link |
| C main 実行 | Probe=0、5/5（範囲 0–0） | 戻り値 |

[原データ](../results/c-archive.json)。研究用 main.go の mach RSS helper も cgo を使うが TagLib 自体は cgo 不要。tiny C main はアプリではなく独立 CLI。

## 結論

**採用。** この依存だけを導入する c-archive 上のリンク障害は再現しなかった。

## 次の一手／未検証

実アプリ全体の ABI／署名／配布・macOS 14.2 deployment target・Windows は未検証。本実験の既定 deployment target と scripts/build-uxcore.sh の -mmacosx-version-min=14.2 を同一視しない。
