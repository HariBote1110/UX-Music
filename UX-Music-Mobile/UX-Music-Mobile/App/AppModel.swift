import Foundation
import Observation

enum LibraryLoadState: Equatable {
    case idle
    case loading
    case loaded([Song])
    case failed(String)
}

enum DesktopPlaylistMissingPolicy: String, CaseIterable, Identifiable, Sendable {
    /// Keep desktop order; drop tracks that are not stored locally.
    case omitMissingDownloads
    /// Download each missing track from the desktop, then build the full playlist (failed downloads are skipped).
    case downloadMissingTracks

    var id: String { rawValue }
}

struct DesktopPlaylistImportOutcome: Equatable, Sendable {
    var playlistsCreated: Int
    var playlistsSkippedEmpty: Int
    var desktopPathsMissingFromLibrary: Int
    var tracksOmittedNotDownloaded: Int
    var failedTrackDownloads: Int
}

/// How to render on-device lyrics in the dedicated lyrics screen.
enum LocalLyricsDisplayMode: Equatable {
    case plain(String)
    case synced([LRCParser.TimedLine])
}

/// How to render on-device lyrics *with* their Japanese translation (和訳) merged in — an
/// additive counterpart to `LocalLyricsDisplayMode` kept as a separate type/API
/// (`AppModel.localBilingualLyricsDisplay(for:)`) rather than changing that enum's associated
/// values, so `Views/NowPlayingLyricsScreen.swift`'s existing `.plain(String)`/`.synced([LRCParser
/// .TimedLine])` switch keeps compiling unchanged. The View agent can adopt this new API when
/// building the 和訳 UI.
enum BilingualLyricsDisplayMode: Equatable {
    case plain([TranslatedPlainLine])
    case synced([TranslatedTimedLine])
}

enum DesktopPlaylistImportError: LocalizedError {
    case serverNotConfigured

    var errorDescription: String? {
        switch self {
        case .serverNotConfigured:
            return String(localized: "Please pair with the desktop app in Settings.")
        }
    }
}

/// Central app state (Riverpod providers folded into one `@Observable` model).
@MainActor
@Observable
final class AppModel {
    var serverConfig: ServerConfig {
        didSet {
            persistSettings()
            RemoteArtworkSource.shared.configure(client())
        }
    }

    var libraryState: LibraryLoadState = .idle

    /// User-selected local Library sort order, persisted to `UserDefaults` so it survives relaunch.
    var librarySortOrder: LibrarySortOrder {
        didSet {
            guard librarySortOrder != oldValue else { return }
            UserDefaults.standard.set(librarySortOrder.rawValue, forKey: AppConstants.librarySortOrderKey)
        }
    }

    /// User-selected local Library album grid sort order, persisted to `UserDefaults` so it survives relaunch.
    var albumSortOrder: AlbumSortOrder {
        didSet {
            guard albumSortOrder != oldValue else { return }
            UserDefaults.standard.set(albumSortOrder.rawValue, forKey: AppConstants.albumSortOrderKey)
        }
    }

    /// User-selected local Library artist list sort order, persisted to `UserDefaults` so it survives relaunch.
    var artistSortOrder: ArtistSortOrder {
        didSet {
            guard artistSortOrder != oldValue else { return }
            UserDefaults.standard.set(artistSortOrder.rawValue, forKey: AppConstants.artistSortOrderKey)
        }
    }

    /// User-selected audio quality for new downloads (Settings → ダウンロード音質), persisted to
    /// `UserDefaults` so it survives relaunch. Only affects downloads requested after the change —
    /// see `downloadSong` and `progress/download-audio-quality.md`.
    var downloadAudioQuality: DownloadAudioQuality {
        didSet {
            guard downloadAudioQuality != oldValue else { return }
            UserDefaults.standard.set(downloadAudioQuality.rawValue, forKey: AppConstants.downloadAudioQualityKey)
        }
    }

    /// User preference for lowering YouTube playback quality on cellular data, persisted to
    /// `UserDefaults` so it survives relaunch.
    var youtubeLowQualityOnCellular: Bool {
        didSet {
            guard youtubeLowQualityOnCellular != oldValue else { return }
            UserDefaults.standard.set(youtubeLowQualityOnCellular, forKey: AppConstants.youtubeLowQualityOnCellularKey)
            player.youtubeLowQualityOnCellular = youtubeLowQualityOnCellular
        }
    }

    /// User-selected AAC bitrate for new AAC downloads (Settings → ダウンロード音質), persisted to
    /// `UserDefaults` so it survives relaunch. Only meaningful when `downloadAudioQuality` requests
    /// an AAC variant (`.aac`/`.both`); see `downloadSong` and `progress/download-audio-quality.md`.
    var downloadAACBitrate: DownloadAACBitrate {
        didSet {
            guard downloadAACBitrate != oldValue else { return }
            UserDefaults.standard.set(downloadAACBitrate.rawValue, forKey: AppConstants.downloadAACBitrateKey)
        }
    }

    /// "For You" server-generated playlists (`GET /v1/remote/situation-playlists`), loaded on // LEGACY(P4-B2)
    /// demand via `refreshSituationPlaylists()`. Empty (not an error state) when the desktop
    /// predates the endpoint (404) or hasn't been queried yet.
    private(set) var situationPlaylists: [SituationPlaylist] = []

    /// Message from the most recent failed `redeemPairing` call (invalid/expired secret, unreachable
    /// host, …), shown by Settings next to the pairing field.
    var pairingError: String?

    /// Code-mode pairing in progress (probe → phrase → session → code → approval). Nothing is saved
    /// until it reaches `paired`.
    var pendingCodePairing: PendingCodePairing?

    /// Identity probe for code-mode pairing; tests replace it.
    var codePairingProbe: @Sendable (String) async throws -> LANPinProbeResult = { try await LANIdentityProbe().probe(baseURLString: $0) }

    /// Pause between confirm attempts while the Mac has not approved the session yet; tests shorten it.
    var codePairingRetryNanoseconds: UInt64 = 2_000_000_000

    /// The approval wait for the code pairing, so cancelling also stops the retry loop.
    @ObservationIgnored private var codePairingTask: Task<Bool, Never>?

    /// Drives the full-screen now playing sheet (lives on `AppModel` so `tabViewBottomAccessory` can update presentation reliably).
    var isNowPlayingSheetPresented = false

    // MARK: - Sidecar (desktop-pushed fullscreen now-playing display)

