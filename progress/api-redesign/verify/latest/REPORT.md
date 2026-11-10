# 実プロセス検証レポート（生成物）

- 開始: 2026-11-10 12:25:09
- 終了: 2026-11-10 12:25:16
- バイナリ: `/tmp/uxvbin-504098060/uxm`
- データフォルダ: `/tmp/uxv-1287853415`（保持: いいえ）
- プロセス終了: exit status 0 / ソケットファイル削除: はい

## 概要

| 分類 | 件数 |
|---|---|
| 合計（registry の operation） | 150 |
| pass（期待どおり・schema 適合） | 59 |
| fail | 2 |
| unavailable（capability_unavailable） | 6 |
| waived（lan-only・IPC 不可） | 4 |
| uncalled（呼べていない） | 79 |

## シナリオの主張

| 名前 | 結果 | 内容 |
|---|---|---|
| migration.tracks | 合格 | listTracks returned 6 items as the fixture defines |
| migration.albums | 合格 | listAlbums returned 2 items as the fixture defines |
| migration.artists | 合格 | listArtists returned 2 items as the fixture defines |
| migration.playlists | 合格 | listPlaylists returned 1 items as the fixture defines |
| migration.log | 合格 | process log contains "legacy library migrated" |
| library.baseline-count | 合格 | library has the 6 fixture tracks before the scenario |
| library.roots-readback | 合格 | library roots read back unchanged after setLibraryRoots |
| library.rescan-no-duplicates | 合格 | rescanning the unchanged folder keeps the track count |
| library.add-extra-count | 合格 | one added file gives one more track after rescan |
| library.track-readback | 合格 | getTrack returns the added track |
| library.album-tracks-contain-added | 合格 | listAlbumTracks of the added track's album lists it |
| library.remove-restores-count | 合格 | removing the added track restores the fixture track count |
| playlist.add-entries-readback | 合格 | addPlaylistEntries adds three entries in the given order |
| playlist.reorder-readback | 合格 | setPlaylistEntryOrder puts the reversed order in effect |
| playlist.remove-entry-readback | 合格 | removePlaylistEntry leaves two entries without the removed one |
| playlist.rename-readback | 合格 | updatePlaylist renames the playlist |
| playlist.delete-readback | 合格 | deletePlaylist removes the scenario playlist; the baseline playlist remains |
| lyrics.migrated | 合格 | the migrated .lrc lyrics are readable and non-empty |
| lyrics.migrated-timed-cues | 合格 | the migrated lyrics expose 2 timed cue(s) |
| lyrics.put-plain-readback | 合格 | putLyrics (plain) reads back |
| lyrics.put-lrc-readback | 合格 | putLyrics (lrc) reads back with timed cues |
| lyrics.translation-readback | 合格 | putLyrics stores a translation |
| lyrics.import-readback | 合格 | importLyrics replaces the lyrics with the uploaded text |
| metadata.update-readback | 合格 | updateTrackMetadata changes the title, read back with getTrack |
| metadata.query-readback | 合格 | getTrackMetadata answers after the update |
| metadata.reload-tags | 合格 | reloadTrackTags finished |
| album.track-order-readback | 合格 | setAlbumTrackOrder applies the reversed order |
| settings.shuffle-readback | 合格 | updateSettings flips the default shuffle, read back by getSettings |
| settings.equaliser-readback | 合格 | updateSettings toggles the equaliser, read back by getSettings |
| settings.restore-readback | 合格 | the original default shuffle is restored |
| collection.set-readback | 合格 | setCollectionPreferences sets shuffle on for the playlist |
| jobs.get-finished | 合格 | getJob returns a finished job |
| jobs.cancel-finished-rejected | 合格 | cancelJob on a finished job is rejected with 412 precondition_failed |
| analysis.loudness-readback | 合格 | analyseLoudness stores a measurement for the extra track |
| normalise.preview | 合格 | previewNormalisation finished and left the extra file byte-identical |
| normalise.apply | 合格 | normaliseAudio finished and rewrote the extra file (read back from disk) |

## fail の operation

| operationId | 呼び出し | status | error code | 最初の問題 |
|---|---|---|---|---|
| getNetworkStatus | GET /v1/local/network-status | 503 | dependency_unavailable | product: dependency unavailable |
| setLibraryRoots | PUT /v1/local/library-roots | 404 | not_found | product: not found |

