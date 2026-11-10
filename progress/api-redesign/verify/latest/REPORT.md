# 実プロセス検証レポート（生成物）

- 開始: 2026-11-10 12:11:09
- 終了: 2026-11-10 12:11:12
- バイナリ: `/tmp/uxvbin-284626506/uxm`
- データフォルダ: `/tmp/uxv-3112421151`（保持: いいえ）
- プロセス終了: exit status 0 / ソケットファイル削除: はい

## 概要

| 分類 | 件数 |
|---|---|
| 合計（registry の operation） | 150 |
| pass（期待どおり・schema 適合） | 34 |
| fail | 1 |
| unavailable（capability_unavailable） | 4 |
| waived（lan-only・IPC 不可） | 4 |
| uncalled（呼べていない） | 107 |

## シナリオの主張

| 名前 | 結果 | 内容 |
|---|---|---|
| migration.tracks | 合格 | listTracks returned 6 items as the fixture defines |
| migration.albums | 合格 | listAlbums returned 2 items as the fixture defines |
| migration.artists | 合格 | listArtists returned 2 items as the fixture defines |
| migration.playlists | 合格 | listPlaylists returned 1 items as the fixture defines |
| migration.log | 合格 | process log contains "legacy library migrated" |

## fail の operation

| operationId | 呼び出し | status | error code | 最初の問題 |
|---|---|---|---|---|
| getNetworkStatus | GET /v1/local/network-status | 503 | dependency_unavailable | product: dependency unavailable |

## unavailable の operation

| operationId | 呼び出し | status | error code |
|---|---|---|---|
| getLocalInstanceStatus | GET /v1/local/instance-status | 409 | capability_unavailable |
| getVisualisation | GET /v1/local/visualisation | 409 | capability_unavailable |
| listDiscs | GET /v1/local/discs | 409 | capability_unavailable |
| listMtpDevices | GET /v1/local/mtp-devices | 409 | capability_unavailable |

## uncalled の operation（パス接頭辞ごと）

### /v1/albums（2 件）

- `setAlbumArtwork` PUT /v1/albums/{id}/artwork: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `setAlbumTrackOrder` PUT /v1/albums/{id}/track-order: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う

### /v1/assets（2 件）

- `inspectMedia` HEAD /v1/assets/{id}/renditions/{renditionId}: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `readMedia` GET /v1/assets/{id}/renditions/{renditionId}: call class "transfer" は V1-a の対象外（V1-b 以降）

### /v1/collection-preferences（1 件）

- `setCollectionPreferences` PUT /v1/collection-preferences: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う

### /v1/device-preference-imports（1 件）

- `importLegacyDevicePreferences` POST /v1/device-preference-imports: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う

### /v1/downloads（1 件）

- `downloadTracks` POST /v1/downloads: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う

### /v1/event-batches（1 件）

- `readEventBatch` GET /v1/event-batches: required query parameter(s) topics not supplied by the V1-a default input

### /v1/events（1 件）

- `subscribeEvents` GET /v1/events: call class "subscription" は V1-a の対象外（V1-b 以降）

### /v1/jobs（3 件）

- `cancelJob` POST /v1/jobs/{id}/cancel: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `getJob` GET /v1/jobs/{id}: no id: the list operation for "jobs" returned no items in this run
- `listJobItems` GET /v1/jobs/{id}/items: no id: the list operation for "jobs" returned no items in this run

### /v1/local（42 件）

