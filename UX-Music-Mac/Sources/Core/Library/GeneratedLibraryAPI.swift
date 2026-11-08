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
                // The key is the playlist's id: titles are not unique, and the caller holds the id it showed.
                let playlist = try await client.getPlaylist(.init(path: .init(id: ref.key))).ok.body.json.result
                return PlaybackCollection(kind: .playlist, id: playlist.id, revision: playlist.revision)
            }
        }
    }

    private func albumID(ofTrack trackID: String) async throws -> String? {
        try await client.getTrack(.init(path: .init(id: trackID))).ok.body.json.result.albumId
    }

    private func call<Value>(_ work: () async throws -> Value) async throws -> Value {
        try await contractCall(work)
    }
}

/// Unwraps the generated client's `ClientError` so callers see `ContractError` / `ContractFailure`.
private func contractCall<Value>(_ work: () async throws -> Value) async throws -> Value {
    do {
        return try await work()
    } catch {
        if let failure = ContractError.failure(in: error) { throw ContractError.failure(failure) }
        if ContractError.isCancellation(error) { throw CancellationError() }
        if let client = error as? ClientError { throw client.underlyingError }
        throw error
    }
}

// MARK: - Library read model (P4-K6-M1)

/// One page of a contract list: its items and the cursor of the next page, if any.
struct ContractLibraryPage<Item: Sendable>: Sendable {
    let items: [Item]
    let nextCursor: String?
}

/// The contract's library lists, page by page. `ContractLibraryReader` pages through them to the end.
protocol ContractLibraryBackend: Sendable {
    func trackPage(cursor: String?) async throws -> ContractLibraryPage<Components.Schemas.Track>
    func albumPage(cursor: String?) async throws -> ContractLibraryPage<Components.Schemas.Album>
    func artistPage(cursor: String?) async throws -> ContractLibraryPage<Components.Schemas.Artist>
    func playlistPage(cursor: String?) async throws -> ContractLibraryPage<Components.Schemas.Playlist>
    func playlistEntryPage(playlistID: String, cursor: String?) async throws -> ContractLibraryPage<Components.Schemas.PlaylistEntry>
}

/// The library as the Mac shows it, built from the contract. Every order is Go's; every link is an id.
struct LibraryReadModel: Sendable {
    let songs: [Song]
    let collections: LibraryCollections
    let playlists: [PlaylistSummary]
    /// Play count by track id.
    let playCounts: [String: Int]
}

/// What `LibraryStore` reads. A fake stands in for it in tests.
protocol LibraryReadSource: Sendable {
    func read() async throws -> LibraryReadModel
    func readPlayCounts() async throws -> [String: Int]
}

struct ContractLibraryReader: LibraryReadSource {
    let backend: any ContractLibraryBackend

    func read() async throws -> LibraryReadModel {
        let tracks = try await allPages { try await backend.trackPage(cursor: $0) }
        let albums = try await allPages { try await backend.albumPage(cursor: $0) }
        let artists = try await allPages { try await backend.artistPage(cursor: $0) }
        let playlists = try await allPages { try await backend.playlistPage(cursor: $0) }
        var entries: [String: [Components.Schemas.PlaylistEntry]] = [:]
        for playlist in playlists {
            entries[playlist.id] = try await allPages { try await backend.playlistEntryPage(playlistID: playlist.id, cursor: $0) }
        }
        return ContractLibraryMapping.readModel(tracks: tracks, albums: albums, artists: artists, playlists: playlists, entries: entries)
    }

    func readPlayCounts() async throws -> [String: Int] {
        ContractLibraryMapping.playCounts(of: try await allPages { try await backend.trackPage(cursor: $0) })
    }

    private func allPages<Item: Sendable>(_ page: (String?) async throws -> ContractLibraryPage<Item>) async throws -> [Item] {
        var items: [Item] = []
        var cursor: String?
        repeat {
            let current = try await page(cursor)
            items += current.items
            cursor = current.nextCursor
        } while cursor != nil
        return items
    }
}

/// The generated client behind `ContractLibraryBackend`.
struct GeneratedLibraryBackend: ContractLibraryBackend {
    let client: Client

    init(transport: ContractTransport) { client = ContractClient.make(transport: transport) }

    func trackPage(cursor: String?) async throws -> ContractLibraryPage<Components.Schemas.Track> {
        try await contractCall {
            let page = try await client.listTracks(.init(query: .init(cursor: cursor, limit: 200))).ok.body.json.result
            return ContractLibraryPage(items: page.items, nextCursor: page.nextCursor)
        }
    }

    func albumPage(cursor: String?) async throws -> ContractLibraryPage<Components.Schemas.Album> {
        try await contractCall {
            let page = try await client.listAlbums(.init(query: .init(cursor: cursor, limit: 200))).ok.body.json.result
            return ContractLibraryPage(items: page.items, nextCursor: page.nextCursor)
        }
    }

    func artistPage(cursor: String?) async throws -> ContractLibraryPage<Components.Schemas.Artist> {
        try await contractCall {
            let page = try await client.listArtists(.init(query: .init(cursor: cursor, limit: 200))).ok.body.json.result
            return ContractLibraryPage(items: page.items, nextCursor: page.nextCursor)
        }
    }