    /// Latest `sidecar.active` reading from `/v1/remote/state`, driven by `startSidecarPolling()` // LEGACY(P4-B2)
    /// while the app is foregrounded (see `SidecarDirective`). `SidecarScreen`'s `fullScreenCover`
    /// is bound to `isSidecarPresented`, not this property directly, so a local dismissal (the
    /// screen's close button) is respected even while the desktop keeps reporting `active == true`.
    private(set) var sidecarActive = false
    /// `songId` from the desktop's directive, when present (see `SidecarDirective`).
    private(set) var sidecarSongId: String?
    /// `artworkId` from the desktop's directive, when present.
    private(set) var sidecarArtworkId: String?
    private(set) var sidecarTitle = ""
    private(set) var sidecarArtist = ""
    private(set) var sidecarAlbum = ""
    private(set) var sidecarPosition: Double = 0
    private(set) var sidecarDuration: Double = 0
    private(set) var sidecarPlaying = false
    /// Wall-clock time `sidecarPosition` was captured at, for `SidecarProgressInterpolation`.
    private(set) var sidecarPositionTimestamp = Date()

    /// Set by `SidecarScreen`'s close button; cleared automatically once the desktop directive
    /// goes false and then true again (see `SidecarPresentationPolicy.shouldClearDismissal`).
    private var sidecarLocallyDismissed = false
    private var sidecarPollTask: Task<Void, Never>?

    /// Whether `SidecarScreen`'s `fullScreenCover` should currently be shown.
    var isSidecarPresented: Bool {
        SidecarPresentationPolicy.shouldPresent(active: sidecarActive, locallyDismissed: sidecarLocallyDismissed)
    }

    /// Starts polling `/v1/remote/state` for the sidecar directive every 2s. Safe to call multiple // LEGACY(P4-B2)
    /// times (cancels any previous task first) — intended to be driven by the app root's
    /// `scenePhase` becoming `.active`. Coexists with `RemoteControlScreen`'s own polling; both are
    /// read-only `GET`s against the same endpoint.
    func startSidecarPolling() {
        sidecarPollTask?.cancel()
        sidecarPollTask = Task {
            while !Task.isCancelled {
                await sidecarPollOnce()
                try? await Task.sleep(nanoseconds: 2_000_000_000)
            }
        }
    }

    /// Stops the sidecar poller (app root's `scenePhase` leaving `.active`) and dismisses the
    /// sidecar screen — it is a foreground-only, display-only surface.
    func stopSidecarPolling() {
        sidecarPollTask?.cancel()
        sidecarPollTask = nil
        sidecarActive = false
    }

    /// Local dismissal from `SidecarScreen`'s close button (see `isSidecarPresented`).
    func dismissSidecarLocally() {
        sidecarLocallyDismissed = true
    }

    private func sidecarPollOnce() async {
        guard let state = try? await withFailover({ try await $0.fetchState() }) else {
            // Keep the previous sidecar state; a transient failure should not flash the screen away.
            return
        }
        let directive = SidecarDirective.parse(from: state)
        if SidecarPresentationPolicy.shouldClearDismissal(previousActive: sidecarActive, newActive: directive.active) {
            sidecarLocallyDismissed = false
        }
        sidecarActive = directive.active
        guard directive.active else { return }

        // position/positionTimestamp are written unconditionally below — SidecarProgressInterpolation
        // needs a fresh wall-clock anchor every successful tick. Everything else is written only
        // when it actually changed: the desktop reports the same track dozens of times per minute
        // while it plays, and an unconditional write fires an @Observable invalidation for every
        // view reading these properties (SidecarArtworkView, the title/artist labels, …) on every
        // 2s tick even though nothing changed (see progress/sidecar-poll-tick-cpu-leak.md).
        let newMetadata = SidecarMetadataSnapshot(
            songId: directive.songId,
            artworkId: directive.artworkId,
            title: state["title"] as? String ?? "",
            artist: state["artist"] as? String ?? "",
            album: state["album"] as? String ?? "",
            duration: Self.doubleValue(state["duration"]),
            playing: state["playing"] as? Bool ?? false
        )
        if newMetadata != currentSidecarMetadata {
            sidecarSongId = newMetadata.songId
            sidecarArtworkId = newMetadata.artworkId
            sidecarTitle = newMetadata.title
            sidecarArtist = newMetadata.artist
            sidecarAlbum = newMetadata.album
            sidecarDuration = newMetadata.duration
            sidecarPlaying = newMetadata.playing
        }
        sidecarPosition = Self.doubleValue(state["position"])
        sidecarPositionTimestamp = Date()
    }

    private var currentSidecarMetadata: SidecarMetadataSnapshot {
        SidecarMetadataSnapshot(
            songId: sidecarSongId,
            artworkId: sidecarArtworkId,
            title: sidecarTitle,
            artist: sidecarArtist,
            album: sidecarAlbum,
            duration: sidecarDuration,
            playing: sidecarPlaying
        )
    }

    private static func doubleValue(_ any: Any?) -> Double {
        if let d = any as? Double { return d }
        if let i = any as? Int { return Double(i) }
        if let n = any as? NSNumber { return n.doubleValue }
        return 0
    }

    /// Debug-only hook (set via `UXM_DEBUG_LYRICS_SONG`, see `UXMusicMobileApp`) asking
    /// `NowPlayingView` to auto-open its synced-lyrics screen once presented, so the lyrics
    /// motion can be recorded/inspected without driving the tap-through UI by hand.
    var debugForceOpenLyrics = false

    /// songId → 0...1 while downloading
    var downloadProgress: [String: Double] = [:]
    /// Last failure from `downloadSong` / `downloadAlbum` (shown on Remote Library).
    var downloadError: String?

    /// Aggregate status for a bulk download in progress (`downloadAlbum`/`downloadPlaylistSongs`),
    /// driving the slim capsule banner above the Library screens' content (see `BulkDownloadStatus`
    /// and `BulkDownloadStatusReducer`). `nil` outside of a bulk download — a standalone
    /// `downloadSong` call never sets this, so it stays `nil` and no banner appears.
    var bulkDownloadStatus: BulkDownloadStatus?

    /// Bumped when local download metadata changes so `@Observable` invalidates library views that do not read `downloadProgress`.
    private(set) var downloadLibraryRevision: Int = 0

    /// Bumped whenever `libraryState` transitions to a fresh `.loaded(songs)` (see `refreshLibrary`).
    /// Stands in for the remote song list's *content* so `RemoteLibraryScreen` can key its
    /// `LibraryDerivedCollections.RemoteInputs` cache on this instead of comparing the songs array
    /// element-by-element on every body evaluation — mirrors `downloadLibraryRevision`'s role for
    /// the local library cache.
    private(set) var remoteLibraryRevision: Int = 0

    let downloadManager: DownloadManager
    /// Metadata-only membership for songs with no local file (YouTube songs added via "ライブラリに追加").
    let libraryMembershipStore: LibraryMembershipStore
    let lyricsFileStore: LyricsFileStore
    let player: MusicPlayerService
    let playlistStore: PlaylistStore
    let collectionShufflePreferenceStore: CollectionShufflePreferenceStore
    let favouriteSongStore: FavouriteSongStore
    let watchTransferBridge: WatchTransferBridge
    let discovery: LANDiscoveryService
    /// Starts playback from Go's offline plans and keeps the active plan for use without the host.
    private(set) var offlinePlayback: OfflinePlaybackController!

