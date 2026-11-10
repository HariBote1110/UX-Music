# 実プロセス検証レポート（生成物）

実行モード: synthetic

- 開始: 2026-11-11 02:54:03
- 終了: 2026-11-11 02:54:13
- バイナリ: `uxm`
- データフォルダ: `uxv-2179838327`（保持: いいえ）
- プロセス終了: exit status 0 / ソケットファイル削除: はい
- 起動時間（IPC 応答まで）: 2.4 s

## 概要

| 分類 | 件数 |
|---|---|
| 合計（registry の operation） | 150 |
| pass（期待どおり・schema 適合） | 112 |
| fail | 0 |
| unavailable（capability_unavailable） | 24 |
| waived（lan-only・IPC 不可） | 0 |
| uncalled（呼べていない） | 14 |

## シナリオの主張

| 名前 | 結果 | 内容 |
|---|---|---|
| migration.tracks | 合格 | listTracks returned 6 items as the fixture defines |
| migration.albums | 合格 | listAlbums returned 2 items as the fixture defines |
| migration.artists | 合格 | listArtists returned 2 items as the fixture defines |
| migration.playlists | 合格 | listPlaylists returned 1 items as the fixture defines |
| migration.log | 合格 | process log contains "legacy library migrated" |
| parity.startup-scan | 合格 | start-up scan job 9add1e04-c024-479b-a189-1eaeb35bcd45 reached succeeded after 0s before the parity phase |
| parity.tracks | 合格 | legacy library 6, listTracks 6 (contract items 6); missing from contract 0; contract tracks without a legacy id 0, of which local audio 0 (counted by the disk-files check) |
| parity.track-fields | 合格 | 0 field mismatches over 6 legacy tracks (title, artist, album, duration, availability) |
| parity.playlists | 合格 | 1 of 1 legacy playlists match by name, resolvable entries and order |
| parity.play-counts | 合格 | 0 play count mismatches over 6 legacy tracks |
| parity.lyrics | 合格 | 6 of 6 assigned lyrics return non-empty text |
| parity.lyrics-timed | 合格 | 0 .lrc lyrics come back without timed cues |
| parity.artwork | 合格 | 0 of 0 referenced artwork ids resolve; 0 of 0 legacy tracks with artwork are unlinked (legacy Artworks files 1) |
| parity.media | 合格 | 6 of 6 sampled tracks: resolve, 64 KiB range and size equal to disk (0 skipped, no file) |
| parity.settings | 合格 | 0 setting checks; all equal: true |
| parity.disk-files | 合格 | 6 audio files on disk under 1 existing library root(s); 6 tracks with local files; 6 matched; 0 missing from the contract (first 0 in parity.json); 0 files not in the legacy library, 0 contract tracks with local audio and no legacy id (counts only); 0 local tracks without a disk file |
| library.baseline-count | 合格 | library has the 6 fixture tracks before the scenario |
| library.roots-readback | 合格 | library roots read back unchanged after setLibraryRoots |
| library.roots-identity-stable | 合格 | setting the identical grant list keeps every root id |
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
| playback.create | 合格 | createPlaybackSession opens an idle session for the host target |
| playback.attach | 合格 | attachPlaybackEngine returns an attachment that is idle or already claimed |
| playback.claim | 合格 | claimPlaybackTarget makes the engine the target |
| playback.replace-inline-readback | 合格 | replaceQueue (inline) yields the given tracks in play order |
| playback.replace-album-readback | 合格 | replaceQueue (album) queues the album tracks |
| playback.replace-playlist-readback | 合格 | replaceQueue (playlist) queues the playlist entries in playlist order |
| playback.play-readback | 合格 | play starts the first entry of the play order |
| playback.seek-readback | 合格 | seek moves the engine to 2.5 s |
| playback.pause-readback | 合格 | pause moves the session to paused |
| playback.next-readback | 合格 | next advances to the second entry of the play order |
| playback.previous-readback | 合格 | previous returns to the first entry |
| playback.jump-readback | 合格 | jump selects the given entry |
| playback.set-volume-readback | 合格 | setVolume sets the session and engine volume to 0 |
| playback.repeat-one-stays | 合格 | with repeat one a finished track stays on the same entry |
| playback.ended-advances | 合格 | with repeat off a finished track advances to the next entry |
| playback.shuffle-readback | 合格 | setQueuePolicy shuffle on keeps the same entries in a new play order |
| playback.edit-insert-readback | 合格 | editQueue insert adds the track to the queue |
| playback.edit-move-readback | 合格 | editQueue move places the entry before the given entry |
| playback.edit-remove-readback | 合格 | editQueue remove takes the entry out again |
| playback.processing-readback | 合格 | setPlaybackProcessing reaches the engine with the preamp |
| playback.list-readback | 合格 | listPlaybackSessions lists the scenario session |
| playback.stale-revision-refused | 合格 | commandPlayback with a stale revision is refused with precondition_failed |
| playback.close-readback | 合格 | closePlaybackSession closes the scenario session |
| events.stream-frame | 合格 | subscribeEvents delivered 1 valid EventEnvelope frame(s) within 3s |
| events.batch-monotonic | 合格 | readEventBatch returned 4 events after the snapshot, sequence non-decreasing above 410 with unique eventIds |
| events.batch-has-mutations | 合格 | readEventBatch returns the queue and playback events of the mutation |
| events.batch-next-page | 合格 |  |
| media.resolve-readback | 合格 | resolveMedia reports the fixture file's size and sha256 |
| media.read-full | 合格 | readMedia returns the fixture bytes (sha256 equal) |
| media.read-range | 合格 | readMedia answers the first 1024 bytes with 206 |
| media.inspect-headers | 合格 | inspectMedia returns the Content-Length and ETag of the resolution |
| media.prefetch-plan | 合格 | planPrefetch returns a plan with a planId and items for the queue |
| media.observation-receipt | 合格 | appendPlayObservations applies the observation |
| media.history-readback | 合格 | listPlayHistory shows the observation as counted |
| media.play-count-readback | 合格 | getTrack playCount rises by one after the observation |
| offline.create-plan | 合格 | createOfflinePlaybackPlan builds a plan for the session |
| offline.manifest-entries | 合格 | the plan manifest references queue entry ids |
| offline.revise-readback | 合格 | reviseOfflinePlaybackPlan appends one entry to the manifest |
| offline.stale-revision-refused | 合格 | a stale plan revision is refused with precondition_failed |
| offline.remove-current-refused | 合格 | removing the current entry from a plan is refused with invalid_request |
| pairing.invitation-carries-secret-and-pin | 合格 | invitation carries secret and SPKI pin |
| pairing.pin-matches-served | 合格 | published pin equals the SPKI SHA-256 of the served certificate |
| pairing.pin-matches-network-status | 合格 | network status publishes the same pin |
| pairing.wrong-pin-rejected | 合格 | a wrong pin fails the TLS handshake before any request |
| pairing.redeem | 合格 | redeem returned the candidate device credential |
| pairing.lan-token-reads-tracks | 合格 | LAN listTracks with the paired token returns 6 tracks, as IPC does |
| pairing.lan-unauthenticated-rejected | 合格 | unauthenticated LAN listTracks rejected (401 unauthenticated) |
| pairing.local-only-over-lan-rejected | 合格 | local-only listDevices over LAN rejected (404 not_found) |
| pairing.second-redeem-rejected | 合格 | second redeem of the same invitation rejected (404 not_found) |
| pairing.rotate-advances-generation | 合格 | rotation advanced the credential generation |
| pairing.old-token-rejected-after-rotate | 合格 | old token rejected after rotation (401 unauthenticated) |
| pairing.new-token-works-after-rotate | 合格 | new token reads tracks |
| pairing.invitation-listed | 合格 | listPairingInvitations shows the new invitation |
| pairing.invitation-get | 合格 | getPairingInvitation reports awaitingCandidate |
| pairing.session-get | 合格 | getPairingSession reports awaitingCode |
| pairing.confirm-before-approval-rejected | 合格 | confirm before local approval rejected (409 resource_busy) |
| pairing.session-approved | 合格 | local approval moved the session to approved |
| pairing.session-confirm | 合格 | confirm returned a device credential |
| pairing.session-rejected | 合格 | rejectPairingSession moved the session out of approved |
| pairing.confirm-after-reject-rejected | 合格 | confirm after reject rejected (404 not_found) |
| pairing.invitation-cancelled | 合格 | cancelPairingInvitation cancelled the invitation |
| pairing.devices-listed | 合格 | 2 paired device(s) listed |
| pairing.device-renamed | 合格 | updateDevice renamed the device |
| pairing.peer-authorisation-unknown-not-found | 合格 | setSyncPeerAuthorisation for a device without a sync peer record answers not_found |
| pairing.revoke-dev_e2everify_pair_a | 合格 | revokeDevice passed |
| pairing.revoke-dev_e2everify_pair_b | 合格 | revokeDevice passed |
| pairing.devices-back-to-baseline | 合格 | device list is at baseline after revocation |
| lan-parity.classification | 合格 | IPC and LAN agree on 16 parameterless GET query operations |
| sync.policy-readback | 合格 | setSyncPolicy toggles catalogueOnly |
| sync.policy-restored | 合格 | the original sync policy is restored |
| sync.run-absent-peer-not-found | 合格 | runSync against an absent peer answers 404 not_found before any job starts |
| sync.pair-peer-absent-terminal | 合格 | pairPeer with an absent invitation ends in terminal status "failed" |
| sync.discover-terminal | 合格 | discoverDevices ends in terminal status "failed" |
| sync.sidecar-cleared | 合格 | setSidecarAssignment clears the receiver |
| sync.device-preference-import | 合格 | legacy device preferences imported |
| sync.lan-snapshot | 合格 | createSyncSnapshot over LAN returned a snapshot |
| sync.lan-snapshot-read | 合格 | readSyncSnapshot over LAN returned the page |
| sync.lan-changes | 合格 | listSyncChanges over LAN passed |
| sync.lan-ack-without-stream-rejected | 合格 | ackSyncChanges without a peer stream rejected (400 invalid_request) |
| sync.lan-import-empty-rejected | 合格 | importSyncChanges with no peer-origin changes rejected (400 invalid_request) |
| sync.propose-unauthorised-peer-denied | 合格 | proposeSyncMutation from an unauthorised peer denied (403 permission_denied) |
| relay.create-gated | 合格 | createRelay over LAN answers capability_unavailable (relay.source) headless |
| platform.cache-policy-readback | 合格 | setCachePolicy keeps the quota, read back |
| platform.cache-evict-terminal | 合格 | evictCache with a 1-byte target ends in terminal status "succeeded" |
| platform.youtube-resolve-terminal | 合格 | resolveYouTube (nonexistent video, once) ends in "failed" |
| platform.lan-upload-write | 合格 | writeUpload over LAN accepted the byte |
| platform.lan-upload-commit | 合格 | commitUpload over LAN returned an asset |
| platform.lan-upload-cancel | 合格 | cancelUpload over LAN passed |
| shutdown.exits | 合格 | process exited by itself within 10s: true, with exit status 0: true |
| shutdown.socket-removed | 合格 | IPC socket file removed after shutdown: true |