- `analyseLoudness` POST /v1/local/loudness-analyses: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `approvePairingSession` POST /v1/local/pairing-sessions/{id}/approve: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `beginEmbedSession` POST /v1/local/embed-sessions: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `cancelPairingInvitation` DELETE /v1/local/pairing-invitations/{id}: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `closeMtpSession` DELETE /v1/local/mtp-sessions/{id}: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `createMtpDirectory` POST /v1/local/mtp-sessions/{id}/directories: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `createPairingInvitation` POST /v1/local/pairing-invitations: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `deleteMtpEntry` DELETE /v1/local/mtp-sessions/{id}/entries/{entryId}: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `discoverDevices` POST /v1/local/discoveries: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `ejectDisc` POST /v1/local/discs/{id}/eject: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `ejectMtpDevice` POST /v1/local/mtp-sessions/{id}/eject: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `endEmbedSession` DELETE /v1/local/embed-sessions/{id}: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `evictCache` POST /v1/local/cache/evictions: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `getPairingInvitation` GET /v1/local/pairing-invitations/{id}: path has more than one parameter; id source not obvious
- `grantDroppedFiles` POST /v1/local/dropped-files: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `importLocalFiles` POST /v1/local/file-imports: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `listMtpEntries` GET /v1/local/mtp-sessions/{id}/entries: path has more than one parameter; id source not obvious
- `listMtpStorages` GET /v1/local/mtp-sessions/{id}/storages: path has more than one parameter; id source not obvious
- `normaliseAudio` POST /v1/local/normalisations: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `openMtpSession` POST /v1/local/mtp-sessions: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `pairPeer` POST /v1/local/peer-pairings: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `planMtpTransfer` POST /v1/local/mtp-transfer-plans: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `previewNormalisation` POST /v1/local/normalisation-previews: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `rejectPairingSession` POST /v1/local/pairing-sessions/{id}/reject: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `reloadTrackTags` POST /v1/local/track-metadata/reloads: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `reportEmbedEngine` POST /v1/local/embed-sessions/{id}/reports: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `revokeDevice` DELETE /v1/local/devices/{id}: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `ripDisc` POST /v1/local/disc-rips: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `runSync` POST /v1/local/sync/runs: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `scanLibrary` POST /v1/local/scans: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `searchDiscMetadata` POST /v1/local/disc-metadata/searches: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `selectDiscMetadata` POST /v1/local/disc-metadata/selections: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `selectLocalFiles` POST /v1/local/file-selections: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `setCachePolicy` PATCH /v1/local/cache/policy: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `setLibraryRoots` PUT /v1/local/library-roots: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `setSidecarAssignment` PUT /v1/local/sidecar-assignment: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `setSyncPeerAuthorisation` PUT /v1/local/sync-peers/{id}/authorisation: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `setSyncPolicy` PUT /v1/local/sync/policy: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `shutdownLocalInstance` POST /v1/local/shutdown: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `transferMtpFiles` POST /v1/local/mtp-transfers: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `updateDevice` PATCH /v1/local/devices/{id}: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `updateSettings` PATCH /v1/local/settings: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う

### /v1/lyrics（1 件）

- `importLyrics` POST /v1/lyrics/imports: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う

### /v1/media-resolutions（1 件）

- `resolveMedia` POST /v1/media-resolutions: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う

### /v1/offline-playback-plans（8 件）

- `ackOfflinePlaybackPlan` POST /v1/offline-playback-plans/{id}/acks: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `activateOfflinePlaybackPlan` POST /v1/offline-playback-plans/{id}/activations: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `createOfflinePlaybackPlan` POST /v1/offline-playback-plans: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `getOfflinePlaybackPlan` GET /v1/offline-playback-plans/{id}: no id: the list operation for "offline-playback-plans" returned no items in this run
- `listOfflinePlanEntries` GET /v1/offline-playback-plans/{id}/manifest: no id: the list operation for "offline-playback-plans" returned no items in this run
- `listOfflinePlanTransitions` GET /v1/offline-playback-plans/{id}/transitions: no id: the list operation for "offline-playback-plans" returned no items in this run
- `retireOfflinePlaybackPlan` DELETE /v1/offline-playback-plans/{id}: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `reviseOfflinePlaybackPlan` POST /v1/offline-playback-plans/{id}/revisions: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う

### /v1/pairing（3 件）

- `confirmPairingSession` POST /v1/pairing/sessions/{id}/confirm: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `getPairingSession` GET /v1/pairing/sessions/{id}: path has more than one parameter; id source not obvious
- `startPairingSession` POST /v1/pairing/sessions: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う

