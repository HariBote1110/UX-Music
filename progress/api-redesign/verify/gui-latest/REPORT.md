# 実プロセス検証レポート（生成物）

実行モード: gui

- 開始: 2026-11-10 17:11:41
- 終了: 2026-11-10 17:12:03
- バイナリ: `/Users/yuki/GitHub/UX-Music-native-bridge/UX-Music-Mac/build/trial-DerivedData/Build/Products/Debug/UX Music Native.app/Contents/MacOS/UX Music Native`
- データフォルダ: `removed after run`（保持: いいえ）
- プロセス終了: pid 90843 exited by itself (script quit) / ソケットファイル削除: はい
- 起動時間（IPC 応答まで）: 2.7 s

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
| gui.launch.socket | 合格 | IPC socket answered after 2.746s |
| gui.capabilities | 合格 | getCapabilities reports 146 operations: 146 available, 0 unavailable |
| gui.launch.tracks | 合格 | listTracks returns 6 tracks (want 6) |
| gui.volume-zero | 合格 | playback.defaultVolume = 0 (want 0 before any playback) |
| gui.isolated-log | 合格 | process log contains the network isolation line |
| gui.no-tcp-listeners | 合格 | the product has no TCP listeners |
| gui.library-visible | 合格 | app dump songs=6 playlists=1; contract listTracks=6 listPlaylists=1 |
| gui.play.playing | 合格 | 16 session reads during the play window; playing observed: true |
| gui.play.position-advances | 合格 | position moved 0.19 s -> 1.00 s between two playing reads |
| gui.play.queue-order | 合格 | observed entries 16 (distinct run 4) against queue of 6; follows queue order: true |
| gui.play.paused | 合格 | session phase after the pause call (toggle-play): "paused" (want paused) |
| gui.play.play-count | 不合格 | highest statistics.playCount among queued tracks: 0 (want >= 1, polled up to 5s) |
| gui.quit.exit | 合格 | process exited 0.0 s after the quitting marker (limit 10s) |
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