## unavailable の operation

| operationId | 呼び出し | status | error code |
|---|---|---|---|
| getLocalInstanceStatus | GET /v1/local/instance-status | 409 | capability_unavailable |
| getVisualisation | GET /v1/local/visualisation | 409 | capability_unavailable |
| grantDroppedFiles | POST /v1/local/dropped-files | 409 | capability_unavailable |
| listDiscs | GET /v1/local/discs | 409 | capability_unavailable |
| listMtpDevices | GET /v1/local/mtp-devices | 409 | capability_unavailable |
| selectLocalFiles | POST /v1/local/file-selections | 409 | capability_unavailable |

## uncalled の operation（パス接頭辞ごと）

### /v1/albums（1 件）

- `setAlbumArtwork` PUT /v1/albums/{id}/artwork: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う

### /v1/assets（2 件）

- `inspectMedia` HEAD /v1/assets/{id}/renditions/{renditionId}: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `readMedia` GET /v1/assets/{id}/renditions/{renditionId}: call class "transfer" は V1-a の対象外（V1-b 以降）

### /v1/device-preference-imports（1 件）

- `importLegacyDevicePreferences` POST /v1/device-preference-imports: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う

### /v1/downloads（1 件）

- `downloadTracks` POST /v1/downloads: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う

### /v1/event-batches（1 件）

- `readEventBatch` GET /v1/event-batches: required query parameter(s) topics not supplied by the V1-a default input

### /v1/events（1 件）

- `subscribeEvents` GET /v1/events: call class "subscription" は V1-a の対象外（V1-b 以降）

### /v1/jobs（1 件）

- `cancelJob` POST /v1/jobs/{id}/cancel: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う

### /v1/local（33 件）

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
- `importLocalFiles` POST /v1/local/file-imports: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `listMtpEntries` GET /v1/local/mtp-sessions/{id}/entries: path has more than one parameter; id source not obvious
- `listMtpStorages` GET /v1/local/mtp-sessions/{id}/storages: path has more than one parameter; id source not obvious
- `openMtpSession` POST /v1/local/mtp-sessions: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `pairPeer` POST /v1/local/peer-pairings: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `planMtpTransfer` POST /v1/local/mtp-transfer-plans: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `rejectPairingSession` POST /v1/local/pairing-sessions/{id}/reject: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `reportEmbedEngine` POST /v1/local/embed-sessions/{id}/reports: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `revokeDevice` DELETE /v1/local/devices/{id}: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `ripDisc` POST /v1/local/disc-rips: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `runSync` POST /v1/local/sync/runs: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `searchDiscMetadata` POST /v1/local/disc-metadata/searches: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `selectDiscMetadata` POST /v1/local/disc-metadata/selections: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `setCachePolicy` PATCH /v1/local/cache/policy: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `setSidecarAssignment` PUT /v1/local/sidecar-assignment: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `setSyncPeerAuthorisation` PUT /v1/local/sync-peers/{id}/authorisation: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `setSyncPolicy` PUT /v1/local/sync/policy: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `shutdownLocalInstance` POST /v1/local/shutdown: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `transferMtpFiles` POST /v1/local/mtp-transfers: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `updateDevice` PATCH /v1/local/devices/{id}: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う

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

### /v1/youtube（3 件）

- `importYouTubePlaylist` POST /v1/youtube/playlist-imports: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `registerYouTube` POST /v1/youtube/registrations: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う
- `resolveYouTube` POST /v1/youtube/resolutions: V1-a は読み取り（GET）だけを呼ぶ。書き込み系は V1-b で扱う

## waived の operation

- `proposeSyncMutation` POST /v1/sync/mutation-proposals: lan-only (V1-b)
- `readRelay` GET /v1/relays/{id}/stream: lan-only (V1-b)
- `redeemPairingInvitation` POST /v1/pairing/redeem: lan-only (V1-b)
- `rotateCredential` POST /v1/credentials/rotate: lan-only (V1-b)

## 旧機能との突き合わせ

| 状態 | 件数 |
|---|---|
| 合計（台帳の行） | 369 |
| verified（全ての目標が pass） | 75 |
| broken（目標に fail がある） | 3 |
| unavailable（目標が capability_unavailable） | 10 |
| unverified（目標が未呼び出しまたは waived） | 108 |
| unknown-target（台帳の目標が registry にない） | 0 |
| not-applicable（operation 以外の disposition） | 173 |

