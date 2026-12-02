import Foundation
import Observation

/// Mirrors the library as Go returns it (songs, albums/artists, playlists). Holds no ordering or
/// grouping logic of its own. The contract is the source: reads go through `reader`, and the
/// library's `library.*` events say when to read again.
@MainActor
@Observable
final class LibraryStore {
    enum Phase: Equatable { case loading, loaded, failed(String) }

    private(set) var index = LibraryIndex.empty
    /// The songs in the order Go lists them (`listTracks`).
    private(set) var orderedSongs: [Song] = []
    /// Bumped by every reload, so album pages know their order has to be read again.
    private(set) var generation = 0
    private(set) var phase = Phase.loading
    private(set) var isScanning = false
    private(set) var scanMessage: String?
    /// Play count by track id, from the contract's `Track.statistics.playCount`.
    private(set) var playCounts: [String: Int] = [:]

    /// Where the library is read from; set once the core has started.
    @ObservationIgnored var reader: (any LibraryReadSource)?
    /// Where the library's writes go (`scanLibrary`, imports, `deleteTracks`); set once the core has started.
    @ObservationIgnored var writer: (any LibraryWriteBackend)?
    /// Where playlist, album-order writes go (`createPlaylist`, `addPlaylistEntries`, `setAlbumTrackOrder`); set once the core has started.
    @ObservationIgnored var collections: (any LibraryCollectionBackend)?
    /// Library writes in flight; `isScanning` is true while any is.
    @ObservationIgnored private var activeWrites = 0
    /// Where Go's album order comes from; set once the core has started.
    @ObservationIgnored var order: (any LibraryOrderAPI)?
    /// Go's order for each album (by the library's album key), read when the album page opens.
    @ObservationIgnored private var albumOrders: [String: [String]] = [:]
    /// Bumped only by full library reloads so in-flight album-order reads from an earlier library
    /// snapshot are dropped without interfering with concurrent reads for other albums.
    @ObservationIgnored private var libraryRevision = 0
    @ObservationIgnored private var contractWatch: Task<Void, Never>?
    /// The read in progress, if any; later `reload()` calls wait for it instead of starting a second read.
    @ObservationIgnored private var reading: Task<Void, Never>?
    /// Set when a reload is asked for while a read runs, so one more read follows it.
    @ObservationIgnored private var rereadRequested = false
    /// Called after the playlists may have changed (a playlist was created, changed or dropped): the default shuffle is read again.
    @ObservationIgnored var playlistsDidChange: (() async -> Void)?

    /// Reads the library. Only one read runs at a time: a request made while one is running waits for it, and one more
    /// read follows, however many were asked for in the meantime (so the last change is never missed).
    func reload() async {
        guard reader != nil else { return }
        if let reading {
            rereadRequested = true
            await reading.value
            return
        }
        let task = Task { [weak self] in
            guard let self else { return }
            repeat {
                self.rereadRequested = false
                await self.readLibrary()
            } while self.rereadRequested
            // No suspension between the check above and this line, so a request cannot slip between them.
            self.reading = nil
        }
        reading = task
        await task.value
    }

    private func readLibrary() async {
        guard let reader else { return }
        do {
            let model = try await reader.read()
            index = LibraryIndex(songs: model.songs, collections: model.collections, playlists: model.playlists)
            albumOrders = [:]
            libraryRevision += 1
            orderedSongs = model.songs
            playCounts = model.playCounts
            generation += 1
            phase = .loaded
        } catch is CancellationError {
            return
        } catch {
            phase = .failed(error.localizedDescription)
        }
    }

    /// Reads what a contract change touched: everything for a library change, the counts alone for a statistics change.
    func react(to change: ContractLibraryChange) async {
        switch change {
        case .statistics:
            if let counts = try? await reader?.readPlayCounts() { playCounts = counts }
        case .library, .tracks, .deleted, .playlist:
            await reload()
            if change == .library || change == .playlist { await playlistsDidChange?() }
        }
    }

    /// Subscribes to the contract's `library` topic and reads again on each change. A closed subscription is re-opened
    /// after a second, with a full read so nothing missed while it was closed stays hidden.
    func watchContractChanges(_ transport: ContractTransport) {
        contractWatch?.cancel()
        contractWatch = Task { [weak self] in
            while !Task.isCancelled {
                // The store going away ends the watch: without this the loop would keep subscribing and
                // sleeping for the rest of the process with nobody to read for. `self` is only bound
                // per step below, so a deallocation mid-stream is still noticed.
                guard self != nil else { return }
                guard let subscription = try? await transport.subscribe(topics: ["library"]) else {
                    try? await Task.sleep(for: .seconds(1))
                    continue
                }
                for await frame in subscription.frames {
                    guard let self else { return }
                    guard case .data(let data) = frame, let change = ContractLibraryChange.parse(data) else { continue }
                    await self.react(to: change)
                }
                // A cancelled watch stops here; it does not sleep and reload once more on its way out.
                guard !Task.isCancelled, let self else { return }
                try? await Task.sleep(for: .seconds(1))
                await self.reload()
            }
        }
    }

