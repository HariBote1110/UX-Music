import Foundation

@MainActor
struct CoreClient {
    struct Method: Sendable { let name: String; let argumentCount: Int }
    nonisolated static let methodNames: [Method] = [
        .init(name: "Ping", argumentCount: 0),
        .init(name: "GetLibrarySongs", argumentCount: 0),
        .init(name: "GetLibraryCollections", argumentCount: 0),
        .init(name: "GetPlaylistSummaries", argumentCount: 0),
        .init(name: "GetArtworkFilePath", argumentCount: 1),
        .init(name: "GetSongLyrics", argumentCount: 1),
        .init(name: "QueuePlaySongIDs", argumentCount: 4),
        .init(name: "QueueNext", argumentCount: 0),
        .init(name: "QueuePrev", argumentCount: 0),
        .init(name: "QueueJump", argumentCount: 1),
        .init(name: "QueueGetState", argumentCount: 0),
        .init(name: "QueueSetShuffle", argumentCount: 1),
        .init(name: "QueueSetLoopMode", argumentCount: 1),
        .init(name: "AudioPause", argumentCount: 0),
        .init(name: "AudioResume", argumentCount: 0),
        .init(name: "AudioStop", argumentCount: 0),
        .init(name: "AudioSeek", argumentCount: 1),
        .init(name: "AudioSetVolume", argumentCount: 1),
        .init(name: "GetSettings", argumentCount: 0),
        .init(name: "SaveSettings", argumentCount: 1),
        .init(name: "ScanLibrary", argumentCount: 1),
        .init(name: "SetLibraryPath", argumentCount: 0),
        .init(name: "LoadPlayCounts", argumentCount: 0),
        .init(name: "CreatePlaylist", argumentCount: 1),
        .init(name: "RenamePlaylist", argumentCount: 1),
        .init(name: "DeletePlaylist", argumentCount: 1),
        .init(name: "AddSongsToPlaylist", argumentCount: 1),
        .init(name: "AddAlbumToPlaylist", argumentCount: 1),
        .init(name: "DeleteSongs", argumentCount: 2),
        .init(name: "SaveAlbumSongOrder", argumentCount: 2),
        .init(name: "SelectAndChangeAlbumArtwork", argumentCount: 1),
        .init(name: "GetCollectionShufflePreferences", argumentCount: 0),
        .init(name: "SetCollectionShufflePreference", argumentCount: 3),
        .init(name: "AudioSetEqualizer", argumentCount: 1),
        .init(name: "AudioListDevices", argumentCount: 0),
        .init(name: "AudioSetDevice", argumentCount: 1),
        .init(name: "AudioGetCurrentDevice", argumentCount: 0),
        .init(name: "AudioGetFrequencyData", argumentCount: 0),
        .init(name: "GetSituationPlaylists", argumentCount: 0),
        .init(name: "SaveLrcFile", argumentCount: 2),
        .init(name: "HandleLyricsDrop", argumentCount: 1),
        .init(name: "GetYouTubeInfo", argumentCount: 1),
        .init(name: "AddYouTubeLink", argumentCount: 1),
        .init(name: "ImportYouTubePlaylist", argumentCount: 1),
        .init(name: "GetYouTubeEmbedURL", argumentCount: 1),
        .init(name: "EmbedSessionBegin", argumentCount: 1),
        .init(name: "EmbedStartAudioTap", argumentCount: 1),
        .init(name: "EmbedReportEnded", argumentCount: 1),
        .init(name: "EmbedReportError", argumentCount: 2),
        .init(name: "EmbedSessionEnd", argumentCount: 1),
        .init(name: "ReportEmbedPlaybackState", argumentCount: 3),
        .init(name: "GetLANServerStatus", argumentCount: 0),
        .init(name: "GetPairingQRDataURL", argumentCount: 0),
        .init(name: "GetPairingURL", argumentCount: 0),
        .init(name: "DiscoverSyncDevices", argumentCount: 1),
        .init(name: "ListSyncDevices", argumentCount: 0),
        .init(name: "ListPairedRemoteDevices", argumentCount: 0),
        .init(name: "StartSyncPairing", argumentCount: 1),
        .init(name: "ConfirmSyncPairing", argumentCount: 4),
        .init(name: "PullSyncLibraryAssets", argumentCount: 2),
        .init(name: "PushSyncLibraryAssetsWithOptions", argumentCount: 3),
        .init(name: "GetSidecarTargetDevice", argumentCount: 0),
        .init(name: "SetSidecarTargetDevice", argumentCount: 1),
        .init(name: "GetMTPDevices", argumentCount: 0),
        .init(name: "MTPWalk", argumentCount: 1),
        .init(name: "MTPGetUntransferredSongs", argumentCount: 1),
        .init(name: "MTPUploadFilesWithStructure", argumentCount: 1),
        .init(name: "MTPDownloadFiles", argumentCount: 1),
        .init(name: "MTPDeleteFile", argumentCount: 1),
        .init(name: "MTPEject", argumentCount: 0),
        .init(name: "SelectFilesForNormalize", argumentCount: 0),
        .init(name: "SelectFolderForNormalize", argumentCount: 0),
        .init(name: "SelectNormalizeOutputFolder", argumentCount: 0),
        .init(name: "GetLibraryForNormalize", argumentCount: 0),
        .init(name: "GetAllLoudnessData", argumentCount: 0),
        .init(name: "GetLoudnessValue", argumentCount: 1),
        .init(name: "NormalizeGetFFmpegStatus", argumentCount: 0),
        .init(name: "NormalizeStartJob", argumentCount: 3),
        .init(name: "NormalizeCancelJob", argumentCount: 0),
        .init(name: "CDScan", argumentCount: 0),
        .init(name: "CDSearchTOC", argumentCount: 1),
        .init(name: "CDSearchText", argumentCount: 1),
        .init(name: "CDSearchVocaDB", argumentCount: 1),
        .init(name: "CDApplyMetadata", argumentCount: 1),
        .init(name: "CDApplyVocaDBMetadata", argumentCount: 1),
        .init(name: "CDStartRip", argumentCount: 1),
        .init(name: "CDCancelRip", argumentCount: 0),
        .init(name: "CDEject", argumentCount: 0),
        .init(name: "GetSongMetadata", argumentCount: 1),
        .init(name: "UpdateSongMetadata", argumentCount: 1),
        .init(name: "ReloadSongTagsFromFile", argumentCount: 1)
    ]
    private let core: UXCore
    init(core: UXCore = .shared) { self.core = core }
    func ping() throws -> String { try core.call("Ping", args: [], as: String.self) }
    func getLibrarySongs() async throws -> [Song] { try await core.callAsync("GetLibrarySongs", args: [], as: [Song].self) }
    func getLibraryCollections() async throws -> LibraryCollections { try await core.callAsync("GetLibraryCollections", args: [], as: LibraryCollections.self) }
    func getPlaylistSummaries() async throws -> [PlaylistSummary] { try await core.callAsync("GetPlaylistSummaries", args: [], as: [PlaylistSummary].self) }
    func getArtworkFilePath(_ id: String) async throws -> String { try await core.callAsync("GetArtworkFilePath", args: [id], as: String.self) }
    func getSongLyrics(_ id: String) async throws -> SongLyrics { try await core.callAsync("GetSongLyrics", args: [id], as: SongLyrics.self) }
    func queuePlaySongIDs(_ ids: [String], startIndex: Int, kind: String, key: String) async throws { let _: JSONValue = try await core.callAsync("QueuePlaySongIDs", args: [ids, startIndex, kind, key], as: JSONValue.self) }
    func queueNext() async throws { let _: JSONValue = try await core.callAsync("QueueNext", args: [], as: JSONValue.self) }
    func queuePrev() async throws { let _: JSONValue = try await core.callAsync("QueuePrev", args: [], as: JSONValue.self) }
    func queueJump(_ index: Int) async throws { let _: JSONValue = try await core.callAsync("QueueJump", args: [index], as: JSONValue.self) }
    func queueGetState() throws -> QueueState { try core.call("QueueGetState", args: [], as: QueueState.self) }
    func queueSetShuffle(_ shuffled: Bool) throws { let _: JSONValue = try core.call("QueueSetShuffle", args: [shuffled], as: JSONValue.self) }
    func queueSetLoopMode(_ mode: QueueLoopMode) throws { let _: JSONValue = try core.call("QueueSetLoopMode", args: [mode.rawValue], as: JSONValue.self) }
    func audioPause() throws { let _: JSONValue = try core.call("AudioPause", args: [], as: JSONValue.self) }
    func audioResume() async throws { let _: JSONValue = try await core.callAsync("AudioResume", args: [], as: JSONValue.self) }
    func audioStop() async throws { let _: JSONValue = try await core.callAsync("AudioStop", args: [], as: JSONValue.self) }
    func audioSeek(_ seconds: Double) async throws { let _: JSONValue = try await core.callAsync("AudioSeek", args: [seconds], as: JSONValue.self) }
    func audioSetVolume(_ volume: Double) throws { let _: JSONValue = try core.call("AudioSetVolume", args: [volume], as: JSONValue.self) }
    func getSettings() throws -> [String: JSONValue] { try core.call("GetSettings", args: [], as: [String: JSONValue].self) }
    /// Go merges `partial` into the saved settings (conditional sync: writes a small file).
    func saveSettings(_ partial: [String: JSONValue]) throws { let _: JSONValue = try core.call("SaveSettings", args: [partial], as: JSONValue.self) }
    func scanLibrary(_ paths: [String]) async throws -> JSONValue { try await core.callAsync("ScanLibrary", args: [paths], as: JSONValue.self) }
    func setLibraryPath() async throws -> String { try await core.callAsync("SetLibraryPath", args: [], as: String.self) }
    /// Asks Go to publish the play counts; they arrive as the `play-counts-updated` event.
    func loadPlayCounts() async throws { let _: JSONValue = try await core.callAsync("LoadPlayCounts", args: [], as: JSONValue.self) }

