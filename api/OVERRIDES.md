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
| add-operation | `reviseOfflinePlaybackPlan` | command | P4-K3：到達可能なホストで計画のキューを改訂し、新計画を返す。 |
| add-operation | `grantDroppedFiles` | command | P4-K5：GUI ホストがドロップされたパスを渡し、Go が selectLocalFiles と同じ検査で grant を発行する。 |
| add-operation | `previewNormalisation` | job | P4-K5：normaliseAudio と同じ要求で、各ファイルの測定値・予定と実際の gain・音割れ・不可逆再エンコードを返す。音声は書かない。 |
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

## Phase 3 追補（P3-C）

P3-00 の7種類・15行の GAP を、既存の4結果スキーマへの任意項目だけで閉じる。公開 operation の追加・削除・権限変更は行わない。README §1 / §1.1 の署名なし・TV はホスト経由・単純な pairing と queue 作成を維持する。

| 既存スキーマ / operation | 任意の追補 |
|---|---|
| `DiagnosticSnapshot` / `getDiagnostics` | `runtime`（goHeapAllocBytes / goSysBytes / rssBytes は ByteSize、goroutineCount / libraryTrackCount は非負整数、sampledAt は日時）、`playback`（sessionId / normalisationGainDb は −24〜12 の double / liveCorrectionGainLinear は非負 double）、`unavailableSources`（文字列配列）。runtime / playback の子項目もすべて任意とし、取得に失敗した値は省略して unavailableSources に取得元を記録する。既存の必須 cpuPercent / memoryBytes / rms は変更しない。 |
| `TrackMetadataItem` / `getTrackMetadata` | fileMetadata（既存 TrackMetadata）、mismatchedFields、tagWritable、unwritableReason、fileHasArtwork、bitrateBitsPerSecond、durationSeconds。既存 mixedFields / writableFields に名前付きの項目名 enum がないため、mismatchedFields も文字列配列とした。bitrate は非負整数、duration は非負 double。 |
| `YouTubeResolutionResult` / `resolveYouTube` | author / durationSeconds / description / artwork（既存 ArtworkDescriptor）、captionTracks（新設 YouTubeCaptionTrack の配列）、contentLoudness（必須 status は available/unavailable、lufs / unavailableReason は任意）、unavailableFields（文字列配列）。captionId は opaque、languageCode / label / kind（manual/automatic）は必須。既存 captions の文字列配列と必須性は維持。公式経路で取得できない情報は unavailable とし、非公式抽出を要求しない。 |
| `MtpDevice` / `listMtpDevices` | manufacturer / model / deviceVersion / serialNumber / product（文字列）。既存 x-transports は bridge / wails、scope は local であり、機器識別情報を LAN に公開しない。 |

以下の9スキーマを `x-internal: true` とし、`internal/storage/layout.go` のコレクション定数と `Schemas` に登録する。公開操作からの推移的な非参照とコレクション対応を既存 apigen テストで検証する。

