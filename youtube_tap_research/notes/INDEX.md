# YouTube プロセスタップ無音の調査 INDEX

ネイティブ Mac アプリ（feature/native-mac-bridge）で YouTube 公式埋め込みのプロセスタップが無音になる件の調査。

| 日付 | トピック | 結論 | ファイル |
|---|---|---|---|
| 2026-10-24 | 無音の原因切り分け（H1〜H5） | 原因は Info.plist に NSAudioCaptureUsageDescription が入っていないこと（tccd が認可要求を拒否）。PID 網羅・サンプルレート・OS は棄却 | silent-tap-root-cause.md |

ツール: `tools/audioprocs.swift`（Core Audio のプロセスオブジェクトを PID・責任 PID・出力中フラグ付きで列挙する読み取り専用ツール。`swiftc -O audioprocs.swift -o audioprocs`）
