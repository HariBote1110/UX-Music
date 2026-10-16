import Foundation
import Observation

/// For You: the generated playlists of `GetSituationPlaylists`. Loaded when the page opens and kept as
/// that snapshot (some buckets are random), so a card's detail page shows what the card promised.
@MainActor
@Observable
final class SituationStore {
    private(set) var playlists: [SituationPlaylist] = []
    private(set) var isLoaded = false
    @ObservationIgnored private let client = CoreClient()
    @ObservationIgnored var errorReporter: (@MainActor (String) -> Void)?

    func playlist(forKey key: String) -> SituationPlaylist? { playlists.first { $0.key == key } }

    func reload() async {
        do {
            playlists = try await client.getSituationPlaylists()
            isLoaded = true
        } catch is CancellationError {
        } catch {
            errorReporter?("For You を読み込めませんでした: \(error.localizedDescription)")
        }
    }
}