    /// Locally persisted playlists (order matches `playlistStore`).
    private(set) var playlists: [Playlist] = []
    /// Mirror of `favouriteSongStore.orderedIds` so `@Observable` invalidates views when favourites change.
    private(set) var favouriteSongIds: [String] = []

    init(
        playlistStore: PlaylistStore? = nil,
        lyricsFileStore: LyricsFileStore? = nil,
        discovery: LANDiscoveryService = LANDiscoveryService()
    ) {
        serverConfig = Self.loadSettings()
        self.discovery = discovery
        if let raw = UserDefaults.standard.string(forKey: AppConstants.librarySortOrderKey),
           let restored = LibrarySortOrder(rawValue: raw) {
            librarySortOrder = restored
        } else {
            librarySortOrder = .album
        }
        if let raw = UserDefaults.standard.string(forKey: AppConstants.albumSortOrderKey),
           let restored = AlbumSortOrder(rawValue: raw) {
            albumSortOrder = restored
        } else {
            albumSortOrder = .name
        }
        if let raw = UserDefaults.standard.string(forKey: AppConstants.artistSortOrderKey),
           let restored = ArtistSortOrder(rawValue: raw) {
            artistSortOrder = restored
        } else {
            artistSortOrder = .name
        }
        downloadAudioQuality = DownloadAudioQuality.restored(
            fromRawValue: UserDefaults.standard.string(forKey: AppConstants.downloadAudioQualityKey)
        )
        youtubeLowQualityOnCellular = UserDefaults.standard.object(forKey: AppConstants.youtubeLowQualityOnCellularKey) as? Bool ?? true
        downloadAACBitrate = DownloadAACBitrate.restored(
            fromRawValue: UserDefaults.standard.integer(forKey: AppConstants.downloadAACBitrateKey)
        )
        downloadManager = DownloadManager()
        libraryMembershipStore = LibraryMembershipStore()
        watchTransferBridge = WatchTransferBridge(downloadManager: downloadManager)
        // Activated here (app model construction, i.e. at process launch) rather than from a
        // view's onAppear: WCSession.activate() completes asynchronously, and a `send` requested
        // before that completion must see the bridge already mid-activation to be queued correctly
        // (see WatchTransferBridge.send / handleActivationCompletion).
        watchTransferBridge.activate()
        self.lyricsFileStore = lyricsFileStore ?? LyricsFileStore()
        collectionShufflePreferenceStore = CollectionShufflePreferenceStore()
        self.playlistStore = playlistStore ?? PlaylistStore(collectionShufflePreferenceStore: collectionShufflePreferenceStore)
        favouriteSongStore = FavouriteSongStore()
        favouriteSongIds = favouriteSongStore.orderedIds
        player = MusicPlayerService()
        player.youtubeLowQualityOnCellular = youtubeLowQualityOnCellular
        RemoteArtworkSource.shared.configure(client())
        player.loadArtworkImage = { [weak self] song in
            guard let self else { return nil }
            let s = self.artworkURL(for: song.artworkId)
            guard !s.isEmpty, let url = URL(string: s) else { return nil }
            return await NowPlayingArtworkImageLoader.uiImage(from: url)
        }
        player.resolveYouTubeVideoID = { [weak self] song in
            guard let self else { return nil }
            let url = song.sourceURL ?? song.path
            return try? await self.withFailover { try await $0.resolveYouTubeVideo(url: url).videoId }
        }
        offlinePlayback = OfflinePlaybackController(
            player: player,
            host: ContractOfflineHost(model: self),
            assets: DownloadedAssetStore(
                downloadManager: downloadManager,
                songLookup: { [weak self] in self?.knownSong(id: $0) },
                download: { [weak self] song in await self?.downloadSong(song) }
            ),
            store: OfflinePlanStore(
                directory: FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
                    .appendingPathComponent("OfflinePlans", isDirectory: true),
                allocateSequence: { PlayObservationLedger.shared.allocateSequence() }
            ),
            deviceId: DeviceIdentity.deviceId,
            alignSequence: { PlayObservationLedger.shared.ensure(atLeast: $0) },
            shufflePreference: { [weak self] reference in
                self?.collectionShufflePreferenceStore.preference(for: reference).map { $0 == .on }
            },
            downloadProfile: { [weak self] in self?.downloadPlaybackProfile ?? .original }
        )
        Task { await offlinePlayback.restoreSavedPlan() }
        refreshPlaylists()
        // Wired up after every stored property is initialised (not passed into
        // WatchTransferBridge's own initialiser) because downloading needs `withFailover`/
        // `RemoteAPIClient`, which live on `AppModel` itself — giving the bridge a closure avoids a
        // circular dependency between the two types.
        watchTransferBridge.downloadHandler = { [weak self] song in
            guard let self else { return false }
            await self.downloadSong(song)
            return self.downloadManager.isDownloaded(songId: song.id)
        }
    }

    /// What the last queue edit from a song row (Play Next / Add to End) has to tell the user, or
    /// `nil`. The queue screen reports its own edits itself.
    var queueEditNotice: String?

    /// Asks the host to apply `edits` to the plan in progress (see `OfflinePlaybackController`).
    func editQueue(_ edits: [OfflineQueueEdit]) async {
        queueEditNotice = await offlinePlayback.editQueue(edits).userMessage
    }

    /// Plays `song` as part of `list`. Go builds the order from the list the user was looking at;
    /// without the host, the plan already on the phone plays.
    func play(_ song: Song, in list: [Song], collection: PlaybackCollectionRef? = nil) async {
        await offlinePlayback.play(song, in: list, collection: collection)
    }

    /// The songs a tap should queue: the ones already on the phone, plus the tapped song itself
    /// (which Go's plan will have downloaded). The order is the order shown.
    func playableList(for song: Song, in list: [Song]) -> [Song] {
        list.filter { $0.id == song.id || isSongDownloaded(songId: $0.id) }
    }

    /// A song the app knows by id: downloaded, in the loaded desktop library, or added from YouTube.
    func knownSong(id: String) -> Song? {
        if let song = librarySongsById[id] { return song }
        if case .loaded(let songs) = libraryState { return songs.first { $0.id == id } }
        return nil
    }

    private func touchDownloadLibrary() {
        downloadLibraryRevision &+= 1
    }

    /// Every song that is a member of the local Library: downloaded files, plus YouTube songs
    /// added via "ライブラリに追加" (no local file — see `LibraryMembershipStore`). Downloaded
    /// metadata wins on an id clash, though the two sets do not overlap in practice.
    private var librarySongsById: [String: Song] {
        _ = downloadLibraryRevision
        var byId = libraryMembershipStore.songs
        for (id, song) in downloadManager.downloadedSongs { byId[id] = song }
        return byId
    }