| スキーマ / collection | キー | 内容・判断 |
|---|---|---|
| `TlsIdentityRecord` / `tlsIdentity` | SingletonID | certificatePem / spkiFingerprint（既存 SPKIFingerprint：SPKI の SHA-256、padding なし base64url）/ notBefore / notAfter / generation（Sequence）/ privateKeyRef。秘密鍵本体は保存値に含めず、データディレクトリ直下のファイル名のみを参照する。P3-07 が別ファイルへ権限0600で保存する。 |
| `PairingSecretRecord` / `pairingSecrets` | InvitationId | invitationId / secretHash（既存 Sha256）/ attemptsRemaining（0〜5）/ expiresAt、任意の consumedAt。既存 PairingInvites は公開 PairingInvitation を保存し、secretHash・残試行数・消費日時を持たないため別記録とした。公開招待の secret / code をハッシュ保存の代用にしない。消費と端末登録は P3-07 で同一 commit にする。 |
| `PeerAuthorisationRecord` / `peerAuthorisations` | DeviceId | deviceId / roles（文字列配列）/ relayAllowed / updatedAt / reachability（必須 addresses、任意 lastSeenAt / spkiFingerprint）。既存 C05 の owner/origin allowlist と revision を失わないよう、既存 PeerAuthorisation を保持する任意の authorisation も追加。P3-08 は deviceId と peerDeviceId、relayAllowed と mayRelay の一致を検証する。roles は権限として扱わない。 |
| `SyncPolicyRecord` / `syncPolicy` | SingletonID | mode（auto/catalogOnly/pull/push）/ encoding（既存 DiscEncoding）/ limits（既存 Limits）。Settings に sync 節がないため追加。公開 SyncPolicy の enabled / peerIds / direction / catalogueOnly / revision を保持できるよう、任意の policy を既存型への参照として追加。P3-08 は mode / encoding との整合を検証する。limits は独自の自由形式 map を作らず既存の上限構造を利用する。 |
| `SyncCheckpointRecord` / `syncCheckpoints` | peer DeviceId/checkpointId | checkpointId（opaque な文字列）/ peerDeviceId / revision（Revision）/ createdAt / expiresAt / pageCount（非負整数）。固定 snapshot の本文・ページはこの記録自体には含めない。 |
| `SyncAckRecord` / `syncAcks` | peer DeviceId | peerDeviceId / ackedThroughSequence（Sequence）/ receivedRanges（既存 SequenceRange 配列）/ updatedAt。C05 の durable な連続範囲だけを ack とし、最大受信値や deferred 項目で前進しない。範囲整合と未配布 ack の拒否は P3-18 が実装する。 |
| `CacheEntryRecord` / `cacheEntries` | AssetId | assetId / byteSize（ByteSize）/ pinned / lastAccessedAt / state（downloading/ready/evicting）、任意の sourceDeviceId。 |
| `UploadRecord` / `uploads` | UploadId | uploadId / ownerDeviceId / expectedByteSize（ByteSize）/ expectedSha256（既存 Sha256）/ receivedBytes（ByteSize）/ state（open/committed/cancelled/expired）/ expiresAt / stagingRef。stagingRef は内部参照であり公開パスにしない。 |
| `SidecarAssignmentRecord` / `sidecarAssignment` | SingletonID | 既存 SidecarAssignment と同じ必須 revision（Revision）、任意 primaryReceiverDeviceId。未割当て状態を保持する。 |

日時は date-time、通常件数は0〜9007199254740991、Sequence / Revision / ByteSize は既存の十進文字列型を参照する。内部 enum には既存公開 Go 定数を改名しないため必要に応じて固有名を付ける。

`relay.receiverLagged` は追加しない。contract-decisions §1 の E01–E50 に対応するイベントも、それを示唆する E 番号もない。phase3-plan の保存不足一覧には relay の遅延通知があるが、今回の条件付き決定に従い、P3-14 が必要とする場合は P1-01 へ契約変更を依頼する。

`p3-00/build_ledger.py` と生成された `ledger.tsv` の GAP 参照を getDiagnostics / getTrackMetadata / resolveYouTube / listMtpDevices に置き換え、理由欄も実際の追補へ更新した。旧項目の件数・実装担当は維持する。契約操作数は実際の143のままとし、P3-00 の報告・units の旧 GAP 記述は今回の編集範囲外なので変更しない。台帳の閉鎖は各サービスの実装完了を意味しない。

生成物は `tools/apigen` で再生成する。module・依存バージョン・生成器本体は変更しない。Swift の生成入力は更新するが、Swift ビルドと実機での秘密鍵保存・TLS/pairing・Sync の意味検証はホストと後続 unit が行う。

## Phase 3 追補（P3-C2）

Round B の依頼と Round C の Job 項目結果を追補する。operation の追加・削除・権限・transport の変更はない。既存の Go 型名・定数名を維持する。

| スキーマ | 追補と利用者 |
|---|---|
| `JobItemResult` | `LibraryItemResult`（kind / trackId / action: added・updated・unchanged・locatorRemoved・removed・fileDeleted、P3-02）、`ArtworkImportItemResult`（kind / artworkId / assetId / sha256: Sha256 / byteSize: ByteSize / mediaType、P3-03）、`DiscTrackItemResult`（kind / trackNumber ≥ 1、任意 title / trackId、P3-11）を追加。kind discriminator の mapping も追加する。DiscRipResult.failedItemsRef は DiscTrackItemResult と JobItem.error の ApiError を持つ JobItems を参照し、trackId は取込後に設定する。 |
| `MetadataUpdateItemResult` / `TrackMetadataItem` | 任意 libraryOnlyReason と unwritableReason は共通の `MetadataLibraryOnlyReason` enum。現 librarymetadata の説明文を wire 値として維持し、writeTags=false 用の writeTagsDisabled を追加する。値は no readable local file / file tags could not be read / file tags are not writable / audio format or file permissions do not permit tag writeback / unsupported format / tag writeback was not requested / writeTagsDisabled。unsupported format は既存の注入 TagData と契約検証に現れる値。新しい writeTags=false の結果には writeTagsDisabled を使う。Go は x-go-type: string の alias とし、既存の *string 代入を維持する。P3-03 が理由欄への移行を行う。 |
| `TrackMetadataItem` | 任意の文字列 fileTitle / fileAlbumTitle。P3-03 がファイル側 title / album の比較表示に使用する。 |
| `ArtworkAssignmentResult` | artworkId を任意にする。clear 後は省略。Go では x-go-type-skip-optional-pointer と omitempty により既存の ArtworkId 文字列型を維持し、空文字列で省略する。入力 `ArtworkAssignment.artworkId` は必須のままで set / clear を明示する。keep は setAlbumArtwork を呼ばないこと。Round B の入力任意化の依頼は採用しない。 |

