import Foundation
import UXMAPIClient
import UXMAPITypes

// P4-K6-M7: For You through the contract. The cards and their order are Go's; each card's tracks come from its recommendation id.

protocol SituationBackend: Sendable {
    /// Every recommendation in Go's order, each with its tracks.
    func playlists() async throws -> [SituationPlaylist]
}

struct ContractSituationBackend: SituationBackend {
    private let client: Client

    init(transport: ContractTransport) { client = ContractClient.make(transport: transport) }

    func playlists() async throws -> [SituationPlaylist] {
        try await contractCall {
            var cards: [SituationPlaylist] = []
            for recommendation in try await allRecommendations() {
                let trackIDs = try await allTrackIDs(recommendationID: recommendation.id)
                cards.append(SituationPlaylist(key: recommendation.id, title: recommendation.title,
                                               description: recommendation.description.flatMap { $0.isEmpty ? nil : $0 },
                                               songIDs: trackIDs, revision: recommendation.selectionVersion))
            }
            return cards
        }
    }

    private func allRecommendations() async throws -> [Components.Schemas.PlaylistRecommendation] {
        var items: [Components.Schemas.PlaylistRecommendation] = []
        var cursor: String?
        var seenCursors: Set<String> = []
        while true {
            let page = try await client.listPlaylistRecommendations(.init(query: .init(cursor: cursor, limit: 200))).ok.body.json.result
            items += page.items
            // A cursor that is empty or already seen can never advance the scan; treating it as the end
            // keeps a misbehaving page from looping forever.
            guard let next = page.nextCursor, !next.isEmpty, seenCursors.insert(next).inserted else { break }
            cursor = next
        }
        return items
    }

    private func allTrackIDs(recommendationID: String) async throws -> [String] {
        var ids: [String] = []
        var cursor: String?
        var seenCursors: Set<String> = []
        while true {
            let page = try await client.listPlaylistRecommendationTracks(.init(path: .init(id: recommendationID),
                                                                              query: .init(cursor: cursor, limit: 200))).ok.body.json.result
            ids += page.items.map(\.id)
            guard let next = page.nextCursor, !next.isEmpty, seenCursors.insert(next).inserted else { break }
            cursor = next
        }
        return ids
    }
}
