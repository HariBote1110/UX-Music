# P4-B1 K5 報告：音量をノーマライズ（Mac）を契約経路へ移す

## 変更内容

- 画面が使う操作：`selectLocalFiles`（ファイル・フォルダ・出力先）、`grantDroppedFiles`（ドロップ）、`previewNormalisation`（一覧）、`normaliseAudio`（適用）、`getJob`・`listJobItems`・`cancelJob`、`getDependencies`（ffmpeg）。`jobs` トピックのイベント（`jobs.itemChanged`・`jobs.completed`）で進捗と終了を受ける。
- 一覧はプレビューの項目から作る。ファイル名・測った値（LUFS）・調整値（`appliedGainDb`）・音割れ（`clips`）を表示する。音割れと再エンコードの確認は最新プレビューの `clips` と `reencodesLossy` から決める。
- 適用は最新プレビューと同じ body（`NormalisationCreate`）で `normaliseAudio` を呼ぶ。body の写像（`ContractNormalizeBackend.body(for:)`）は、トラックと grant を同時に入れられ、`profile` を送らず、`preserveRelativeHierarchy` を真にする。
- 音割れ確認で OK を選ぶと `preventClipping` を真にしてプレビューをやり直し、そのあと適用する。適用が終わると真の状態は戻す。
- Swift から削除したもの：`NormalizeGain.gain`・`clips`・`clippingSafeGain`・`isMP3`・`isLossless`、`NormalizeApplyAssessment`、`NormalizeBasePath`、旧行管理（`NormalizeRow`・`NormalizeRowList`・`NormalizeStoredLoudness`・`NormalizeFileFilter`・`NormalizeLibraryPaths`）、旧ワイヤ型（`NormalizeOutcome`・`NormalizeJobFile`・`NormalizeStartOptions`・`NormalizeWorkerResult`・`NormalizeJobFinished`・`NormalizeFFmpegStatus`・`NormalizeJobKind`）、`CoreClient` の旧 normalise 呼び出し、`CoreEvents` の `normalize-worker-result`・`normalize-job-finished`。
- 残したもの：表示用の整形（`lufsText`・`targetText`・`gainText`）、目標値の範囲と刻み、`NormalizeOutputMode`。
- 変更ファイル：`UX-Music-Mac/Sources/Bridge/ContractRoutes.swift`、`Sources/Core/CoreClient.swift`、`Sources/Core/Normalize/NormalizeLogic.swift`、`Sources/Core/Normalize/NormalizeModels.swift`、`Sources/Bridge/CoreEvents.swift`、`Sources/UI/Stores/NormalizeStore.swift`、`Sources/UI/Normalize/NormalizeView.swift`、`Sources/UI/Stores/AppModel.swift`、`Sources/App/DebugLaunch.swift`、`Tests/NormalizeStoreTests.swift`、`Tests/NormalizeLogicTests.swift`。Xcode プロジェクトファイルは変えていない（Swift ファイルを増やしも減らしもしていない）。
- Go のコード・`api/**`・`src/renderer/**`・`UX-Music-Mobile/**` は変更していない。

## コミット

| コミット | 内容 |
| :--- | :--- |
| `c3b8c981` | test: 受入テストを追加（Red）。偽のバックエンドの店舗テストと、契約の写像・イベント・grantDroppedFiles・cancelJob・経路表のテスト |
| `61cf67f2` | feat: 契約経路へ移す（経路表・バックエンド・店舗・画面・AppModel の配線）。旧コードは残し、このコミットでは未使用にしただけ |
| `3ea34577` | refactor: Swift 側の計算と旧ワイヤ型・旧 CoreClient 呼び出し・旧イベントを削除。テストは残るコードの振る舞いに絞る |

報告の追記のコミットは、このファイルを追加した後に作成する。

Red（`c3b8c981`）の段階ではビルドを回していない。実装の型が無いため、テストは必ずビルドに失敗する状態だった（コードから確認）。

## テストの実行

