"""インベントリの名前と参照を抽出し、明示的な対応表から台帳を再生成する。"""
from pathlib import Path
import collections
import csv
import re

ROOT = Path(__file__).resolve().parents[3]
OUT = Path(__file__).resolve().parent
inventory = (ROOT / 'progress/api-redesign/inventory.md').read_text()
registry = (ROOT / 'api/generated/registry/registry.go').read_text()
operations = set(re.findall(r'\{ID: "([^"]+)"', registry))
spec = (ROOT / 'api/openapi.yaml').read_text()
schemas = set(re.findall(r'^    (\w+):$', spec, re.M))


def section(start, end):
    return inventory[inventory.index(start):inventory.index(end)]


def entries(start, end):
    for line in section(start, end).splitlines():
        if line.startswith('|`'):
            cells = line.split('|')
            yield re.findall(r'`([^`]+)`', cells[1])[0], cells, line


rows = []


def add(source, name, ref, disposition, target, unit, reason=''):
    rows.append([source, name, ref, disposition, target, unit, reason])


# 各 operation の実装所有者。後続の unit 文書もこの集合から照合する。
unit_operations = {
 'P3-01': 'getAlbum getArtist getTrack listAlbumTracks listAlbums listArtists listLoudness listTracks getLibraryRoots setLibraryRoots setAlbumTrackOrder getCollectionPreferences setCollectionPreferences',
 'P3-02': 'scanLibrary importLocalFiles deleteTracks',
 'P3-03': 'getTrackMetadata updateTrackMetadata reloadTrackTags setAlbumArtwork',
 'P3-04': 'analyseLoudness normaliseAudio',
 'P3-05': 'getLyrics putLyrics importLyrics exportLyrics',
 'P3-06': 'addPlaylistEntries createPlaylist deletePlaylist getPlaylist listPlaylistEntries listPlaylistRecommendations listPlaylists removePlaylistEntry setPlaylistEntryOrder updatePlaylist',
 'P3-07': 'createPairingInvitation startPairingSession confirmPairingSession redeemPairingInvitation getPairingInvitation getPairingSession listPairingInvitations cancelPairingInvitation rotateCredential revokeDevice',
 'P3-08': 'runSync proposeSyncMutation setSyncPeerAuthorisation getSyncPolicy setSyncPolicy',
 'P3-09': 'listMtpDevices openMtpSession listMtpStorages listMtpEntries closeMtpSession createMtpDirectory ejectMtpDevice deleteMtpEntry planMtpTransfer transferMtpFiles',
 'P3-10': 'listDiscs searchDiscMetadata selectDiscMetadata ripDisc ejectDisc',
 'P3-11': 'selectLocalFiles shutdownLocalInstance getDependencies getDiagnostics getVisualisation getLocalInstanceStatus',
 'P3-12': 'resolveYouTube registerYouTube importYouTubePlaylist beginEmbedSession endEmbedSession reportEmbedEngine',
 'P3-13': 'downloadTracks evictCache planPrefetch getCache setCachePolicy',
 'P3-14': 'createRelay readRelay listRelays stopRelay',
 'P3-15': 'createUpload writeUpload commitUpload cancelUpload',
 'P3-16': 'importLegacyDevicePreferences',
 'P3-17': 'discoverDevices pairPeer listDevices updateDevice getNetworkStatus getSidecarAssignment setSidecarAssignment',
 'P3-18': 'createSyncSnapshot readSyncSnapshot listSyncChanges importSyncChanges ackSyncChanges',
}
owner = {op: unit for unit, text in unit_operations.items() for op in text.split()}
assert len(owner) == sum(len(x.split()) for x in unit_operations.values())
assert set(owner) <= operations


def op_unit(target):
    units = {owner.get(op, 'done') for op in target.split('|')}
    units.discard('done')
    # 複数 unit の合成は最後の利用側を所有者にし、依存を units.md に記載する。
    return sorted(units)[-1] if units else 'done'


methods = {}


def map_methods(names, target):
    for name in names.split():
        assert name not in methods, name
        methods[name] = ('operation', target, op_unit(target), '')


def internal_methods(names, unit, reason):
    for name in names.split():
        assert name not in methods, name
        methods[name] = ('transportInternal', '-', unit, reason)


def delete_methods(names, reason):
    for name in names.split():
        assert name not in methods, name
        methods[name] = ('deleted', '-', '-', reason)


