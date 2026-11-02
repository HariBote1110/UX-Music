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

## P1 統合で受けた追補

以下は統括担当が確定した追補のみを反映する。公開操作の追加や依存モジュールの変更は行わない。

| 対象 | 追補・判断 | 依頼元 |
|---|---|---|
| `EventEnvelope.resourceId` | opaque な文字列を必須として追加。`contract-decisions.md` §1 の欠落を補完する。必須化後も `internal/events` テストは成功したため、暫定任意化は行わない。ただし現 producer が出力する空文字列を実リソースの ID に置き換える作業は後続担当が行う。 | P1-07、P1-01 の欠落修正 |
| `EventSubscription.lanes`、`EventLane` | 任意の `EventLane` 配列を追加。省略時は全レーン。列挙値は既存 envelope と同じ invalidation / progress / directive。既存の Go `EventEnvelopeLane` と定数を維持するため envelope 側の inline 列挙は変更しない。 | P1-07 |
| `JobDefinition` | `x-internal` な保存スキーマを追加。必須は jobId / operationId / ownerKind（device または local）/ scopes（文字列配列）/ progressRevision（Revision）/ itemPages（非負整数）。ownerDeviceId / input（任意の JSON 値、null を含む）/ progress（JobProgressPayload）は任意。公開 Job は変更しない。 | P1-06 |
| `CredentialRecord` | 必須の secretRef（文字列）/ needsPairing（真偽値）、任意の legacyPeerAddress（文字列）を追加。秘密本体を含めず SecretStore の参照を保持する。 | P1-04 |
| `LegacyDeviceRecord` | `x-internal` な保存スキーマを追加。deviceId / needsPairing は必須、legacyAddress は任意。未信頼の旧アドレスを公開 Device に追加しない。 | P1-04、統括判断 |
| `ReplicaProvenance` | 任意の私有フィールド unverifiedArtworkName（文字列）/ originCountRaw（文字列）/ quarantined（真偽値）/ originalValue（任意の JSON 値、null を含む）を追加。originCountRaw は未検証の旧 count を丸めず保持する文字列とし、十進形式を強制しない。 | P1-04 |
| `MigrationCommit`、`MigrationIdMapping` | commit に必須の appliedRevision（Revision）/ backupRef（文字列）/ summary を追加。summary は entityCounts（collection 名→非負整数）/ historyAppends / issues（非負整数）を必須とする。ID 対応は新設の `x-internal` な MigrationIdMapping（migrationId / legacyKey / newId / kind を必須）で1対応1行。entity の全コピーや ID 対応の埋込みは追加しない。再実行の返却結果は summary から再構築する。 | P1-04、統括判断 |
| すべての `type: number` | Track.durationSeconds / SelectionStatistic.score を含め、配列要素まで `format: double` を追加し生成 Go 型を float64 に統一。全26箇所を再帰走査するテストと生成 Go AST の float32 禁止テストで保護する。 | P1-04、統括判断による全 number への適用 |
| `SelectionStatistic.lastSkippedAt` | 任意化し、旧 score だけのデータに日時を捏造しない。生成 Go は `*time.Time` となる。 | P1-04 |
| `TrackMetadata.releaseDate`、`importPolicy` | 変更しない。releaseDate は省略可・null 不可を維持し、importPolicy の copy/reference と CPU 使用方針を混同しない。 | P1-04 の検討依頼に対する統括判断 |

整数上限は周辺契約に合わせて 9007199254740991 とする。既存イベント・credential fixture と TypeScript の型付き fixture を新しい必須項目に追従させる。生成物は `tools/apigen` から再生成する。

統合上の注意: P1-04 の既存実装にある明示的な float32 代入3箇所と lastSkippedAt の time.Time 代入は、新しい生成型への追従が必要。今回の編集範囲には internal/migration を含めないため、修正は P1-04 の担当範囲とする。MigrationCommit の summary 保存・再実行の再構築、MigrationIdMapping / LegacyDeviceRecord の保存も P1-04 で接続する。
