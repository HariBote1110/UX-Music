import Foundation
import Observation

/// Mirrors the library as Go returns it (songs, albums/artists, playlists). Holds no ordering or
/// grouping logic of its own.
@MainActor
@Observable
final class LibraryStore {
    enum Phase: Equatable { case loading, loaded, failed(String) }

    private(set) var index = LibraryIndex.empty
    /// The songs in the order Go lists them (`listTracks`). Songs Go did not list follow in the library's own order.
    private(set) var orderedSongs: [Song] = []
    /// Bumped by every reload, so album pages know their order has to be read again.
    private(set) var generation = 0
    private(set) var phase = Phase.loading
    private(set) var isScanning = false
    private(set) var scanMessage: String?
    /// Play count per file path, from Go's `play-counts-updated` event.
    private(set) var playCounts: [String: Int] = [:]

    @ObservationIgnored private let client = CoreClient()
    /// Where Go's order comes from; set once the core has started.
    @ObservationIgnored var order: (any LibraryOrderAPI)?
    /// Go's order for each album (by the library's album key), read when the album page opens.
    @ObservationIgnored private var albumOrders: [String: [String]] = [:]

    func reload() async {
        do {
            async let songs = client.getLibrarySongs()
            async let collections = client.getLibraryCollections()
            async let playlists = client.getPlaylistSummaries()
            index = LibraryIndex(songs: try await songs, collections: try await collections, playlists: try await playlists)
            albumOrders = [:]
            let songOrder = (try? await order?.trackOrder()) ?? []
            orderedSongs = GoOrder.apply(songOrder, to: index.songs)
            generation += 1
            phase = .loaded
            try? await client.loadPlayCounts()
        } catch is CancellationError {
            return
        } catch {
            phase = .failed(error.localizedDescription)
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

    func reloadPlaylists() async {
        guard let playlists = try? await client.getPlaylistSummaries() else { return }
        index = LibraryIndex(songs: index.songs, collections: index.collections, playlists: playlists)
    }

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

    func handle(_ event: CoreEvent) async {
        switch event.name {
        case "scan-complete", "load-library", "songs-deleted", "album-order-saved", "artwork-changed", "song-metadata-changed":
            isScanning = false
            await reload()
        case "play-counts-updated":
            if let counts = event.playCounts() { playCounts = counts }
        case "playlists-updated":
            await reloadPlaylists()
        default:
            break
        }
    }
}