map_methods('Ping', 'getIdentity')
map_methods('SelectAndChangeAlbumArtwork', 'selectLocalFiles|importLocalFiles|setAlbumArtwork')
map_methods('AudioListDevices', 'listOutputs')
map_methods('AudioSetDevice', 'setPlaybackOutput')
map_methods('AudioGetCurrentDevice AudioIsLocalMuted AudioGetPosition AudioGetDuration AudioIsPlaying AudioIsPaused AudioGetStatus', 'getPlaybackSession')
map_methods('AudioPlay', 'createPlaybackSession|replaceQueue|commandPlayback')
map_methods('AudioPause AudioResume AudioStop AudioSeek AudioSetVolume QueueNext QueuePrev QueueJump', 'commandPlayback')
map_methods('AudioDebugOutputRMS', 'getDiagnostics')
map_methods('GetPerformanceSnapshot', 'getDiagnostics|GAP:getPerformanceDiagnostics')
methods['GetPerformanceSnapshot'] = ('operation', 'getDiagnostics|GAP:getPerformanceDiagnostics', 'P3-11', 'CPU/RSS 以外の Go heap・goroutine・取得成否の型付き欄がない')
map_methods('AudioSetEqualizer AudioStartLiveLoudnessCorrection AudioStopLiveLoudnessCorrection', 'setPlaybackProcessing')
map_methods('AudioLiveLoudnessCorrectionGain', 'GAP:getPlaybackGainDiagnostics')
methods['AudioLiveLoudnessCorrectionGain'] = ('operation', 'GAP:getPlaybackGainDiagnostics', 'P3-04', '現在の契約に適用中の補正 gain の読取欄がない')
map_methods('AudioGetFrequencyData', 'getVisualisation')
internal_methods('Startup Shutdown BeforeClose', 'P3-11', 'README §2.1・contract-decisions §3.2：起動・drain・window の lifecycle は bootstrap adapter が所有')
internal_methods('MarkNextPlaybackRemoteInitiated AudioSetNormalisationGain AudioSetNowPlayingMetadata', 'done', 'README §2.2：origin・gain・OS metadata の決定は Go の再生 core 内部へ移設')
internal_methods('AudioStartWebViewTap AudioStopWebViewTap EmbedStartAudioTap', 'P3-14', 'contract-decisions §3.2・astra-proposal §4.5：公式 embed の tap は relay source adapter の内部 lifecycle')
internal_methods('StartDeviceWatcher StopDeviceWatcher', 'P3-11', 'contract-decisions §3.2・astra-proposal §4.5：watcher は bootstrap 所有で公開の開閉操作を除去')
map_methods('CDScan', 'listDiscs')
map_methods('CDSearchTOC CDSearchText CDSearchVocaDB', 'searchDiscMetadata')
map_methods('CDApplyMetadata CDApplyVocaDBMetadata', 'selectDiscMetadata')
map_methods('CDStartRip', 'ripDisc')
map_methods('CDCancelRip NormalizeCancelJob', 'cancelJob')
map_methods('CDEject', 'ejectDisc')
map_methods('GetCollectionShufflePreferences', 'getCollectionPreferences')
map_methods('SetCollectionShufflePreference', 'setCollectionPreferences')
map_methods('EmbedSessionBegin GetYouTubeEmbedURL', 'beginEmbedSession')
map_methods('EmbedSessionEnd', 'endEmbedSession')
map_methods('EmbedReportEnded EmbedReportError ReportEmbedPlaybackState NotifyYouTubePlaybackState', 'reportEmbedEngine')
map_methods('DeleteSongs', 'deleteTracks')
map_methods('SaveAlbumSongOrder', 'setAlbumTrackOrder')
map_methods('GetLyrics GetSongLyrics', 'getLyrics')
map_methods('SaveLrcFile', 'putLyrics')
map_methods('HandleLyricsDrop', 'importLyrics')
map_methods('MTPInitialize', 'openMtpSession')
map_methods('GetMTPDevices', 'listMtpDevices')
methods['MTPFetchDeviceInfo'] = ('operation', 'listMtpDevices|GAP:getMtpDeviceInformation', 'P3-09', 'manufacturer/model/version/serialNumber の型付き読取先がない')
map_methods('MTPFetchStorages', 'listMtpStorages')
map_methods('MTPWalk', 'listMtpEntries')
map_methods('MTPUploadFiles MTPDownloadFiles MTPUploadFilesWithStructure', 'planMtpTransfer|transferMtpFiles')
map_methods('MTPDeleteFile', 'deleteMtpEntry')
map_methods('SelectMTPDownloadFolder MTPSelectDownloadFolder SelectFilesForNormalize SelectNormalizeOutputFolder SelectFolderForNormalize', 'selectLocalFiles')
map_methods('MTPMakeDirectory', 'createMtpDirectory')
map_methods('MTPDispose', 'closeMtpSession')
map_methods('MTPEject', 'ejectMtpDevice')
map_methods('MTPGetUntransferredSongs', 'planMtpTransfer')
map_methods('NormalizeAnalyze', 'analyseLoudness')
map_methods('NormalizeApply', 'normaliseAudio')
map_methods('NormalizeGetFFmpegStatus', 'getDependencies')
map_methods('NormalizeStartJob', 'analyseLoudness|normaliseAudio')
map_methods('GetLoudnessValue GetAllLoudnessData', 'listLoudness')
map_methods('GetLibraryForNormalize GetUnifiedLibrary GetLibrarySongs', 'listTracks')
internal_methods('RecordParkUIState ConsumeParkedUIState WindowSetParked', 'P3-11', 'contract-decisions §3.2・astra-proposal §4.5：scroll/view は UI 保存、window は platform adapter 内部')
delete_methods('ConsumePendingIntent', 'README §2.2・contract-decisions §3.2・astra-proposal §4.5：park の文字列 intent replay を廃止し Go session snapshot から復帰')
delete_methods('LoadLibrary RequestInitialLibrary', 'contract-decisions §1 E11・§3.2：全件 emit 専用 API を廃止し listTracks と snapshotCursor で初期読込')
map_methods('LoadPlayCounts', 'listPlayHistory|listTracks')
map_methods('IncrementPlayCount', 'appendPlayObservations')
map_methods('SongFinished SongSkipped QueueAdvanceFinished', 'reportPlaybackEngine')
map_methods('RequestPlaylistsWithArtwork GetAllPlaylists GetPlaylistSummaries', 'listPlaylists')
map_methods('GetPlaylistDetails', 'getPlaylist|listPlaylistEntries')
map_methods('GetSituationPlaylists', 'listPlaylistRecommendations')
map_methods('CreatePlaylist', 'createPlaylist')
map_methods('DeletePlaylist', 'deletePlaylist')
map_methods('RenamePlaylist', 'updatePlaylist')
map_methods('AddSongsToPlaylist AddAlbumToPlaylist', 'addPlaylistEntries')
map_methods('UpdatePlaylistSongOrder', 'setPlaylistEntryOrder')
map_methods('QueueSet QueueSetWithShuffle QueueStartCollection QueuePlaySongIDs', 'replaceQueue')
map_methods('QueueSetShuffle QueueSetLoopMode', 'setQueuePolicy')
map_methods('QueueGetState', 'getQueue')
map_methods('GetLANAddress GetLANServerStatus', 'getNetworkStatus')
map_methods('GetPairingURL GetPairingQRDataURL', 'createPairingInvitation')
map_methods('ScanLibrary', 'scanLibrary')
map_methods('SetLibraryPath', 'selectLocalFiles|setLibraryRoots')
map_methods('GetSettings', 'getSettings')
map_methods('SaveSettings', 'updateSettings')
delete_methods('GetArtworksDir GetArtworkAsDataURL GetArtworkFilePath', 'README §2.1・contract-decisions §3.1 A01・§3.2・astra-proposal §4.5：artwork の directory/path/base64 公開を廃止し Asset/Rendition と lease の byte adapter へ統一')
map_methods('ListPairedRemoteDevices ListSyncDevices', 'listDevices')
map_methods('SetSidecarTargetDevice', 'setSidecarAssignment')
map_methods('GetSidecarTargetDevice', 'getSidecarAssignment')
methods['GetSongMetadata'] = ('operation', 'getTrackMetadata|GAP:inspectTrackTagComparison', 'P3-03', 'library metadata と file tags の差分・書込不可理由の型付き読取先がない')
map_methods('UpdateSongMetadata', 'updateTrackMetadata')
map_methods('ReloadSongTagsFromFile', 'reloadTrackTags')
map_methods('DiscoverSyncDevices', 'discoverDevices')
map_methods('StartSyncPairing', 'pairPeer|startPairingSession')
map_methods('ConfirmSyncPairing', 'confirmPairingSession')
map_methods('PullSyncLibraryAssets PushSyncLibraryAssets PushSyncLibraryAssetsWithOptions AutoSyncPairedDevices RefreshSyncRemoteCatalog', 'runSync')
map_methods('DownloadSyncTrack', 'downloadTracks')
map_methods('PrefetchSyncTracks', 'planPrefetch')
methods['GetYouTubeInfo'] = ('operation', 'resolveYouTube|GAP:resolveYouTubeMetadata', 'P3-12', '公式 metadata の author/duration/thumbnail 等の解決結果が未定義')
map_methods('AddYouTubeLink', 'registerYouTube')
delete_methods('ResolveYouTubeStreamURL', 'README §1：YouTube は公式再生のみ。非公式 direct stream URL の抽出を廃止')
methods['GetYouTubeEmbedLoudness'] = ('operation', 'GAP:getYouTubeLoudnessDiagnostics', 'P3-12', '公式経路の unavailable を表現する loudness diagnostics が現行契約にない')
internal_methods('EmbedDebugLog GetE2EEmbedVideoID', 'P3-12', 'contract-decisions §3.2・astra-proposal §4.5：production API から除去し adapter logger と試験 fixture injection に限定')
map_methods('ImportYouTubePlaylist', 'importYouTubePlaylist')
map_methods('GetLibraryCollections', 'listAlbums|listArtists')
methods['SelectAndChangeAlbumArtwork'] = ('operation', 'selectLocalFiles|importLocalFiles|setAlbumArtwork', 'P3-03', '')
methods['SetLibraryPath'] = ('operation', 'selectLocalFiles|setLibraryRoots', 'P3-01', '')
for signature, cells, line in entries('### 3.1', '### 3.2'):
    name = signature.split('(')[0]
    ref = re.findall(r'`([^`]+:\d+)`', cells[2])[0]
    add('appMethod', name, ref, *methods.pop(name))