    /// Local Library tracks in album / disc / track order (not global title sort — avoids scrambled queues and grids).
    var sortedDownloadedSongsForLibrary: [Song] {
        librarySongsById.values.sorted(by: Song.libraryFlatDisplayOrderAscending)
    }

    func isSongDownloaded(songId: String) -> Bool {
        _ = downloadLibraryRevision
        return downloadManager.isDownloaded(songId: songId)
    }

    /// Whether `songId` belongs to the local Library at all — a downloaded file, or a YouTube
    /// song added via "ライブラリに追加". Unlike `isSongDownloaded`, true for YouTube members
    /// even though they have no local file.
    func isLibrarySongMember(songId: String) -> Bool {
        _ = downloadLibraryRevision
        return libraryMembershipStore.contains(songId: songId) || downloadManager.isDownloaded(songId: songId)
    }

    /// Adds a YouTube song (`song.isYouTube == true`) to the local Library as metadata only —
    /// no file download, no Watch transfer (see `WatchTransferMenuPolicy`).
    func addYouTubeSongToLibrary(_ song: Song) {
        guard song.isYouTube else { return }
        libraryMembershipStore.add(song)
        touchDownloadLibrary()
    }

    func removeYouTubeSongFromLibrary(songId: String) {
        favouriteSongStore.remove(songId: songId)
        favouriteSongIds = favouriteSongStore.orderedIds
        libraryMembershipStore.remove(songId: songId)
        touchDownloadLibrary()
    }

    /// Removes a Library song regardless of kind — a downloaded file or a YouTube membership.
    func removeDownloadedSong(songId: String) {
        if libraryMembershipStore.contains(songId: songId) {
            removeYouTubeSongFromLibrary(songId: songId)
            return
        }
        lyricsFileStore.remove(for: songId)
        downloadManager.remove(songId: songId)
        touchDownloadLibrary()
    }

    /// Library songs not already in the playlist (for “Add songs”); observes `downloadLibraryRevision`.
    func downloadedSongsEligibleForPlaylist(excludingPlaylistSongIds songIds: Set<String>) -> [Song] {
        librarySongsById.values
            .filter { !songIds.contains($0.id) }
            .sorted(by: Song.libraryFlatDisplayOrderAscending)
    }

    /// Host settings live in `UserDefaults`; the device token lives in the Keychain.
    private static let configStore = ServerConfigStore()

    private static func loadSettings() -> ServerConfig {
        configStore.load()
    }

    private func persistSettings() {
        Self.configStore.save(serverConfig)
    }

    /// Test seam: when set, every LAN request uses this session instead of the pinned one.
    var urlSession: URLSession?

    /// The session for a LAN request to the desktop pinned by `spkiFingerprint`.
    func lanSession(spkiFingerprint: String?) -> URLSession {
        urlSession ?? RemoteLANURLSession.pinned(spkiFingerprint: spkiFingerprint)
    }

    func client() -> RemoteAPIClient {
        RemoteAPIClient(
            baseURLString: serverConfig.baseURLString,
            token: serverConfig.token,
            deviceId: DeviceIdentity.deviceId,
            session: lanSession(spkiFingerprint: serverConfig.spkiFingerprint)
        )
    }

    /// Runs `operation` against the current server; on a connection-level failure (`URLError`),
    /// retries each `fallbackHosts` entry in order and promotes the first one that succeeds to
    /// `serverConfig.host`. HTTP-status errors (`RemoteAPIError`) mean the server was reached, so
    /// they are not retried against fallback hosts.
    func withFailover<T>(_ operation: @Sendable (RemoteAPIClient) async throws -> T) async throws -> T {
        let storedConfig = serverConfig
        // A host saved without a pin is never tried over plain HTTP or unpinned TLS.
        if storedConfig.requiresRepairing {
            throw RemoteRepairRequiredError()
        }
        let outcome = try await RemoteConnectionResolver.withFailover(
            config: storedConfig,
            session: lanSession(spkiFingerprint: storedConfig.spkiFingerprint),
            discover: { await self.storedDesktopEndpoint(for: storedConfig) },
            persistRecoveredConfig: { self.serverConfig = $0 },
            operation: operation
        )
        if let updatedConfig = outcome.updatedConfig {
            serverConfig = updatedConfig
        }
        return outcome.value
    }

    private func storedDesktopEndpoint(for config: ServerConfig) async -> RemoteConnectionEndpoint? {
        guard let deviceId = config.serverDeviceId,
              let peer = await discovery.resolvePairedPeer(deviceId: deviceId)
        else { return nil }
        return RemoteConnectionEndpoint(host: peer.host, port: peer.port)
    }

    /// Remote Wear URL, or `file://` when the jacket was cached under `DownloadedArtwork/` after a download.
    func artworkURL(for artworkId: String) -> String {
        guard !artworkId.isEmpty else { return "" }
        if let local = downloadManager.localArtworkFileURLIfPresent(artworkId: artworkId) {
            return local.absoluteString
        }
        if let preview = RemoteArtworkPreviewCache.shared.fileURLIfPresent(artworkId: artworkId) {
            return preview.absoluteString
        }
        return client().artworkURL(artworkId: artworkId)
    }

    /// Applies a pairing URL from QR or deep link: probes every LAN address the desktop advertised
    /// (`hosts=`) for reachability, then redeems the embedded one-time secret against whichever
    /// candidate answered, mirroring the mDNS-discovery failover in `RemoteConnectionResolver`.
    /// Returns whether pairing succeeded; on any failure — malformed URL, no reachable host, or a
    /// rejected secret — `pairingError` is set to a user-facing message rather than failing silently.
    @discardableResult
    func applyPairingURL(_ url: URL) async -> Bool {
        guard let request = ServerConfig.pairingRequest(fromPairingURL: url) else {
            pairingError = String(localized: "Could not read the QR code. Please update the desktop app to the latest version.")
            return false
        }
        return await redeemPairing(
            hosts: request.hosts,
            port: request.port,
            invitationId: request.invitationId,
            secret: request.secret,
            spkiFingerprint: request.spkiFingerprint
        )
    }

