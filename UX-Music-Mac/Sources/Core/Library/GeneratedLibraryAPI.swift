import Foundation
import OpenAPIRuntime
import UXMAPIClient
import UXMAPITypes

/// What Go says about the order of the library. The Mac shows lists in this order and sorts nothing itself.
protocol LibraryOrderAPI: Sendable {
    /// Every track id of `listTracks`, in Go's order.
    func trackOrder() async throws -> [String]
    /// The track ids of the album `trackID` belongs to (`listAlbumTracks`), in the album's order; empty when it has no album.
    func albumTrackOrder(containingTrackID trackID: String) async throws -> [String]
}

/// Library lookups over the generated client and the in-process transport.
struct GeneratedLibraryAPI: LibraryOrderAPI, CollectionResolving {
    let client: Client

    init(transport: ContractTransport) { client = ContractClient.make(transport: transport) }

    // The song list's order is `listTracks`; nothing is sorted or grouped in Swift.
    func trackOrder() async throws -> [String] {
        try await call {
            var ids: [String] = []
            var cursor: String?
            repeat {
                let page = try await client.listTracks(.init(query: .init(cursor: cursor, limit: 200))).ok.body.json.result
                ids += page.items.map(\.id)
                cursor = page.nextCursor
            } while cursor != nil
            return ids
        }
    }

    // An album's order is `listAlbumTracks` (custom order, disc and track number are Go's).
    func albumTrackOrder(containingTrackID trackID: String) async throws -> [String] {
        try await call {
            guard let albumID = try await albumID(ofTrack: trackID) else { return [] }
            var ids: [String] = []
            var cursor: String?
            repeat {
                let page = try await client.listAlbumTracks(.init(path: .init(id: albumID), query: .init(cursor: cursor, limit: 200))).ok.body.json.result
                ids += page.items.map(\.id)
                cursor = page.nextCursor
            } while cursor != nil
            return ids
        }
    }

    func collection(for ref: CollectionRef, firstTrackID: String?) async throws -> PlaybackCollection? {
        try await call {
            switch ref.kind {
            case .album:
                guard let firstTrackID, let albumID = try await albumID(ofTrack: firstTrackID) else { return nil }
                let album = try await client.getAlbum(.init(path: .init(id: albumID))).ok.body.json.result
                return PlaybackCollection(kind: .album, id: album.id, revision: album.revision)
            case .playlist:
                var cursor: String?
                repeat {
                    let page = try await client.listPlaylists(.init(query: .init(cursor: cursor, limit: 200))).ok.body.json.result
                    if let match = page.items.first(where: { $0.title == ref.key }) {
                        return PlaybackCollection(kind: .playlist, id: match.id, revision: match.revision)
                    }
                    cursor = page.nextCursor
                } while cursor != nil
                return nil
            }
        }
    }

    private func albumID(ofTrack trackID: String) async throws -> String? {
        try await client.getTrack(.init(path: .init(id: trackID))).ok.body.json.result.albumId
    }

    /// Unwraps the generated client's `ClientError` so callers see `ContractError` / `ContractFailure`.
    private func call<Value>(_ work: () async throws -> Value) async throws -> Value {
        do {
            return try await work()
        } catch {
            if let failure = ContractError.failure(in: error) { throw ContractError.failure(failure) }
            if ContractError.isCancellation(error) { throw CancellationError() }
            if let client = error as? ClientError { throw client.underlyingError }
            throw error
        }
    }
}

/// The song list in Go's order. Songs Go did not return keep their own order after the ones it did.
enum GoOrder {
    static func apply(_ order: [String], to songs: [Song]) -> [Song] {
        guard !order.isEmpty else { return songs }
        let byID = Dictionary(songs.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        var placed = Set<String>()
        var result: [Song] = []
        result.reserveCapacity(songs.count)
        for id in order where !placed.contains(id) {
            guard let song = byID[id] else { continue }
            placed.insert(id)
            result.append(song)
        }
        for song in songs where !placed.contains(song.id) {
            placed.insert(song.id)
            result.append(song)
        }
        return result
    }
}