## fail の operation

（なし）

## unavailable の operation

| operationId | 呼び出し | status | error code |
|---|---|---|---|
| beginEmbedSession | POST /v1/local/embed-sessions | 409 | capability_unavailable |
| closeMtpSession | DELETE /v1/local/mtp-sessions/{id} | 409 | capability_unavailable |
| createMtpDirectory | POST /v1/local/mtp-sessions/{id}/directories | 409 | capability_unavailable |
| createRelay | POST /v1/relays | 409 | capability_unavailable |
| deleteMtpEntry | DELETE /v1/local/mtp-sessions/{id}/entries/{entryId} | 409 | capability_unavailable |
| ejectDisc | POST /v1/local/discs/{id}/eject | 409 | capability_unavailable |
| ejectMtpDevice | POST /v1/local/mtp-sessions/{id}/eject | 409 | capability_unavailable |
| endEmbedSession | DELETE /v1/local/embed-sessions/{id} | 409 | capability_unavailable |
| getLocalInstanceStatus | GET /v1/local/instance-status | 409 | capability_unavailable |
| getVisualisation | GET /v1/local/visualisation | 409 | capability_unavailable |
| grantDroppedFiles | POST /v1/local/dropped-files | 409 | capability_unavailable |
| listDiscs | GET /v1/local/discs | 409 | capability_unavailable |
| listMtpDevices | GET /v1/local/mtp-devices | 409 | capability_unavailable |
| listMtpEntries | GET /v1/local/mtp-sessions/{id}/entries | 409 | capability_unavailable |
| listMtpStorages | GET /v1/local/mtp-sessions/{id}/storages | 409 | capability_unavailable |
| openMtpSession | POST /v1/local/mtp-sessions | 409 | capability_unavailable |
| planMtpTransfer | POST /v1/local/mtp-transfer-plans | 409 | capability_unavailable |
| reportEmbedEngine | POST /v1/local/embed-sessions/{id}/reports | 409 | capability_unavailable |
| ripDisc | POST /v1/local/disc-rips | 409 | capability_unavailable |
| searchDiscMetadata | POST /v1/local/disc-metadata/searches | 409 | capability_unavailable |
| selectDiscMetadata | POST /v1/local/disc-metadata/selections | 409 | capability_unavailable |
| selectLocalFiles | POST /v1/local/file-selections | 409 | capability_unavailable |
| setPlaybackOutput | PUT /v1/playback-sessions/{id}/output | 409 | capability_unavailable |
| transferMtpFiles | POST /v1/local/mtp-transfers | 409 | capability_unavailable |