MTP / 端末 Job を監査した。`TransferItemResult` は assetId / byteSize が必須のため、ライブラリの曲と一致しない MTP 項目に使うと偽の AssetId が必要になる。`MtpTransferPlan.itemsPageRef` の JobItems 用に `MtpPlanItemResult` を追加した。必須 kind、任意 trackId / entryId / assetId / byteSize / unmatchedReason（noLibraryMatch・ambiguousLibraryMatch・missingLocalFile・unsupportedFormat）を持つ。JobItem.itemId が各項目を識別し、利用可能な source ID を trackId / entryId に入れる。未一致は unmatchedReason、処理失敗は JobItem.error。既存 MtpTransferPlan の必須性は変更しない。転送は既存 TransferItemResult を使い、削除には新しい `MtpEntryItemResult`（kind / entryId）を使う。P3-11 が採用する。

`discoverDevices` の候補参照にも `pairPeer` にも専用の JobItemResult がなかったため、`DiscoveryItemResult`（kind / candidate: 既存 DeviceCandidate）と `PeerPairingItemResult`（kind / deviceId）を追加した。失敗は JobItem.error とし、登録前で deviceId が未確定の失敗は result を省略できる。秘密は item に含めない。P3-17 が採用する。`searchDiscMetadata` は既存 DiscMetadataSearchResult.releasesPageRef / providers / errors、`importYouTubePlaylist` は既存 YouTubeImportItemResult、転送は既存 TransferItemResult で表現できるため変更しない。

| 内部スキーマ / collection | キー | 内容・担当 |
|---|---|---|
| `TombstoneRecord` / `tombstones` | `<collection>/<entityId>` | x-internal。必須 collection / entityId / deletedAt（date-time）/ revision（削除時の Revision）、任意 ownerDeviceId。storage の定数と Schemas に登録。P3-02 の削除と P3-18 の Sync が使用する。保持期間・回収条件は P3-18 が決める。ChangeLog.Delete とは別の保存場所であり、今回サービス側での書込みは追加しない。 |

pairing は契約の「60 per host per minute」を維持し、実装で送信元アドレスごと10回/分と host 全体60回/分の両方を課す。P3-07 の送信元別制限だけでは完了ではなく、P3-16 が統合時に host 側制限を接続・検証する。schema は変更しない。

PairingSecrets の ChangeLog には非公開 hash がある。公開イベントへこの記録や生 JSON を流してはならない。イベントへの射影・除外と回帰検証は P3-16 の担当であり、本追補ではイベントを変更しない。

`internal/jobs.Service.AcceptInCommit(ctx, AcceptRequest, CommitExtras)` を追加する。extras は任意の `ExpectedRevision *string`、追加 Entities、ChangeLog、`Receipt *repository.Receipt`。JobDefinition と JobRecord を含め1回の repository.Commit で確定する。期待 revision 指定時の ErrRevisionConflict は再試行せず、そのエラーのまま返す。呼出し側が snapshot・認可・冪等性を再検証する。省略時の競合再試行と既存 Accept の挙動は維持する。Receipt.Response は加工せず保存する。Start は成功後に呼ぶ。Round B の各サービスは今回変更せず、P3-16 と各 unit が後続で採用する。

生成器本体と go.mod / go.sum は変更しない。Go / TypeScript / registry / C fingerprint / Swift 入力を再生成する。Swift の生成・ビルド・実機確認はホスト側で行う。

## Phase 3 追補（P3-C3）

Round C・D・E の契約不足を次表で確定する。操作の追加・削除、scope・transport の変更はない。既存 Go 型名を維持し、廃止フィールドの互換コピーは残さない。新情報の取得・保存・利用は P3-RF2、依存注入とイベント合成は P3-16 が担当する。

