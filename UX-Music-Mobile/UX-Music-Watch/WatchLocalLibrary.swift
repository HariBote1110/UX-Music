import Foundation

/// Storage locations for the Watch-side library, kept as plain (non-actor-isolated) computation so
/// they can be resolved from the WatchConnectivity delegate callback — which arrives on a background
/// queue — without first hopping to the main actor. `WCSessionFile.fileURL` is only guaranteed valid
/// for the duration of that callback, so the destination path (and the copy itself) must be
/// resolvable synchronously from a nonisolated context; only the `@Published` index update needs to
/// happen on the main actor.
enum WatchAudioStorage {
    static let audioDirectory: URL = {
        let fileManager = FileManager.default
        let supportDir = fileManager.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
        return supportDir.appendingPathComponent("Audio", isDirectory: true)
    }()

    static let artworkDirectory: URL = {
        let fileManager = FileManager.default
        let supportDir = fileManager.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
        return supportDir.appendingPathComponent("Artwork", isDirectory: true)
    }()

    static var indexFileURL: URL {
        let supportDir = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
        return supportDir.appendingPathComponent("library.json")
    }

    static func ensureDirectories() {
        let fileManager = FileManager.default
        try? fileManager.createDirectory(at: audioDirectory, withIntermediateDirectories: true)
        try? fileManager.createDirectory(at: artworkDirectory, withIntermediateDirectories: true)
    }

    /// Destination URL for a song's audio asset (used by the receiver to move the transferred file
    /// into place, and by the player to load it). Pure given `meta` — safe to call from any thread.
    /// This is the canonical (current, hashed) name; use `existingAudioFileURL(for:)` when
    /// *reading* a file that may have been stored before the hashing change.
    static func audioFileURL(for meta: WatchTransferMeta) -> URL {
        audioDirectory.appendingPathComponent(meta.storedFileName)
    }

    /// URL of a song's audio file under the legacy (pre-hash) naming scheme — see
    /// `WatchTransferMeta.legacyStorageStem`.
    static func legacyAudioFileURL(for meta: WatchTransferMeta) -> URL {
        audioDirectory.appendingPathComponent(meta.legacyStoredFileName)
    }

    /// URL of the audio file actually on disk for `meta`: the current (hashed) name when
    /// present, otherwise the legacy name, otherwise the current name (so an existence check
    /// against the result simply reports "not there").
    static func existingAudioFileURL(for meta: WatchTransferMeta) -> URL {
        let current = audioFileURL(for: meta)
        if FileManager.default.fileExists(atPath: current.path) { return current }
        let legacy = legacyAudioFileURL(for: meta)
        if FileManager.default.fileExists(atPath: legacy.path) { return legacy }
        return current
    }

    /// Destination URL for a song's downscaled artwork JPEG, resolved from `id` alone (not from
    /// `WatchTransferMeta.artworkFileName`) so the receiver can save it without needing the full
    /// song metadata — see `WatchTransferMeta.storedArtworkFileName(forId:)`.
    static func artworkFileURL(forId id: String) -> URL {
        artworkDirectory.appendingPathComponent(WatchTransferMeta.storedArtworkFileName(forId: id))
    }

    /// URL of a song's artwork file under the legacy (pre-hash) naming scheme.
    static func legacyArtworkFileURL(forId id: String) -> URL {
        artworkDirectory.appendingPathComponent(WatchTransferMeta.legacyStoredArtworkFileName(forId: id))
    }

    /// URL of the artwork file actually on disk for `id`, with the same current-then-legacy
    /// fallback as `existingAudioFileURL(for:)`.
    static func existingArtworkFileURL(forId id: String) -> URL {
        let current = artworkFileURL(forId: id)
        if FileManager.default.fileExists(atPath: current.path) { return current }
        let legacy = legacyArtworkFileURL(forId: id)
        if FileManager.default.fileExists(atPath: legacy.path) { return legacy }
        return current
    }

    /// One-way migration: renames any legacy-named audio/artwork files for `songs` to their
    /// current hashed names. A legacy file is moved only while the current name is still free.
    /// When two legacy ids had already collided onto a single file, the first song processed
    /// claims it and the other is left with no file (its index entry is then dropped by the
    /// existence filter in `WatchLocalLibrary.readFromDisk`) — the collision's damage cannot
    /// be undone after the fact, only stopped from growing.
    static func migrateLegacyFileNames(for songs: [WatchTransferMeta]) {
        let fileManager = FileManager.default
        for meta in songs {
            moveIfLegacyOnly(from: legacyAudioFileURL(for: meta), to: audioFileURL(for: meta), fileManager: fileManager)
            moveIfLegacyOnly(from: legacyArtworkFileURL(forId: meta.id), to: artworkFileURL(forId: meta.id), fileManager: fileManager)
        }
    }

    private static func moveIfLegacyOnly(from legacy: URL, to current: URL, fileManager: FileManager) {
        guard legacy != current,
              fileManager.fileExists(atPath: legacy.path),
              !fileManager.fileExists(atPath: current.path)
        else { return }
        try? fileManager.moveItem(at: legacy, to: current)
    }
}

/// Persisted index of songs received from the iPhone, stored under Application Support as JSON
/// (`library.json`). Merge/remove semantics live in `WatchLibraryIndex` (shared, pure, tested from
/// the iOS test target); this class only owns the on-disk read/write and the audio file lifecycle.
@MainActor
final class WatchLocalLibrary: ObservableObject {

    @Published private(set) var songs: [WatchTransferMeta] = []

    /// The flat "Songs" list's album-sorted order plus per-row connector positions (see
    /// `WatchFlatSongOrder`), and the "Albums" browse mode's per-album grouping (see
    /// `WatchAlbumGrouping.albums(from:)`) — both derived from `songs` and recomputed exactly once
    /// by `setSongs(_:)` whenever `songs` actually changes, rather than inline inside
    /// `WatchSongListView`'s body. That view used to call `WatchAlbumGrouping.songsSortedByAlbum`/
    /// `AlbumGrouping.positions(forAlbumKeys:)`/`WatchAlbumGrouping.albums(from:)` itself on every
    /// body evaluation — including evaluations triggered by `NavigationLink(destination:label:)`
    /// eagerly building its destination as soon as the Library page's row appears, well before the
    /// user actually taps into either list (confirmed by instrumented counts while running the app
    /// — see `progress/watch-ui-redesign.md`).
    @Published private(set) var flatOrder: WatchFlatSongOrder = .empty
    @Published private(set) var albums: [WatchAlbumGroup] = []

    private var isLoading = false
    private var mutationRevision = 0
    private var pendingSongChanges: [String: WatchTransferMeta] = [:]
    private var pendingRemovedSongIDs: Set<String> = []
    /// Ensures overlapping reloads join the in-flight run instead of racing it (M-14).
    private let reloadCoalescer = WatchReloadCoalescer()

    static let shared = WatchLocalLibrary()

    init(fileManager: FileManager = .default) {
        _ = fileManager
    }

    /// URL of a song's audio asset for *reading* (playback): resolves the file actually on
    /// disk, falling back to the legacy file name for songs received before the hashing
    /// change. (Writes always go to the canonical name — see `WatchAudioStorage`.)
    func audioFileURL(for meta: WatchTransferMeta) -> URL {
        WatchAudioStorage.existingAudioFileURL(for: meta)
    }

    /// URL for a song's cached artwork JPEG, if one has been received — `nil` if no artwork has
    /// been transferred for this song yet (e.g. it was sent before artwork support existed;
    /// re-sending from the iPhone will fill it in).
    func artworkFileURLIfPresent(for meta: WatchTransferMeta) -> URL? {
        let url = WatchAudioStorage.existingArtworkFileURL(forId: meta.id)
        return FileManager.default.fileExists(atPath: url.path) ? url : nil
    }

    /// Registers a newly received song whose audio file has already been moved to
    /// `audioFileURL(for:)`. No-op if the id is already present (see `WatchLibraryIndex.adding`).
    func addSong(_ meta: WatchTransferMeta) {
        mutationRevision += 1
        if isLoading {
            pendingSongChanges[meta.id] = meta
            pendingRemovedSongIDs.remove(meta.id)
            return
        }
        setSongs(WatchLibraryIndex.adding(meta, to: songs))
        saveToDisk()
    }

    /// Removes the song's index entry and deletes its audio file.
    func removeSong(id: String) {
        let meta = songs.first(where: { $0.id == id }) ?? pendingSongChanges[id]
        if isLoading {
            mutationRevision += 1
            pendingSongChanges.removeValue(forKey: id)
            pendingRemovedSongIDs.insert(id)
            deleteAudioFile(for: id, meta: meta)
            return
        }
        guard let meta else { return }
        mutationRevision += 1
        setSongs(WatchLibraryIndex.removing(id: id, from: songs))
        saveToDisk()
        deleteAudioFile(for: id, meta: meta)
    }

    /// Deletes a received song's assets — audio *and* artwork — without making the main
    /// actor perform filesystem work. (This used to delete only the audio file, orphaning
    /// the artwork JPEG of every removed song.) Both the current (hashed) and legacy file
    /// names are removed — a song received before the hashing change may still live under
    /// its legacy name. When a removal arrives during the initial index load, the full
    /// metadata may not be in memory yet, so fall back to matching either stem against the
    /// directory contents of both asset directories.
    private func deleteAudioFile(for id: String, meta: WatchTransferMeta?) {
        var knownURLs: [URL] = [
            WatchAudioStorage.artworkFileURL(forId: id),
            WatchAudioStorage.legacyArtworkFileURL(forId: id)
        ]
        if let meta {
            knownURLs.append(WatchAudioStorage.audioFileURL(for: meta))
            knownURLs.append(WatchAudioStorage.legacyAudioFileURL(for: meta))
        }
        let stems: Set<String> = [
            WatchTransferMeta.storageStem(for: id),
            WatchTransferMeta.legacyStorageStem(for: id)
        ]
        DispatchQueue(label: "UXMusicWatch.libraryAssetDeletion", qos: .utility).async {
            #if DEBUG
            WatchPerfBreadcrumb.mark("library.removeAudioFile.begin")
            #endif
            for url in knownURLs {
                try? FileManager.default.removeItem(at: url)
            }
            if meta == nil {
                for directory in [WatchAudioStorage.audioDirectory, WatchAudioStorage.artworkDirectory] {
                    guard let urls = try? FileManager.default.contentsOfDirectory(
                        at: directory,
                        includingPropertiesForKeys: nil,
                        options: [.skipsHiddenFiles]
                    ) else { continue }
                    for url in urls where stems.contains(url.deletingPathExtension().lastPathComponent) {
                        try? FileManager.default.removeItem(at: url)
                    }
                }
            }
            #if DEBUG
            WatchPerfBreadcrumb.mark("library.removeAudioFile.end")
            #endif
        }
    }

    /// Re-reads the on-disk index, e.g. when the app returns to the foreground. Cheap and
    /// idempotent — mirrors `loadFromDisk()` at init but is safe to call again at any time.
    func reload() {
        #if DEBUG
        WatchPerfBreadcrumb.mark("library.reload.begin")
        #endif
        Task { @MainActor in
            await reloadAndWait()
        }
    }

    /// Loads the index and all derived collections off the main actor, then publishes one coherent
    /// snapshot. Callers that need the songs (notably resume restoration) await this method.
    func reloadAndWait() async {
        await reloadCoalescer.run { [weak self] in
            await self?.performReload()
        }
    }

    private func performReload() async {
        isLoading = true
        let startingRevision = mutationRevision
        #if DEBUG
        WatchPerfBreadcrumb.mark("library.reload.detached.begin")
        #endif
        let snapshot = await Task.detached(priority: .utility) { () -> WatchLibraryDiskSnapshot in
            Self.readFromDisk()
        }.value
        guard !Task.isCancelled else {
            isLoading = false
            pendingSongChanges.removeAll()
            pendingRemovedSongIDs.removeAll()
            return
        }
        let didMutateDuringLoad = mutationRevision != startingRevision
        var finalSnapshot = snapshot
        if didMutateDuringLoad {
            var merged = snapshot.songs.filter { !pendingRemovedSongIDs.contains($0.id) }
            for meta in pendingSongChanges.values {
                if let index = merged.firstIndex(where: { $0.id == meta.id }) {
                    merged[index] = meta
                } else {
                    merged.append(meta)
                }
            }
            finalSnapshot = .computed(from: merged)
        }
        isLoading = false
        pendingSongChanges.removeAll()
        pendingRemovedSongIDs.removeAll()
        #if DEBUG
        WatchPerfBreadcrumb.mark("library.reload.publish.begin")
        #endif
        songs = finalSnapshot.songs
        flatOrder = finalSnapshot.flatOrder
        albums = finalSnapshot.albums
        #if DEBUG
        WatchPerfBreadcrumb.mark("library.reload.publish.end")
        #endif
        if didMutateDuringLoad {
            saveToDisk()
        }
    }

    nonisolated private static func readFromDisk() -> WatchLibraryDiskSnapshot {
        #if DEBUG
        WatchPerfBreadcrumb.mark("library.readDisk.begin")
        #endif
        WatchAudioStorage.ensureDirectories()
        guard let data = try? Data(contentsOf: WatchAudioStorage.indexFileURL) else {
            // No index on disk yet (first launch, or the file was quarantined below) —
            // starting empty is correct here.
            #if DEBUG
            WatchPerfBreadcrumb.mark("library.readDisk.end")
            #endif
            return .empty
        }
        guard let decoded = try? JSONDecoder().decode([WatchTransferMeta].self, from: data) else {
            // The index exists but cannot be decoded (truncated write, schema break).
            // Silently returning .empty makes the whole library look deleted — and the
            // next saveToDisk() would overwrite the only copy. Move the corrupt file aside
            // first: the audio files stay on disk for a future repair/re-index, and the
            // failure leaves visible evidence instead of vanishing.
            quarantineCorruptIndexFile()
            #if DEBUG
            WatchPerfBreadcrumb.mark("library.readDisk.end")
            #endif
            return .empty
        }
        // Converge any pre-hash file names to the current scheme before filtering, so the
        // existence check below (and every later read) only has to consider one name.
        WatchAudioStorage.migrateLegacyFileNames(for: decoded)
        let songs = WatchLibraryIndex.retainingExistingFiles(decoded) { meta in
            let url = WatchAudioStorage.existingAudioFileURL(for: meta)
            return FileManager.default.fileExists(atPath: url.path)
        }
        let snapshot = WatchLibraryDiskSnapshot(
            songs: songs,
            flatOrder: WatchFlatSongOrder.computed(from: songs),
            albums: WatchAlbumGrouping.albums(from: songs)
        )
        #if DEBUG
        WatchPerfBreadcrumb.mark("library.readDisk.end")
        #endif
        return snapshot
    }

    /// Moves an undecodable `library.json` aside to `library-corrupt-<unix-time>.json`
    /// (same directory), so starting from an empty index never destroys the evidence — or
    /// the only copy of the user's song list.
    nonisolated private static func quarantineCorruptIndexFile() {
        let fileManager = FileManager.default
        let source = WatchAudioStorage.indexFileURL
        let quarantine = source.deletingLastPathComponent()
            .appendingPathComponent("library-corrupt-\(Int(Date().timeIntervalSince1970)).json")
        do {
            try fileManager.moveItem(at: source, to: quarantine)
            print("[WatchLocalLibrary] Quarantined undecodable library index to \(quarantine.lastPathComponent)")
        } catch {
            print("[WatchLocalLibrary] Failed to quarantine corrupt library index: \(error)")
        }
    }

    /// Single choke point for updating `songs`: also refreshes the derived `flatOrder`/`albums`
    /// caches in the same step, so they can never go stale relative to `songs` and are computed
    /// exactly once per actual change (see the doc comment on `flatOrder`).
    private func setSongs(_ newSongs: [WatchTransferMeta]) {
        songs = newSongs
        flatOrder = WatchFlatSongOrder.computed(from: newSongs)
        albums = WatchAlbumGrouping.albums(from: newSongs)
    }

    private func saveToDisk() {
        WatchLibraryDiskWriter.shared.enqueue(songs)
    }
}

private struct WatchLibraryDiskSnapshot: Sendable {
    let songs: [WatchTransferMeta]
    let flatOrder: WatchFlatSongOrder
    let albums: [WatchAlbumGroup]

    static let empty = WatchLibraryDiskSnapshot(
        songs: [],
        flatOrder: .empty,
        albums: []
    )

    static func computed(from songs: [WatchTransferMeta]) -> WatchLibraryDiskSnapshot {
        WatchLibraryDiskSnapshot(
            songs: songs,
            flatOrder: WatchFlatSongOrder.computed(from: songs),
            albums: WatchAlbumGrouping.albums(from: songs)
        )
    }
}
private enum WatchLibraryDiskWriter {
    static let shared = WatchCoalescingJSONWriter<[WatchTransferMeta]>(
        label: "UXMusicWatch.libraryDiskWriter",
        fileURL: { WatchAudioStorage.indexFileURL }
    )
}