## uncalled の operation（パス接頭辞ごと）

### /v1/albums（1 件）

- `setAlbumArtwork` PUT /v1/albums/{id}/artwork: needs an uploaded artwork asset id; the synthetic fixture's artwork is not uploaded through the contract in this run, so the call is not made

### /v1/downloads（1 件）

- `downloadTracks` POST /v1/downloads: 書き込み系（非 GET）で、どのシナリオも呼んでいない

### /v1/jobs（1 件）

- `cancelJob` POST /v1/jobs/{id}/cancel: only a finished job was available: the contract rejects it with 412 precondition_failed (probed, not recorded); a successful cancel needs a running job, which the sub-second fixture jobs never are

### /v1/local（3 件）

- `importLocalFiles` POST /v1/local/file-imports: grant ids come only from selectLocalFiles or grantDroppedFiles, both platform.gui and capability_unavailable headless; no grant can be made, so the import is not called
- `runSync` POST /v1/local/sync/runs: only the absent-peer error path is probed: a 404 not_found for an unknown peer (declared in api/openapi.yaml); no real sync peer is created headlessly, so the successful run is not called
- `setSyncPeerAuthorisation` PUT /v1/local/sync-peers/{id}/authorisation: sync peer record は実際の同期ペア作成（pairPeer、headless では不可）でしか生まれない。この run では未登録端末に対する not_found だけを Probe で確認（pairing.peer-authorisation-unknown-not-found）