disposition 別: deleted 26, event 36, operation 196, schema 71, transportInternal 40

### broken（旧機能の目標が fail）

| 旧名 | source | 参照 | 目標 | 未知の目標 |
|---|---|---|---|---|
| GetLANAddress | appMethod | server/app_remote.go:1043 | getNetworkStatus |  |
| GetLANServerStatus | appMethod | server/app_remote.go:1048 | getNetworkStatus |  |
| SetLibraryPath | appMethod | server/app_scanner.go:108 | selectLocalFiles, setLibraryRoots |  |

### unavailable（目標が GUI 専用などで headless では評価不能）

| 旧名 | source | 参照 | 目標 | 未知の目標 |
|---|---|---|---|---|
| AudioGetFrequencyData | appMethod | server/app_audio.go:333 | getVisualisation |  |
| CDScan | appMethod | server/app_cdrip.go:13 | listDiscs |  |
| GetMTPDevices | appMethod | server/app_mtp.go:368 | listMtpDevices |  |
| MTPFetchDeviceInfo | appMethod | server/app_mtp.go:23 | listMtpDevices |  |
| MTPSelectDownloadFolder | appMethod | server/app_mtp.go:229 | selectLocalFiles |  |
| SelectAndChangeAlbumArtwork | appMethod | server/app_artwork.go:17 | selectLocalFiles, importLocalFiles, setAlbumArtwork |  |
| SelectFilesForNormalize | appMethod | server/app_normalize.go:331 | selectLocalFiles |  |
| SelectFolderForNormalize | appMethod | server/app_normalize.go:354 | selectLocalFiles |  |
| SelectMTPDownloadFolder | appMethod | server/app_mtp.go:219 | selectLocalFiles |  |
| SelectNormalizeOutputFolder | appMethod | server/app_normalize.go:344 | selectLocalFiles |  |

### unverified（目標が未呼び出しまたは waived・source 別）

#### appMethod（75 件）