    /// Redeems a pairing secret (from QR or manual entry) for a device token and, on success, saves
    /// it as `serverConfig`. Uses `DeviceIdentity` for `deviceId`/`displayName` so the desktop can
    /// identify and later revoke this specific device.
    @discardableResult
    func redeemPairing(host: String, port: Int, invitationId: String, secret: String, spkiFingerprint: String?) async -> Bool {
        // A typed code carries no certificate pin, so it cannot reach the desktop safely: scan the QR.
        guard let spkiFingerprint else {
            pairingError = String(localized: "Scan the QR code shown by the desktop app to pair securely.")
            return false
        }
        let baseURLString = ServerConfig(host: host, port: port).baseURLString
        let session = lanSession(spkiFingerprint: spkiFingerprint)
        do {
            let result = try await RemoteAPIClient.redeemPairingSecret(
                baseURLString: baseURLString,
                invitationId: invitationId,
                secret: secret,
                deviceId: DeviceIdentity.deviceId,
                displayName: DeviceIdentity.displayName,
                session: session
            )
            let remoteDeviceId = try? await RemoteAPIClient(
                baseURLString: baseURLString,
                deviceId: DeviceIdentity.deviceId,
                session: session
            ).fetchIdentity().deviceId
            serverConfig = ServerConfig(
                host: host,
                port: port,
                token: result.token,
                serverDeviceId: remoteDeviceId?.isEmpty == false ? remoteDeviceId : nil,
                spkiFingerprint: spkiFingerprint
            )
            pairingError = nil
            return true
        } catch {
            pairingError = Self.pairingErrorMessage(for: error)
            return false
        }
    }

    /// Probes all `hosts` concurrently for the first one that answers
    /// `GET /v1/identity`, then redeems the secret against that reachable host. On success, the
    /// remaining candidates are kept as `fallbackHosts` so later requests can fail over too.
    @discardableResult
    func redeemPairing(hosts: [String], port: Int, invitationId: String, secret: String, spkiFingerprint: String?) async -> Bool {
        let candidates = hosts.map { ServerConfig(host: $0, port: port) }
        let session = lanSession(spkiFingerprint: spkiFingerprint)
        let resolved = await RemoteConnectionResolver.resolve(candidates: candidates) { candidate in
            try await RemoteAPIClient(baseURLString: candidate.baseURLString, session: session).ping()
        }
        guard let resolved else {
            pairingError = String(localized: "Could not reach the desktop app. Check that you are on the same Wi-Fi network.")
            return false
        }
        let ok = await redeemPairing(
            host: resolved.config.host,
            port: port,
            invitationId: invitationId,
            secret: secret,
            spkiFingerprint: spkiFingerprint
        )
        if ok {
            serverConfig.fallbackHosts = hosts.filter { $0 != resolved.config.host }
        }
        return ok
    }

    /// Code-mode pairing, step 1: probes the typed host's public identity for its SPKI pin, then stops at
    /// the phrase. No session is opened and no secret is sent.
    func beginCodePairing(host: String, port: Int) async {
        pairingError = nil
        let pending = PendingCodePairing(host: host, port: port)
        pendingCodePairing = pending
        do {
            let probed = try await codePairingProbe(ServerConfig(host: host, port: port).baseURLString)
            applyCodePairing(.probed(spkiPin: probed.spkiPin), flow: pending.id)
        } catch {
            applyCodePairing(.probeFailed(message: Self.codeProbeErrorMessage(for: error)), flow: pending.id)
        }
    }

    /// Code-mode pairing, step 2: the person matched the phrase. Opens the session under the probed pin,
    /// with no invitation id, and then waits for the code the Mac shows.
    func confirmCodePhrase() async {
        guard let pending = pendingCodePairing else { return }
        applyCodePairing(.phraseMatched, flow: pending.id)
        guard case .starting(let pin)? = pendingCodePairing?.step else { return }
        do {
            let started = try await RemoteAPIClient.startPairingSession(
                baseURLString: ServerConfig(host: pending.host, port: pending.port).baseURLString,
                deviceId: DeviceIdentity.deviceId,
                displayName: DeviceIdentity.displayName,
                session: lanSession(spkiFingerprint: pin)
            )
            applyCodePairing(.sessionStarted(sessionId: started.sessionId, expiresAt: started.expiresAt), flow: pending.id)
        } catch {
            applyCodePairing(.startFailed(message: Self.pairingSessionMessage(for: error)), flow: pending.id)
        }
    }

    /// Code-mode pairing, step 3: the person typed the code the Mac shows. Confirms over the pinned session
    /// and keeps retrying while the Mac has not approved. The host is saved only when the confirm succeeds.
    @discardableResult
    func submitPairingCode(_ code: String) async -> Bool {
        guard let pending = pendingCodePairing,
              case .awaitingCode(let pin, let sessionId, let expiresAt) = pending.step
        else { return false }
        applyCodePairing(.codeSubmitted, flow: pending.id)
        let trimmed = code.trimmingCharacters(in: .whitespacesAndNewlines)
        let replacementToken = DeviceTokenGenerator.make()
        let task = Task { @MainActor in
            await self.confirmUntilApproved(
                flow: pending.id,
                host: pending.host,
                port: pending.port,
                pin: pin,
                sessionId: sessionId,
                expiresAt: expiresAt,
                code: trimmed,
                replacementToken: replacementToken
            )
        }
        codePairingTask = task
        return await task.value
    }

    /// Discards the pending code pairing and stops its approval retry. Nothing has been saved, so nothing is undone.
    func cancelCodePairing() {
        codePairingTask?.cancel()
        codePairingTask = nil
        if let pending = pendingCodePairing {
            applyCodePairing(.cancel, flow: pending.id)
        }
        pendingCodePairing = nil
    }

    private func confirmUntilApproved(
        flow: UUID,
        host: String,
        port: Int,
        pin: String,
        sessionId: String,
        expiresAt: Date,
        code: String,
        replacementToken: String
    ) async -> Bool {
        let baseURLString = ServerConfig(host: host, port: port).baseURLString
        while true {
            guard isCurrentCodePairing(flow), !Task.isCancelled else { return false }
            if Date() >= expiresAt {
                applyCodePairing(.expired(message: LANPairingSessionError.expired.message), flow: flow)
                return false
            }
            do {
                _ = try await RemoteAPIClient.confirmPairingSession(
                    baseURLString: baseURLString,
                    sessionId: sessionId,
                    code: code,
                    replacementToken: replacementToken,
                    session: lanSession(spkiFingerprint: pin)
                )
                guard isCurrentCodePairing(flow) else { return false }
                applyCodePairing(.confirmSucceeded, flow: flow)
                await saveCodePairedHost(host: host, port: port, token: replacementToken, spkiPin: pin)
                return true
            } catch LANPairingSessionError.busy {
                guard isCurrentCodePairing(flow) else { return false }
                applyCodePairing(.approvalPending, flow: flow)
                do {
                    try await Task.sleep(nanoseconds: codePairingRetryNanoseconds)
                } catch {
                    return false
                }
                applyCodePairing(.retryDue, flow: flow)
            } catch {
                applyCodePairing(.confirmFailed(message: Self.pairingSessionMessage(for: error)), flow: flow)
                return false
            }
        }
    }

