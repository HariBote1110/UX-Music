# UX Music Native の常駐メモリ基準値（巡回シナリオ）

## 目的 / 仮説
ユーザー報告「使っていると 200MB を超える（目標 100MB）」の再現と内訳の確定。
仮説: 起動直後は小さく、画面を巡回するにつれて UI 側（SwiftUI のビュー構造・アートワークの展開画像・CoreAnimation）が積み上がる。Go 側は過去調査（go_memory_research/）で 28〜44MB と確定済みで、GOGC / GOMEMLIMIT の調整は棄却済み。

## 環境
- Apple M4 / 32GB / macOS 26.6.2
- ブランチ feature/native-mac-bridge の `9075aa93`（v1.0.0-Beta-92b）を別作業ツリーに切り出してビルド
- データ: 実ライブラリ（966 曲）のコピー。lyrics-sync-models・RemoteCache・rip_*.wav・WearCache・yt-dlp は除外
- 計測: `footprint <pid>`（phys_footprint）

## 手順
- Release・起動のみ: `tools/measure.sh <label>`（起動 30 秒後／60 秒後）
- Debug・巡回: `tools/measure-debug.sh <label> <app> <albums|songs>`。`--debug-window-size 1400x900 --debug-screen <画面> --debug-input-script tools/tour.txt`（1500pt ずつ 45000pt までスクロールし、先頭へ戻す）。巡回が終わった 5 秒後に計測する
- ユーザー実機（/Applications の Release、長時間使用後）は参考値

## 結果

| 条件 | footprint | 主な内訳（dirty） |
|---|---|---|
| ユーザー実機・長時間使用後（参考） | 277 MB | MALLOC_SMALL 111 / untagged 65 / CoreAnimation 45 / CG raster 39 |
| Release・起動 60 秒後 | 70 MB | untagged 28 / MALLOC_SMALL 28 / CoreAnimation 1.8 |
| Debug・アルバム一覧を巡回（2 回） | 205 / 206 MB | CoreAnimation 61 / CG raster 58 / MALLOC_SMALL 42 / untagged 34 |
| Debug・曲一覧を巡回（2 回） | 236 / 240 MB | MALLOC_SMALL 110 / untagged 71 / CoreAnimation 27 |

曲一覧巡回後の heap: 1,093,552 ノード・128MB。`AGSubgraph` 14,810 個・`SwiftUI.ViewList` 14,790 個・`ContextMenu` 修飾子 11,453 個 → 966 行ぶんのサブグラフが画面外でも残っている（1 行あたり約 15）。

## 結論
- 起動時点（70MB）は目標の範囲内。増えるのは巡回後の UI 側で、仮説は支持された。
- アルバム一覧: 展開済みのアートワーク（CG raster 58MB）とそのレイヤー（CoreAnimation 61MB）が主因。`ArtworkStore` の NSCache は `countLimit = 1500` だけでサイズ上限がなく、グリッドのジャケットは `minItemWidth * 1.4` pt → 2 倍で 480px を超えると 1200px 版（1 枚あたり約 5.7MB）を展開している。
- 曲一覧: LazyVStack が作った行を手放さず、SwiftUI のビュー構造が MALLOC で約 110MB。untagged（主に Go のヒープ）も 34 → 71MB に増えるため、行の描画に伴う Go 呼び出しのごみも疑わしい（未検証）。

## 次の一手 / 未検証事項
- 削減策は Codex（Sol high）に委譲し、毎回この 2 つのシナリオで計測する。
- untagged の増加が Go ヒープ由来かどうかは未確認（`runtime.MemStats` で確認する）。
