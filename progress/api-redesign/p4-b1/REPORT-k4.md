# P4-K4: Mac アプリを Go 側の変更（grant の Go 発行・outputs.changed）に追従させる

## 変更内容

### 1. ファイル選択の応答を paths のみにする

- `UX-Music-Mac/Sources/Bridge/FileSelection.swift`
  - `FileSelectionDialogs.answer` の応答を `{"status":"selected","paths":[…]}` / `{"status":"cancelled"}` に変更した。
  - `file` と `folder` は先頭 1 件、`files` は全件を返す。パスは絶対パスで、空でなく NUL を含まないものだけを送る（該当がなければ cancelled）。
  - `FileGrantRegistry`、`grantLifetime`、grant 用の `expiresAt`、`now` の注入を削除した。`init` は `(presenter:send:)` になった。
- `UX-Music-Mac/Sources/Bridge/ContractBridge.swift`: 構築を新しい `init` に合わせた。
- `url(forGrant:)` を使う箇所は Mac ツリーにほかになかったため、レジストリごと削除した。
- 取消後・タイムアウト後に届いた応答は、既存の `open` 管理（閉じられたハンドルは応答しない）で送られない。Go 側でも拒否される。

### 2. outputs.changed でデバイス一覧を再取得する

- `UX-Music-Mac/Sources/Core/Playback/PlaybackModels.swift`
  - `PlaybackEvent` に `outputsChanged` を追加した。`outputs.changed` を `.outputsChanged` にデコードする。
  - 購読トピックを `PlaybackEventSource.topics`（`playback`・`queue`・`outputs`）に集約した。
- `UX-Music-Mac/Sources/Bridge/UXCore.swift`: 購読は `PlaybackEventSource.topics` を使う。
- `UX-Music-Mac/Sources/UI/Stores/PlayerStore.swift`: `onOutputsChanged` コールバックを追加し、`.outputsChanged` で呼ぶ（`onTransitioned` と同じ形）。
- `UX-Music-Mac/Sources/UI/Stores/AppModel.swift`
  - `player.onOutputsChanged` で `devices.refresh()` を呼ぶ。
  - レガシーリスナー（`audio-devices-changed` / `audio-default-device-changed`）を削除した。`handle(_:)` は、テストから呼べるように private から internal に変えた。

## コミット

- `3fe10afe` test: 選択結果のパスのみ応答・outputs.changed による一覧更新・レガシー音声イベントの非依存を検証するテストを追加（先に書いたテスト）
- `fdeee593` feat: ファイル選択の応答を選択パスのみにし、Mac 側の grant 発行を廃止
- `ad88c40b` feat: outputs.changed でデバイス一覧を再取得し、レガシー音声イベントの監視を廃止

リファクタリングのコミットはない。

## テスト結果

- 対象テスト（`-only-testing` で `FileSelectionDialogTests`、`PlaybackEventDecodingTests`、`PlaybackEventStreamTests`、`OutputsChangedTests`、`AudioOutputEventTests`、`DeviceStoreTests`）: 26 件、すべて成功。
- 全体: `xcodebuild test -scheme UXMusicMac -destination 'platform=macOS' -collect-test-diagnostics never`（UX-Music-Mac で実行）。993 件、すべて成功（`** TEST SUCCEEDED **`）。前回の 987 件から、今回追加した 6 件を加えた数。
- 注意: 赤の状態を実行して失敗を確認してから実装する手順は踏まなかった。テストは実装前にコミットしたが、テストターゲットがコンパイルできない状態（新 API が無い）であることを確かめずに実装へ進んだ。

## 判断・残課題

- `outputs.changed` の入口は、契約イベントの購読（`playback` 系と同じ購読）に統合した。別の購読を増やさないため。
- 購読が Go 側で閉じられて再購読する間に届いた `outputs.changed` は、再取得されない。`.resync` では一覧を再取得していない。必要なら次の段階で `.resync` でも `devices.refresh()` を呼ぶ。
- `audio-devices-changed` 等は Go がまだ発行しているが、Mac は無視する。`library.handle` には従来どおり渡る（未知のイベント名として扱われる）。
- ファイル選択の `paths` は `URL.path` から作る。Go 側の検証（絶対・非空・NUL 無し）と同じ条件をかけている。

## 実機で確認すること

Go 側（K4-1、K4-4）の変更を含めて、GUI 版の Mac アプリで次を確認する。

1. ライブラリのルートを選ぶ（フォルダ選択）。選んだフォルダが登録され、そのフォルダを使う操作が成功すること。
2. 曲を取り込む（ファイル選択、複数選択）。選んだファイルが取り込まれること。
3. エクスポートする（保存先の選択）。保存されること。
4. オーディオデバイスを抜き差しする。デバイス一覧（出力の popup）が自動で変わること。
5. システム設定で既定の出力を切り替える。既定出力の表示（★）が更新されること。
6. 取消（ファイル選択で閉じる）の後、何も起きず、次の選択が普通にできること。
