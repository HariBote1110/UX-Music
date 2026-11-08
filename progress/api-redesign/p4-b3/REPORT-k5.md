# P4-B3 K5 報告：Wails のノーマライズ画面を契約経路へ移す

（Haiku の作業者が書けなかったため、親が報告の本文から書き起こした。）

## 変えたこと

- 追加：`src/renderer/js/features/normalize-controller.ts`。状態・preview・適用・job の追跡・キャンセルを持つ。
- 書き換え：`normalize-view.ts`・`normalize-view-html.ts` は controller の snapshot を描くだけにした。gain・音割れ・基準フォルダの計算は消した。解析ボタン・行の選択・全選択はなくし、キャンセルを足した。
- 削除：`normalize-lookup.ts` とそのテスト、`env-setup.ts` の旧チャンネル、解析ボタンの CSS。
- 使う操作：previewNormalisation・normaliseAudio・getJob・listJobItems・cancelJob・selectLocalFiles・grantDroppedFiles・listTracks・getDependencies、event の topic `jobs`。

## コミット

- 43d5a881 test：契約経路のノーマライズの受入テスト
- e7615082 feat：normalize-controller.ts（テストの誤った期待を一件直した）
- b9fea6fa feat：画面を controller に移し、旧 Wails 呼び出しを外した
- bf2f220f refactor：旧チャンネル・normalize-lookup・不要 CSS を削除

## テスト

- `npx vitest run js/features/normalize`：2 ファイル 13 件成功
- `npx vitest run`：65 ファイル 563 件成功
- `npx tsc --noEmit`：既知の `wailsjs/go/models.ts(776,15)` だけ

## 動きの変化

- 入力が変わるたびに preview を流す。古い preview の結果は捨てる。目標値のスライダーは離したときに preview する。
- 音割れと再エンコードの確認は preview の `clips`・`reencodesLossy` で出す。音割れの確認を受け入れると `preventClipping` を立てて preview し直してから適用する。
- フォルダから来た行を外すと、そのフォルダの grant ごと外れる（画面に書いてある）。
- 「ライブラリから読み込む」は「ライブラリから追加」になり、trackIds を送る。合計 5000 件を超えると適用できない。
- profile は送らない（各ファイルは元の形式のまま）。
- 進捗は項目ごとに進む（`jobs.progress` に normalise の payload がないため）。

## 残り

- Wails のドロップは `js/core/init-listeners.ts` の `processDroppedPaths` がライブラリ走査に送っており、この画面に届かない。ノーマライズ画面の表示中は `offerDroppedNormalizePaths(paths)` に渡す配線が要る。
- `js/core/ipc.ts` の `loudness-analysis-result` の受け手は送り手がなくなった。

## 実機で確かめること

ファイル追加・フォルダ追加・ライブラリから追加・ドロップ（配線のあと）・目標値の変更（すぐ返るか）・音割れの注意と確認・上書き＋バックアップ（.bak と再エンコードの警告）・別フォルダ保存（出力先がないと適用できない）・キャンセル（済んだ行と残りの行）・フォルダ行を外すと grant ごと外れること。