### /v1/offline-playback-plans（3 件）

- `ackOfflinePlaybackPlan` POST /v1/offline-playback-plans/{id}/acks: refused over IPC with status 403 "permission_denied": the bridge caller is the host (roles [host]), which is not the receiver that acknowledges the transfer; needs a paired receiver over LAN
- `activateOfflinePlaybackPlan` POST /v1/offline-playback-plans/{id}/activations: not called: activation needs a verified plan, and the verification is the receiver ack that this harness cannot send over IPC (the ack is refused, so activate would only return 412 plan_not_verified)
- `retireOfflinePlaybackPlan` DELETE /v1/offline-playback-plans/{id}: not called: retire needs the engine's stop confirmation (plan_not_retirable 412 for a plan that never reached a stopped state), which depends on the receiver reconcile above; the plan stays in the temporary data folder

### /v1/relays（2 件）

- `readRelay` GET /v1/relays/{id}/stream: relay の作成（createRelay）が headless では capability_unavailable（relay.source）のため、読むリレーがない
- `stopRelay` DELETE /v1/relays/{id}: relay の作成（createRelay）が headless では capability_unavailable（relay.source）のため、止めるリレーがない

### /v1/sync（3 件）

- `ackSyncChanges` POST /v1/sync/acks: 確認対象の change stream（peer 由来）が headless では作れないため、存在しない stream への確認を Probe で行い documented な拒否を確かめる（sync.lan-ack-without-stream-rejected）
- `importSyncChanges` POST /v1/sync/imports: peer 由来の change が headless では作れないため、空の batch への documented な拒否を Probe で確かめる（sync.lan-import-empty-rejected）
- `proposeSyncMutation` POST /v1/sync/mutation-proposals: オーナーが peer を許可する必要があり、peer 記録は headless で作れないため、未許可 peer への permission_denied を Probe で確かめる（sync.propose-unauthorised-peer-denied）

