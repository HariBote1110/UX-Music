import Foundation

/// A card of the For You page: one generated playlist from Go's `GetSituationPlaylists`.
struct SituationPlaylist: Equatable, Sendable, Identifiable {
    let key: String
    let title: String
    let description: String?
    let songIDs: [String]
    var id: String { key }
}

enum SituationPlaylists {
    /// Go answers with an object keyed by bucket (`recently_added`, `most_played`, …).
    static func parse(_ data: Data) -> [SituationPlaylist] { [] }
}
