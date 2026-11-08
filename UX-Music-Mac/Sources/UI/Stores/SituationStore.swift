import Foundation
import Observation

/// For You: the cards of `listPlaylistRecommendations`, with their tracks. Loaded when the page opens and kept as
/// that snapshot (some buckets are random), so a card's detail page shows what the card promised.
@MainActor
@Observable
final class SituationStore {
    private(set) var playlists: [SituationPlaylist] = []
    private(set) var isLoaded = false
    /// Where the cards are read from; set once the core has started.
    @ObservationIgnored var backend: (any SituationBackend)?
    @ObservationIgnored var errorReporter: (@MainActor (String) -> Void)?

    func playlist(forKey key: String) -> SituationPlaylist? { playlists.first { $0.key == key } }

    func reload() async {
        guard let backend else { return }
        do {
            playlists = try await backend.playlists()
            isLoaded = true
        } catch is CancellationError {
        } catch {
            errorReporter?("For You を読み込めませんでした: \(error.localizedDescription)")
        }
    }
}