    // MARK: - Library operations (Go emits `playlists-updated`, `songs-deleted`, `album-order-saved`, `artwork-changed`)

    func createPlaylist(_ name: String) async throws { let _: JSONValue = try await core.callAsync("CreatePlaylist", args: [name], as: JSONValue.self) }
    func renamePlaylist(from oldName: String, to newName: String) async throws {
        let _: JSONValue = try await core.callAsync("RenamePlaylist", args: [RenamePlaylistPayload(oldName: oldName, newName: newName)], as: JSONValue.self)
    }
    func deletePlaylist(_ name: String) async throws { let _: JSONValue = try await core.callAsync("DeletePlaylist", args: [name], as: JSONValue.self) }
    /// Returns how many songs were added (those already in the playlist are skipped).
    func addSongsToPlaylist(_ payload: PlaylistAddPayload) async throws -> Int { try await core.callAsync("AddSongsToPlaylist", args: [payload], as: Int.self) }
    func addAlbumToPlaylist(_ payload: AlbumAddPayload) async throws -> Int {
        try await core.callAsync("AddAlbumToPlaylist", args: [payload], as: AlbumAddResult.self).addedCount
    }
    /// Removes the songs from the library. `deleteFiles` stays false in the app, as in the web UI.
    func deleteSongs(paths: [String], deleteFiles: Bool) async throws -> [String] {
        try await core.callAsync("DeleteSongs", args: [paths, deleteFiles], as: [String].self)
    }
    func saveAlbumSongOrder(albumKey: String, orderedSongIDs: [String]) async throws {
        let _: JSONValue = try await core.callAsync("SaveAlbumSongOrder", args: [albumKey, orderedSongIDs], as: JSONValue.self)
    }
    /// Go opens the image picker through the bridge's dialog handler; cancelling is not an error.
    func selectAndChangeAlbumArtwork(albumKey: String) async throws {
        let _: JSONValue = try await core.callAsync("SelectAndChangeAlbumArtwork", args: [albumKey], as: JSONValue.self)
    }
    func getCollectionShufflePreferences() async throws -> [String: String] {
        try await core.callAsync("GetCollectionShufflePreferences", args: [], as: [String: String].self)
    }
    func setCollectionShufflePreference(_ preference: ShufflePreference, for ref: CollectionRef) async throws {
        let _: JSONValue = try await core.callAsync("SetCollectionShufflePreference", args: [ref.kindName, ref.key, preference.goValue], as: JSONValue.self)
    }