## waived の operation

（なし）

## 旧機能との突き合わせ

| 状態 | 件数 |
|---|---|
| 合計（台帳の行） | 369 |
| verified（全ての目標が pass） | 145 |
| broken（目標に fail がある） | 0 |
| unavailable（目標が capability_unavailable） | 37 |
| unverified（目標が未呼び出しまたは waived） | 14 |
| unknown-target（台帳の目標が registry にない） | 0 |
| not-applicable（operation 以外の disposition） | 173 |

disposition 別: deleted 26, event 36, operation 196, schema 71, transportInternal 40

### broken（旧機能の目標が fail）

（なし）

### unavailable（目標が GUI 専用などで headless では評価不能）

| 旧名 | source | 参照 | 目標 | 未知の目標 |
|---|---|---|---|---|
| AudioGetFrequencyData | appMethod | server/app_audio.go:333 | getVisualisation |  |
| AudioSetDevice | appMethod | server/app_audio.go:45 | setPlaybackOutput |  |
| CDApplyMetadata | appMethod | server/app_cdrip.go:25 | selectDiscMetadata |  |
| CDApplyVocaDBMetadata | appMethod | server/app_cdrip.go:40 | selectDiscMetadata |  |
| CDEject | appMethod | server/app_cdrip.go:200 | ejectDisc |  |
| CDScan | appMethod | server/app_cdrip.go:13 | listDiscs |  |
| CDSearchTOC | appMethod | server/app_cdrip.go:17 | searchDiscMetadata |  |
| CDSearchText | appMethod | server/app_cdrip.go:21 | searchDiscMetadata |  |
| CDSearchVocaDB | appMethod | server/app_cdrip.go:36 | searchDiscMetadata |  |
| CDStartRip | appMethod | server/app_cdrip.go:51 | ripDisc |  |
| EmbedReportEnded | appMethod | server/app_embed_native.go:409 | reportEmbedEngine |  |
| EmbedReportError | appMethod | server/app_embed_native.go:430 | reportEmbedEngine |  |
| EmbedSessionBegin | appMethod | server/app_embed_native.go:164 | beginEmbedSession |  |
| EmbedSessionEnd | appMethod | server/app_embed_native.go:399 | endEmbedSession |  |
| GetMTPDevices | appMethod | server/app_mtp.go:368 | listMtpDevices |  |
| GetYouTubeEmbedURL | appMethod | server/embed_host.go:172 | beginEmbedSession |  |
| MTPDeleteFile | appMethod | server/app_mtp.go:215 | deleteMtpEntry |  |
| MTPDispose | appMethod | server/app_mtp.go:235 | closeMtpSession |  |
| MTPDownloadFiles | appMethod | server/app_mtp.go:70 | planMtpTransfer, transferMtpFiles |  |
| MTPEject | appMethod | server/app_mtp.go:239 | ejectMtpDevice |  |
| MTPFetchDeviceInfo | appMethod | server/app_mtp.go:23 | listMtpDevices |  |
| MTPFetchStorages | appMethod | server/app_mtp.go:27 | listMtpStorages |  |
| MTPGetUntransferredSongs | appMethod | server/app_mtp.go:265 | planMtpTransfer |  |
| MTPInitialize | appMethod | server/app_mtp.go:19 | openMtpSession |  |
| MTPMakeDirectory | appMethod | server/app_mtp.go:225 | createMtpDirectory |  |
| MTPSelectDownloadFolder | appMethod | server/app_mtp.go:229 | selectLocalFiles |  |
| MTPUploadFiles | appMethod | server/app_mtp.go:55 | planMtpTransfer, transferMtpFiles |  |
| MTPUploadFilesWithStructure | appMethod | server/app_mtp.go:128 | planMtpTransfer, transferMtpFiles |  |
| MTPWalk | appMethod | server/app_mtp.go:31 | listMtpEntries |  |
| NotifyYouTubePlaybackState | appMethod | server/app_remote_relay_notify.go:43 | reportEmbedEngine |  |
| ReportEmbedPlaybackState | appMethod | server/app_remote_embed_state.go:65 | reportEmbedEngine |  |
| SelectAndChangeAlbumArtwork | appMethod | server/app_artwork.go:17 | selectLocalFiles, importLocalFiles, setAlbumArtwork |  |
| SelectFilesForNormalize | appMethod | server/app_normalize.go:331 | selectLocalFiles |  |
| SelectFolderForNormalize | appMethod | server/app_normalize.go:354 | selectLocalFiles |  |
| SelectMTPDownloadFolder | appMethod | server/app_mtp.go:219 | selectLocalFiles |  |
| SelectNormalizeOutputFolder | appMethod | server/app_normalize.go:344 | selectLocalFiles |  |
| SetLibraryPath | appMethod | server/app_scanner.go:108 | selectLocalFiles, setLibraryRoots |  |