assert not methods, methods

lan = {
 '/v1/identity':'getIdentity', '/v1/pairing/start':'startPairingSession', '/v1/pairing/confirm':'confirmPairingSession', '/v1/pairing/redeem':'redeemPairingInvitation',
 '/v1/remote/songs':'listTracks', '/v1/remote/lyrics':'getLyrics', '/v1/remote/playlists':'listPlaylists', '/v1/remote/situation-playlists':'listPlaylistRecommendations',
 '/v1/remote/loudness':'listLoudness', '/v1/remote/state':'getPlaybackSession|getSidecarAssignment', '/v1/remote/queue':'getQueue',
 '/v1/remote/command':'commandPlayback|replaceQueue|setQueuePolicy', '/v1/remote/play-event':'appendPlayObservations',
 '/v1/remote/file':'resolveMedia|readMedia|inspectMedia', '/v1/remote/file/':'resolveMedia|readMedia|inspectMedia', '/v1/remote/artwork/':'resolveMedia|readMedia',
 '/v1/remote/relay':'readRelay', '/v1/remote/youtube/resolve':'resolveYouTube|GAP:resolveYouTubeMetadata', '/v1/remote/youtube/add':'registerYouTube',
 '/v1/sync/library/snapshot':'createSyncSnapshot|readSyncSnapshot', '/v1/sync/library/import':'createUpload|writeUpload|commitUpload|importSyncChanges',
 '/v1/sync/library/events':'appendPlayObservations|importSyncChanges|ackSyncChanges',
 '/v1/sync/assets/':'resolveMedia|readMedia', '/v1/sync/discover':'discoverDevices',
 '/v1/local/shutdown':'shutdownLocalInstance',
}
for line in section('### 1.1', '### 1.8').splitlines():
    if not line.startswith('|') or not re.search(r'\|`/v1/', line): continue
    cells = line.split('|')
    name = re.findall(r'`([^`]+)`', cells[2])[0]
    ref = re.findall(r'`([^`]+:\d+)`', cells[3])[0]
    if name in lan:
        target = lan.pop(name)
        add('lanRoute', name, ref, 'operation', target, op_unit(target))
    else: raise ValueError(name)