    /// The album's songs in Go's album order (`listAlbumTracks`); until it has been read, in the library's own order.
    func albumSongs(_ album: LibraryAlbum) -> [Song] {
        GoOrder.apply(albumOrders[album.key] ?? [], to: index.songs(for: album.songIds))
    }

    func loadAlbumOrder(_ album: LibraryAlbum) async {
        let mine = libraryRevision
        guard albumOrders[album.key] == nil, let first = album.songIds.first, let order,
              let ids = try? await order.albumTrackOrder(containingTrackID: first) else { return }
        guard mine == libraryRevision else { return }
        albumOrders[album.key] = ids
        generation += 1
    }

    func markFailed(_ message: String) { phase = .failed(message) }

    /// 「+ ライブラリを管理」: the folder is chosen in a dialog Go opens; it becomes the library's root and is scanned.
    func manageLibrary() async {
        _ = await writing(label: "スキャン中…", failure: "スキャンに失敗しました") { writer in
            _ = try await writer.chooseLibraryFolder()
            return nil
        }
    }

    /// Scans the library's current roots again.
    func rescan() async -> String? {
        await writing(label: "スキャン中…", failure: "スキャンに失敗しました") { writer in
            try await writer.rescanLibrary()
            return nil
        }
    }

    /// A folder typed in as a network path: granted the way a drop is, then scanned by its grant.
    func scanFolder(_ path: String) async -> String? {
        await writing(label: "スキャン中…", failure: "スキャンに失敗しました") { writer in
            let grants = try await writer.grantPaths([path])
            try await writer.scanFolders(grantIDs: grants.map(\.id))
            return nil
        }
    }

    /// Files and folders dropped on the window: audio files are imported as tracks and folders scanned, in one
    /// `grantDroppedFiles` call; lyrics files are granted in a second call and imported. Returns the message to show, if any.
    func importDropped(_ paths: [String]) async -> String? {
        let split = DroppedPaths.split(paths)
        var messages: [String] = []
        if !split.music.isEmpty, let message = await writing(label: "スキャン中…", failure: "スキャンに失敗しました", { writer in
            let grants = try await writer.grantPaths(split.music)
            let files = grants.filter { !$0.isDirectory }.map(\.id)
            let folders = grants.filter(\.isDirectory).map(\.id)
            if !files.isEmpty { try await writer.importTracks(grantIDs: files) }
            if !folders.isEmpty { try await writer.scanFolders(grantIDs: folders) }
            return nil
        }) { messages.append(message) }
        if !split.lyrics.isEmpty, let message = await writing(label: "取り込み中…", failure: "歌詞を取り込めませんでした", { writer in
            let grants = try await writer.grantPaths(split.lyrics)
            let skipped = try await writer.importLyrics(grantIDs: grants.map(\.id))
            return skipped == 0 ? "歌詞を取り込みました" : "歌詞を取り込みました（曲と対応しなかった \(skipped) 件は取り込めませんでした）"
        }) { messages.append(message) }
        return messages.isEmpty ? nil : messages.joined(separator: "\n")
    }

    /// Removes the tracks from the library; their files too when `deleteFiles`. The failure is thrown for the caller to show.
    func deleteTracks(ids: [String], deleteFiles: Bool) async throws {
        guard let writer else { return }
        try await writer.deleteTracks(ids: ids, deleteFiles: deleteFiles)
    }

    /// Runs one library write with the scan state on. Returns what to show: the failure, or a notice from the write.
    /// A cancelled write shows nothing.
    private func writing(label: String, failure: String, _ work: (any LibraryWriteBackend) async throws -> String?) async -> String? {
        guard let writer else { return nil }
        activeWrites += 1
        isScanning = true
        scanMessage = label
        defer {
            activeWrites -= 1
            isScanning = activeWrites > 0
        }
        do {
            let notice = try await work(writer)
            scanMessage = nil
            return notice
        } catch is CancellationError {
            scanMessage = nil
            return nil
        } catch {
            let message = "\(failure): \(error.localizedDescription)"
            scanMessage = message
            return message
        }
    }

    /// Legacy write channels still report their completion here. Each one re-reads the contract, which holds the library now.
    /// `load-library` is still sent by Go's `LoadLibrary`, which the UX Sync refresh and the start of a queue item call; it stays
    /// until those move to the contract. Album artwork no longer announces itself here (the change reloads the library itself).
    func handle(_ event: CoreEvent) async {
        switch event.name {
        case "load-library":
            await reload()
        default:
            break
        }
    }
}
