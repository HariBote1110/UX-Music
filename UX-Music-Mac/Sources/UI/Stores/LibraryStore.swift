import Foundation
import Observation

/// Mirrors the library as Go returns it (songs, albums/artists, playlists). Holds no ordering or
/// grouping logic of its own.
@MainActor
@Observable
final class LibraryStore {
    enum Phase: Equatable { case loading, loaded, failed(String) }

    private(set) var index = LibraryIndex.empty
    private(set) var phase = Phase.loading
    private(set) var isScanning = false
    private(set) var scanMessage: String?
    /// Play count per file path, from Go's `play-counts-updated` event.
    private(set) var playCounts: [String: Int] = [:]

    @ObservationIgnored private let client = CoreClient()

    func reload() async {
        do {
            async let songs = client.getLibrarySongs()
            async let collections = client.getLibraryCollections()
            async let playlists = client.getPlaylistSummaries()
            index = LibraryIndex(songs: try await songs, collections: try await collections, playlists: try await playlists)
            phase = .loaded
            try? await client.loadPlayCounts()
        } catch is CancellationError {
            return
        } catch {
            phase = .failed(error.localizedDescription)
        }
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
            isScanning = true
            scanMessage = "スキャン中…"
            _ = try await client.scanLibrary([path])
            scanMessage = nil
        } catch {
            scanMessage = "スキャンに失敗しました: \(error.localizedDescription)"
        }
        isScanning = false
    }

    func handle(_ event: CoreEvent) async {
        switch event.name {
        case "scan-complete", "load-library":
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
