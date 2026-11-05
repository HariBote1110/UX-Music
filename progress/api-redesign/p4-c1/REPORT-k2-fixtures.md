# K2 後の ContractAPIClientTests fixture 更新 報告

## 変更内容
対象は `UX-Music-Mobile/UX-Music-MobileTests/ContractAPIClientTests.swift` のみ。本番コードと `api/**` は変更していない。

1. `ContractJSON.session(...)`（PlaybackSession の fixture）
   - `currentEntryId: null` を追加（契約上 required・nullable）
   - `volume: 1` を追加（required）
   - `outputId: null` を追加（required・nullable）
   - `positionAnchor` を追加（required）。`durationMs: null` を含む（`PlaybackPositionAnchor` の required は durationMs / positionMs / anchoredAt / playing / rate）
   - この fixture は `stubHostSession()` 経由で、失敗していた 11 件すべての入口になっていた。
2. `testFetchQueueMapsEntriesPolicyAndCurrentIndex` 内の queue エントリ fixture
   - `playPosition`（0 と 1）を追加（`QueueEntry` の required）。

Commit: `bd7f0b28` `test: K2 の必須項目に合わせて ContractAPIClientTests の fixture を更新`（pathspec 指定で当該ファイルのみ）

## テスト実行
- 前提: 起動中の simulator は無かったため、iPhone 17 Pro (BB28E7C9-BD5D-4EF6-B58B-FBFA1A3366F0) を 1 台だけ boot した。
- 修正前（red）: `xcodebuild test -scheme UX-Music-Mobile -only-testing:UX-Music-MobileTests/ContractAPIClientTests -collect-test-diagnostics never` → TEST FAILED。失敗 11 件:
  testFetchQueueMapsEntriesPolicyAndCurrentIndex / testMissingQueueCapabilityIsTypedAsUnavailable / testPlaySongCommandReplacesQueueThenPlays / testPlaySongOnHeadlessHostSurfacesCapabilityUnavailable / testQueueJumpSendsJumpCommandWithEntryId / testRelayRequestUsesTheRelayLeaseURLNotTheDeviceToken / testRevisionConflictOnQueueCommandIsTypedAsChanged / testSendCommandSeekAndPreviousMapToContractKinds / testSendCommandToggleTargetsOpenHostSessionWithItsRevision / testSetLoopSendsRepeatPatch / testSetShuffleSendsQueuePolicyPatch
- session fixture 修正後: 失敗 1 件（testFetchQueueMapsEntriesPolicyAndCurrentIndex、queue entry の playPosition 欠落）
- queue entry 修正後（最終）: `** TEST SUCCEEDED **`、40 件 passed、0 件 failed。

## ledger（decisions.tsv）で解消した id
なし（fixture 更新のみで、台帳の状態には触れていない）。

## 残っている LEGACY マーカー
- `ContractAPIClientTests.swift` の `GET /v1/remote/state` stub（`// LEGACY(P4-B2)`）は残した。`fetchQueue()` の現在インデックスは、まだこの legacy state から取っているため。契約側の現在エントリ（`PlaybackSession.currentEntryId`）への置き換えは本番コードの変更になるので、今回の範囲外。

## 契約の不足
見つからなかった。fixture の欠落はすべて `api/openapi.yaml` の required で説明できる。

## 実機確認が必要な項目
なし（単体テストのみ。シミュレータ上の XCTest で完結）。
