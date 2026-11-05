# 契約テスト 52 件の網羅確認

対象は `go test ./internal/contracttest -run '^$' -list '^Test'` で列挙されたトップレベルテスト全 52 件。API operation 数（147）とは別の件数。

列挙と実行指定を照合し、18 / 17 / 17 件の和集合が全 52 件と一致すること、重複 0 件・未割当て 0 件を確認した。各分割の正規表現にも同じ名前が含まれる。`internal/contracttest` にテストの skip はない。

監査ログ: [coverage-52-audit.txt](coverage-52-audit.txt)。列挙元: [acceptance-list.txt](acceptance-list.txt)。race ビルドでも同じ 52 件であることを [acceptance-race-list.txt](acceptance-race-list.txt) で確認した。割当て: [contract-race-shards.json](contract-race-shards.json)。実行コマンド: [acceptance-commands.txt](acceptance-commands.txt)。

通常の全件実行は exit 0（[acceptance-internal.txt](acceptance-internal.txt)）。operation invocation の網羅検査も有効にする。race の分割実行では `-run` を指定するため、その集計は通常の全件実行の成功で別途確認する。

| 分割 | 件数 | race 実行時間 | exit code | 生ログ |
|---|---|---|---|---|
| 1 | 18 | 1308.205s | 0 | [分割 1](acceptance-contract-race-1.txt) |
| 2 | 17 | 2090.017s | 0 | [分割 2](acceptance-contract-race-2.txt) |
| 3 | 17 | 1504.772s | 0 | [分割 3](acceptance-contract-race-3.txt) |

## 個別の実行結果

全 52 件で race 検査に成功した。通常の全件実行も exit 0。