- AddYouTubeLink（server/app_youtube.go:94）→ registerYouTube
- AudioGetCurrentDevice（server/app_audio.go:53）→ getPlaybackSession
- AudioGetDuration（server/app_audio.go:300）→ getPlaybackSession
- AudioGetPosition（server/app_audio.go:289）→ getPlaybackSession
- AudioGetStatus（server/app_audio.go:342）→ getPlaybackSession
- AudioIsLocalMuted（server/app_audio.go:82）→ getPlaybackSession
- AudioIsPaused（server/app_audio.go:322）→ getPlaybackSession
- AudioIsPlaying（server/app_audio.go:311）→ getPlaybackSession
- AudioPause（server/app_audio.go:109）→ commandPlayback
- AudioPlay（server/app_audio.go:90）→ createPlaybackSession, replaceQueue, commandPlayback
- AudioResume（server/app_audio.go:125）→ commandPlayback
- AudioSeek（server/app_audio.go:208）→ commandPlayback
- AudioSetDevice（server/app_audio.go:45）→ setPlaybackOutput
- AudioSetEqualizer（server/app_audio.go:281）→ setPlaybackProcessing
- AudioSetVolume（server/app_audio.go:219）→ commandPlayback
- AudioStartLiveLoudnessCorrection（server/app_live_loudness.go:33）→ setPlaybackProcessing
- AudioStop（server/app_audio.go:141）→ commandPlayback
- AudioStopLiveLoudnessCorrection（server/app_live_loudness.go:41）→ setPlaybackProcessing
- AutoSyncPairedDevices（server/app_sync_auto.go:37）→ runSync
- CDApplyMetadata（server/app_cdrip.go:25）→ selectDiscMetadata
- CDApplyVocaDBMetadata（server/app_cdrip.go:40）→ selectDiscMetadata
- CDCancelRip（server/app_cdrip.go:197）→ cancelJob
- CDEject（server/app_cdrip.go:200）→ ejectDisc
- CDSearchTOC（server/app_cdrip.go:17）→ searchDiscMetadata
- CDSearchText（server/app_cdrip.go:21）→ searchDiscMetadata
- CDSearchVocaDB（server/app_cdrip.go:36）→ searchDiscMetadata
- CDStartRip（server/app_cdrip.go:51）→ ripDisc
- ConfirmSyncPairing（server/app_sync.go:159）→ confirmPairingSession
- DiscoverSyncDevices（server/app_sync.go:111）→ discoverDevices
- DownloadSyncTrack（server/app_sync_unified.go:26）→ downloadTracks
- EmbedReportEnded（server/app_embed_native.go:409）→ reportEmbedEngine
- EmbedReportError（server/app_embed_native.go:430）→ reportEmbedEngine
- EmbedSessionBegin（server/app_embed_native.go:164）→ beginEmbedSession
- EmbedSessionEnd（server/app_embed_native.go:399）→ endEmbedSession
- GetPairingQRDataURL（server/app_remote.go:1058）→ createPairingInvitation
- GetPairingURL（server/app_remote.go:1053）→ createPairingInvitation
- GetYouTubeEmbedLoudness（server/app_youtube.go:313）→ resolveYouTube
- GetYouTubeEmbedURL（server/embed_host.go:172）→ beginEmbedSession
- GetYouTubeInfo（server/app_youtube.go:23）→ resolveYouTube
- ImportYouTubePlaylist（server/app_youtube_playlist.go:99）→ importYouTubePlaylist
- IncrementPlayCount（server/app_playlist.go:83）→ appendPlayObservations
- MTPDeleteFile（server/app_mtp.go:215）→ deleteMtpEntry
- MTPDispose（server/app_mtp.go:235）→ closeMtpSession
- MTPDownloadFiles（server/app_mtp.go:70）→ planMtpTransfer, transferMtpFiles
- MTPEject（server/app_mtp.go:239）→ ejectMtpDevice
- MTPFetchStorages（server/app_mtp.go:27）→ listMtpStorages
- MTPGetUntransferredSongs（server/app_mtp.go:265）→ planMtpTransfer
- MTPInitialize（server/app_mtp.go:19）→ openMtpSession
- MTPMakeDirectory（server/app_mtp.go:225）→ createMtpDirectory
- MTPUploadFiles（server/app_mtp.go:55）→ planMtpTransfer, transferMtpFiles
- MTPUploadFilesWithStructure（server/app_mtp.go:128）→ planMtpTransfer, transferMtpFiles
- MTPWalk（server/app_mtp.go:31）→ listMtpEntries
- NormalizeCancelJob（server/app_normalize.go:143）→ cancelJob
- NotifyYouTubePlaybackState（server/app_remote_relay_notify.go:43）→ reportEmbedEngine
- PrefetchSyncTracks（server/app_sync_unified.go:83）→ planPrefetch
- PullSyncLibraryAssets（server/app_sync_assets.go:301）→ runSync
- PushSyncLibraryAssets（server/app_sync_assets.go:372）→ runSync
- PushSyncLibraryAssetsWithOptions（server/app_sync_assets.go:376）→ runSync
- QueueAdvanceFinished（server/app_queue.go:503）→ reportPlaybackEngine
- QueueGetState（server/app_queue.go:490）→ getQueue
- QueueJump（server/app_queue.go:454）→ commandPlayback
- QueueNext（server/app_queue.go:417）→ commandPlayback
- QueuePlaySongIDs（server/native_ui_api.go:86）→ replaceQueue
- QueuePrev（server/app_queue.go:436）→ commandPlayback
- QueueSet（server/app_queue.go:363）→ replaceQueue
- QueueSetLoopMode（server/app_queue.go:480）→ setQueuePolicy
- QueueSetShuffle（server/app_queue.go:471）→ setQueuePolicy
- QueueSetWithShuffle（server/app_queue.go:378）→ replaceQueue
- QueueStartCollection（server/app_queue.go:392）→ replaceQueue
- RefreshSyncRemoteCatalog（server/app_sync_unified.go:15）→ runSync
- ReportEmbedPlaybackState（server/app_remote_embed_state.go:65）→ reportEmbedEngine
- SetSidecarTargetDevice（server/app_sidecar.go:167）→ setSidecarAssignment
- SongFinished（server/app_playlist.go:163）→ reportPlaybackEngine
- SongSkipped（server/app_playlist.go:185）→ reportPlaybackEngine
- StartSyncPairing（server/app_sync.go:123）→ pairPeer, startPairingSession

#### dto（3 件）