### /v1/play-observations（1 件）

- `appendPlayObservations` POST /v1/play-observations: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う

### /v1/playback-engines（2 件）

- `attachPlaybackEngine` POST /v1/playback-engines: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `detachPlaybackEngine` DELETE /v1/playback-engines/{id}: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う

### /v1/playback-sessions（13 件）

- `claimPlaybackTarget` POST /v1/playback-sessions/{id}/target-claims: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `closePlaybackSession` DELETE /v1/playback-sessions/{id}: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `commandPlayback` POST /v1/playback-sessions/{id}/commands: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `createPlaybackSession` POST /v1/playback-sessions: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `editQueue` POST /v1/playback-sessions/{id}/queue-edits: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `getPlaybackSession` GET /v1/playback-sessions/{id}: no id: the list operation for "playback-sessions" returned no items in this run
- `getQueue` GET /v1/playback-sessions/{id}/queue: no id: the list operation for "playback-sessions" returned no items in this run
- `listPlaybackDirectives` GET /v1/playback-sessions/{id}/directives: no id: the list operation for "playback-sessions" returned no items in this run
- `replaceQueue` PUT /v1/playback-sessions/{id}/queue: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `reportPlaybackEngine` POST /v1/playback-sessions/{id}/reports: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `setPlaybackOutput` PUT /v1/playback-sessions/{id}/output: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `setPlaybackProcessing` PUT /v1/playback-sessions/{id}/processing: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `setQueuePolicy` PATCH /v1/playback-sessions/{id}/queue-policy: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う

### /v1/playlists（6 件）

- `addPlaylistEntries` POST /v1/playlists/{id}/entries: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `createPlaylist` POST /v1/playlists: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `deletePlaylist` DELETE /v1/playlists/{id}: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `removePlaylistEntry` DELETE /v1/playlists/{id}/entries/{entryId}: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `setPlaylistEntryOrder` PUT /v1/playlists/{id}/entry-order: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `updatePlaylist` PATCH /v1/playlists/{id}: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う

### /v1/prefetch-plans（1 件）

- `planPrefetch` POST /v1/prefetch-plans: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う

### /v1/relays（2 件）

- `createRelay` POST /v1/relays: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `stopRelay` DELETE /v1/relays/{id}: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う

### /v1/sync（4 件）

- `ackSyncChanges` POST /v1/sync/acks: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `createSyncSnapshot` POST /v1/sync/snapshots: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `importSyncChanges` POST /v1/sync/imports: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `readSyncSnapshot` GET /v1/sync/snapshots/{id}: path has more than one parameter; id source not obvious

### /v1/track-deletions（1 件）

- `deleteTracks` POST /v1/track-deletions: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う

### /v1/track-metadata（2 件）

- `getTrackMetadata` POST /v1/track-metadata/query: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `updateTrackMetadata` POST /v1/track-metadata/updates: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う

### /v1/tracks（1 件）

- `putLyrics` PUT /v1/tracks/{id}/lyrics: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う

### /v1/uploads（4 件）

- `cancelUpload` DELETE /v1/uploads/{id}: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `commitUpload` POST /v1/uploads/{id}/commit: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `createUpload` POST /v1/uploads: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `writeUpload` PUT /v1/uploads/{id}/content: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う

### /v1/youtube（3 件）

- `importYouTubePlaylist` POST /v1/youtube/playlist-imports: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `registerYouTube` POST /v1/youtube/registrations: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `resolveYouTube` POST /v1/youtube/resolutions: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う

## waived の operation

- `proposeSyncMutation` POST /v1/sync/mutation-proposals: lan-only (V1-b)
- `readRelay` GET /v1/relays/{id}/stream: lan-only (V1-b)
- `redeemPairingInvitation` POST /v1/pairing/redeem: lan-only (V1-b)
- `rotateCredential` POST /v1/credentials/rotate: lan-only (V1-b)