assert not lan, lan
add('lanRoute', '/embed', 'server/embed_host.go:129', 'deleted', '-', '-', 'contract-decisions §3.1 A01：旧 loopback HTML 入口を削除し beginEmbedSession の localDocumentHandle へ統一')
for name, ref in [('/v1/identity',102),('/v1/remote/state',107),('/v1/remote/command',134)]:
    add('tvosRoute', name, f'UX-Music-Mobile/UX-Music-TV/TVRemoteControlServer.swift:{ref}', 'deleted', '-', '-', 'README §1.1：TV は executor 専用で制御は常にホスト経由。独立 receiver HTTP と control token を廃止')
for signature, cells, line in entries('### 4.2', '### 4.3'):
    name = re.search(r'\b(uxm_\w+)\(', signature)[1]
    ref = re.findall(r'`([^`]+:\d+)`', cells[1])[0]
    if name in ['uxm_call', 'uxm_call_async', 'uxm_catalogue']:
        add('cAbi', name, ref, 'deleted', '-', '-', 'README §2.1・contract-decisions §3.2：reflection method 名呼出し／catalogue を廃止し明示 registry の非同期 invoke・capabilities へ統合')
    else:
        add('cAbi', name, ref, 'transportInternal', '-', 'done', 'contract-decisions §3.2：bootstrap・completion/event/dialog callback・snapshot/FFT・buffer 所有権は version 付き ABI の内部境界として維持（製品接続は Phase 4/5）')

