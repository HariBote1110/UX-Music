# 実プロセス検証レポート（生成物）

実行モード: gui

- 開始: 2026-11-11 16:54:19
- 終了: 2026-11-11 16:54:58
- バイナリ: `UX Music Native`
- データフォルダ: `removed after run`（保持: いいえ）
- プロセス終了: pid 98238 exited by itself (script quit) / ソケットファイル削除: はい
- 起動時間（IPC 応答まで）: 2.3 s

## 概要

| 分類 | 件数 |
|---|---|
| 合計（registry の operation） | 0 |
| pass（期待どおり・schema 適合） | 0 |
| fail | 0 |
| unavailable（capability_unavailable） | 0 |
| waived（lan-only・IPC 不可） | 0 |
| uncalled（呼べていない） | 0 |

## シナリオの主張

| 名前 | 結果 | 内容 |
|---|---|---|
| gui.launch.socket | 合格 | IPC socket answered after 2.326s |
| gui.capabilities | 合格 | getCapabilities reports 146 operations: 146 available, 0 unavailable |
| gui.launch.tracks | 合格 | listTracks returns 6 tracks (want 6) |
| gui.volume-zero | 合格 | playback.defaultVolume = 0 (want 0 before any playback) |
| gui.isolated-log | 合格 | process log contains the network isolation line |
| gui.no-tcp-listeners | 合格 | the product has no TCP listeners |
| gui.library-visible | 合格 | app dump songs=6 playlists=1; contract listTracks=6 listPlaylists=1 |
| gui.play.playing | 合格 | 16 session reads during the play window; playing observed: true |
| gui.play.position-advances | 合格 | position moved 0.19 s -> 0.56 s between two playing reads |
| gui.play.queue-order | 合格 | observed entries 16 (distinct run 4) against queue of 6; follows queue order: true |
| gui.outputs.list | 合格 | listOutputs returns 1 outputs; host audio output ids [hostAudio] (want at least one) |
| gui.outputs.current | 合格 | session ps_d11404640817ab5c2afb2d60036a9715 reports output "hostAudio" (listed as host audio: true) |
| gui.outputs.set-same | 合格 | setPlaybackOutput with the current output "hostAudio": status 200, outcome pass ok |
| gui.outputs.readback | 合格 | session reports output "hostAudio" after the set (want "hostAudio") |
| gui.play.paused | 合格 | session phase after the pause call (toggle-play): "paused" (want paused) |
| gui.play.play-count | 合格 | highest statistics.playCount among queued tracks: 1 (want >= 1, polled up to 5s) |
| gui.drop-import.tracks | 合格 | listTracks returns 7 tracks after the drop (want 7, polled up to 15s, reached in 0.0 s) |
| gui.drop-import.new-track | 合格 | tracks added by the drop: 1 ([track_be38cf37ffe3b27b58c41b8a3c77ae97]), want 1 |
| gui.drop-import.bytes | 合格 | resolveMedia for track_be38cf37ffe3b27b58c41b8a3c77ae97: lease read status 200, sha256 b32f598c4c36d912df509909b290e4d1b0795ded1b1a07aca5a8c9006ea38f73, want b32f598c4c36d912df509909b290e4d1b0795ded1b1a07aca5a8c9006ea38f73 (err <nil>). Files with the same bytes under the temp folder: the dropped file itself |
| gui.drop-import.dump | 合格 | app dump after the drop: uiSongs=7 (want 7); legacy songs=6 (information only) |
| gui.contract.getCache | 合格 | in-process bridge: getCache: status=200 bytes=318 |
| gui.contract.createPairingInvitation | 合格 | in-process bridge: createPairingInvitation: status=200 bytes=726 |
| gui.quit.exit | 合格 | process exited 0.5 s after the quitting marker (limit 10s) |
| gui.quit.socket-removed | 合格 | IPC socket file removed after exit |
| gui.quit.lock-released | 合格 | no process holds the instance lock file |

## fail の operation

（なし）

## unavailable の operation

（なし）

## uncalled の operation（パス接頭辞ごと）

（なし）

## waived の operation

（なし）

## 旧機能との突き合わせ

（台帳なし：`--ledger ""` で無効化された）

## GUI 検証: getCapabilities

利用可能（146）: ackOfflinePlaybackPlan, ackSyncChanges, activateOfflinePlaybackPlan, addPlaylistEntries, analyseLoudness, appendPlayObservations, approvePairingSession, attachPlaybackEngine, beginEmbedSession, cancelJob, cancelPairingInvitation, cancelUpload, claimPlaybackTarget, closeMtpSession, closePlaybackSession, commandPlayback, commitUpload, confirmPairingSession, createMtpDirectory, createOfflinePlaybackPlan, createPairingInvitation, createPlaybackSession, createPlaylist, createRelay, createSyncSnapshot, createUpload, deleteMtpEntry, deletePlaylist, deleteTracks, detachPlaybackEngine, discoverDevices, downloadTracks, editQueue, ejectDisc, ejectMtpDevice, endEmbedSession, evictCache, exportLyrics, getAlbum, getArtist, getCache, getCapabilities, getCollectionPreferences, getDependencies, getDiagnostics, getIdentity, getJob, getLibraryRoots, getLocalInstanceStatus, getLyrics, getNetworkStatus, getOfflinePlaybackPlan, getPairingInvitation, getPairingSession, getPlaybackSession, getPlaylist, getQueue, getSettings, getSidecarAssignment, getSyncPolicy, getTrack, getTrackMetadata, getVisualisation, grantDroppedFiles, importLegacyDevicePreferences, importLocalFiles, importLyrics, importSyncChanges, importYouTubePlaylist, inspectMedia, listAlbumTracks, listAlbums, listArtists, listDevices, listDiscs, listJobItems, listJobs, listLoudness, listMtpDevices, listMtpEntries, listMtpStorages, listOfflinePlanEntries, listOfflinePlanTransitions, listOutputs, listPairingInvitations, listPairingSessions, listPlayHistory, listPlaybackDirectives, listPlaybackSessions, listPlaylistEntries, listPlaylistRecommendationTracks, listPlaylistRecommendations, listPlaylists, listRelays, listSyncChanges, listTracks, normaliseAudio, openMtpSession, pairPeer, planMtpTransfer, planPrefetch, previewNormalisation, putLyrics, readEventBatch, readMedia, readSyncSnapshot, registerYouTube, rejectPairingSession, reloadTrackTags, removePlaylistEntry, replaceQueue, reportEmbedEngine, reportPlaybackEngine, resolveMedia, resolveYouTube, retireOfflinePlaybackPlan, reviseOfflinePlaybackPlan, revokeDevice, ripDisc, runSync, scanLibrary, searchDiscMetadata, selectDiscMetadata, selectLocalFiles, setAlbumArtwork, setAlbumTrackOrder, setCachePolicy, setCollectionPreferences, setLibraryRoots, setPlaybackOutput, setPlaybackProcessing, setPlaylistEntryOrder, setQueuePolicy, setSidecarAssignment, setSyncPeerAuthorisation, setSyncPolicy, shutdownLocalInstance, startPairingSession, stopRelay, subscribeEvents, transferMtpFiles, updateDevice, updatePlaylist, updateSettings, updateTrackMetadata, writeUpload

利用不可（0）:

