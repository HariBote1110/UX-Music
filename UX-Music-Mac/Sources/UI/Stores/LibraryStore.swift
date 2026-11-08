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

    @ObservationIgnored private let client = CoreClient()
    /// Where the library is read from; set once the core has started.
    @ObservationIgnored var reader: (any LibraryReadSource)?
    /// Where Go's album order comes from; set once the core has started.
    @ObservationIgnored var order: (any LibraryOrderAPI)?
    /// Go's order for each album (by the library's album key), read when the album page opens.
    @ObservationIgnored private var albumOrders: [String: [String]] = [:]
    @ObservationIgnored private var contractWatch: Task<Void, Never>?

    func reload() async {
        guard let reader else { return }
        do {
            let model = try await reader.read()
            index = LibraryIndex(songs: model.songs, collections: model.collections, playlists: model.playlists)
            albumOrders = [:]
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
        }
    }

    /// Subscribes to the contract's `library` topic and reads again on each change. A closed subscription is re-opened
    /// after a second, with a full read so nothing missed while it was closed stays hidden.
    func watchContractChanges(_ transport: ContractTransport) {
        contractWatch?.cancel()
        contractWatch = Task { [weak self] in
            while !Task.isCancelled {
                guard let subscription = try? await transport.subscribe(topics: ["library"]) else {
                    try? await Task.sleep(for: .seconds(1))
                    continue
                }
                for await frame in subscription.frames {
                    guard case .data(let data) = frame, let change = ContractLibraryChange.parse(data) else { continue }
                    await self?.react(to: change)
                }
                try? await Task.sleep(for: .seconds(1))
                await self?.reload()
            }
        }
    }

    /// The album's songs in Go's album order (`listAlbumTracks`); until it has been read, in the library's own order.
    func albumSongs(_ album: LibraryAlbum) -> [Song] {
        GoOrder.apply(albumOrders[album.key] ?? [], to: index.songs(for: album.songIds))
    }

    func loadAlbumOrder(_ album: LibraryAlbum) async {
        guard albumOrders[album.key] == nil, let first = album.songIds.first, let order,
              let ids = try? await order.albumTrackOrder(containingTrackID: first) else { return }
        albumOrders[album.key] = ids
        generation += 1
    }

    func markFailed(_ message: String) { phase = .failed(message) }

    /// 「+ ライブラリを管理」: Go shows the folder dialog through the bridge, then scans the chosen
    /// folder. The library is refreshed when Go emits `scan-complete`.
    func manageLibrary() async {
        guard !isScanning else { return }
        do {
            let path = try await client.setLibraryPath()
            guard !path.isEmpty else { return }
            _ = await scan([path])
        } catch {
            scanMessage = "スキャンに失敗しました: \(error.localizedDescription)"
        }
    }

    /// Scans files or folders (also what a drop on the window does). Returns the failure message, if any.
    func scan(_ paths: [String]) async -> String? {
        guard !isScanning else { return nil }
        isScanning = true
        scanMessage = "スキャン中…"
        defer { isScanning = false }
        do {
            _ = try await client.scanLibrary(paths)
            scanMessage = nil
            return nil
        } catch {
            let message = "スキャンに失敗しました: \(error.localizedDescription)"
            scanMessage = message
            return message
        }
    }

    /// Legacy write channels still report their completion here. Each one re-reads the contract, which holds the library now.
    func handle(_ event: CoreEvent) async {
        switch event.name {
        case "scan-complete":
            isScanning = false
            await reload()
        case "load-library", "songs-deleted", "album-order-saved", "artwork-changed", "song-metadata-changed", "playlists-updated":
            await reload()
        default:
            break
        }
    }
}