    /// Saves the paired host, reading the desktop's own id for it as the redeem path did.
    private func saveCodePairedHost(host: String, port: Int, token: String, spkiPin: String) async {
        let baseURLString = ServerConfig(host: host, port: port).baseURLString
        let session = lanSession(spkiFingerprint: spkiPin)
        let remoteDeviceId = try? await RemoteAPIClient(
            baseURLString: baseURLString,
            deviceId: DeviceIdentity.deviceId,
            session: session
        ).fetchIdentity().deviceId
        serverConfig = ServerConfig(
            host: host,
            port: port,
            token: token,
            serverDeviceId: remoteDeviceId?.isEmpty == false ? remoteDeviceId : nil,
            spkiFingerprint: spkiPin
        )
        pairingError = nil
        pendingCodePairing = nil
    }

    private func isCurrentCodePairing(_ flow: UUID) -> Bool {
        pendingCodePairing?.id == flow
    }

    /// Applies an event to the code pairing of `flow` only, so a late response from a cancelled or
    /// replaced pairing cannot change the current one. A failed step reports its message and drops the
    /// pending pairing; a cancelled one drops it silently.
    private func applyCodePairing(_ event: LANCodePairingEvent, flow: UUID) {
        guard var pending = pendingCodePairing, pending.id == flow else { return }
        pending.step = LANCodePairingReducer.reduce(pending.step, event)
        switch pending.step {
        case .failed(let message):
            pendingCodePairing = nil
            pairingError = message
        case .cancelled, .paired:
            pendingCodePairing = nil
        default:
            pendingCodePairing = pending
        }
    }

    private static func pairingSessionMessage(for error: Error) -> String {
        if let probeError = error as? LANIdentityProbeError {
            return probeError.localizedDescription
        }
        return LANPairingSessionError.classify(error).message
    }

    private static func codeProbeErrorMessage(for error: Error) -> String {
        if error is URLError {
            return String(localized: "Could not reach the desktop app. Check that you are on the same Wi-Fi network.")
        }
        return error.localizedDescription
    }

    private static func pairingErrorMessage(for error: Error) -> String {
        switch error {
        case let error as RemoteAPIError where error.isAuthenticationFailure:
            return String(localized: "The pairing code is invalid or has expired.")
        case RemoteAPIError.server(_, let message):
            return message
        default:
            return error.localizedDescription
        }
    }

    func refreshLibrary() async {
        libraryState = .loading
        do {
            let songs = try await withFailover { try await $0.fetchSongs() }
            libraryState = .loaded(songs)
            remoteLibraryRevision &+= 1
            // The host answered: tell it what the phone played while it was out of reach, and
            // allow queue edits again.
            Task {
                await offlinePlayback.reportPendingPlays()
                await offlinePlayback.refreshHostReachability()
            }
        } catch is CancellationError {
            // Tab switched away (LazyTabRoot) or view replaced; avoid stuck `.loading`.
            if case .loading = libraryState {
                libraryState = .idle
            }
        } catch {
            libraryState = .failed(error.localizedDescription)
        }
    }

    /// The rendition the download quality setting fetches into a song's main file; an offline plan
    /// asks for the same one so its manifest describes the file on the device.
    var downloadPlaybackProfile: ContractSchemas.MediaProfile {
        downloadAudioQuality.playbackProfile(aacBitrate: downloadAACBitrate)
    }

    /// Downloads `song` in the rendition(s) the download quality names (`MediaProfile`): the host
    /// prepares each with `downloadTracks` (`DownloadCreate.profile`) and `resolveMedia` leases it
    /// (`acceptedProfiles`), so the phone only fetches the lease it is given. With "Full + AAC" the
    /// AAC rendition is stored as the variant Apple Watch transfers use. `prepareFirst` is false
    /// when a bulk download already prepared the whole batch.
    // P4-DELEGATED(D034)
    func downloadSong(_ song: Song, prepareFirst: Bool = true) async {
        guard downloadProgress[song.id] == nil else { return }
        downloadError = nil
        downloadProgress[song.id] = 0
        let profiles = downloadAudioQuality.profiles(aacBitrate: downloadAACBitrate)
        let tempDest = downloadManager.temporaryDownloadURL(songId: song.id)
        let variantTemp = tempDest.appendingPathExtension("aac")
        do {
            try await withFailover { c in
                for (index, profile) in profiles.enumerated() {
                    if prepareFirst { try await c.prepareDownload(trackIds: [song.id], profile: profile) }
                    // Only the main file's bytes drive the progress ring; the variant follows it.
                    let destination = index == 0 ? tempDest : variantTemp
                    try await c.downloadFile(songId: song.id, profile: profile, to: destination) { received, total in
                        guard index == 0 else { return }
                        Task { @MainActor in
                            guard total > 0 else { return }
                            self.publishDownloadProgress(songId: song.id, fraction: Double(received) / Double(total))
                        }
                    }
                }
            }
            try downloadManager.finalizeDownloadedPart(at: tempDest, song: song)
            if profiles.count > 1 {
                try downloadManager.finalizeAACVariant(at: variantTemp, songId: song.id)
            }
            downloadManager.register(song)
        } catch {
            try? FileManager.default.removeItem(at: tempDest)
            try? FileManager.default.removeItem(at: variantTemp)
            downloadError = error.localizedDescription
            downloadProgress.removeValue(forKey: song.id)
            return
        }

        await cacheArtworkAfterDownloadIfNeeded(for: song)
        await fetchAndStoreLyricsIfAvailable(for: song)
        touchDownloadLibrary()
        downloadProgress.removeValue(forKey: song.id)
    }

    /// Writes `downloadProgress[songId]` (and, when a bulk download is in progress, the banner's
    /// `bulkDownloadStatus.currentFraction`) throttled via `ProgressPublishThrottle` to roughly 1%
    /// steps — `downloadFile`'s progress callback ticks many times per second, and publishing every
    /// tick re-renders every visible row observing `downloadProgress` (see
    /// `mobile_perf_research/notes/static-review-2026-08.md` finding 3).
    private func publishDownloadProgress(songId: String, fraction: Double) {
        let previous = downloadProgress[songId] ?? 0
        guard ProgressPublishThrottle.shouldPublish(previous: previous, next: fraction) else { return }
        downloadProgress[songId] = fraction
        if let status = bulkDownloadStatus {
            bulkDownloadStatus = BulkDownloadStatusReducer.progress(status, fraction: fraction)
        }
    }

    /// Downloads every track in `album` that is not already local, in album order (sequential).
    /// YouTube entries have no downloadable file on the desktop side and are skipped. Drives
    /// `bulkDownloadStatus` (see `BulkDownloadStatusReducer`) for the bulk download banner while
    /// more than zero tracks actually need downloading; cleared on every exit path, including an
    /// early return or a thrown error inside `downloadSong`.
    // P4-DELEGATED(D035)
    func downloadAlbum(_ album: Album) async {
        await runBulkDownload(album.songs.filter { !$0.isYouTube && !downloadManager.isDownloaded(songId: $0.id) })
    }

