# 同一ディレクトリの一時コピー・rename と開いた FD

## 目的／仮説

一時コピーの path API による編集・検証・rename ができ、開いた FD は旧内容を維持する。反証条件は protocol.md。

## 環境

- 実測ホスト: darwin/arm64、macOS 26.6.2 (25G83)、Go 1.25.5。CPU 製品名は取得していない。旧メモリ調査の M4／macOS 26.5.2 と同一環境とは仮定しない。
- go.senan.xyz/taglib v0.15.0（同梱 TagLib 2.1.1）、wazero v1.11.1-0.20260428013916-2bbd517b7633、x/sys v0.43.0。
- dhowden/tag v0.0.0-20240417053706-3d75831295e8（主 go.mod と一致）、ffmpeg／ffprobe 8.0.1。
- 環境変数・ツール情報は [environment.txt](../results/environment.txt)。基礎実験の全 argv／cwd は [commands.json](../results/commands.json)。各補足の正確な argv はリンク先 Python スクリプト内にある。

実行コマンド（リポジトリルート）:
```sh
python3 metadata_research/tools/run.py
python3 metadata_research/tools/supplement.py
```

## 手順

FLAC の原本を os.Open し、goroutine で Seek(0)→ReadAll を繰り返す。同じ親フォルダの別名コピーを編集・両 reader で検査し、os.Rename 後も 20 ms 読み続ける。正否は旧全バイトとの一致と新 open のバイト差で判定する。追加で異なる親、入れ子、日本語・空白、相対パス、拡張子なしを試す。各 6 回の先頭除外。

## 結果

| 条件 | 成功 回/回 | 旧 FD 読取ループ 回 中央値 (min–max) |
|---|---:|---:|
| 同一親の日本語・空白を含む一時コピー | 5/5 | 22 (22–23) |
| 別の親・相対パス・拡張子なし | 5/5 | 22 (22–23) |

全例で old_fd_unchanged=true、新バイトは異なり、タグの書込を確認。基礎の番号・Artist の reader 不一致は roundtrip.md に記載したため、これは「全項目が正しいと判定して差し替えた」テストではなく、FD と rename の機構実験。

ReadTags/WriteTags は filepath.Abs 後、対象親フォルダをその絶対パスに mount（taglib.go:404–418）。読み取りは WithReadOnlyDirMount、書込みは WithDirMount。固定の事前登録ディレクトリに限られず、ホストプロセスがアクセスできる指定対象の親が都度選ばれる。本実験は研究ディレクトリ内だけ。macOS sandbox／TCC／symlink 越境／外部 volume は未検証。

raw: [safe.json](../results/safe.json)、[fs.json](../results/fs.json)。

## 結論

**採用。** 同一ディレクトリのコピーと原本 FD の独立性を実測確認。macOS の FD を保った decoder に適する。

## 次の一手／未検証

本番では変更項目の厳密な検証を通してから rename。コピー時の permission／拡張属性維持、同一曲排他、fsync とクラッシュ整合性、失敗時 cleanup、symlink の方針も実装する。decoder が close/reopen する場合と OSStatus 等の再生挙動は実機確認。