| 番号 | テスト | 定義ファイル | race 分割 | 結果 |
|---|---|---|---|---|
| 1 | `TestClientDecisionLedger` | [client_decisions_test.go](../../../internal/contracttest/client_decisions_test.go) | 1 | 成功（exit 0） |
| 2 | `TestClientDecisionIdentifier` | [client_decisions_test.go](../../../internal/contracttest/client_decisions_test.go) | 2 | 成功（exit 0） |
| 3 | `TestClientDecisionDelegation` | [client_decisions_test.go](../../../internal/contracttest/client_decisions_test.go) | 3 | 成功（exit 0） |
| 4 | `TestExposureParity` | [exposure_test.go](../../../internal/contracttest/exposure_test.go) | 1 | 成功（exit 0） |
| 5 | `TestCrashCommitParity` | [fault_test.go](../../../internal/contracttest/fault_test.go) | 2 | 成功（exit 0） |
| 6 | `TestCancellationParity` | [fault_test.go](../../../internal/contracttest/fault_test.go) | 3 | 成功（exit 0） |
| 7 | `TestLegacyCoverageLedger` | [ledger_test.go](../../../internal/contracttest/ledger_test.go) | 1 | 成功（exit 0） |
| 8 | `TestP4K1ControllerSnapshot` | [p4_k1_test.go](../../../internal/contracttest/p4_k1_test.go) | 2 | 成功（exit 0） |
| 9 | `TestP4K1RecommendationTracks` | [p4_k1_test.go](../../../internal/contracttest/p4_k1_test.go) | 3 | 成功（exit 0） |
| 10 | `TestP4K1QueueOrder` | [p4_k1_test.go](../../../internal/contracttest/p4_k1_test.go) | 1 | 成功（exit 0） |
| 11 | `TestP4K1LocalPairingApproval` | [p4_k1_test.go](../../../internal/contracttest/p4_k1_test.go) | 2 | 成功（exit 0） |
| 12 | `TestP4K1AnchorReport` | [p4_k1_test.go](../../../internal/contracttest/p4_k1_test.go) | 3 | 成功（exit 0） |
| 13 | `TestP4K2CLIProcess` | [p4_k2_cli_test.go](../../../internal/contracttest/p4_k2_cli_test.go) | 1 | 成功（exit 0） |
| 14 | `TestP4K2CLIApprovalEndToEnd` | [p4_k2_cli_test.go](../../../internal/contracttest/p4_k2_cli_test.go) | 2 | 成功（exit 0） |
| 15 | `TestP4K2ReadModel` | [p4_k2_test.go](../../../internal/contracttest/p4_k2_test.go) | 3 | 成功（exit 0） |
| 16 | `TestP4K2EmbedDocument` | [p4_k2_test.go](../../../internal/contracttest/p4_k2_test.go) | 1 | 成功（exit 0） |
| 17 | `TestP4K2CodePairPeerAfterHostApproval` | [p4_k2_test.go](../../../internal/contracttest/p4_k2_test.go) | 2 | 成功（exit 0） |
| 18 | `TestP4K2ControllerInvalidations` | [p4_k2_test.go](../../../internal/contracttest/p4_k2_test.go) | 3 | 成功（exit 0） |
| 19 | `TestP4K2PreampContract` | [p4_k2_test.go](../../../internal/contracttest/p4_k2_test.go) | 1 | 成功（exit 0） |
| 20 | `TestP4T1RenditionRange` | [p4_t1_test.go](../../../internal/contracttest/p4_t1_test.go) | 2 | 成功（exit 0） |
| 21 | `TestP4T1MissingTranscoder` | [p4_t1_test.go](../../../internal/contracttest/p4_t1_test.go) | 3 | 成功（exit 0） |
| 22 | `TestP4T1JoinedDeviceCanReadJob` | [p4_t1_test.go](../../../internal/contracttest/p4_t1_test.go) | 1 | 成功（exit 0） |
| 23 | `TestTransportParity` | [parity_test.go](../../../internal/contracttest/parity_test.go) | 2 | 成功（exit 0） |
| 24 | `TestPhase2EndToEnd` | [phase2_test.go](../../../internal/contracttest/phase2_test.go) | 3 | 成功（exit 0） |
| 25 | `TestDirectiveRecovery` | [phase2_test.go](../../../internal/contracttest/phase2_test.go) | 1 | 成功（exit 0） |
| 26 | `TestSessionTargetLifecycle` | [phase2_test.go](../../../internal/contracttest/phase2_test.go) | 2 | 成功（exit 0） |
| 27 | `TestHostRestartRecovery` | [phase2_test.go](../../../internal/contracttest/phase2_test.go) | 3 | 成功（exit 0） |
| 28 | `TestLargeQueueSelection` | [phase2_test.go](../../../internal/contracttest/phase2_test.go) | 1 | 成功（exit 0） |
| 29 | `TestOutputReadModelIsolation` | [phase2_test.go](../../../internal/contracttest/phase2_test.go) | 2 | 成功（exit 0） |
| 30 | `TestOfflineToOnline` | [phase2_test.go](../../../internal/contracttest/phase2_test.go) | 3 | 成功（exit 0） |
| 31 | `TestPhase3CacheLeaseGuard` | [phase3_cache_test.go](../../../internal/contracttest/phase3_cache_test.go) | 1 | 成功（exit 0） |
| 32 | `TestPhase3LibraryJobs` | [phase3_library_test.go](../../../internal/contracttest/phase3_library_test.go) | 2 | 成功（exit 0） |
| 33 | `TestPhase3Playlists` | [phase3_library_test.go](../../../internal/contracttest/phase3_library_test.go) | 3 | 成功（exit 0） |
| 34 | `TestPhase3TwoRuntimeRepositories` | [phase3_lifecycle_test.go](../../../internal/contracttest/phase3_lifecycle_test.go) | 1 | 成功（exit 0） |
| 35 | `TestPhase3UploadExpirySchedule` | [phase3_lifecycle_test.go](../../../internal/contracttest/phase3_lifecycle_test.go) | 2 | 成功（exit 0） |
| 36 | `TestPhase3Lyrics` | [phase3_lyrics_test.go](../../../internal/contracttest/phase3_lyrics_test.go) | 3 | 成功（exit 0） |
| 37 | `TestPhase3PairingAndDevices` | [phase3_pairing_test.go](../../../internal/contracttest/phase3_pairing_test.go) | 1 | 成功（exit 0） |
| 38 | `TestPhase3Platform` | [phase3_platform_test.go](../../../internal/contracttest/phase3_platform_test.go) | 2 | 成功（exit 0） |
| 39 | `TestPhase3DialogOutcomes` | [phase3_platform_test.go](../../../internal/contracttest/phase3_platform_test.go) | 3 | 成功（exit 0） |
| 40 | `TestPhase3LegacyPreferences` | [phase3_platform_test.go](../../../internal/contracttest/phase3_platform_test.go) | 1 | 成功（exit 0） |
| 41 | `TestPhase3StreamPortOverrides` | [phase3_ports_test.go](../../../internal/contracttest/phase3_ports_test.go) | 2 | 成功（exit 0） |
| 42 | `TestPhase3Relay` | [phase3_relay_test.go](../../../internal/contracttest/phase3_relay_test.go) | 3 | 成功（exit 0） |
| 43 | `TestPhase3RuntimeComposition` | [phase3_runtime_test.go](../../../internal/contracttest/phase3_runtime_test.go) | 1 | 成功（exit 0） |
| 44 | `TestPhase3PrivateEventsAndWatermark` | [phase3_runtime_test.go](../../../internal/contracttest/phase3_runtime_test.go) | 2 | 成功（exit 0） |
| 45 | `TestPhase3PublicEvents` | [phase3_runtime_test.go](../../../internal/contracttest/phase3_runtime_test.go) | 3 | 成功（exit 0） |
| 46 | `TestPhase3WatermarkRestart` | [phase3_runtime_test.go](../../../internal/contracttest/phase3_runtime_test.go) | 1 | 成功（exit 0） |
| 47 | `TestPhase3AssetEvents` | [phase3_runtime_test.go](../../../internal/contracttest/phase3_runtime_test.go) | 2 | 成功（exit 0） |
| 48 | `TestPhase3SyncCatalogueAndMedia` | [phase3_sync_test.go](../../../internal/contracttest/phase3_sync_test.go) | 3 | 成功（exit 0） |
| 49 | `TestPhase3SyncProposal` | [phase3_sync_test.go](../../../internal/contracttest/phase3_sync_test.go) | 1 | 成功（exit 0） |
| 50 | `TestPhase3SyncPinnedTLS` | [phase3_tls_test.go](../../../internal/contracttest/phase3_tls_test.go) | 2 | 成功（exit 0） |
| 51 | `TestPhase3UploadChunksAndCancel` | [phase3_upload_test.go](../../../internal/contracttest/phase3_upload_test.go) | 3 | 成功（exit 0） |
| 52 | `TestPhase3OfficialYouTube` | [phase3_youtube_test.go](../../../internal/contracttest/phase3_youtube_test.go) | 1 | 成功（exit 0） |