# イベント処置は SSoT が採用する E01–E50 の台帳に対応する。
events = {
 'album-order-saved':'library.albumChanged', 'artwork-changed':'library.albumChanged',
 'audio-default-device-changed':'outputs.changed', 'audio-devices-changed':'outputs.changed',
 'cd-rip-complete':'library.changed','cd-rip-finished':'jobs.completed','embed-command':'engine.directive',
 'lan-server-status':'local.network.changed','loudness-analysis-result':'jobs.itemChanged',
 'mtp-device-connected':'local.mtp.changed','mtp-device-disconnected':'local.mtp.changed',
 'mtp-download-preprocess':'jobs.progress','mtp-download-progress':'jobs.progress','mtp-upload-preprocess':'jobs.progress','mtp-upload-progress':'jobs.progress',
 'normalize-job-finished':'jobs.completed','normalize-worker-result':'jobs.itemChanged','play-counts-updated':'library.statisticsChanged',
 'playlists-updated':'library.playlistChanged','queue-advanced':'playback.transitioned','queue-play-embed':'engine.directive','queue-state-changed':'queue.changed',
 'remote-embed-command':'engine.directive','rip-progress':'jobs.progress','scan-complete':'jobs.completed|library.changed',
 'settings-loaded':'local.settings.changed','song-metadata-changed':'library.tracksChanged','song-metadata-progress':'jobs.progress',
 'songs-deleted':'library.tracksDeleted','sync-track-download':'jobs.progress|jobs.completed|availability.changed',
 'ux-sync-auto-result':'jobs.completed','ux-sync-transfer-progress':'jobs.progress','youtube-playlist-import-progress':'jobs.progress',
}
event_internal = {'app-visibility-changed':('P3-11','E02：platform window adapter の VisibilityChanged'), 'audio-playback-finished':('done','E06：audio adapter から EngineReport.ended を Go へ送信し内部で遷移'), 'native-tray-quit':('P3-11','E20：tray から local shutdown と drain'), 'native-tray-show':('P3-11','E21：window adapter の showWindow'), 'os-media-command':('done','E24：OS/tray adapter が Go commandPlayback を呼ぶ')}
event_deleted = {'load-library':'E11：初期読込は listTracks と snapshotCursor、二重の全件 payload を廃止','remote-command':'E30：commandPlayback が Go で裁定し UI 委譲を廃止','remote-play-song':'E32：replaceQueue と commandPlayback の typed command へ移設','show-notification':'E36：ApiError・typed Job result・CommandReceipt から UI が通知文を生成','youtube-link-processed':'E43：registerYouTube の Track 結果と library.tracksChanged に統合'}
for name, cells, line in entries('## 5. Events','### 5.1'):
    ref = re.findall(r'`([^`]+:\d+)`', cells[2])[0]
    if name in event_deleted:
        add('event',name,ref,'deleted','-','-','contract-decisions §1 '+event_deleted[name])
    elif name in event_internal:
        unit, reason = event_internal[name]
        add('event',name,ref,'transportInternal','-',unit,'contract-decisions §1 '+reason)
    elif name == 'lyrics-added-notification':
        add('event',name,ref,'operation','importLyrics','P3-05','contract-decisions §1 E13：importLyrics の typed Job 結果から UI が通知を生成')
    else:
        target = events.pop(name)
        if name.startswith('mtp-'): unit='P3-09'
        elif name.startswith('cd-') or name=='rip-progress': unit='P3-10'
        elif name.startswith('normalize-') or name=='loudness-analysis-result': unit='P3-04'
        elif name.startswith('ux-sync-'): unit='P3-08'
        elif name=='sync-track-download': unit='P3-13'
        elif name.startswith('song-metadata-') or name=='artwork-changed': unit='P3-03'
        elif name=='album-order-saved': unit='P3-01'
        elif name=='songs-deleted' or name=='scan-complete': unit='P3-02'
        elif name=='playlists-updated': unit='P3-06'
        elif name=='youtube-playlist-import-progress': unit='P3-12'
        elif name=='lan-server-status': unit='P3-17'
        else: unit='done'
        add('event',name,ref,'event',target,unit)