- server.YouTubeEmbedLoudness（server/app_youtube.go:305）→ resolveYouTube
- youtube.CaptionTrackInfo（internal/youtube/youtube.go:59）→ resolveYouTube
- youtube.YouTubeVideoInfo（internal/youtube/youtube.go:22）→ resolveYouTube

#### lanRoute（19 件）

- /v1/local/shutdown（server/app_local.go:42）→ shutdownLocalInstance
- /v1/pairing/confirm（server/app_pairing.go:134）→ confirmPairingSession
- /v1/pairing/redeem（server/app_pairing.go:195）→ redeemPairingInvitation
- /v1/pairing/start（server/app_pairing.go:92）→ startPairingSession
- /v1/remote/artwork/（server/app_remote.go:394）→ resolveMedia, readMedia
- /v1/remote/command（server/app_remote.go:523）→ commandPlayback, replaceQueue, setQueuePolicy
- /v1/remote/file（server/app_remote.go:309）→ resolveMedia, readMedia, inspectMedia
- /v1/remote/file/（server/app_remote.go:309）→ resolveMedia, readMedia, inspectMedia
- /v1/remote/play-event（server/app_remote_play_event.go:38）→ appendPlayObservations
- /v1/remote/queue（server/app_remote_queue.go:24）→ getQueue
- /v1/remote/relay（server/app_remote_relay.go:322）→ readRelay
- /v1/remote/state（server/app_remote.go:458）→ getPlaybackSession, getSidecarAssignment
- /v1/remote/youtube/add（server/app_remote_youtube.go:46）→ registerYouTube
- /v1/remote/youtube/resolve（server/app_remote_youtube.go:17）→ resolveYouTube
- /v1/sync/assets/（server/app_sync_assets.go:171）→ resolveMedia, readMedia
- /v1/sync/discover（server/app_sync.go:96）→ discoverDevices
- /v1/sync/library/events（server/app_sync.go:494）→ appendPlayObservations, importSyncChanges, ackSyncChanges
- /v1/sync/library/import（server/app_sync_assets.go:247）→ createUpload, writeUpload, commitUpload, importSyncChanges
- /v1/sync/library/snapshot（server/app_sync_assets.go:113）→ createSyncSnapshot, readSyncSnapshot

#### musicApi（11 件）

- confirmSyncPairing（src/renderer/js/core/bridge.ts:244）→ confirmPairingSession
- discoverSyncDevices（src/renderer/js/core/bridge.ts:202）→ discoverDevices
- downloadSyncTrack（src/renderer/js/core/bridge.ts:258）→ downloadTracks
- playbackStarted（src/renderer/js/core/bridge.ts:94）→ appendPlayObservations
- prefetchSyncTracks（src/renderer/js/core/bridge.ts:266）→ planPrefetch
- pullSyncLibraryAssets（src/renderer/js/core/bridge.ts:251）→ runSync
- pushSyncLibraryAssets（src/renderer/js/core/bridge.ts:274）→ runSync
- setSidecarTargetDevice（src/renderer/js/core/bridge.ts:223）→ setSidecarAssignment
- songFinished（src/renderer/js/core/bridge.ts:101）→ reportPlaybackEngine
- songSkipped（src/renderer/js/core/bridge.ts:108）→ reportPlaybackEngine
- startSyncPairing（src/renderer/js/core/bridge.ts:237）→ pairPeer, startPairingSession

### unknown-target（台帳の目標が registry に存在しない）

（なし）

### deleted（意図的に削除された旧機能）

