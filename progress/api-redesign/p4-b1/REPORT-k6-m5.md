# P4-K6-M5：Mac の設定を契約へ

返ってきた報告を、親がまとめた。

## コミット

949d66ac（test）、0c470e42（feat）。

## 変えたこと

- `GeneratedSettingsBackend`（Core/Settings/ContractSettings.swift）を足した。次の値を、一項目ずつの patch で読み書きする。
  - `playback.selectionPolicy`・`defaultVolume`
  - `import.cdRipMode`・`discEncoding`
  - `platform.hiddenOutputIds`
- revision が衝突したら、一度読み直して同じ変更を送り直す。`local.settings.changed` を受けたら読み直す。
- 表示だけの好み（visualiserMode・gridDensity・enableEasterEggs）は、`DisplayPreferences` に置き、UserDefaults に保存する。
- sync の鍵だけ旧経路に残し、`LEGACY(P4-K6-M5-sync)` を付けた。
- 画面から消したもの：解析キューの期間のスライダー、インポートモード。

## テスト

全体で 985 件が通った。

## 確かめたこと

旧の cdRipMode `paranoia` は、変換で `secure` になる（internal/migration/settings.go:42）。

## 実機で確かめること

- 各設定が保存され、再起動しても残ること。表示だけの好みは既定値から始まる。
- CD の形式。
- 音量。