assert not events, events
listeners = {
 'app-info-response':('deleted','-','-','contract-decisions §1 E45：Go emit のない旧 listener を削除し getIdentity/getDependencies へ置換'),
 'force-reload-playlist':('deleted','-','-','contract-decisions §1 E46：旧 listener を削除し library.playlistChanged で失効'),
 'navigate-back':('transportInternal','-','P3-11','contract-decisions §1 E47：renderer navigation store 内部の画面遷移'),
 'request-mtp-transfer':('transportInternal','-','P3-09','contract-decisions §1 E48：renderer modal から planMtpTransfer/transferMtpFiles を呼ぶ'),
 'request-new-playlist-with-songs':('transportInternal','-','P3-06','contract-decisions §1 E49：renderer modal の初期選択から createPlaylist/addPlaylistEntries を呼ぶ'),
 'show-edit-metadata-modal':('transportInternal','-','P3-03','contract-decisions §1 E50：renderer inspector から getTrackMetadata を呼ぶ'),
}
for name,cells,line in entries('### 5.1','### 5.2'):
    add('rendererListener',name,re.findall(r'`([^`]+:\d+)`',cells[2])[0],*listeners[name])

# DTO は field 名の同一性ではなく、移設先の型付き表現へ対応させる。
dto_map = {
 'server.AudioEqualizerSettings':'Equaliser','server.PerformanceSnapshot':'DiagnosticSnapshot','server.LANServerStatus':'NetworkStatus',
 'server.PairedRemoteDevice':'Device','server.EmbedSessionInfo':'EmbedSessionDescriptor','server.YouTubePlaylistImportResult':'YouTubePlaylistImportResult',
 'server.YouTubePlaylistImportSkip':'YouTubeImportItemResult','server.SongMetadataUpdate':'TrackMetadataUpdate','server.ArtworkChange':'ArtworkAssociation',
 'server.SongMetadataFailure':'JobItem|ApiError','server.SongMetadataResult':'MetadataUpdateResult','server.SongMetadataMergedField':'TrackMetadataItem',
 'server.SongMetadataFileInfo':'OriginalTechnicalMetadata|Track|FileLocator','server.SongMetadataSongSnapshot':'TrackMetadataItem','server.SongMetadataSnapshot':'TrackMetadataSnapshot',
 'server.SyncPairingStartResult':'PairingSession|PeerPairingResult','server.SyncPairingConfirmResult':'PeerPairingResult','server.SyncDeviceRecord':'Device',
 'server.SyncPullResult':'SyncRunResult','server.SyncPushResult':'SyncRunResult','server.SyncTransferOptions':'SyncRunCreate',
 'server.SyncTransferProgress':'SyncTransferProgress','server.SyncTrackRef':'DownloadCreate|ReplicaProvenance','server.SyncAutoResult':'SyncRunResult',
 'server.LibraryAlbum':'Album','server.LibraryArtist':'Artist','server.LibraryCollections':'AlbumPage|ArtistPage','server.SongLyrics':'LyricsDocument',
 'scanner.Song':'Track|TrackMetadata|FileLocator','scanner.ScanResult':'ScanResult','audio.Device':'Output',
 'mtp.Storage':'MtpStorage','mtp.FileInfo':'MtpEntry','mtp.WalkOptions':'MtpEntryQuery','mtp.TransferOptions':'MtpTransferPlanCreate|MtpTransferCreate',
 'mtp.TransferProgress':'MtpTransferProgress','mtp.DeleteOptions':'MtpEntryDelete','mtp.MakeDirOptions':'MtpDirectoryCreate',
 'normalize.AnalysisResult':'LoudnessAnalysisItemResult','normalize.OutputSettings':'NormalisationCreate','normalize.NormalizeJob':'NormalisationCreate',
 'normalize.NormalizeResult':'NormalisationItemResult','cdrip.Track':'DiscTrack','cdrip.ReleaseInfo':'DiscMetadata','cdrip.RipOptions':'DiscRipCreate',
 'cdrip.RipProgress':'DiscRipProgress','cdrip.RipFailure':'JobItem|ApiError','youtube.YouTubeVideoInfo':'YouTubeResolutionResult',
 'uxsync.MDNSPeer':'Device','server.apiErrorDetail':'ApiError','server.apiErrorBody':'FailureResponse',
 'server.identityResponse':'Identity','server.syncIdentityResponse':'Identity','server.syncProtocolNegotiation':'Identity|Capabilities',
 'server.syncPairingStartRequest':'PairingStart','server.syncPairingStartResponse':'PairingSession','server.syncPairingConfirmRequest':'PairingConfirm',
 'server.syncPairingConfirmResponse':'DeviceCredential','server.pairingRedeemRequest':'PairingRedeem','server.pairingRedeemResponse':'DeviceCredential',
 'server.remotePlayEventRequest':'PlayObservation','server.remotePlayEventResponse':'ObservationAck','server.remoteYouTubeAddRequest':'YouTubeRegistration',
 'server.syncLibrarySnapshotResponse':'SyncSnapshotPage','server.syncLibraryImportRequest':'SyncImportBatch','server.syncLibraryImportResponse':'SyncImportResult',
 'server.syncLibraryEventsRequest':'PlayObservationBatch','server.syncLibraryEventsResponse':'ObservationAck','uxsync.PlayEvent':'PlayObservation',
 'uxsync.PlayCount':'TrackStatistics','uxsync.EventAck':'ObservationAck','nativebridge.envelope':'FailureResponse|CommandReceipt',
 'nativebridge.bridgeError':'ApiError','nativebridge.dialogResult':'FileSelection','server.FileFilter':'FileSelectionRequest','server.DialogOptions':'FileSelectionRequest',
 'audio.PlaybackSnapshot':'PlaybackSession',
}
for name,cells,line in entries('### 6.1','### 6.2'):
    ref = re.findall(r'`([^`]+:\d+)`',cells[2])[0]
    if name == 'youtube.Format':
        add('dto',name,ref,'deleted','-','-','README §1：YouTube は公式再生のみ。抽出用 itag/音声動画 format DTO を廃止')
    elif name == 'nativebridge.catalogueEntry':
        add('dto',name,ref,'deleted','-','-','README §2.1・contract-decisions §3.2：reflection catalogue を廃止し registry/capabilities へ統合')
    elif name == 'server.EmbedTapResult':
        add('dto',name,ref,'transportInternal','-','P3-14','contract-decisions §3.2・astra-proposal §4.5：tap の内部 lifecycle。共有 raw path/独自 model を公開しない')
    elif name == 'nativebridge.envelope':
        dto_map.pop(name)
        add('dto',name,ref,'transportInternal','-','done','README §2.2a：transport completion は共通 OperationResponse/FailureResponse を運び、旧汎用 envelope は内部変換のみ')
    elif name == 'server.YouTubeEmbedLoudness':
        add('dto',name,ref,'operation','GAP:getYouTubeLoudnessDiagnostics','P3-12','適用可能性と unavailable を含む型付き diagnostics が必要')
    elif name == 'youtube.CaptionTrackInfo':
        add('dto',name,ref,'operation','GAP:listYouTubeCaptionTracks','P3-12','公式 caption metadata の型付き列挙先が現行契約にない')
    else:
        target=dto_map.pop(name)
        gap_types = {'server.PerformanceSnapshot':('getDiagnostics|GAP:getPerformanceDiagnostics','P3-11'), 'server.SongMetadataSongSnapshot':('getTrackMetadata|GAP:inspectTrackTagComparison','P3-03'), 'server.SongMetadataSnapshot':('getTrackMetadata|GAP:inspectTrackTagComparison','P3-03'), 'server.SongMetadataFileInfo':('getTrackMetadata|GAP:inspectTrackTagComparison','P3-03'), 'youtube.YouTubeVideoInfo':('resolveYouTube|GAP:resolveYouTubeMetadata','P3-12')}
        if name in gap_types:
            target, unit = gap_types[name]
            add('dto',name,ref,'operation',target,unit,'旧 DTO の情報を表せない契約の不足を GAP として保持')
            continue
        if name.startswith('mtp.'): unit='P3-09'
        elif name.startswith('cdrip.'): unit='P3-10'
        elif name.startswith('normalize.'): unit='P3-04'
        elif 'syncLibrary' in name: unit='P3-18'
        elif name.startswith('server.SyncPairing'): unit='P3-07'
        elif name=='server.SyncDeviceRecord': unit='P3-17'
        elif name.startswith('server.Sync'): unit='P3-08'
        elif name in ['uxsync.MDNSPeer', 'server.PairedRemoteDevice', 'server.LANServerStatus', 'server.SyncDeviceRecord']: unit='P3-17'
        elif 'Pairing' in name or 'pairing' in name: unit='P3-07'
        elif 'SongMetadata' in name or name=='server.ArtworkChange': unit='P3-03'
        elif name in ['server.LibraryAlbum','server.LibraryArtist','server.LibraryCollections','scanner.Song']: unit='P3-01'
        elif name=='scanner.ScanResult': unit='P3-02'
        elif name=='server.SongLyrics': unit='P3-05'
        elif name.startswith('server.YouTube') or name=='youtube.YouTubeVideoInfo' or name=='server.EmbedSessionInfo' or name=='server.remoteYouTubeAddRequest': unit='P3-12'
        elif name in ['server.FileFilter','server.DialogOptions','server.PerformanceSnapshot','nativebridge.dialogResult']: unit='P3-11'
        else: unit='done'
        add('dto',name,ref,'schema',target,unit)