    /// Shared bulk-download loop for `downloadAlbum`/`downloadPlaylistSongs`: both already filter
    /// their input down to the songs that actually need downloading before calling this.
    private func runBulkDownload(_ songs: [Song]) async {
        guard !songs.isEmpty else { return }
        var status = BulkDownloadStatusReducer.start(total: songs.count)
        bulkDownloadStatus = status
        defer { bulkDownloadStatus = BulkDownloadStatusReducer.finish(status) }

        // One `downloadTracks` call per rendition for the whole batch; a failure here is not fatal
        // because the per-song `resolveMedia` answers with the real availability.
        let ids = songs.map(\.id)
        for profile in downloadAudioQuality.profiles(aacBitrate: downloadAACBitrate) {
            _ = try? await withFailover { try await $0.prepareDownload(trackIds: ids, profile: profile) }
        }

        for song in songs {
            status = BulkDownloadStatusReducer.songStarted(status, title: song.displayTitle)
            bulkDownloadStatus = status
            await downloadSong(song, prepareFirst: false)
            status = BulkDownloadStatusReducer.songFinished(status)
            bulkDownloadStatus = status
        }
    }

    /// Downloads every track in `songs` in list order (sequential), skipping already local files
    /// and YouTube entries (see `downloadAlbum`).
    func downloadPlaylistSongs(_ songs: [Song]) async {
        await runBulkDownload(songs.filter { !$0.isYouTube && !downloadManager.isDownloaded(songId: $0.id) })
    }

    func albumHasTracksToDownload(_ album: Album) -> Bool {
        _ = downloadLibraryRevision
        return album.songs.contains { !$0.isYouTube && !downloadManager.isDownloaded(songId: $0.id) }
    }

    func playlistSongsContainUndownloaded(_ songs: [Song]) -> Bool {
        _ = downloadLibraryRevision
        return songs.contains { !$0.isYouTube && !downloadManager.isDownloaded(songId: $0.id) }
    }

    private func cacheArtworkAfterDownloadIfNeeded(for song: Song) async {
        guard !song.artworkId.isEmpty else { return }
        guard !downloadManager.hasLocalArtwork(artworkId: song.artworkId) else { return }
        do {
            let dest = downloadManager.localArtworkDestinationURL(artworkId: song.artworkId)
            try await withFailover { try await $0.downloadArtwork(artworkId: song.artworkId, to: dest) }
        } catch {
            // Optional: list rows still use remote artwork when reachable.
        }
    }

    /// Plain lyrics text if a file was saved for this track (after download or manual sync).
    func localLyricsPlainText(for songId: String) -> String? {
        lyricsFileStore.plainTextIfPresent(for: songId)
    }

    /// Lyrics for the full-screen viewer: LRC files use timed sync; `.txt` stays plain scrolling text.
    func localLyricsDisplay(for songId: String) -> LocalLyricsDisplayMode? {
        guard let raw = lyricsFileStore.plainTextIfPresent(for: songId) else { return nil }
        if lyricsFileStore.hasLRCFile(for: songId) {
            let timed = LRCParser.parseTimedLines(raw)
            if !timed.isEmpty { return .synced(timed) }
        }
        return .plain(raw)
    }

    /// Whether the user can open the lyrics screen (saved file exists).
    func hasLocalLyricsFile(for songId: String) -> Bool {
        lyricsFileStore.hasLyrics(for: songId)
    }

    /// Lyrics for the full-screen viewer, merged with the Japanese translation sidecar when one was
    /// saved (see `LyricsTranslationMerger`). `nil` when no local lyrics file exists at all.
    func localBilingualLyricsDisplay(for songId: String) -> BilingualLyricsDisplayMode? {
        guard let raw = lyricsFileStore.plainTextIfPresent(for: songId) else { return nil }
        let translationRaw = lyricsFileStore.translationPlainTextIfPresent(for: songId)

        guard lyricsFileStore.hasLRCFile(for: songId) else {
            return .plain(LyricsTranslationMerger.mergePlainWithJaTxt(primaryText: raw, translationText: translationRaw ?? ""))
        }
        let timed = LRCParser.parseTimedLines(raw)
        guard !timed.isEmpty else {
            return .plain(LyricsTranslationMerger.mergePlainWithJaTxt(primaryText: raw, translationText: translationRaw ?? ""))
        }
        guard let translationRaw else {
            return .synced(timed.map { TranslatedTimedLine(id: $0.id, startTime: $0.startTime, text: $0.text, translation: nil) })
        }
        if lyricsFileStore.hasJaLRCFile(for: songId) {
            let translationTimed = LRCParser.parseTimedLines(translationRaw)
            return .synced(LyricsTranslationMerger.mergeTimedWithJaLRC(primary: timed, translation: translationTimed))
        }
        return .synced(LyricsTranslationMerger.mergeTimedWithJaTxt(primary: timed, translationText: translationRaw))
    }

    private func fetchAndStoreLyricsIfAvailable(for song: Song) async {
        do {
            let payload = try await withFailover { try await $0.fetchLyrics(songId: song.id) }
            guard payload.found else { return }
            guard let type = payload.type else { return }
            guard let content = payload.content?.trimmingCharacters(in: .whitespacesAndNewlines), !content.isEmpty else { return }
            try lyricsFileStore.saveLyrics(content, wearType: type, songId: song.id)
            if let translationFormat = payload.translationFormat,
               let translationContent = payload.translationContent?.trimmingCharacters(in: .whitespacesAndNewlines),
               !translationContent.isEmpty {
                try? lyricsFileStore.saveTranslation(translationContent, translationFormat: translationFormat, songId: song.id)
            }
        } catch {
            // Lyrics are optional; do not surface as download errors.
        }
    }

    // MARK: - For You (situation playlists)

    /// Loads `GET /v1/remote/situation-playlists` on demand. On a 404 (desktop predates the // LEGACY(P4-B2)
    /// endpoint) resolves to an empty list rather than surfacing an error — this is a graceful
    /// "feature not available yet" outcome, not a failure. Other errors leave the previous
    /// `situationPlaylists` value in place (a failed refresh keeps the previous value).
    func refreshSituationPlaylists() async {
        do {
            situationPlaylists = try await withFailover { try await $0.fetchSituationPlaylists() }
        } catch RemoteAPIError.httpStatus(404) {
            situationPlaylists = []
        } catch {
            // Keep the previous value; the desktop may just be briefly unreachable.
        }
    }