| 対象 | 追補・理由 | 採用単位 |
|---|---|---|
| `NetworkStatus.spkiFingerprint` | 自ホストの TLS SPKI SHA-256 を既存 SPKIFingerprint（padding なし base64url）で返す任意欄。別の pin 形式を作らない。 | P3-17 / deviceservice、P3-RF2 |
| `NetworkStatus.interfaces` / `NetworkInterface` | name / addresses の公開射影を任意配列で返す。OS の私有情報を丸ごと返さない。 | P3-17 / deviceservice、P3-RF2 |
| `NetworkStatus.peers` / `NetworkPeer` | deviceId / addresses / spkiFingerprint / reachable、任意 lastSeenAt の任意配列。PeerAuthorisationRecord の token・secret 参照・ファイルパスは公開しない。 | P3-17 / deviceservice、P3-RF2 |
| `SidecarAssignmentSet` | primaryReceiverDeviceId を任意化し、省略を解除とする。x-go-type-skip-optional-pointer により既存 Go の DeviceId 型を維持し、空値を JSON から省略する。読取 SidecarAssignment と保存 SidecarAssignmentRecord は既に任意であり維持。 | P3-17 / deviceservice、P3-RF2 |
| mDNS TXT | schema 変更なし。deviceservice は `spki=<fingerprint>` を広告し、QR / pairing から得た pin と照合する。phase3-plan の `spkiFingerprint=` 案より今回の確定キーを優先。 | P3-17 / deviceservice、P3-RF2 |
| `YouTubeThumbnail` / `YouTubeResolutionResult.thumbnails` | HTTPS URL / 正整数 width / height、任意配列は最大8件。公式 URL をそのまま表示し、artwork として取得・保存しない。 | P3-12 / officialyoutube、P3-RF2 |
| `FileSelection` | cancelled boolean を削除し、status を selected / cancelled / timedOut にする。取消しと timeout を別の状態で表す。 | P3-11 / platformservice、P3-RF2 |
| `Dependency.problem` | notFound / notExecutable / versionUnsupported / probeFailed の任意 enum。実行ファイルのパスや生 probe エラーは含めない。 | P3-11 / platformservice、P3-RF2 |
| `listMtpStorages` | entries と同じ cursor / limit（既定100、最大200）/ snapshotRevision / filter / sort を operation・論理入力・request envelope に追加。 | P3-09 / mtpservice、P3-RF2 |
| `MtpTransferPlanCreate.trackIds` | library track の upload 用に最大5000件の任意配列を追加。 | P3-09 / mtpservice、P3-RF2 |
| `MtpTransferPlanCreate.target` / `MtpTransferTarget` | 任意 target に必須 storageId / 任意 folderEntryId。folderEntryId の省略は storage root。 | P3-09 / mtpservice、P3-RF2 |
| MTP の重複・未一致 | duplicatePolicy の skip / overwrite / rename と unmatchedReason の既存4値は既に型付きなので維持。MtpPlanItemResult に duplicateReason（alreadyOnDevice / nameConflict）の任意 enum を追加。汎用 ConflictErrorDetails.reason を MTP 専用に狭めない。 | P3-09 / mtpservice、P3-RF2 |
| `DiscMetadataSearchResult` / `DiscRelease` | releasesPageRef を削除し、必須 releases（最大25件）に置換。候補は releaseId / title / artist / trackCount / provider、任意 year。存在しない取得操作への参照をなくす。 | P3-10 / discservice、P3-RF2 |
| `DiscMetadata.revision` | 任意 Revision を追加。選択 revision を捏造せず、サービスが保有する revision を採用時に設定する。 | P3-10 / discservice、P3-RF2 |
| `DiscTrack.title` | TrackMetadata に title がないため任意欄を追加。TrackMetadata 側へ重複追加しない。 | P3-10 / discservice、P3-RF2 |
| `SyncCheckpointRecord` / `syncCheckpoints` | x-internal の既存保存型に必須 kind（snapshot / pullCursor / pushCursor）、任意 cursor / direction（pull / push）を追加。同じ collection を使い、ID 接頭辞と永久 Receipt による cursor の代用を P3-RF2 で廃止する。 | P3-08 / syncrunner、P3-18 / syncprotocol、P3-RF2 |
| `SyncSnapshot` / `SyncSnapshotPage` / `OriginWatermark` | 両方に任意 originWatermarks（originDeviceId / sequence）を追加。固定 snapshot に含む origin ごとの上限を渡す。省略された snapshot から圧縮済み履歴を復旧できるとは扱わない。 | P3-18 / syncprotocol、P3-08 / syncrunner、P3-RF2 |
| snapshot import | 新規公開操作なし。syncprotocol のローカル method で snapshot と origin marks を原子的に取り込み、その後の delta を取得する。SyncEntity に changeId / payloadHash は足さない。 | P3-18 / syncprotocol、P3-08 / syncrunner、P3-RF2 |
| `SyncTransferItemResult` | JobItemResult に peerDeviceId / direction / imported / deferred / rejected、任意 pauseReason / rejections（最大50件、entityId / ErrorCode）の variant を追加。拒否全件の私有 archive と公開要約を区別する。 | P3-08 / syncrunner、P3-RF2 |
| `SyncProposalItemResult` | JobItemResult に entityId、任意 appliedOwnerRevision / cancelOutcome の variant を追加。cancelOutcome は Job と同じ cancelled / tooLate / unsupported。 | P3-08 / syncrunner、P3-RF2 |
| `SyncPauseReason` | 指示が参照する「既存 pause enum」は HEAD になく、SyncRunResult.pauseReason は自由文字列だった。現 runner の peerUnreachable / insufficientStorage / cancelled を共通 enum にし、転送項目でも使用する。x-go-type: string により既存 Go の文字列代入を維持。 | P3-08 / syncrunner、P3-RF2 |
| asset 未着の新規 track | schema 変更なし。syncprotocol は locator のない catalogue replica と provenance を即時に import し、媒体を別に download する。SyncImportItemResult に asset 不足専用の理由 enum は存在しない。observation の参照 track 不足などに必要な deferred 状態は維持。 | P3-18 / syncprotocol、P3-08 / syncrunner、P3-13 / mediadownloads、P3-RF2 |
| relay の TTL・再取得 | RelayCreate に LeaseTTL 入力は存在しないので削除なし。MediaLease.ttlSeconds=300 を維持。readRelay の説明に media.read を持つ primary receiver が descriptor 読取で新しい lease を取得し、古い lease は自然失効すると明記。RelayStreamDescriptor に任意 lease を追加。renew 操作は作らない。サービス内部 LeaseTTL 設定の固定化と再取得実装は P3-RF2。 | P3-14 / relayservice、P3-RF2 |
| eventWatermark | 正本は repository ChangeLog sequence。Broker の採番を P3-16 が合わせる。別 schema / 別 watermark は作らない。 | P3-14、P3-16 |
| JobDefinition / JobItems の ChangeLog | schema 変更なし。全 entity 変更の記録は P3-INF が jobs 基盤で補い、P3-16 が合成確認する。private jobDefinitions を公開イベントにそのまま流さず、jobs.progress / completed を公開射影する。 | P3-INF、P3-16 |
| SecretStore・grant・実機 adapter | schema 変更なし。pairingservice / deviceservice で保存場所・権限・バックアップを揃える。GrantIssuer、複数 MTP 機器、Runtime / Instance / Visualisation / Shutdown、実 FreeSpace は合成で接続する。 | P3-09・10・11・17、P3-16 |
| FileBlobStore の削除と競合 | schema 変更なし。DeleteBlob と Promote / 排除のロックは P3-INF の media 基盤で補い、evicting の起動時照合・孤立 blob 回収を接続する。 | P3-INF、P3-13・15、P3-16 |
| relay / sync / 横断の接続 | schema 変更なし。LeaseChecker / WithLeaseGuard / Touch / queue 認可、RelaySource / LeaseVerifier の readRelay 振分けと終了・失効 hook、RunAuto の定期・発見時起動、Notifier / Cancel と適用後取消し hook、共通 PinningClient を接続する。 | P3-08・13・14・17、P3-16 |
| Phase 4 の継続事項 | push 前 transcoding、playlist entry 転送、期限切れ upload 再作成、relay registry / Receipt の保持上限は今回の schema 変更に含めない。 | P3-08・14・18、Phase 4 |

新しい公開情報は採用前の欠落を虚偽の値で埋めないため任意とした。NetworkPeer / DiscRelease / YouTubeThumbnail / OriginWatermark 自体の識別・必須値は必須。既存保存型の discriminator kind は必須化し、現 producer の保存値も snapshot / pullCursor / pushCursor に追従する。collection の追加は不要で、internal/storage.Schemas の SyncCheckpoints → SyncCheckpointRecord と SidecarAssignment → SidecarAssignmentRecord の対応を維持する。