### unverified（目標が未呼び出しまたは waived・source 別）

#### appMethod（8 件）

- AutoSyncPairedDevices（server/app_sync_auto.go:37）→ runSync
- CDCancelRip（server/app_cdrip.go:197）→ cancelJob
- DownloadSyncTrack（server/app_sync_unified.go:26）→ downloadTracks
- NormalizeCancelJob（server/app_normalize.go:143）→ cancelJob
- PullSyncLibraryAssets（server/app_sync_assets.go:301）→ runSync
- PushSyncLibraryAssets（server/app_sync_assets.go:372）→ runSync
- PushSyncLibraryAssetsWithOptions（server/app_sync_assets.go:376）→ runSync
- RefreshSyncRemoteCatalog（server/app_sync_unified.go:15）→ runSync

#### lanRoute（3 件）

- /v1/remote/relay（server/app_remote_relay.go:322）→ readRelay
- /v1/sync/library/events（server/app_sync.go:494）→ appendPlayObservations, importSyncChanges, ackSyncChanges
- /v1/sync/library/import（server/app_sync_assets.go:247）→ createUpload, writeUpload, commitUpload, importSyncChanges

#### musicApi（3 件）

- downloadSyncTrack（src/renderer/js/core/bridge.ts:258）→ downloadTracks
- pullSyncLibraryAssets（src/renderer/js/core/bridge.ts:251）→ runSync
- pushSyncLibraryAssets（src/renderer/js/core/bridge.ts:274）→ runSync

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


