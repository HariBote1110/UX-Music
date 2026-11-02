# 契約の上書き台帳

出典の優先順位は `progress/api-redesign/README.md` §1.1、§2.2a、`api_redesign_research/notes/phase0-verdict.md`、`progress/api-redesign/contract-decisions.md`。本表の機械可読行を TestContractCompleteness が読む。操作の追加・削除・call class の変更を暗黙に行わない。

| 処置 | 識別子 | 変更後の call class | 出典・理由 |
|---|---|---|---|
| remove-operation | `approvePairingInvitation` | — | README §1.1 ペアリングの単純化 |
| remove-operation | `rejectPairingInvitation` | — | README §1.1 ペアリングの単純化 |
| remove-operation | `createReceiverControlGrant` | — | README §1.1 TV はホスト経由のみ |
| remove-operation | `createSelection` | — | README §1.1 キュー作成の単純化 |
| remove-operation | `getSelection` | — | README §1.1 キュー作成の単純化 |
| remove-operation | `writeSelectionPage` | — | README §1.1 キュー作成の単純化 |
| remove-operation | `listSelectionPages` | — | README §1.1 キュー作成の単純化 |
| remove-operation | `commitSelection` | — | README §1.1 キュー作成の単純化 |
| remove-operation | `deleteSelection` | — | README §1.1 キュー作成の単純化 |
| change-operation | `replaceQueue` | command | README §1.1、5秒の同期確定、QueueSnapshot を返す |
| add-operation | `cancelPairingInvitation` | command | ユーザー指定「local invitation cancel を維持」。§4 の97行には取消操作がないため DELETE /local/pairing-invitations/{id} を追加 |

| スキーマ・操作 | 処置 | 出典 |
|---|---|---|
| `PairingApproval`, `PairingRejection` | 操作と共に削除 | README §1.1 |
| `ReceiverControlGrant`, `ReceiverControlGrantCreate` | 削除 | README §1.1 |
| `Selection*`, `SelectionRef`, `TrackSelectionItem`, `InlineTrackSelection`, `QueueBuildResult` | 選択リソース専用型を削除。保存統計の SelectionStatistic は選択リソースとは別であり維持 | README §1.1、保存台帳 F38–39 |
| `pollToken`, `PairingRedemption`, `PairingRedemption.pendingApproval`, `possessionProof`, `DeviceCandidate.publicKey` | 削除 | README §1.1 |
| `redeemPairingInvitation`, `confirmPairingSession` | DeviceCredential を直接返す | README §1.1 |
| `PairingInvitation`, `PairingSession`, `getPairingSession` | awaitingApproval を削除。公開 session は状態と期限のみ、code・credential を含めない。pollToken なしで状態照会を維持 | README §1.1、カタログ §4 |
| `PairingInvitationCreate`, `PairingRedeem`, `PairingStart`, `PairingConfirm`, `CredentialRotate` | QR 300秒、code 120秒、5回上限。replacementToken を必須、公開 start に code なし | README §1.1、C04 |
| `OfflinePlaybackPlan.signature`, `Provenance.signature`, `Provenance.signerDeviceId`, `Provenance.keyId`, `ForwardedEngineReportBatch.originSignature`, `Ed25519` | 署名・署名専用項目を削除。unsigned identity・出自を維持 | README §1.1 |
| `OfflinePlaybackPlan`, `OfflinePlaybackPlanCreate`, `OfflineTargetKind` | iPhone / Watch のみ。TV の offlineExecuting を削除 | README §1.1 |
| `QueueReplace.source`, `CollectionRef`, `InlineTrackIds` | collection または最大5000の trackIds。libraryQuery を追加 | README §1.1 |
| `Capabilities.limits.maxInlineTrackIds` | 上限5000を広告 | README §1.1 |
| `setAlbumTrackOrder`, `setPlaylistEntryOrder`, `AlbumTrackOrderSet`, `PlaylistEntryOrder` | ID配列を直接受ける | README §1.1 |
| `TrackMetadataQuery`, `TrackMetadataUpdate`, `PlaylistEntriesAdd`, `QueueEdit`, `OfflinePlaybackPlanCreate`, `TracksChanged`, `TracksDeleted`, `StatisticsChanged` | selectionRef を削除し、直接ID・collection参照または全体失効に変更 | README §1.1 |
| `PlaybackSession`, `PlaybackDirective`, `listPlaybackDirectives` | directive は接続中再送とsnapshot回復のみ。再起動で interrupted、永続outboxなし | README §1.1 |

§1.1以外の適用: patch は型ごとの Set/Clear（README §2.2a）。`reloadTrackTags` と Sync policy/run は scope local のため `/local/` に配置（ユーザーのnamespace規則をカタログより優先）。`range_not_supported` は400、`resync_required` はevent-control、`cancelled` はcompletion専用（astra §7.1）。全feature scopeにはsync.read/writeも含む（README §1 が C05 の明示追加限定より優先）。廃止F25/F35/F55のfixtureは active DTOではなく MigrationIssue の処置記録へ結び付ける。非公開保存DTOは `x-internal: true` とし公開operationから参照しない。