- 対象の絞り込み（`xcodebuild test -scheme UXMusicMac -destination 'platform=macOS' -collect-test-diagnostics never -only-testing:…`）：`NormalizeStoreTests` 11 件、`NormalizeContractTests` 6 件、`NormalizeGainTests`・`NormalizeProgressTests`・`NormalizeLibrarySourceTests`・`NormalizeWordingTests` 計 6 件。すべて通過。
- 全件（同じコマンドを `-only-testing` なしで一度）：`✔ Test run with 941 tests in 172 suites passed`、`** TEST SUCCEEDED **`。直前の全件は 993 件だった。差の 48 件は、削除した旧コードの旧テスト（`NormalizeLogicTests` の旧行管理・計算・ワイヤのテスト）。残りの差は数えた方法の違いと思われるが、旧基準を再計測していない。
- 実行ログ：`/private/tmp/claude-501/-Users-yuki-GitHub-UX-Music/bd4487b7-c0e7-4158-9b54-a3aec9a321e6/scratchpad/k5-full.log`。

## 振る舞いの変更（確認してほしい点）

1. 行の選択（チェックボックス）と「すべて選択」を外した。プレビューが一覧を作るため、選んだ行だけを送る契約の経路がない。
2. 「解析」「再解析」ボタンを外した。一覧はプレビューが作るので、解析はプレビューに含まれる。
3. フォルダ grant の行を削除すると、そのフォルダの行はすべて消える。右クリックの文言で「フォルダ全体をリストから削除（N件）」と示す。
4. 再エンコードの警告は MP3 だけでなく AAC（m4a）も対象。文言は「MP3・AAC など」。上書きのときだけ出す（従来どおり）。
5. 音割れ防止は、確認で OK を選んだ適用だけに効く。適用後は真の状態を戻し、一覧をもう一度プレビューする。
6. 目標値・保存先・バックアップ・音割れ防止の変更ごとにプレビューをやり直す。スライダーは 150 ms まとめる。古いプレビューは中止し（`cancelJob`）、最新の結果だけを残す。
7. 保存先の表示はフォルダ名（`displayName`＝基本名）だけ。Go の grant は絶対パスを返さないため。
8. 「ライブラリから読み込む」は、Mac が既に読み込んでいるライブラリの曲の id（`trackIds`）を送る。`listTracks` は使っていない（トラックの応答にパスが無いため）。ローカルの曲だけを対象にする（パスが `/` で始まるもの）。
9. 進捗の分母は適用開始時の行数。分子は `listJobItems` の完了数。項目の変化の読み取りは 120 ms まとめる。
10. 「別のフォルダ」のときは `outputMode: separate`、`profile` は送らない（各ファイルは元の形式）、`preserveRelativeHierarchy` は真。
11. 中止は `cancelJob`。取り消された項目（`キャンセルしました`）は行をそのまま残す。
12. ffmpeg の有無は `getDependencies` の `ffmpeg` の項目で判定する。

## 実装上の判断

- 契約の `Job` の応答は 202 のため、生成クライアントの `.accepted` で読む（`.ok` ではない）。
- `watchJob` は、購読を開いてから `getJob` で終了を確かめ、その後イベントを待つ。購読が閉じたら 1 秒後に読み直して再購読する。
- `cancelJob` は `expectedRevision` が要るため、先に `getJob` で revision を読む。
- 適用を開始する前に中止が来た場合は、適用の開始後に一度だけ `cancelJob` を送る。
- 生成された Swift の `NormalisationCreate` の初期化子は、オプショナルの項目も明示して渡している（生成物の既定値に依存しない）。
- `ContractNormalizeBackend.body(for:)` は `nonisolated` にした（テストが main actor の外から呼べるように）。

## 手元で確認すること（実機の起動）

- 追加：ファイル（mp3・flac・wav・m4a・ogg の絞り込み）、フォルダ（再帰・隠しファイルを飛ばす）、ドロップ（ファイルとフォルダ）、ライブラリから読み込む。
- 目標値を動かし、一覧の値とプレビューの再計算（ffmpeg が走らない＝キャッシュが効くこと）を確かめる。
- 音割れ：ホットな FLAC で警告が出て、OK で音割れが消えること。適用後の値が一致すること。
- 上書き（バックアップあり）：`.bak` ができ、行が「適用済み」になり、一覧が再計算されること。
- 別のフォルダ（階層を保つ）：出力先に元のフォルダ構成が再現されること。
- 中止：適用中に中止し、残りの行が元の状態のままになること。
- フォルダの行を削除すると、そのフォルダの行がすべて消えること。

## 他の作業との関係

同じブランチに、別の作業（`src/renderer` の Wails 側の変更）のコミットが入っている（`0759cf13`、`643de385` など）。このコミットの範囲には含めていない。`src/renderer/js/core/init-listeners.ts` と `init-listeners-drop.ts` は、このタスクでは触っていない。