## 実データの突き合わせ

- 旧の曲数 6 / 契約の曲数 6（旧にだけある 0・契約にだけある 0。先頭 20 件まで）
- 曲の項目の不一致 0 件（先頭 20 件まで）
- プレイリスト 1 件中 1 件が順序まで一致
- 再生回数の不一致 0 件
- 歌詞 6 件中 6 件が本文を返す。timed cue のない .lrc 0 件
- 旧の artwork ファイル 1・参照された ID 0 件のうち解決できた 0 件
- 媒体の抜き取り 6 件中 6 件（ファイルがない 0 件は除く）
- ライブラリ直下の音声ファイル 6 件（1 件の root）のうち、契約に実ファイルとして現れないもの 0 件。移行後に追加されたため旧ライブラリに無いファイル 0 件（契約側で旧 id を持たないローカル音声の曲 0 件と一致すべき）。ローカル音声を持つ契約の曲 6 件


## 既存の台帳検査

| 検査 | 結果 | 出力 |
|---|---|---|
| UXM_LEDGER_STRICT=1 TestLegacyCoverageLedger（旧機能の台帳） | PASS | strict-ledger.txt |
| UXM_DECISIONS_STRICT=1 TestClientDecisionLedger（クライアントの判断台帳） | FAIL | strict-decisions.txt |

### decisions の未解決の行（最大 40 行）