    /// Fetches playlist metadata from the desktop (no local changes).
    func fetchDesktopPlaylistsPreview() async throws -> [RemoteDesktopPlaylist] {
        guard serverConfig.isConfigured else { throw DesktopPlaylistImportError.serverNotConfigured }
        return try await withFailover { try await $0.fetchDesktopPlaylists() }
    }

    /// Imports desktop playlists from `listPlaylists`. Requires a configured server.
    func importDesktopPlaylists(missingPolicy: DesktopPlaylistMissingPolicy) async throws -> DesktopPlaylistImportOutcome {
        guard serverConfig.isConfigured else { throw DesktopPlaylistImportError.serverNotConfigured }
        var outcome = DesktopPlaylistImportOutcome(
            playlistsCreated: 0,
            playlistsSkippedEmpty: 0,
            desktopPathsMissingFromLibrary: 0,
            tracksOmittedNotDownloaded: 0,
            failedTrackDownloads: 0
        )
        let rows = try await withFailover { try await $0.fetchDesktopPlaylists() }
        let remoteSongs = try await withFailover { try await $0.fetchSongs() }
        var remoteById: [String: Song] = [:]
        for s in remoteSongs { remoteById[s.id] = s }

        for row in rows {
            outcome.desktopPathsMissingFromLibrary += row.pathsNotInLibrary?.count ?? 0
            var idsOrdered = row.songIds

            switch missingPolicy {
            case .omitMissingDownloads:
                let before = idsOrdered.count
                idsOrdered = idsOrdered.filter { downloadManager.isDownloaded(songId: $0) }
                outcome.tracksOmittedNotDownloaded += before - idsOrdered.count
            case .downloadMissingTracks:
                for sid in row.songIds where !downloadManager.isDownloaded(songId: sid) {
                    guard let song = remoteById[sid] else {
                        outcome.failedTrackDownloads += 1
                        continue
                    }
                    await downloadSong(song)
                    if !downloadManager.isDownloaded(songId: sid) {
                        outcome.failedTrackDownloads += 1
                    }
                }
                let before = idsOrdered.count
                idsOrdered = idsOrdered.filter { downloadManager.isDownloaded(songId: $0) }
                outcome.tracksOmittedNotDownloaded += before - idsOrdered.count
            }

            guard !idsOrdered.isEmpty else {
                outcome.playlistsSkippedEmpty += 1
                continue
            }
            let name = uniquePlaylistName(desired: row.name)
            let pl = try playlistStore.createPlaylist(name: name)
            try playlistStore.addSongIds(to: pl.id, songIds: idsOrdered)
            outcome.playlistsCreated += 1
        }
        refreshPlaylists()
        return outcome
    }

    private func uniquePlaylistName(desired: String) -> String {
        let trimmed = desired.trimmingCharacters(in: .whitespacesAndNewlines)
        let base = trimmed.isEmpty ? "Desktop playlist" : trimmed
        var n = 0
        while true {
            let candidate: String
            if n == 0 {
                candidate = base
            } else if n == 1 {
                candidate = "\(base) (Desktop)"
            } else {
                candidate = "\(base) (Desktop) \(n)"
            }
            let lower = candidate.lowercased()
            let clash = playlistStore.orderedPlaylists().contains { $0.name.lowercased() == lower }
            if !clash { return candidate }
            n += 1
        }
    }

    // MARK: - Playlists (local)

    func refreshPlaylists() {
        playlists = playlistStore.orderedPlaylists()
        // Resends the full playlist set to the paired Watch on every local mutation (create/
        // rename/delete/reorder/song add-remove all funnel through `refreshPlaylists`) — see
        // `WatchTransferBridge.sendPlaylists`.
        watchTransferBridge.sendPlaylists(playlists)
    }

    func createPlaylist(name: String) throws {
        _ = try playlistStore.createPlaylist(name: name)
        refreshPlaylists()
    }

    func deletePlaylist(id: String) throws {
        try playlistStore.deletePlaylist(id: id)
        refreshPlaylists()
    }

    func renamePlaylist(id: String, newName: String) throws {
        try playlistStore.renamePlaylist(id: id, newName: newName)
        refreshPlaylists()
    }

    func addSongsToPlaylist(playlistId: String, songIds: [String]) throws {
        try playlistStore.addSongIds(to: playlistId, songIds: songIds)
        refreshPlaylists()
    }

    func removeSongsFromPlaylist(playlistId: String, songIds: [String]) throws {
        try playlistStore.removeSongIds(from: playlistId, songIds: songIds)
        refreshPlaylists()
    }

    func movePlaylists(fromOffsets: IndexSet, toOffset: Int) throws {
        var ids = playlists.map(\.id)
        ids.move(fromOffsets: fromOffsets, toOffset: toOffset)
        try playlistStore.setPlaylistOrder(ids: ids)
        refreshPlaylists()
    }

    func moveSongs(inPlaylistId playlistId: String, fromOffsets: IndexSet, toOffset: Int) throws {
        guard let pl = playlistStore.playlist(id: playlistId) else { throw PlaylistStoreError.notFound }
        var ids = pl.songIds
        ids.move(fromOffsets: fromOffsets, toOffset: toOffset)
        try playlistStore.setSongOrder(playlistId: playlistId, orderedIds: ids)
        refreshPlaylists()
    }

    /// Maps `playlist.songIds` to Library `Song`s (downloaded or YouTube members); missing IDs
    /// are skipped (removed tracks).
    func resolvedSongs(for playlist: Playlist) -> [Song] {
        let byId = librarySongsById
        return playlist.songIds.compactMap { byId[$0] }
    }

    func artworkIdForPlaylist(_ playlist: Playlist) -> String {
        let byId = librarySongsById
        for sid in playlist.songIds {
            if let s = byId[sid], !s.artworkId.isEmpty {
                return s.artworkId
            }
        }
        return ""
    }

    // MARK: - Favourites (local)

    func isFavouriteSong(songId: String) -> Bool {
        favouriteSongIds.contains(songId)
    }

    func toggleFavourite(songId: String) {
        favouriteSongStore.toggle(songId: songId)
        favouriteSongIds = favouriteSongStore.orderedIds
    }

    func removeFavourite(songId: String) {
        favouriteSongStore.remove(songId: songId)
        favouriteSongIds = favouriteSongStore.orderedIds
    }

    /// Favourite ids mapped to Library `Song`s (downloaded or YouTube members; missing entries omitted).
    func favouriteSongsForPlayback() -> [Song] {
        let byId = librarySongsById
        return favouriteSongIds.compactMap { byId[$0] }
    }
}

/// A code-mode pairing in progress. `id` identifies the flow, so a late response from an earlier one
/// cannot change this one. Holds no code and no token: the typed code lives only in the submit call.
struct PendingCodePairing: Equatable {
    var host: String
    var port: Int
    var id = UUID()
    var step: LANCodePairingStep = .probing
}