    // MARK: - Playback settings, output devices, For You

    /// Applies the equaliser to the running audio engine; Go keeps no copy (the app saves `equalizer` itself).
    func audioSetEqualizer(_ payload: EqualiserBackendPayload) throws {
        let _: JSONValue = try core.call("AudioSetEqualizer", args: [payload], as: JSONValue.self)
    }
    func audioListDevices() async throws -> [OutputDevice] { try await core.callAsync("AudioListDevices", args: [], as: [OutputDevice].self) }
    func audioSetDevice(_ id: String) async throws { let _: JSONValue = try await core.callAsync("AudioSetDevice", args: [id], as: JSONValue.self) }
    /// The name of the device Go is outputting to; empty until a choice has been made.
    func audioGetCurrentDevice() throws -> String { try core.call("AudioGetCurrentDevice", args: [], as: String.self) }
    /// The FFT bytes (0–255, dB scale) for the visualiser. A synchronous call: it only copies a small buffer.
    func audioGetFrequencyData() throws -> [UInt8] { [UInt8](try core.call("AudioGetFrequencyData", args: [], as: Data.self)) }
    func getSituationPlaylists() async throws -> [SituationPlaylist] {
        let raw = try await core.callAsync("GetSituationPlaylists", args: [], as: JSONValue.self)
        return SituationPlaylists.parse((try? JSONEncoder().encode(raw)) ?? Data())
    }
}