assert not dto_map, dto_map

app_rows={r[1]:r for r in rows if r[0]=='appMethod'}
wrapper_events={'onLoadLibrary':('operation','listTracks','P3-01',''), 'onSettingsLoaded':('event','local.settings.changed','done',''), 'onPlaylistsUpdated':('event','library.playlistChanged','P3-06',''), 'onPlayCountsUpdated':('event','library.statisticsChanged','done','')}
for name,cells,line in entries('### 3.2','### 3.3'):
    ref=re.findall(r'`([^`]+:\d+)`',cells[1])[0]
    if name in wrapper_events: values=wrapper_events[name]
    elif name in ['requestAppInfo','onAppInfoResponse']: values=('operation','getIdentity|getDependencies','P3-11','')
    elif name=='appReady': values=('transportInternal','-','P3-11','inventory §3.2：Go 呼出しのない renderer 準備 shim。README §2.1 の四つの Wails facade 以外を公開しない')
    elif name=='onForceReloadPlaylist': values=listeners['force-reload-playlist']
    elif name=='onNavigateBack': values=listeners['navigate-back']
    else:
        calls=re.findall(r'`([^`]+)`',cells[2])
        linked=[app_rows[x] for x in calls]
        if all(x[3]=='operation' for x in linked):
            target='|'.join(dict.fromkeys(op for row in linked for op in row[4].split('|')))
            values=('operation',target,linked[0][5] if len(linked)==1 else op_unit(target),'')
        else:
            assert len(linked)==1
            values=tuple(linked[0][3:])
    add('musicApi',name,ref,*values)

expected={'lanRoute':26,'tvosRoute':3,'appMethod':155,'cAbi':14,'event':44,'rendererListener':6,'dto':82,'musicApi':39}
assert collections.Counter(r[0] for r in rows)==expected
invalid={x for r in rows if r[3]=='schema' for x in r[4].split('|') if x not in schemas}
if invalid: raise ValueError(f'未照合の schema 名: {sorted(invalid)}')
for r in rows:
    if r[3]=='operation':
        assert all(op in operations or op.startswith('GAP:') for op in r[4].split('|')), r
rows.sort(key=lambda r:(list(expected).index(r[0]),r[1]))
with (OUT/'ledger.tsv').open('w',newline='') as f:
    writer=csv.writer(f,delimiter='\t',lineterminator='\n')
    writer.writerow(['source','legacyName','legacyRef','disposition','target','phase3Unit','reason'])
    writer.writerows(rows)
covered={op for r in rows if r[3]=='operation' for op in r[4].split('|') if not op.startswith('GAP:')}
print('件数:',dict(collections.Counter(r[0] for r in rows)))
print('新規候補:', ' '.join(sorted(operations-covered)))
