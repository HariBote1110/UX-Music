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
func contractCall<Value>(_ work: () async throws -> Value) async throws -> Value {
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

    /// Restarts a list from its first page when a cursor expires (the library changed between pages), up to this many times.
    private static let maxCursorRestarts = 3

    /// Reads one whole list. A page that fails with `cursor_expired` restarts that list from its first page; no pages of
    /// two attempts are mixed. Any other failure, or one after the last restart, is thrown as it is.
    private func allPages<Item: Sendable>(_ page: (String?) async throws -> ContractLibraryPage<Item>) async throws -> [Item] {
        var restarts = 0
        while true {
            do {
                return try await readPages(page)
            } catch let error where restarts < Self.maxCursorRestarts && ContractError.failure(in: error)?.code == "cursor_expired" {
                restarts += 1
            }
        }
    }

    private func readPages<Item: Sendable>(_ page: (String?) async throws -> ContractLibraryPage<Item>) async throws -> [Item] {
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

    // The song list is Go's album order (`sort: "album"`): albums grouped, each in its own track order.
    func trackPage(cursor: String?) async throws -> ContractLibraryPage<Components.Schemas.Track> {
        try await contractCall {
            let page = try await client.listTracks(.init(query: .init(cursor: cursor, limit: 200, sort: "album"))).ok.body.json.result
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

// MARK: - Library writes (P4-K6-M3a)

/// A grant Go made for a file or folder the user chose or dropped.
struct LibraryGrant: Equatable, Sendable {
    let id: String
    let isDirectory: Bool
}

/// The library's write operations through the contract. Each one is a call into Go; a job Go starts is waited for,
/// and a job that failed throws its error. `ContractLibraryWriter` is the app's; tests stand in for it.
protocol LibraryWriteBackend: Sendable {
    /// `selectLocalFiles` (a folder for the library), then `setLibraryRoots` with it as the only root, then `scanLibrary`.
    /// Returns false when the user cancelled the dialog.
    func chooseLibraryFolder() async throws -> Bool
    /// `getLibraryRoots`, then `scanLibrary` over those roots.
    func rescanLibrary() async throws
    /// `grantDroppedFiles` for the paths. Go validates them all or none.
    func grantPaths(_ paths: [String]) async throws -> [LibraryGrant]
    /// `scanLibrary` over folder grants.
    func scanFolders(grantIDs: [String]) async throws
    /// `importLocalFiles` (purpose track) over file grants.
    func importTracks(grantIDs: [String]) async throws
    /// `importLyrics` over lyrics file grants. Returns how many files matched no track (the skipped items).
    func importLyrics(grantIDs: [String]) async throws -> Int
    /// `deleteTracks` with the library's current revision. Removes the tracks from the library, and their files too when `deleteFiles`.
    func deleteTracks(ids: [String], deleteFiles: Bool) async throws
}

struct ContractLibraryWriter: LibraryWriteBackend {
    private let client: Client
    private let transport: ContractTransport
    private let waiter: ContractJobWaiter

    init(transport: ContractTransport) {
        self.transport = transport
        client = ContractClient.make(transport: transport)
        waiter = ContractJobWaiter(client: client, transport: transport)
    }

    func chooseLibraryFolder() async throws -> Bool {
        try await call {
            let request = Components.Schemas.FileSelectionRequest(kind: .folder, purpose: .libraryRoot, filters: nil, timeoutMilliseconds: nil)
            let selection = try await client.selectLocalFiles(.init(body: .json(request))).ok.body.json.result
            let grantIDs = selection.grants.map(\.grantId)
            guard !grantIDs.isEmpty else { return false }
            // The chosen folder replaces the roots: the library has one library path, as the legacy app did.
            let current = try await client.getLibraryRoots(.init()).ok.body.json.result
            let roots = try await client.setLibraryRoots(.init(body: .json(
                Components.Schemas.LibraryRootsSet(expectedRevision: current.revision, grantIds: grantIDs)))).ok.body.json.result
            try await scan(Components.Schemas.ScanRequest(rootIds: roots.roots.map(\.rootId), grantIds: nil))
            return true
        }
    }

    func rescanLibrary() async throws {
        try await call {
            let roots = try await client.getLibraryRoots(.init()).ok.body.json.result
            try await scan(Components.Schemas.ScanRequest(rootIds: roots.roots.map(\.rootId), grantIds: nil))
        }
    }

    func grantPaths(_ paths: [String]) async throws -> [LibraryGrant] {
        try await call {
            let selection = try await client.grantDroppedFiles(.init(body: .json(Components.Schemas.DroppedFiles(paths: paths)))).ok.body.json.result
            return selection.grants.map { LibraryGrant(id: $0.grantId, isDirectory: $0.kind.rawValue == "directory") }
        }
    }

    func scanFolders(grantIDs: [String]) async throws {
        try await call { try await scan(Components.Schemas.ScanRequest(rootIds: nil, grantIds: grantIDs)) }
    }

    func importTracks(grantIDs: [String]) async throws {
        try await call {
            let body = Components.Schemas.LocalFileImport(grantIds: grantIDs, purpose: .track)
            let job = try await client.importLocalFiles(.init(body: .json(body))).accepted.body.json.result
            _ = try await finish(job.jobId)
        }
    }

    func importLyrics(grantIDs: [String]) async throws -> Int {
        try await call {
            // Lyrics are matched to tracks by Go from the file names; no explicit mappings are sent.
            let body = Components.Schemas.LyricsImport(mappings: [], grantIds: grantIDs)
            let job = try await client.importLyrics(.init(body: .json(body))).accepted.body.json.result
            _ = try await finish(job.jobId)
            return try await skippedItemCount(jobID: job.jobId)
        }
    }

    func deleteTracks(ids: [String], deleteFiles: Bool) async throws {
        try await call {
            let page = try await client.listTracks(.init(query: .init(cursor: nil, limit: 1))).ok.body.json.result
            let body = Components.Schemas.TrackDeletion(trackIds: ids,
                                                        mode: deleteFiles ? .trashLocalFile : .removeMembership,
                                                        expectedRevision: page.revision)
            let job = try await client.deleteTracks(.init(body: .json(body))).accepted.body.json.result
            _ = try await finish(job.jobId)
        }
    }

    // MARK: Jobs

    private func scan(_ request: Components.Schemas.ScanRequest) async throws {
        let job = try await client.scanLibrary(.init(body: .json(request))).accepted.body.json.result
        _ = try await finish(job.jobId)
    }

    /// A job that failed, was cancelled or was interrupted throws its error.
    private func finish(_ id: String) async throws -> Components.Schemas.Job {
        try Self.outcome(try await waiter.wait(id))
    }

    private static func outcome(_ job: Components.Schemas.Job) throws -> Components.Schemas.Job {
        guard ["failed", "cancelled", "interrupted"].contains(job.status.rawValue) else { return job }
        throw ContractFailure(code: job.error?.code.rawValue ?? job.status.rawValue,
                              message: job.error?.message ?? "処理に失敗しました",
                              retryable: job.error?.retryable ?? false)
    }

    private func skippedItemCount(jobID: String) async throws -> Int {
        var skipped = 0
        var cursor: String?
        repeat {
            let page = try await client.listJobItems(.init(path: .init(id: jobID), query: .init(cursor: cursor, limit: 200))).ok.body.json.result
            skipped += page.items.filter { $0.status.rawValue == "skipped" }.count
            cursor = page.nextCursor
        } while cursor != nil
        return skipped
    }

    private func call<Value>(_ work: () async throws -> Value) async throws -> Value {
        try await contractCall(work)
    }
}

// MARK: - Playlists, album order and default shuffle (P4-K6-M3b)

/// The playlist, album-order and default-shuffle writes through the contract. Each one is a call into Go. A stale revision is
/// read again once where the user's intent still holds (rename, add, delete); album order and shuffle show the error instead.
protocol LibraryCollectionBackend: Sendable {
    func createPlaylist(title: String) async throws
    func renamePlaylist(_ playlist: PlaylistSummary, to title: String) async throws
    func deletePlaylist(_ playlist: PlaylistSummary) async throws
    /// Adds the tracks as inline ids. Returns how many entries the playlist gained.
    func addTracks(_ trackIDs: [String], to playlist: PlaylistSummary) async throws -> Int
    /// Adds the album as a collection. Returns how many entries the playlist gained.
    func addAlbum(_ albumID: String, to playlist: PlaylistSummary) async throws -> Int
    /// Sets the album's track order with the album's current revision.
    func setAlbumTrackOrder(albumID: String, trackIDs: [String]) async throws
    /// Every collection's default shuffle, by collection id. `inherit` is `.unset`.
    func shufflePreferences() async throws -> [String: ShufflePreference]
    /// Sets one collection's default shuffle. `.unset` is sent as `inherit`.
    func setShufflePreference(_ preference: ShufflePreference, collectionID: String) async throws
    /// Changes the album's artwork: `selectLocalFiles` (artwork), `importLocalFiles`, then `setAlbumArtwork` with the album's
    /// revision. Returns the new artwork id, or nil when the user cancelled the choice.
    func changeAlbumArtwork(albumID: String) async throws -> String?
}

extension ContractLibraryWriter: LibraryCollectionBackend {
    func createPlaylist(title: String) async throws {
        try await call {
            _ = try await client.createPlaylist(.init(body: .json(Components.Schemas.PlaylistCreate(title: title)))).ok.body.json.result
        }
    }

    func renamePlaylist(_ playlist: PlaylistSummary, to title: String) async throws {
        try await call {
            try await retryingOnce(playlistID: playlist.id, revision: try await knownRevision(playlist)) { revision in
                let patch = Components.Schemas.PlaylistPatch(expectedRevision: revision, title: .set(.init(kind: .set, value: title)))
                _ = try await client.updatePlaylist(.init(path: .init(id: playlist.id), body: .json(patch))).ok.body.json.result
            }
        }
    }

    func deletePlaylist(_ playlist: PlaylistSummary) async throws {
        try await call {
            try await retryingOnce(playlistID: playlist.id, revision: try await knownRevision(playlist)) { revision in
                let body = Components.Schemas.PlaylistDelete(expectedRevision: revision)
                _ = try await client.deletePlaylist(.init(path: .init(id: playlist.id), body: .json(body))).ok.body.json.result
            }
        }
    }

    func addTracks(_ trackIDs: [String], to playlist: PlaylistSummary) async throws -> Int {
        try await call {
            try await addEntries(to: playlist, source: .inlineTrackIds(.init(kind: .inlineTrackIds, trackIds: trackIDs)))
        }
    }

    func addAlbum(_ albumID: String, to playlist: PlaylistSummary) async throws -> Int {
        try await call {
            let album = try await client.getAlbum(.init(path: .init(id: albumID))).ok.body.json.result
            return try await addEntries(to: playlist, source: .album(.init(kind: .album, id: albumID, revision: album.revision)))
        }
    }

    func setAlbumTrackOrder(albumID: String, trackIDs: [String]) async throws {
        try await call {
            let album = try await client.getAlbum(.init(path: .init(id: albumID))).ok.body.json.result
            let body = Components.Schemas.AlbumTrackOrderSet(expectedRevision: album.revision, trackIds: trackIDs)
            _ = try await client.setAlbumTrackOrder(.init(path: .init(id: albumID), body: .json(body))).ok.body.json.result
        }
    }

    func changeAlbumArtwork(albumID: String) async throws -> String? {
        try await call {
            let request = Components.Schemas.FileSelectionRequest(kind: .file, purpose: .artwork, filters: ContractArtwork.imageFilters, timeoutMilliseconds: nil)
            let selection = try await client.selectLocalFiles(.init(body: .json(request))).ok.body.json.result
            guard let grant = selection.grants.first else { return nil }
            let artworkID = try await waiter.importArtwork(grantID: grant.grantId)
            try await setAlbumArtwork(albumID: albumID, artworkID: artworkID)
            return artworkID
        }
    }

    func shufflePreferences() async throws -> [String: ShufflePreference] {
        try await call {
            let current = try await collectionPreferences()
            return Dictionary(current.items.map { ($0.collectionId, ShufflePreference(contractValue: $0.shuffle.rawValue)) },
                              uniquingKeysWith: { first, _ in first })
        }
    }

    func setShufflePreference(_ preference: ShufflePreference, collectionID: String) async throws {
        try await call {
            // The item's own revision when it has a preference, otherwise the page's revision.
            let current = try await collectionPreferences()
            let revision = current.items.first { $0.collectionId == collectionID }?.revision ?? current.revision
            let shuffle = Components.Schemas.CollectionPreferenceSet.shufflePayload(rawValue: preference.contractValue) ?? .inherit
            let body = Components.Schemas.CollectionPreferenceSet(collectionId: collectionID, shuffle: shuffle, expectedRevision: revision)
            _ = try await client.setCollectionPreferences(.init(body: .json(body))).ok.body.json.result
        }
    }

    // MARK: Helpers

    /// The playlist's revision as the list showed it, or read from the contract when the list had none.
    private func knownRevision(_ playlist: PlaylistSummary) async throws -> String {
        if let revision = playlist.revision { return revision }
        return try await client.getPlaylist(.init(path: .init(id: playlist.id))).ok.body.json.result.revision
    }

    /// Runs `write` with the playlist's revision. On a revision conflict the playlist is read once and `write` runs again with the
    /// fresh revision; a second conflict is thrown.
    private func retryingOnce(playlistID: String, revision: String, _ write: (String) async throws -> Void) async throws {
        do {
            try await write(revision)
        } catch let error where ContractError.failure(in: error)?.isRevisionConflict == true {
            let fresh = try await client.getPlaylist(.init(path: .init(id: playlistID))).ok.body.json.result
            try await write(fresh.revision)
        }
    }

    /// Sets the album's artwork with its current revision. A revision conflict reads the album once and sets it again.
    private func setAlbumArtwork(albumID: String, artworkID: String) async throws {
        let revision = try await client.getAlbum(.init(path: .init(id: albumID))).ok.body.json.result.revision
        do {
            try await sendAlbumArtwork(albumID: albumID, revision: revision, artworkID: artworkID)
        } catch let error where ContractError.failure(in: error)?.isRevisionConflict == true {
            let fresh = try await client.getAlbum(.init(path: .init(id: albumID))).ok.body.json.result.revision
            try await sendAlbumArtwork(albumID: albumID, revision: fresh, artworkID: artworkID)
        }
    }

    private func sendAlbumArtwork(albumID: String, revision: String, artworkID: String) async throws {
        let body = Components.Schemas.ArtworkAssignment(expectedRevision: revision, artworkId: .set(.init(kind: .set, value: artworkID)))
        let job = try await client.setAlbumArtwork(.init(path: .init(id: albumID), body: .json(body))).accepted.body.json.result
        _ = try await waiter.finish(job)
    }

    /// Adds `source` to the playlist and returns how many entries it gained. The count is the entry count before and after the
    /// add, both from the contract's playlist. A revision conflict reads the playlist once and adds again.
    private func addEntries(to playlist: PlaylistSummary, source: Components.Schemas.QueueSource) async throws -> Int {
        let before = try await client.getPlaylist(.init(path: .init(id: playlist.id))).ok.body.json.result.entryCount
        do {
            return try await postEntries(playlistID: playlist.id, revision: try await knownRevision(playlist), source: source, entryCountBefore: before)
        } catch let error where ContractError.failure(in: error)?.isRevisionConflict == true {
            let fresh = try await client.getPlaylist(.init(path: .init(id: playlist.id))).ok.body.json.result
            return try await postEntries(playlistID: playlist.id, revision: fresh.revision, source: source, entryCountBefore: fresh.entryCount)
        }
    }

    private func postEntries(playlistID: String, revision: String, source: Components.Schemas.QueueSource, entryCountBefore: Int) async throws -> Int {
        let body = Components.Schemas.PlaylistEntriesAdd(expectedRevision: revision, source: source)
        let after = try await client.addPlaylistEntries(.init(path: .init(id: playlistID), body: .json(body))).ok.body.json.result
        return max(0, after.entryCount - entryCountBefore)
    }

    /// Every page of the collection preferences, with the revision of the last page (used for a collection without a preference).
    private func collectionPreferences() async throws -> (items: [Components.Schemas.CollectionPreference], revision: String) {
        var items: [Components.Schemas.CollectionPreference] = []
        var cursor: String?
        var revision = ""
        repeat {
            let page = try await client.getCollectionPreferences(.init(query: .init(cursor: cursor, limit: 200))).ok.body.json.result
            items += page.items
            revision = page.revision
            cursor = page.nextCursor
        } while cursor != nil
        return (items, revision)
    }
}