extension CoreClient {
    // MARK: - Lyrics (Go writes into the user-data `Lyrics` directory, never next to the audio file)

    /// Writes `fileName` (`*.lrc`, `*.ja.lrc` or `*.ja.txt` only) into the `Lyrics` folder of the data directory.
    func saveLrcFile(fileName: String, content: String) async throws {
        let _: JSONValue = try await core.callAsync("SaveLrcFile", args: [fileName, content], as: JSONValue.self)
    }

    /// Copies dropped `.lrc` / `.txt` files into the `Lyrics` folder; Go then emits `lyrics-added-notification`.
    func handleLyricsDrop(_ paths: [String]) async throws {
        let _: JSONValue = try await core.callAsync("HandleLyricsDrop", args: [paths], as: JSONValue.self)
    }
}

extension CoreClient {
    // MARK: - YouTube (official embed registration only; Go emits `scan-complete`, `youtube-link-processed`, `show-notification`)

    func getYouTubeInfo(url: String) async throws -> YouTubeVideoInfo {
        try await core.callAsync("GetYouTubeInfo", args: [url], as: YouTubeVideoInfo.self)
    }

    func addYouTubeLink(_ payload: YouTubeAddPayload) async throws {
        let _: JSONValue = try await core.callAsync("AddYouTubeLink", args: [payload], as: JSONValue.self)
    }

    /// Progress arrives as `youtube-playlist-import-progress`; at the end Go emits `scan-complete`,
    /// `playlists-updated` and `show-notification`. Go rejects a second import while one runs.
    func importYouTubePlaylist(url: String) async throws -> PlaylistImportResult {
        try await core.callAsync("ImportYouTubePlaylist", args: [PlaylistImportPayload(url: url)], as: PlaylistImportResult.self)
    }
}

extension CoreClient {
    // MARK: - YouTube official playback (Go owns the session rules; the app hosts the page and relays)

