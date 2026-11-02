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

## Phase 2 追補（P2-00）

公開操作・既存公開スキーマは変更せず、再生の縦切りに必要な8個の保存スキーマを `x-internal: true` で追加する。保存値は各スキーマの JSON とし、`internal/storage/layout.go` の定数と `Schemas` に登録する。

| スキーマ / collection | キー | 追加内容 |
|---|---|---|
| `PlaybackQueueRecord` / `playbackQueues` | SessionId | 必須の sessionId / queueRevision（Revision）/ entries（QueueEntry 配列、正規順）/ playOrder（QueueEntryId 配列、Go が固定した shuffle 順。shuffle 無効時は正規順）/ policy（QueuePolicy）/ nextEntryOrdinal。currentEntryId / source（QueueSource）/ shuffleSeed は任意。配列は各100000件まで、1保存値に全件を保持する（P1-03 の測定に基づく）。 |
| `PlaybackRuntimeRecord` / `playbackRuntime` | SessionId | 必須の sessionId / positionSeconds（非負 double）/ volume（0〜1 double）/ entryOccurrence / lastAcceptedReportSequence（Sequence）。currentEntryId / preparedEntryId / positionObservedAt / attachmentId / interruptedReason（hostRestart / targetDetached / closed）は任意。entryOccurrence は entry の開始ごとに増加し、観測の重複排除に使う。 |
| `EngineAttachmentRecord` / `engineAttachments` | AttachmentId | 必須の attachmentId / targetDeviceId / engineInstanceId / ownerDeviceId / bootEpoch / profile（EngineProfile）/ supportedActions（文字列配列）/ state / authorityEpoch / reportSequence / attachedAt。detachedAt / detachReason（文字列）は任意。epoch と reportSequence は Sequence。 |
| `OfflineManifestPageRecord` / `offlineManifestPages` | PlanId/20桁 pageIndex | 必須の planId / pageIndex / items（OfflineManifestEntry 配列、最大200件）。 |
| `OfflineTransitionPageRecord` / `offlineTransitionPages` | PlanId/20桁 pageIndex | 必須の planId / pageIndex / items（OfflineTransition 配列、最大200件）。 |
| `ReconcileRecord` / `offlineReconciles` | ReconcileId | 必須の reconcileId / planId / executionEpoch（Sequence）/ originDeviceId / phase / receivedRanges（既存 SequenceRange 配列）/ durableThroughSequence（Sequence）。finalState（OfflineReconcileBatch と同じ OfflineState）/ positionDisposition / result（完了後の再送応答用 ReconcileResult）は任意。 |
| `ObservationReceiptRecord` / `observationReceipts` | originDeviceId/20桁 deviceSequence | 全項目必須: observationId / originDeviceId / deviceSequence（Sequence）/ dedupKey（sessionId/executionEpoch/entryId/entryOccurrence から構成）/ acceptedAt / historyAppended。C02 の恒久 origin-sequence 索引であり、24時間の command receipt とは別に保持する。 |
| `OfflinePlanRecord` / `offlinePlanRecords` | PlanId | 必須の planId / state / manifestPages / transitionPages。ackedAt / activatedAt / retiredAt / startingDeviceSequence（Sequence）/ jobId は任意。公開 OfflinePlaybackPlan は既存 offlinePlans に保持する。 |

日時は date-time、整数は周辺契約と同じ非負・上限9007199254740991とする。queueRevision は Revision、Sequence を含むカウンターは既存の十進文字列型を参照する。

既存の `EngineAttachment.state`、`ReconcileResult.phase` / `positionDisposition`、`OfflinePlanState.state` は inline enum である。名前付きスキーマへの抽出によって生成される公開 Go 型名やその宣言が変わることを避けるため、公開定義を維持し、保存側へ同じ列挙値を複製する。一致は契約テストで検証する。既存の名前付き型（SequenceRange / OfflineState / QueuePolicy など）は `$ref` で再利用する。

既存契約の不整合として、`OfflinePlanState.state` は retiring / retired のみであり、C02 の preparing → ready → transferring → verified → active → retiring → retired / expired 全体を表現できない。今回の指定どおり保存側もこの2値だけとし、公開契約は変更しない。P1-01 と P2-03 は、本格的な lifecycle 保存を実装する前に状態型の追補を調整する必要がある。

`PlaybackSessions` のコメントから実際には公開 PlaybackSession に存在しない「queue entries included」を削除した。全スキーマの内部性・公開操作からの推移的な非参照と、全 collection のスキーマ対応（生 JSON 用 Legacy とキー定数 SingletonID は除外）は `tools/apigen` の契約テストで検証する。テストの配置は今回の編集許可範囲に合わせたもの。Go / TypeScript / registry / Swift パッケージ入力などの生成物は既存 `tools/apigen` から全件再生成し、生成器本体と依存モジュールは変更しない。

保存側の EngineAttachmentRecord.state には `x-enum-varnames` で固有の Go 定数名を指定した。値の複製だけでは oapi-codegen の衝突回避によって既存公開定数 AttachedIdle / Claimed / Detached / Releasing まで改名されるためであり、既存公開定数名を維持する回帰テストを追加した。wire の列挙値や公開定義は変更しない。
- `OfflinePlanRecord.state` は公開の `OfflinePlanState.state`（retiring/retired のみ）を流用せず、C02 の全段階 `preparing/ready/transferring/verified/active/retiring/retired/expired` を持つ x-internal 専用の enum とした（親レビューによる修正。公開型は変更しない）。

## Phase 2 追補（P2-01 の要求）

すべて任意項目の追加で、既存の wire 形は変わらない。

- `PrepareDirectiveAction.entryOccurrence?` と `PlayObservation.entryOccurrence?`（0 以上の整数）。entry が始まるたびに Go が採番し、executor は prepare で受け取った値を observation に返す。repeat one で同じ entry を繰り返すときの履歴の重複防止キーに使う。
- `PrepareDirectiveAction.gainDb?`（-24〜+12 dB の double）。Go が計算した normalisation gain。省略時は gain なし。
- `ReportAck.reportReceipts?`（`ReportReceipt` の配列、最大 200 件）。online batch の report ごとに applied/duplicate/rejected を返す。stale な epoch や engine の report は rejected になり、batch 全体は失敗にしない。
- `PlaybackRuntimeRecord.processing?`（x-internal）。session の現在の processing。
- pending directive の 201 件目以降は保存しない。§1.1 で directive はホスト再起動をまたがないため、全件は core のメモリに持つ。保存する `PlaybackSession.pendingDirectives` は先頭 200 件のまま。

## Phase 2 追補（P2-03・P2-04 の要求）

- `OfflineAction` の `setShuffle` / `setRepeat` を `ended` / `toggleShuffle` / `setRepeatOff` / `setRepeatAll` / `setRepeatOne` に置き換えた（C02 の遷移表は引数なしの action で表すため。旧 API 互換は保たない方針）。
- `OfflineState.phase?`（playing / paused / stopped / ended / failed）。reconcile の finalState で端末が最終状態を明示する。省略時は P2-03 の暫定規則（最終 batch の report から推定）。
- `OfflineManifestEntry.gainDb?` と `SetProcessingDirectiveAction.gainDb?`（-24〜+12 dB の double）。Go が計算した normalisation gain を offline 端末と setProcessing でも運ぶ。prepare の gainDb と同じ意味。
