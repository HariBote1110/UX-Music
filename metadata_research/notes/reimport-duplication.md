# タグ変更後の再スキャン・外部再取り込みによる重複

## 目的／仮説

同じ path を保てば重複しないという計画上の仮説をコードと独立実験で検証。

## 環境

- 実測ホスト: darwin/arm64、macOS 26.6.2 (25G83)、Go 1.25.5。CPU 製品名は取得していない。旧メモリ調査の M4／macOS 26.5.2 と同一環境とは仮定しない。
- go.senan.xyz/taglib v0.15.0（同梱 TagLib 2.1.1）、wazero v1.11.1-0.20260428013916-2bbd517b7633、x/sys v0.43.0。
- dhowden/tag v0.0.0-20240417053706-3d75831295e8（主 go.mod と一致）、ffmpeg／ffprobe 8.0.1。
- 環境変数・ツール情報は [environment.txt](../results/environment.txt)。基礎実験の全 argv／cwd は [commands.json](../results/commands.json)。各補足の正確な argv はリンク先 Python スクリプト内にある。

実行コマンド（リポジトリルート）:
```sh
python3 metadata_research/tools/duplication.py
```

## 手順

server は編集せず importSongsToLibrary・sort helpers・mergeScannedSong と ScanLibrary の merge loop を抜き出して独立 CLI 化。scanner.Song をローカル型、UUID を連番へ置換し、SamePath は原実装と同じ Abs/Clean 比較。走査／store／event は模擬、FLAC の書込と dhowden/tag の読込・コピーは実行する。各ケースを新フォルダで 6 回、先頭除外。ソース SHA-256 を raw に記録。

## 結果

| 入力条件 | 最終エントリ数 中央値 (min–max)、件 | 追加数 件 | 正否 回/回 |
|---|---:|---:|---:|
| library 内で TITLE 変更後の再スキャン | 1 (1–1) | 0 | 5/5 |
| library 内で ALBUM 変更後の再スキャン | 2 (2–2) | 1 | 5/5 |
| library 内で ALBUMARTIST 変更後の再スキャン | 2 (2–2) | 1 | 5/5 |
| 外部原本は未変更、library 内 ALBUM のみ変更して原本を再取込 | 1 (1–1) | 0 | 5/5 |
| 外部原本の ALBUM も新値に変えて再取込 | 2 (2–2) | 1 | 5/5 |

全例で最初の行の ID は保持。外部未変更の再取込で既存の新しい album が古値に戻らないことも確認。

根拠（現行 server/app_scanner.go）:
- **38–39 行**: library をスキャンした場合も importSongsToLibrary を通す。
- **139–154 行**: AlbumArtist（空なら Artist）、Album、basename から destination を再計算。
- **161–174 行**: 元ファイルと destination が違い、destination がなければコピー。新しい path にする。
- **175 行**: import ごとに UUID を新規発行。
- **43–64 行**: merge の重複判定は import 後 path の完全一致のみ。
- **293–339 行**: mergeScannedSong は通常の既存タグを上書きせず、ID も空等でなければ維持。
- internal/scanner/scanner.go:129–131 は走査直後の ID を path にするが import で再発行される。

[原データ](../results/duplication.json)。production の統合テストではなく、関数を抜き出した境界実験。

## 結論

**「path を固定すれば library 再スキャンでも重複しない」は棄却済み。** 外部未変更の再取込は現状の元フォルダ構成のままなら重複しないが、library 再スキャン又は外部のタグ変更で再コピーされる。

## 次の一手／未検証

Phase 1 前提として library 配下の既存ファイルを import で移動・コピーしない経路と、元 ID/path の維持を用意する。外部源のタグ変更にも一般に対応するなら source provenance／内容同一性の照合が別途必要。タイトルだけ変えた外部 source は basename 不変なので別名コピーにはならない。