    func getYouTubeEmbedURL(videoID: String) async throws -> String {
        try await core.callAsync("GetYouTubeEmbedURL", args: [videoID], as: String.self)
    }
    func embedSessionBegin(songID: String) async throws -> EmbedSessionInfo {
        try await core.callAsync("EmbedSessionBegin", args: [songID], as: EmbedSessionInfo.self)
    }
    /// Call on the session's first playing state; the page may be unmuted only if `established` comes back true.
    func embedStartAudioTap(songID: String) async throws -> EmbedTapResult {
        try await core.callAsync("EmbedStartAudioTap", args: [songID], as: EmbedTapResult.self)
    }
    func embedReportEnded(songID: String) async throws { let _: JSONValue = try await core.callAsync("EmbedReportEnded", args: [songID], as: JSONValue.self) }
    func embedReportError(songID: String, code: Int) async throws {
        let _: JSONValue = try await core.callAsync("EmbedReportError", args: [songID, code], as: JSONValue.self)
    }
    func embedSessionEnd(songID: String) async throws { let _: JSONValue = try await core.callAsync("EmbedSessionEnd", args: [songID], as: JSONValue.self) }
    /// Every `time` message (about every 250 ms): a synchronous call, Go only stores three numbers.
    func reportEmbedPlaybackState(position: Double, duration: Double, playing: Bool) throws {
        let _: JSONValue = try core.call("ReportEmbedPlaybackState", args: [position, duration, playing], as: JSONValue.self)
    }
}

extension CoreClient {
    // MARK: - 連携: mobile pairing, UX Sync, sidecar (Go emits `lan-server-status`, `ux-sync-transfer-progress`, `ux-sync-auto-result`, `sync-track-download`)

    func getLANServerStatus() async throws -> LANServerStatus {
        try await core.callAsync("GetLANServerStatus", args: [], as: LANServerStatus.self)
    }
    /// A `data:image/png;base64,…` URL of the QR code the mobile app scans.
    func getPairingQRDataURL() async throws -> String { try await core.callAsync("GetPairingQRDataURL", args: [], as: String.self) }
    func getPairingURL() async throws -> String { try await core.callAsync("GetPairingURL", args: [], as: String.self) }

    /// Bonjour browse for `timeoutMs` (Go caps it at 10 s); read with `UXSync.peers(from:)`.
    func discoverSyncDevices(timeoutMs: Int) async throws -> JSONValue {
        try await core.callAsync("DiscoverSyncDevices", args: [timeoutMs], as: JSONValue.self)
    }
    func listSyncDevices() async throws -> JSONValue { try await core.callAsync("ListSyncDevices", args: [], as: JSONValue.self) }
    func listPairedRemoteDevices() async throws -> [PairedRemoteDevice] {
        try await core.callAsync("ListPairedRemoteDevices", args: [], as: [PairedRemoteDevice]?.self) ?? []
    }

    func startSyncPairing(baseURL: String) async throws -> JSONValue {
        try await core.callAsync("StartSyncPairing", args: [baseURL], as: JSONValue.self)
    }
    func confirmSyncPairing(baseURL: String, sessionID: String, code: String, expectedRemoteDeviceID: String) async throws -> JSONValue {
        try await core.callAsync("ConfirmSyncPairing", args: [baseURL, sessionID, code, expectedRemoteDeviceID], as: JSONValue.self)
    }
    /// `limit` 0 means every track. Progress arrives as `ux-sync-transfer-progress`.
    func pullSyncLibraryAssets(baseURL: String, limit: Int) async throws -> JSONValue {
        try await core.callAsync("PullSyncLibraryAssets", args: [baseURL, limit], as: JSONValue.self)
    }
    func pushSyncLibraryAssets(baseURL: String, limit: Int, encodingMode: UXSyncSettings.EncodingMode) async throws -> JSONValue {
        try await core.callAsync("PushSyncLibraryAssetsWithOptions", args: [baseURL, limit, SyncTransferOptionsPayload(encodingMode: encodingMode.rawValue)], as: JSONValue.self)
    }

    func getSidecarTargetDevice() async throws -> String { try await core.callAsync("GetSidecarTargetDevice", args: [], as: String.self) }
    /// An empty id clears the target; Go refuses an id that is not a paired device.
    func setSidecarTargetDevice(_ deviceID: String) async throws {
        let _: JSONValue = try await core.callAsync("SetSidecarTargetDevice", args: [deviceID], as: JSONValue.self)
    }
}

extension CoreClient {
    // MARK: - MTP devices (Go emits `mtp-device-connected`, `mtp-device-disconnected`, `mtp-{upload,download}-{preprocess,progress}`)

