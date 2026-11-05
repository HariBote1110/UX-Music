# P4-C1 追補（K3・T1 への追従）: iPhone のキュー編集・前曲再開・ダウンロード品質

C1 で削った 3 機能を、K3（`reviseOfflinePlaybackPlan`）と T1（`aac_*` プロファイル）の契約で戻した。iOS は生成 Swift package（`api/generated/swift`）の型を使う。

## 変更

### キュー編集
- `OfflineQueueEdit`（次に再生・末尾に追加・移動・削除）を `OfflinePlanEdit` に対応付ける。`onMove` からの変換は `OfflineQueueEdit.reorder`。
- `OfflinePlaybackController.editQueue` の流れ:
  1. ホスト到達を確認する。届かなければ何も送らない（キュー画面は読み取り専用）。
  2. 改訂を送る。端末でモードを変えていたときだけ `currentStateId` を添える。
  3. `transferState.missingAssetIds` の資産を取得・検証して ack する。
  4. 取得中に別の曲へ移っていれば、activate しない。
  5. 旧計画のジャーナルを `isFinal=false` で報告する。失敗したら中止する。
  6. 新計画を activate する。旧計画の退役はホストが行う。
  7. `MusicPlayerService.adopt` で、再生を止めずにシーケンサを差し替える。
- `invalid_request` は理由を付けて却下する。`precondition_failed` は「編集は適用されませんでした」と通知し、今の再生順から計画を作り直す。
- UI: 「次に再生」画面の並べ替えと削除を戻した（現在の曲は削除できない）。曲行の長押しメニューの「次に再生」「キューの末尾に追加」も戻した（YouTube 曲には出さない）。ホストに届かないときは無効にする。文言は ja/en を 4 キー追加した。
- 生成 Swift は nil の `beforeEntryId` をキーごと省く。そのため `ContractWireFixups`（`ContractTransport.swift`）で、move に明示的な `null` を足している。

### 前へ（3 秒規則）
- `OfflinePlanExecutor.previousAction(positionMs:)` が `previousRestartThresholdMs` と比べる。3000 ms ちょうどは `previous`、それを超えたら `restart`。
- `PlaybackSequencing.previousAction` の既定は `.previous`（TV の `LegacyQueueSequencer` は既定のまま）。ロック画面の前へも同じ経路を通る。

### ダウンロード品質
- original は `[original]`、aac は `[aac_<kbps>]`、both は `[original, aac_<kbps>]` を指定する。`DownloadCreate.profile` と `MediaResolve.acceptedProfiles` に送る。
- 計画作成でも main ファイルと同じ profile（`DownloadAudioQuality.playbackProfile`）を指定する。Go は `engineProfile.acceptedProfiles` で manifest の rendition を決めるため、ずれると SHA-256 の検証が失敗する。
- LEGACY(P4-B2) の `/v1/remote/file?bitrate=` の記述と `["original"]` の固定指定を削除した。

### その他
- `fetchQueue()` の現在位置は `PlaybackSession.currentEntryId` から取る。旧 `/v1/remote/state` の呼出しとテストのスタブは削除した。
- `OfflineStateAddress`（状態 ID の解析）を削除した。状態は遷移行の `entryId`／`shuffle`／`repeat` から読む。
- C1 のビルドが保存した計画はデコードできないので、計画・状態・ジャーナルをまとめて破棄し、作り直す（移行処理はない）。

## コミット
2a38a372・d86316fc・bb22eeeb（test）、c51b8887（feat）、767ad0ed（refactor）。

## テスト
- iOS 全体（iPhone 17 Pro・iOS 26.5）: 902 件中、成功 889、スキップ 9、失敗 4。
  - 失敗は既知の 3 系統。
    - `LocalizationCatalogCompleteness`: iOS と Watch で 1 件ずつ。今回追加したキーは対象外。
    - `ReleaseBundleIdentity`
    - `WatchBackgroundAudioInfoPlist.testWatchBuildConfigsReferenceInfoPlistFile`: pbxproj は未変更。
- TV の build-for-testing（tvOS 27）と Watch のビルド（watchOS 27）は成功した。TV のテストは実行していない。

## 実機で確認すること
1. 4 種類の編集が反映され、再生が途切れないこと。未ダウンロードの曲は、取得してから反映されること。
2. 機内モードでは読み取り専用になり、再生とジャンプは動くこと。
3. 編集直前の再生が、改訂後に再生回数としてホストへ記録されること。
4. 端末で shuffle／repeat を変えてから編集しても、モードと現在の曲が保たれること。
5. 前へを 2.9 秒・3.0 秒・3.1 秒付近で押したときの動き。ロック画面からの前へ。
6. AAC 128／192／256／320 と「Full + AAC」で、容量と再生を確認する。品質を変えたあと、不一致のファイルが取り直されること。
7. `precondition_failed` を再現させ、通知が出て、作り直した後の編集が通ること。
8. 旧ビルドから更新したあと、保存済みの計画が破棄されて作り直されること。

## 残る課題
- `precondition_failed` の後の作り直しは、今の順序を `inlineTrackIds` で渡す。シャッフル中は Go が並べ直すため、順序が保たれないことがある。
- 旧計画の報告から activate までの短い間に終わった再生は、報告できずに失われる。
- 「Full + AAC」で AAC 変種の取得に失敗すると、その曲全体を失敗として扱う。
- 末尾への move に明示的な `null` を送ったとき、ホストがどう判定するかは、ホストとの結合で確認する。