| 旧名 | 参照 | 理由 |
|---|---|---|
| /embed | server/embed_host.go:129 | contract-decisions §3.1 A01：旧 loopback HTML 入口を削除し beginEmbedSession の localDocumentHandle へ統一 |
| /v1/identity | UX-Music-Mobile/UX-Music-TV/TVRemoteControlServer.swift:102 | README §1.1：TV は executor 専用で制御は常にホスト経由。独立 receiver HTTP と control token を廃止 |
| /v1/remote/command | UX-Music-Mobile/UX-Music-TV/TVRemoteControlServer.swift:134 | README §1.1：TV は executor 専用で制御は常にホスト経由。独立 receiver HTTP と control token を廃止 |
| /v1/remote/state | UX-Music-Mobile/UX-Music-TV/TVRemoteControlServer.swift:107 | README §1.1：TV は executor 専用で制御は常にホスト経由。独立 receiver HTTP と control token を廃止 |
| ConsumePendingIntent | server/app_park.go:259 | README §2.2・contract-decisions §3.2・astra-proposal §4.5：park の文字列 intent replay を廃止し Go session snapshot から復帰 |
| GetArtworkAsDataURL | server/app_settings.go:55 | README §2.1・contract-decisions §3.1 A01・§3.2・astra-proposal §4.5：artwork の directory/path/base64 公開を廃止し Asset/Rendition と lease の byte adapter へ統一 |
| GetArtworkFilePath | server/native_ui_api.go:40 | README §2.1・contract-decisions §3.1 A01・§3.2・astra-proposal §4.5：artwork の directory/path/base64 公開を廃止し Asset/Rendition と lease の byte adapter へ統一 |
| GetArtworksDir | server/app_settings.go:49 | README §2.1・contract-decisions §3.1 A01・§3.2・astra-proposal §4.5：artwork の directory/path/base64 公開を廃止し Asset/Rendition と lease の byte adapter へ統一 |
| LoadLibrary | server/app_playlist.go:21 | contract-decisions §1 E11・§3.2：全件 emit 専用 API を廃止し listTracks と snapshotCursor で初期読込 |
| RequestInitialLibrary | server/app_playlist.go:71 | contract-decisions §1 E11・§3.2：全件 emit 専用 API を廃止し listTracks と snapshotCursor で初期読込 |
| ResolveYouTubeStreamURL | server/app_youtube.go:290 | README §1：YouTube は公式再生のみ。非公式 direct stream URL の抽出を廃止 |
| uxm_call | cmd/uxcore/uxcore.h:14 | README §2.1・contract-decisions §3.2：reflection method 名呼出し／catalogue を廃止し明示 registry の非同期 invoke・capabilities へ統合 |
| uxm_call_async | cmd/uxcore/uxcore.h:15 | README §2.1・contract-decisions §3.2：reflection method 名呼出し／catalogue を廃止し明示 registry の非同期 invoke・capabilities へ統合 |
| uxm_catalogue | cmd/uxcore/uxcore.h:22 | README §2.1・contract-decisions §3.2：reflection method 名呼出し／catalogue を廃止し明示 registry の非同期 invoke・capabilities へ統合 |
| load-library | server/app_playlist.go:30 | contract-decisions §1 E11：初期読込は listTracks と snapshotCursor、二重の全件 payload を廃止 |
| remote-command | server/app_remote.go:604 | contract-decisions §1 E30：commandPlayback が Go で裁定し UI 委譲を廃止 |
| remote-play-song | server/app_remote.go:639 | contract-decisions §1 E32：replaceQueue と commandPlayback の typed command へ移設 |
| show-notification | server/app_cdrip.go:163 | contract-decisions §1 E36：ApiError・typed Job result・CommandReceipt から UI が通知文を生成 |
| youtube-link-processed | server/app_youtube.go:169 | contract-decisions §1 E43：registerYouTube の Track 結果と library.tracksChanged に統合 |
| app-info-response | src/renderer/js/core/bridge.ts:287 | contract-decisions §1 E45：Go emit のない旧 listener を削除し getIdentity/getDependencies へ置換 |
| force-reload-playlist | src/renderer/js/core/bridge.ts:293 | contract-decisions §1 E46：旧 listener を削除し library.playlistChanged で失効 |
| nativebridge.catalogueEntry | internal/nativebridge/dispatcher.go:19 | README §2.1・contract-decisions §3.2：reflection catalogue を廃止し registry/capabilities へ統合 |
| youtube.Format | internal/youtube/youtube.go:35 | README §1：YouTube は公式再生のみ。抽出用 itag/音声動画 format DTO を廃止 |
| getArtworksDir | src/renderer/js/core/bridge.ts:138 | README §2.1・contract-decisions §3.1 A01・§3.2・astra-proposal §4.5：artwork の directory/path/base64 公開を廃止し Asset/Rendition と lease の byte adapter へ統一 |
| loadLibrary | src/renderer/js/core/bridge.ts:57 | contract-decisions §1 E11・§3.2：全件 emit 専用 API を廃止し listTracks と snapshotCursor で初期読込 |
| onForceReloadPlaylist | src/renderer/js/core/bridge.ts:291 | contract-decisions §1 E46：旧 listener を削除し library.playlistChanged で失効 |

