# 製品ラインの整理：Wails は維持、Native は凍結、Next が主流（2026-11-24）

UX Music には3つの製品ラインがある。混同しやすいので、系譜と現在のステータスをここに固定する。

## ライン定義

| ライン | アプリ | バンドル ID | ソースとビルド | データフォルダ | 対象 | ステータス |
|---|---|---|---|---|---|---|
| Wails | `UX-Music.app` | `com.wails.UX-Music`（v1.0.0） | リポジトリ直下の Go + Wails（`wails.json`）+ `src/renderer` の Web UI | `ux-music` | Windows / macOS | **維持** |
| Native | `UX Music Native.app` | `com.uxlabs.uxMusicMac` | `UX-Music-Mac`（SwiftUI）+ Go コア。`project.yml` の既定値そのままの形態 | `ux-music`（Wails と共有） | macOS | **凍結** |
| Next | `UX Music Next.app` | `com.uxlabs.uxMusicNext` | Native と同じ `UX-Music-Mac` ソースを、`scripts/install-native-next.sh` が製品名・バンドル ID・データフォルダ名を上書きしてビルド | `ux-music-next` | macOS | **主流** |

- Native と Next は同一ソースの別形態で、CFBundleShortVersionString はどちらにも無い。見分けはバンドル ID とデータフォルダで行う。
- 系譜: Electron（旧、技術仕様は `markdown/archive/`）→ Wails → Native（新 API + ネイティブ macOS UI）→ Next（2026-11-12 に試用として分離、`native-mac-next-trial-app.md`）。

## 構造の軸

系譜（世代交代の軸）とは別に、構造としては、Go の共通コアが1つ、その上に殻が2つ乗る — Windows 殻＝Wails、Mac 殻＝ネイティブ。Native と Next は別ラインではなく Mac 殻の2形態で、Native が旧形態（凍結）、Next が現行形態。コアは Next の所有物ではなく、両殻が共有する土台。

## Decision

- 2026-11-24 ユーザー決定: **Next を今後のメインストリームとする。** 新規開発・修正・ビルドはすべて Next を対象に行う。
- **Native は Next に置き換える形で凍結する。** Native を対象とした新規開発と、製品としてのビルド・インストールは行わない。ソースとブランチは削除しない（同じソースが Next として出荷されるため）。`/Applications` の既存の Native アプリもそのまま残す。
- **Wails は Windows 対応のためにしばらく残す。** macOS の主流は Next に移ったが、ライン自体は維持し、削除も凍結もしない。
- **運用ルール（2026-11-24 追加）: Wails は Mac 向けではなく Windows 向けのラインである。** 明確に Wails 側へ手をつける指示がない限り、作業対象は Next 側（Next をビルドする `UX-Music-Mac` ソース）とする。修正バッチなどの計画で Wails 側（Go/Wails アプリ本体）に触れる項目がある場合は、Wails 側の項目として区別して示すこと。

## Constraints / Gotchas

- `UX-Music-Mac/project.yml` の既定値（`PRODUCT_NAME: UX Music Native`、`com.uxlabs.uxMusicMac`）は Next のビルドが上書きする前提の土台なので、凍結にあたっても変更しない。凍結の印は project.yml 冒頭のコメントと本記録。
- 検証用スクリプト（`scripts/verify-native-mac.sh`、`scripts/trial-native-mac.sh`）が Native 形態を生成するのは、共有ソースの動作確認のためであり、Native ラインの開発・配布ではない。
- Next のデータ（`ux-music-next`）は 2026-11-12 に `ux-music` から複製して以来、独立に変化している。Native／Wails のデータと混ぜない（`native-mac-next-trial-app.md` の注意点は引き続き有効）。
