# 削減 2 回目: ウィンドウ復元スナップショットの停止・アートワーク予算・修飾子の軽量化

## 目的 / 仮説
1 回目の後に残った分（MALLOC_LARGE 19MB のウィンドウ画像、CG raster＋CoreAnimation 約 29MB、`.help()` などの修飾子）を削れば、両方の巡回で 100MB 以下になる。

## 環境
baseline-footprint.md と同じ。修正後は `5239d15a`。

## 手順
`tools/measure-debug.sh`（終了は AppleScript による正常終了に変更）。Release は `tools/measure.sh`。修正前の Release は `9075aa93` を切り出した作業ツリーでビルドし、交互に計測した。

## 結果

| 条件 | アルバム巡回 | 曲巡回 |
|---|---|---|
| 修正前 | 206 MB | 219 MB |
| 1 回目後 | 110〜135 MB | 93〜117 MB |
| 2 回目後（2 回ずつ） | 101 / 97 MB | 93 / 93 MB |
| 2 回目後・SIGTERM 直後の起動 | 100 MB（MALLOC_LARGE なし） | — |

| Release・起動 60 秒後（交互計測） | 1 回目 | 2 回目 |
|---|---|---|
| 修正前 | 97 MB | 98 MB |
| 修正後 | 79 MB | 78 MB |

2 回目後のアルバム巡回の内訳: MALLOC_SMALL 41〜42 / untagged 30〜33 / CoreAnimation 8.5 / CG raster 7.4。

## 結論
- 目標（巡回後 100MB）はほぼ達成（Debug ビルドでの値。Release はこれより小さい見込みだが、巡回スクリプトが Debug 専用のため未計測）。
- **棄却**: `isRestorable = false` ＋ `NSQuitAlwaysKeepsWindows = false`。次回起動でウィンドウが開かなくなる。`disableSnapshotRestoration()` だけで 19MB は消える。
- 残りの下限の目安: Go ランタイム約 30MB（過去調査で削減策は棄却済み）＋ フレームワークと SwiftUI の土台 約 40MB ＋ 表示中の画像 約 16MB。

## 次の一手 / 未検証事項
- Release ビルドでの長時間使用後の値（ユーザー実機の 277MB 相当）は未計測。実機で確認してもらう。