    /// The device Go sees right now; nil while none is connected.
    func getMTPDevices() async throws -> MTPConnection? {
        MTPConnection.parse(try await core.callAsync("GetMTPDevices", args: [], as: JSONValue.self))
    }
    /// One folder level, as the web browser lists it (`skipDisallowedFiles`, hidden files shown).
    func mtpWalk(storageID: UInt32, path: String) async throws -> [MTPFileEntry] {
        let payload = MTPWalkPayload(storageId: storageID, fullPath: path, recursive: false, skipDisallowedFiles: true, skipHiddenFiles: false)
        return MTPFileEntry.parseWalk(try await core.callAsync("MTPWalk", args: [payload], as: JSONValue.self))
    }
    /// Scans `/Music/` on the device and returns the songs whose file name is not there, plus the device's files.
    func mtpGetUntransferredSongs(_ songs: [MTPLibrarySong]) async throws -> MTPUntransferredResult {
        MTPUntransferredResult.parse(try await core.callAsync("MTPGetUntransferredSongs", args: [songs], as: JSONValue.self))
    }
    func mtpUploadFilesWithStructure(storageID: UInt32, items: [MTPTransferItem]) async throws -> MTPUploadResult {
        MTPUploadResult.parse(try await core.callAsync("MTPUploadFilesWithStructure", args: [MTPUploadPayload(storageId: storageID, transferList: items)], as: JSONValue.self))
    }
    /// `destination` is a folder on this Mac, chosen with the app's own open panel (Go's dialog needs the Wails window).
    func mtpDownloadFiles(storageID: UInt32, sources: [String], destination: String) async throws {
        let payload = MTPDownloadPayload(storageId: storageID, sources: sources, destination: destination, preprocessFiles: false)
        let _: JSONValue = try await core.callAsync("MTPDownloadFiles", args: [payload], as: JSONValue.self)
    }
    func mtpDeleteFile(storageID: UInt32, files: [String]) async throws {
        let _: JSONValue = try await core.callAsync("MTPDeleteFile", args: [MTPDeletePayload(storageId: storageID, files: files)], as: JSONValue.self)
    }
    /// Go refuses while a transfer runs; on success it emits `mtp-device-disconnected`.
    func mtpEject() async throws { let _: JSONValue = try await core.callAsync("MTPEject", args: [], as: JSONValue.self) }
}

extension CoreClient {
    // MARK: - 音量をノーマライズ (Go emits `normalize-worker-result` per file and `normalize-job-finished`)

    func normalizeGetFFmpegStatus() async throws -> JSONValue { try await core.callAsync("NormalizeGetFFmpegStatus", args: [], as: JSONValue.self) }
    /// Go's own dialogs reach the app's open panel; cancelling answers null.
    func selectFilesForNormalize() async throws -> [String] { try await core.callAsync("SelectFilesForNormalize", args: [], as: [String]?.self) ?? [] }
    func selectFolderForNormalize() async throws -> [String] { try await core.callAsync("SelectFolderForNormalize", args: [], as: [String]?.self) ?? [] }
    func selectNormalizeOutputFolder() async throws -> String? {
        let path = try await core.callAsync("SelectNormalizeOutputFolder", args: [], as: String?.self)
        return path?.isEmpty == false ? path : nil
    }
    func getLibraryForNormalize() async throws -> JSONValue { try await core.callAsync("GetLibraryForNormalize", args: [], as: JSONValue.self) }
    func getAllLoudnessData() async throws -> JSONValue { try await core.callAsync("GetAllLoudnessData", args: [], as: JSONValue.self) }
    /// The stored loudness as a plain number; nil when none is stored.
    func getLoudnessValue(path: String) async throws -> Double? { try await core.callAsync("GetLoudnessValue", args: [path], as: Double?.self) }
    /// Returns at once; Go refuses a second job with `normalize-job-finished {rejected: true}`.
    func normalizeStartJob(kind: NormalizeJobKind, files: [NormalizeJobFile], options: NormalizeStartOptions) async throws {
        let _: JSONValue = try await core.callAsync("NormalizeStartJob", args: [kind.jobType, files, options], as: JSONValue.self)
    }
    func normalizeCancelJob() async throws { let _: JSONValue = try await core.callAsync("NormalizeCancelJob", args: [], as: JSONValue.self) }
}