    func playlistPage(cursor: String?) async throws -> ContractLibraryPage<Components.Schemas.Playlist> {
        try await contractCall {
            let page = try await client.listPlaylists(.init(query: .init(cursor: cursor, limit: 200))).ok.body.json.result
            return ContractLibraryPage(items: page.items, nextCursor: page.nextCursor)
        }
    }

    func playlistEntryPage(playlistID: String, cursor: String?) async throws -> ContractLibraryPage<Components.Schemas.PlaylistEntry> {
        try await contractCall {
            let page = try await client.listPlaylistEntries(.init(path: .init(id: playlistID), query: .init(cursor: cursor, limit: 200))).ok.body.json.result
            return ContractLibraryPage(items: page.items, nextCursor: page.nextCursor)
        }
    }
}

/// Builds the Mac's library models from the contract's lists. Ids are the keys; nothing is matched by name or title.
enum ContractLibraryMapping {
    static func readModel(tracks: [Components.Schemas.Track], albums: [Components.Schemas.Album], artists: [Components.Schemas.Artist],
                          playlists: [Components.Schemas.Playlist], entries: [String: [Components.Schemas.PlaylistEntry]]) -> LibraryReadModel {
        let albumTitles = Dictionary(albums.map { ($0.id, $0.title) }, uniquingKeysWith: { first, _ in first })
        var tracksByArtist: [String: [String]] = [:]
        for track in tracks {
            for credit in track.artists where tracksByArtist[credit.artistId]?.last != track.id {
                tracksByArtist[credit.artistId, default: []].append(track.id)
            }
        }
        let albumKeysByArtist = albums.reduce(into: [String: [String]]()) { result, album in
            for credit in album.artists where result[credit.artistId]?.last != album.id { result[credit.artistId, default: []].append(album.id) }
        }
        let libraryAlbums = albums.map { album in
            LibraryAlbum(key: album.id, title: album.title, artist: names(album.artists), artworkId: album.artworkId ?? "", songIds: album.trackOrder)
        }
        let libraryArtists = artists.map { artist in
            LibraryArtist(name: artist.name, artworkId: "", songIds: tracksByArtist[artist.id] ?? [], albumKeys: albumKeysByArtist[artist.id] ?? [])
        }
        let summaries = playlists.map { playlist in
            PlaylistSummary(id: playlist.id, revision: playlist.revision, name: playlist.title,
                            songIds: (entries[playlist.id] ?? []).map(\.trackId), pathsNotInLibrary: nil)
        }
        return LibraryReadModel(songs: tracks.map { song($0, albumTitles: albumTitles) },
                                collections: LibraryCollections(albums: libraryAlbums, artists: libraryArtists),
                                playlists: summaries,
                                playCounts: playCounts(of: tracks))
    }

    static func playCounts(of tracks: [Components.Schemas.Track]) -> [String: Int] {
        Dictionary(tracks.compactMap { track in Int(track.statistics.playCount).map { (track.id, $0) } }, uniquingKeysWith: { first, _ in first })
    }

    private static func song(_ track: Components.Schemas.Track, albumTitles: [String: String]) -> Song {
        let metadata = track.metadata
        let technical = metadata.originalTechnicalMetadata
        var sourceType = Song.SourceType.local
        if case .youtube = track.source { sourceType = .youtube }
        let remote = track.availability.state.rawValue == "remote"
        return Song(id: track.id, path: nil, title: track.title,
                    artist: metadata.artistText.isEmpty ? names(track.artists) : metadata.artistText,
                    album: track.albumId.flatMap { albumTitles[$0] },
                    albumArtist: metadata.albumArtistText, year: metadata.releaseDate?.year, genre: metadata.genreText,
                    duration: track.durationSeconds, trackNumber: metadata.trackNumber, discNumber: metadata.discNumber,
                    fileSize: Int(technical.byteSize ?? ""), fileType: technical.format.rawValue.uppercased(),
                    sampleRate: technical.sampleRateHz, bitDepth: technical.bitDepth, artworkId: track.artworkId,
                    sourceType: sourceType, sourceURL: nil, hasLocalAudio: track.availability.localAudio,
                    customOrder: nil, isHiRes: nil,
                    syncAvailability: remote ? "remote" : "local",
                    syncSourceDeviceId: track.availability.remoteDeviceIds.first)
    }

    private static func names(_ credits: [Components.Schemas.ArtistCredit]) -> String {
        credits.map(\.name).joined(separator: ", ")
    }
}

/// The contract's `library.*` events, as the library reads them.
enum ContractLibraryChange: Equatable, Sendable {
    /// The library changed as a whole (a scan, a conversion): read everything again.
    case library
    case tracks
    case deleted
    case playlist
    /// Only play counts moved: read the counts alone.
    case statistics

    static func parse(_ data: Data) -> ContractLibraryChange? {
        guard let envelope = try? JSONDecoder().decode(Envelope.self, from: data), let kind = envelope.payload?.kind else { return nil }
        switch kind {
        case "library.changed": return .library
        case "library.tracksChanged": return .tracks
        case "library.tracksDeleted": return .deleted
        case "library.playlistChanged": return .playlist
        case "library.statisticsChanged": return .statistics
        default: return nil
        }
    }

    private struct Envelope: Decodable { let payload: Payload? }
    private struct Payload: Decodable { let kind: String }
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
