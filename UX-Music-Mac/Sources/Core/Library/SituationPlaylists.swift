import Foundation

/// A card of the For You page: one recommendation of Go's `listPlaylistRecommendations`, with its tracks.
/// The title and description are Go's; `revision` is the selection version the card showed, so playing it plays the same selection.
struct SituationPlaylist: Equatable, Sendable, Identifiable {
    let key: String
    let title: String
    let description: String?
    let songIDs: [String]
    let revision: String
    var id: String { key }
}