extension CoreClient {
    // MARK: - CDからインポート (Go emits `rip-progress` per track, `cd-rip-complete` with the new songs and `cd-rip-finished`)

    /// A disc-less drive is an error (「CD が見つかりません。…」), not an empty list.
    func cdScan() async throws -> [CDTrack] { try await core.callAsync("CDScan", args: [], as: [CDTrack]?.self) ?? [] }
    func cdSearchTOC(_ tracks: [CDTrack]) async throws -> [CDCandidate] { try await core.callAsync("CDSearchTOC", args: [tracks], as: [CDCandidate]?.self) ?? [] }
    func cdSearchText(_ query: String) async throws -> [CDCandidate] { try await core.callAsync("CDSearchText", args: [query], as: [CDCandidate]?.self) ?? [] }
    func cdSearchVocaDB(_ query: String) async throws -> [CDCandidate] { try await core.callAsync("CDSearchVocaDB", args: [query], as: [CDCandidate]?.self) ?? [] }
    func cdApplyMetadata(tracks: [CDTrack], releaseID: String) async throws -> CDMetadataResult {
        try await core.callAsync("CDApplyMetadata", args: [CDApplyPayload(tracks: tracks, releaseId: releaseID)], as: CDMetadataResult.self)
    }
    func cdApplyVocaDBMetadata(tracks: [CDTrack], releaseID: String) async throws -> CDMetadataResult {
        try await core.callAsync("CDApplyVocaDBMetadata", args: [CDApplyPayload(tracks: tracks, releaseId: releaseID)], as: CDMetadataResult.self)
    }
    /// Returns when the rip is over. Go refuses a second start with 「取り込み中です。」.
    func cdStartRip(_ request: CDRipRequest) async throws -> CDRipResult {
        try await core.callAsync("CDStartRip", args: [request], as: CDRipResult.self)
    }
    func cdCancelRip() async throws { let _: JSONValue = try await core.callAsync("CDCancelRip", args: [], as: JSONValue.self) }
    /// Go refuses while a rip runs.
    func cdEject() async throws { let _: JSONValue = try await core.callAsync("CDEject", args: [], as: JSONValue.self) }
}

private struct CDApplyPayload: Encodable { let tracks: [CDTrack]; let releaseId: String }
private struct MTPWalkPayload: Encodable {
    let storageId: UInt32; let fullPath: String; let recursive: Bool; let skipDisallowedFiles: Bool; let skipHiddenFiles: Bool
}
private struct MTPUploadPayload: Encodable { let storageId: UInt32; let transferList: [MTPTransferItem] }
private struct MTPDownloadPayload: Encodable { let storageId: UInt32; let sources: [String]; let destination: String; let preprocessFiles: Bool }
private struct MTPDeletePayload: Encodable { let storageId: UInt32; let files: [String] }
private struct SyncTransferOptionsPayload: Encodable { let encodingMode: String }
private struct PlaylistImportPayload: Encodable { let url: String }
private struct RenamePlaylistPayload: Encodable { let oldName: String; let newName: String }
private struct AlbumAddResult: Decodable { let success: Bool; let addedCount: Int }

extension CoreClient {
    // MARK: - 情報を編集 (Go emits `song-metadata-progress` while saving several songs and `song-metadata-changed` afterwards)

    /// The sheet's initial values: library values, the file's tag values and whether the tags can be written.
    func getSongMetadata(_ songIDs: [String]) async throws -> MetadataSnapshot {
        MetadataSnapshot.parse(try await core.callAsync("GetSongMetadata", args: [songIDs], as: JSONValue.self))
    }
    /// Only the changed fields are in `request`; Go writes the files and the library, one song at a time.
    func updateSongMetadata(_ request: SongMetadataUpdateRequest) async throws -> SongMetadataResult {
        try await core.callAsync("UpdateSongMetadata", args: [request], as: SongMetadataResult.self)
    }
    /// Takes the file's tags into the library (the library followed the file only when its own value was empty).
    func reloadSongTagsFromFile(_ songIDs: [String]) async throws -> SongMetadataResult {
        try await core.callAsync("ReloadSongTagsFromFile", args: [songIDs], as: SongMetadataResult.self)
    }
}