```
--- FAIL: TestClientDecisionLedger (0.19s)
    client_decisions_test.go:123: open D013 [mac/embedPolicy] UX-Music-Mac/Sources/UI/Stores/YouTubeEmbedSession.swift:receive -> delegate:reportEmbedEngine
    client_decisions_test.go:123: open D014 [mac/embedPolicy] UX-Music-Mac/Sources/Core/YouTube/EmbedSessionMachine.swift:observe -> delegate:reportEmbedEngine
    client_decisions_test.go:123: open D019 [ios/selection] UX-Music-Mobile/UX-Music-Mobile/Services/MusicPlayerService.swift:play -> delegate:replaceQueue
    client_decisions_test.go:123: open D023 [ios/next] UX-Music-Mobile/UX-Music-Mobile/Core/WatchPlaybackLogic.swift:nextIndex -> delegate:listOfflinePlanTransitions
    client_decisions_test.go:123: open D024 [ios/previous] UX-Music-Mobile/UX-Music-Mobile/Core/WatchPlaybackLogic.swift:previousIndex -> delegate:listOfflinePlanTransitions
    client_decisions_test.go:123: open D025 [ios/previous] UX-Music-Mobile/UX-Music-Mobile/Core/WatchPlaybackLogic.swift:shouldRestartOnPrevious -> delegate:listOfflinePlanTransitions
    client_decisions_test.go:123: open D026 [ios/repeat] UX-Music-Mobile/UX-Music-Mobile/Core/WatchPlaybackLogic.swift:autoAdvance -> delegate:listOfflinePlanTransitions
    client_decisions_test.go:123: open D027 [ios/repeat] UX-Music-Mobile/UX-Music-Mobile/Core/WatchPlaybackLogic.swift:PlaybackRepeatMode -> delegate:listOfflinePlanTransitions
    client_decisions_test.go:123: open D028 [ios/shuffle] UX-Music-Mobile/UX-Music-Mobile/Core/WatchPlaybackLogic.swift:applyShuffle -> delegate:listOfflinePlanEntries
    client_decisions_test.go:123: open D039 [ios/downloadFirst] UX-Music-Mobile/UX-Music-Mobile/Services/WatchTransferBridge.swift:WatchTransferRestoreReconciliation -> delegate:createOfflinePlaybackPlan
    client_decisions_test.go:123: open D040 [ios/downloadFirst] UX-Music-Mobile/UX-Music-Mobile/Services/WatchTransferBridge.swift:send -> delegate:createOfflinePlaybackPlan
    client_decisions_test.go:123: open D041 [ios/downloadFirst] UX-Music-Mobile/UX-Music-Mobile/Services/WatchTransferBridge.swift:downloadThenQueue -> delegate:downloadTracks
    client_decisions_test.go:123: open D042 [ios/selection] UX-Music-Mobile/UX-Music-Mobile/Core/SituationPlaylistResolver.swift:resolve -> delegate:createOfflinePlaybackPlan
    client_decisions_test.go:123: open D043 [watch/selection] UX-Music-Mobile/UX-Music-Watch/WatchAudioPlayerService.swift:play -> delegate:createOfflinePlaybackPlan
    client_decisions_test.go:123: open D044 [watch/next] UX-Music-Mobile/UX-Music-Watch/WatchAudioPlayerService.swift:next -> delegate:listOfflinePlanTransitions
    client_decisions_test.go:123: open D045 [watch/previous] UX-Music-Mobile/UX-Music-Watch/WatchAudioPlayerService.swift:previous -> delegate:listOfflinePlanTransitions
    client_decisions_test.go:123: open D046 [watch/repeat] UX-Music-Mobile/UX-Music-Watch/WatchAudioPlayerService.swift:cycleRepeatMode -> delegate:listOfflinePlanTransitions
    client_decisions_test.go:123: open D047 [watch/shuffle] UX-Music-Mobile/UX-Music-Watch/WatchAudioPlayerService.swift:toggleShuffle -> delegate:listOfflinePlanTransitions
    client_decisions_test.go:123: open D048 [watch/selection] UX-Music-Mobile/UX-Music-Watch/WatchPlaylistModel.swift:queue -> delegate:createOfflinePlaybackPlan
    client_decisions_test.go:123: open D049 [tv/next] UX-Music-Mobile/UX-Music-TV/TVPlaybackController.swift:advanceStreamingQueue -> delegate:commandPlayback
    client_decisions_test.go:123: open D050 [tv/next] UX-Music-Mobile/UX-Music-TV/TVPlaybackController.swift:advanceAfterStreamEnd -> delegate:reportPlaybackEngine
    client_decisions_test.go:123: open D051 [tv/gain] UX-Music-Mobile/UX-Music-TV/TVPlaybackController.swift:linearLoudnessGain -> delegate:listPlaybackDirectives
    client_decisions_test.go:123: open D052 [tv/prefetch] UX-Music-Mobile/UX-Music-TV/TVPrefetchPlanner.swift:songIdsToPrefetch -> delegate:planPrefetch
    client_decisions_test.go:123: open D053 [tv/cacheEviction] UX-Music-Mobile/UX-Music-TV/TVPlaybackCache.swift:entriesToEvict -> delegate:evictCache
    client_decisions_test.go:123: open D054 [tv/downloadFirst] UX-Music-Mobile/UX-Music-TV/TVSongStreamPlaybackReducer.swift:shouldStream -> delegate:resolveMedia
    client_decisions_test.go:123: open D055 [tv/selection] UX-Music-Mobile/UX-Music-TV/TVPlaylistQueueBuilder.swift:TVPlaylistQueueBuilder -> delegate:replaceQueue
    client_decisions_test.go:130: client mac: 14 rows
    client_decisions_test.go:130: client ios: 28 rows
    client_decisions_test.go:130: client watch: 6 rows
    client_decisions_test.go:130: client tv: 7 rows
    client_decisions_test.go:130: client wails: 16 rows
    client_decisions_test.go:133: kind selection: 10 rows
    client_decisions_test.go:133: kind order: 4 rows
    client_decisions_test.go:133: kind next: 7 rows
    client_decisions_test.go:133: kind previous: 5 rows
    client_decisions_test.go:133: kind shuffle: 9 rows
    client_decisions_test.go:133: kind repeat: 9 rows
    client_decisions_test.go:133: kind gain: 14 rows
    client_decisions_test.go:133: kind prefetch: 2 rows
```

