import Foundation
import Testing
import UXMAPITypes
@testable import UX_Music

/// The library lookups over a fake `uxm_invoke`: Go's order and the collections behind albums and playlists.
struct GeneratedLibraryAPITests {
    private func track(_ id: String, album: String? = nil) -> String {
        let albumPart = album.map { #","albumId":"\#($0)""# } ?? ""
        return #"{"id":"\#(id)","revision":"1","title":"T\#(id)","artists":[],"metadata":{"artistText":"","albumArtistText":"","genreText":"","composerText":"","genres":[],"composers":[],"originalTechnicalMetadata":{"format":"flac","formatLabel":"FLAC"}},"source":{"kind":"file"},"availability":{"state":"local","localAudio":true,"remoteDeviceIds":[],"playable":true,"revision":"1"},"statistics":{"playCount":"0"}\#(albumPart)}"#
    }

    private func page(_ items: [String], next: String? = nil) -> String {
        #"{"items":[\#(items.joined(separator: ","))],"revision":"1","snapshotCursor":"c","eventWatermark":"0"\#(next.map { #","nextCursor":"\#($0)""# } ?? "")}"#
    }

    private func api(_ invoker: FakeInvoker, reply: @escaping @Sendable (_ request: [String: Any]) -> String) -> GeneratedLibraryAPI {
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { request, handle in
            let id = request["requestId"] as? String ?? ""
            let operation = request["operationId"] as? String ?? ""
            transport.deliver(completion: ContractCompletion(handle: handle, status: 0, json: successCompletion(id, operation: operation, result: reply(request))))
        }
        return GeneratedLibraryAPI(transport: transport)
    }

    private func query(_ request: [String: Any]) -> [String: Any] { (request["input"] as? [String: Any])?["query"] as? [String: Any] ?? [:] }
    private func path(_ request: [String: Any]) -> [String: String] { (request["input"] as? [String: Any])?["path"] as? [String: String] ?? [:] }

    @Test func theTrackOrderIsEveryPageOfListTracksInGosOrder() async throws {
        let invoker = FakeInvoker()
        let order = try await api(invoker) { request in
            query(request)["cursor"] as? String == "p2" ? page([track("c")]) : page([track("b"), track("a")], next: "p2")
        }.trackOrder()
        #expect(order == ["b", "a", "c"])
        #expect(invoker.sent.allSatisfy { ($0.request["operationId"] as? String) == "listTracks" })
    }

    @Test func theSongListIsReadInAlbumOrder() async throws {
        let invoker = FakeInvoker()
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { request, handle in
            let id = request["requestId"] as? String ?? ""
            let operation = request["operationId"] as? String ?? ""
            let result = operation == "listTracks" ? page([track("a")]) : page([])
            transport.deliver(completion: ContractCompletion(handle: handle, status: 0, json: successCompletion(id, operation: operation, result: result)))
        }
        _ = try await ContractLibraryReader(backend: GeneratedLibraryBackend(transport: transport)).read()
        let tracks = invoker.sent.map(\.request).filter { ($0["operationId"] as? String) == "listTracks" }
        #expect(!tracks.isEmpty)
        #expect(tracks.allSatisfy { query($0)["sort"] as? String == "album" })
    }

    @Test func anAlbumsOrderComesFromListAlbumTracksOfTheAlbumTheTrackBelongsTo() async throws {
        let invoker = FakeInvoker()
        let order = try await api(invoker) { request in
            switch request["operationId"] as? String {
            case "getTrack": return track("t1", album: "alb1")
            default: return page([track("t2"), track("t1")])
            }
        }.albumTrackOrder(containingTrackID: "t1")
        #expect(order == ["t2", "t1"])
        let sent = invoker.sent.map { $0.request }
        #expect(sent.map { $0["operationId"] as? String } == ["getTrack", "listAlbumTracks"])
        #expect(path(sent[0]) == ["id": "t1"])
        #expect(path(sent[1]) == ["id": "alb1"])
    }

    @Test func aTrackWithoutAnAlbumHasNoAlbumOrder() async throws {
        let invoker = FakeInvoker()
        let order = try await api(invoker) { _ in track("t1") }.albumTrackOrder(containingTrackID: "t1")
        #expect(order.isEmpty)
    }

    @Test func anAlbumCollectionPinsTheAlbumsRevision() async throws {
        let invoker = FakeInvoker()
        let collection = try await api(invoker) { request in
            switch request["operationId"] as? String {
            case "getTrack": return track("t1", album: "alb1")
            default: return #"{"id":"alb1","revision":"7","title":"A","artists":[],"trackOrder":["t1"],"trackCount":1,"tracksPageRef":{"resource":"r","cursor":"c","snapshotRevision":"7"}}"#
            }
        }.collection(for: CollectionRef(kind: .album, key: "k"), firstTrackID: "t1")
        #expect(collection == PlaybackCollection(kind: .album, id: "alb1", revision: "7"))
    }

    @Test func aPlaylistCollectionIsReadByItsIdWithItsOwnRevision() async throws {
        let invoker = FakeInvoker()
        let collection = try await api(invoker) { request in
            let id = path(request)["id"] ?? ""
            return #"{"id":"\#(id)","revision":"5","title":"Mix","entryCount":0,"entriesPageRef":{"resource":"r","cursor":"c","snapshotRevision":"5"}}"#
        }.collection(for: CollectionRef(kind: .playlist, key: "p2"), firstTrackID: nil)
        #expect(collection == PlaybackCollection(kind: .playlist, id: "p2", revision: "5"))
        #expect(invoker.sent.map { $0.request["operationId"] as? String } == ["getPlaylist"])
        #expect(path(invoker.sent[0].request) == ["id": "p2"])
    }

    /// Two playlists titled 「Mix」 stay apart: the collection is the one whose id the caller passed.
    @Test func twoPlaylistsWithOneTitleStayApartWhenOneIsPlayed() async throws {
        let invoker = FakeInvoker()
        let collection = try await api(invoker) { request in
            let id = path(request)["id"] ?? ""
            let revision = id == "p1" ? "2" : "5"
            return #"{"id":"\#(id)","revision":"\#(revision)","title":"Mix","entryCount":0,"entriesPageRef":{"resource":"r","cursor":"c","snapshotRevision":"\#(revision)"}}"#
        }.collection(for: CollectionRef(kind: .playlist, key: "p1"), firstTrackID: nil)
        #expect(collection == PlaybackCollection(kind: .playlist, id: "p1", revision: "2"))
        #expect(path(invoker.sent[0].request) == ["id": "p1"])
    }
}

// MARK: - Library read model from the contract (P4-K6-M1)

/// Decodes a contract value the way the generated client does, so fixtures stay in the contract's shape.
private func contractValue<Value: Decodable>(_ type: Value.Type, _ json: String) -> Value {
    try! JSONDecoder().decode(type, from: Data(json.utf8))
}

private func libraryTrack(_ id: String, album: String?, artistID: String, count: String, sampleRate: Int = 96000, bitDepth: Int = 24) -> Components.Schemas.Track {
    let albumPart = album.map { #","albumId":"\#($0)""# } ?? ""
    return contractValue(Components.Schemas.Track.self, #"{"id":"\#(id)","revision":"1","title":"Title \#(id)","artists":[{"artistId":"\#(artistID)","name":"Artist \#(artistID)"}]\#(albumPart),"durationSeconds":123.5,"metadata":{"artistText":"Artist \#(artistID)","albumArtistText":"AA","genreText":"Rock","composerText":"","trackNumber":2,"discNumber":1,"genres":[],"composers":[],"originalTechnicalMetadata":{"format":"flac","formatLabel":"FLAC","byteSize":"4096","sampleRateHz":\#(sampleRate),"bitDepth":\#(bitDepth)}},"source":{"kind":"file"},"availability":{"state":"local","localAudio":true,"remoteDeviceIds":[],"playable":true,"revision":"1"},"statistics":{"playCount":"\#(count)"}}"#)
}

private func libraryAlbum(_ id: String, title: String, trackOrder: [String], artistID: String) -> Components.Schemas.Album {
    contractValue(Components.Schemas.Album.self, #"{"id":"\#(id)","revision":"1","title":"\#(title)","artists":[{"artistId":"\#(artistID)","name":"Artist \#(artistID)"}],"trackOrder":[\#(trackOrder.map { "\"\($0)\"" }.joined(separator: ","))],"trackCount":\#(trackOrder.count),"tracksPageRef":{"resource":"r","cursor":"c","snapshotRevision":"1"}}"#)
}

private func libraryArtist(_ id: String, name: String) -> Components.Schemas.Artist {
    contractValue(Components.Schemas.Artist.self, #"{"id":"\#(id)","revision":"1","name":"\#(name)","albumsPageRef":{"resource":"r","cursor":"c","snapshotRevision":"1"},"tracksPageRef":{"resource":"r","cursor":"c","snapshotRevision":"1"}}"#)
}

private func libraryPlaylist(_ id: String, title: String, revision: String) -> Components.Schemas.Playlist {
    contractValue(Components.Schemas.Playlist.self, #"{"id":"\#(id)","revision":"\#(revision)","title":"\#(title)","entryCount":0,"entriesPageRef":{"resource":"r","cursor":"c","snapshotRevision":"\#(revision)"}}"#)
}

private func libraryEntry(_ entryID: String, track: String, position: Int) -> Components.Schemas.PlaylistEntry {
    contractValue(Components.Schemas.PlaylistEntry.self, #"{"entryId":"\#(entryID)","trackId":"\#(track)","position":\#(position)}"#)
}

/// Serves each list as pages; the cursor of a page is its index.
private final class FakeContractLibrary: ContractLibraryBackend, @unchecked Sendable {
    var tracks: [[Components.Schemas.Track]] = []
    var albums: [[Components.Schemas.Album]] = []
    var artists: [[Components.Schemas.Artist]] = []
    var playlists: [[Components.Schemas.Playlist]] = []
    var entries: [String: [[Components.Schemas.PlaylistEntry]]] = [:]

    private static func page<Item: Sendable>(_ pages: [[Item]], _ cursor: String?) -> ContractLibraryPage<Item> {
        let index = Int(cursor ?? "0") ?? 0
        return ContractLibraryPage(items: pages[index], nextCursor: index + 1 < pages.count ? String(index + 1) : nil)
    }

    func trackPage(cursor: String?) async throws -> ContractLibraryPage<Components.Schemas.Track> { Self.page(tracks, cursor) }
    func albumPage(cursor: String?) async throws -> ContractLibraryPage<Components.Schemas.Album> { Self.page(albums, cursor) }
    func artistPage(cursor: String?) async throws -> ContractLibraryPage<Components.Schemas.Artist> { Self.page(artists, cursor) }
    func playlistPage(cursor: String?) async throws -> ContractLibraryPage<Components.Schemas.Playlist> { Self.page(playlists, cursor) }
    func playlistEntryPage(playlistID: String, cursor: String?) async throws -> ContractLibraryPage<Components.Schemas.PlaylistEntry> {
        Self.page(entries[playlistID] ?? [[]], cursor)
    }
}

/// A two-page library: listing order t2, t1, t3; album order (Go's) t1, t2; two playlists titled 「Mix」.
private func sampleLibrary() -> FakeContractLibrary {
    let library = FakeContractLibrary()
    library.tracks = [
        [libraryTrack("t2", album: "alb1", artistID: "ar1", count: "5")],
        [libraryTrack("t1", album: "alb1", artistID: "ar1", count: "3"), libraryTrack("t3", album: nil, artistID: "ar2", count: "0", sampleRate: 44100, bitDepth: 16)]
    ]
    library.albums = [
        [libraryAlbum("alb1", title: "Album One", trackOrder: ["t1", "t2"], artistID: "ar1")],
        [libraryAlbum("alb2", title: "Album Two", trackOrder: ["t3"], artistID: "ar2")]
    ]
    library.artists = [[libraryArtist("ar1", name: "Artist ar1")], [libraryArtist("ar2", name: "Artist ar2")]]
    library.playlists = [
        [libraryPlaylist("p1", title: "Mix", revision: "2")],
        [libraryPlaylist("p2", title: "Mix", revision: "5")]
    ]
    library.entries = [
        "p1": [[libraryEntry("e1", track: "t2", position: 0)], [libraryEntry("e2", track: "t1", position: 1)]],
        "p2": [[libraryEntry("e3", track: "t3", position: 0)]]
    ]
    return library
}

/// Stands in for the reader in `LibraryStore` tests and records what was read.
private final class FakeLibraryReadSource: LibraryReadSource, @unchecked Sendable {
    private(set) var readCount = 0
    private(set) var countReadCount = 0

    func read() async throws -> LibraryReadModel {
        readCount += 1
        return LibraryReadModel(songs: [], collections: LibraryCollections(albums: [], artists: []), playlists: [], playCounts: [:])
    }

    func readPlayCounts() async throws -> [String: Int] {
        countReadCount += 1
        return ["t1": 9]
    }
}

struct ContractLibraryReadTests {
    @Test func songsAlbumsArtistsPlaylistsAndCountsAreBuiltFromEveryPage() async throws {
        let model = try await ContractLibraryReader(backend: sampleLibrary()).read()

        #expect(model.songs.map(\.id) == ["t2", "t1", "t3"])
        let t1 = try #require(model.songs.first { $0.id == "t1" })
        #expect(t1.path == nil)
        #expect(t1.title == "Title t1")
        #expect(t1.artist == "Artist ar1")
        #expect(t1.album == "Album One")
        #expect(t1.albumArtist == "AA")
        #expect(t1.genre == "Rock")
        #expect(t1.duration == 123.5)
        #expect(t1.trackNumber == 2)
        #expect(t1.discNumber == 1)
        #expect(t1.fileType == "FLAC")
        #expect(t1.fileSize == 4096)
        #expect(t1.sampleRate == 96000)
        #expect(t1.bitDepth == 24)
        #expect(t1.sourceType == .local)
        #expect(t1.hasLocalAudio == true)
        let t3 = try #require(model.songs.first { $0.id == "t3" })
        #expect(t3.album == nil)

        #expect(model.collections.albums.map(\.key) == ["alb1", "alb2"])
        #expect(model.collections.albums[0].title == "Album One")
        #expect(model.collections.albums[0].artist == "Artist ar1")
        #expect(model.collections.artists.map(\.name) == ["Artist ar1", "Artist ar2"])
        #expect(model.collections.artists[0].albumKeys == ["alb1"])

        #expect(model.playlists.map(\.id) == ["p1", "p2"])
        #expect(model.playlists.map(\.revision) == ["2", "5"])
        #expect(model.playlists.allSatisfy { $0.pathsNotInLibrary == nil })

        #expect(model.playCounts == ["t2": 5, "t1": 3, "t3": 0])
    }

    @Test func gosOrderIsKeptForSongsAlbumsArtistsAndPlaylists() async throws {
        let model = try await ContractLibraryReader(backend: sampleLibrary()).read()
        // The album's order is its `trackOrder`, not the listing order.
        #expect(model.collections.albums[0].songIds == ["t1", "t2"])
        // An artist lists its songs in the library's order, found through the credited artist id.
        #expect(model.collections.artists[0].songIds == ["t2", "t1"])
        #expect(model.collections.artists[1].songIds == ["t3"])
        // A playlist keeps the entries' order.
        #expect(model.playlists[0].songIds == ["t2", "t1"])
        #expect(model.playlists[1].songIds == ["t3"])
    }

    @Test func playlistsWithOneTitleStayDistinctByTheirIds() async throws {
        let model = try await ContractLibraryReader(backend: sampleLibrary()).read()
        #expect(model.playlists.map(\.name) == ["Mix", "Mix"])
        #expect(Set(model.playlists.map(\.id)).count == 2)
        #expect(model.playlists[0].songIds != model.playlists[1].songIds)
    }

    @Test func playCountsAreReadByTrackIdAlone() async throws {
        let counts = try await ContractLibraryReader(backend: sampleLibrary()).readPlayCounts()
        #expect(counts == ["t2": 5, "t1": 3, "t3": 0])
    }

    @Test func libraryEventKindsMapToTheirChange() {
        func event(_ kind: String) -> Data { Data(#"{"apiVersion":1,"payload":{"kind":"\#(kind)","libraryRevision":"3"}}"#.utf8) }
        #expect(ContractLibraryChange.parse(event("library.changed")) == .library)
        #expect(ContractLibraryChange.parse(event("library.tracksChanged")) == .tracks)
        #expect(ContractLibraryChange.parse(event("library.tracksDeleted")) == .deleted)
        #expect(ContractLibraryChange.parse(event("library.playlistChanged")) == .playlist)
        #expect(ContractLibraryChange.parse(event("library.statisticsChanged")) == .statistics)
        #expect(ContractLibraryChange.parse(event("jobs.completed")) == nil)
        #expect(ContractLibraryChange.parse(Data("broken".utf8)) == nil)
    }
}

@MainActor
struct LibraryStoreContractReadTests {
    @Test func aTracksChangeRereadsTheLibraryAndAStatisticsChangeOnlyTheCounts() async {
        let store = LibraryStore()
        let source = FakeLibraryReadSource()
        store.reader = source

        await store.react(to: .tracks)
        #expect(source.readCount == 1)
        #expect(source.countReadCount == 0)

        await store.react(to: .statistics)
        #expect(source.readCount == 1)
        #expect(source.countReadCount == 1)
        #expect(store.playCounts == ["t1": 9])
    }
}

// MARK: - Year, artwork ids and the format from the contract fields (P4-K6-M2)

struct ContractLibraryFieldTests {
    @Test func theYearAndTheArtworkIdsComeFromTheContractFields() throws {
        let track = contractValue(Components.Schemas.Track.self, #"{"id":"t9","revision":"1","title":"Nine","artists":[],"albumId":"alb9","artworkId":"art-track","metadata":{"artistText":"","albumArtistText":"","genreText":"","composerText":"","releaseDate":{"precision":"year","year":1999},"genres":[],"composers":[],"originalTechnicalMetadata":{"format":"flac","formatLabel":"FLAC"}},"source":{"kind":"file"},"availability":{"state":"local","localAudio":true,"remoteDeviceIds":[],"playable":true,"revision":"1"},"statistics":{"playCount":"0"}}"#)
        let album = contractValue(Components.Schemas.Album.self, #"{"id":"alb9","revision":"1","title":"Album Nine","artists":[],"trackOrder":["t9"],"trackCount":1,"tracksPageRef":{"resource":"r","cursor":"c","snapshotRevision":"1"},"artworkId":"art-album"}"#)
        let model = ContractLibraryMapping.readModel(tracks: [track], albums: [album], artists: [], playlists: [], entries: [:])
        let song = try #require(model.songs.first)
        #expect(song.year == 1999)
        #expect(song.artworkId == "art-track")
        #expect(model.collections.albums.first?.artworkId == "art-album")
    }

    @Test func aTrackWithoutADateOrArtworkHasNeitherYearNorArtworkId() throws {
        let track = libraryTrack("t1", album: nil, artistID: "ar", count: "0")
        let model = ContractLibraryMapping.readModel(tracks: [track], albums: [], artists: [], playlists: [], entries: [:])
        let song = try #require(model.songs.first)
        #expect(song.year == nil)
        #expect(song.artworkId == nil)
    }

    @Test func theFormatShownComesFromTheTechnicalMetadataNotThePath() throws {
        let track = contractValue(Components.Schemas.Track.self, #"{"id":"t5","revision":"1","title":"Five","artists":[],"metadata":{"artistText":"","albumArtistText":"","genreText":"","composerText":"","genres":[],"composers":[],"originalTechnicalMetadata":{"format":"aac","formatLabel":"AAC"}},"source":{"kind":"file"},"availability":{"state":"local","localAudio":true,"remoteDeviceIds":[],"playable":true,"revision":"1"},"statistics":{"playCount":"0"}}"#)
        let model = ContractLibraryMapping.readModel(tracks: [track], albums: [], artists: [], playlists: [], entries: [:])
        let song = try #require(model.songs.first)
        #expect(song.path == nil)
        #expect(AudioInfo(song: song).format == "AAC")
    }
}

// MARK: - Library writes (P4-K6-M3a)

private let writeJobOperations: Set<String> = ["scanLibrary", "importLocalFiles", "importLyrics", "deleteTracks", "setAlbumArtwork"]

private func jobJSON(_ operation: String, status: String = "succeeded", error: String? = nil) -> String {
    let errorPart = error.map { #","error":{"code":"internal_error","message":"\#($0)","retryable":false}"# } ?? ""
    return #"{"jobId":"j1","operationId":"\#(operation)","ownerDeviceId":"dev_1","status":"\#(status)","revision":"1","progress":{"stage":"completed","itemsDone":0},"resumeCapability":"none"\#(errorPart)}"#
}

/// Answers the writer over a fake `uxm_invoke`. `reply` answers first; otherwise a job operation succeeds and the
/// event subscription and job reads get their usual answers.
private func libraryWriter(_ invoker: FakeInvoker, _ reply: @escaping @Sendable (_ operation: String, _ request: [String: Any]) -> String?) -> ContractLibraryWriter {
    let transport = ContractTransport(invoker: invoker)
    invoker.respond = { request, handle in
        let id = request["requestId"] as? String ?? ""
        let operation = request["operationId"] as? String ?? ""
        let answer = reply(operation, request)
        if let answer, answer.hasPrefix("!") {
            // "!<code>" answers with a failure envelope (P4-K6-M3b: revision conflicts).
            let code = String(answer.dropFirst())
            let failure = #"{"requestId":"\#(id)","ok":false,"status":409,"error":{"code":"\#(code)","message":"\#(code)","retryable":false}}"#
            transport.deliver(completion: ContractCompletion(handle: handle, status: 0, json: contractJSON(failure)))
            return
        }
        let result: String
        if let answer {
            result = answer
        } else if operation == "subscribeEvents" {
            result = "{}"
        } else if operation == "getJob" || writeJobOperations.contains(operation) {
            result = jobJSON(writeJobOperations.contains(operation) ? operation : "scanLibrary")
        } else {
            result = "{}"
        }
        // Jobs are answered `202 Accepted`; the other operations `200`.
        let status = writeJobOperations.contains(operation) ? 202 : 200
        let envelope = #"{"requestId":"\#(id)","ok":true,"status":\#(status),"result":{"apiMajor":1,"requestId":"\#(id)","operation":"\#(operation)","result":\#(result),"snapshotCursor":"c","eventWatermark":"0"}}"#
        transport.deliver(completion: ContractCompletion(handle: handle, status: 0, json: contractJSON(envelope)))
    }
    return ContractLibraryWriter(transport: transport)
}

private let folderGrant = #"{"grantId":"g1","displayName":"Music","kind":"directory","expiresAt":"2026-11-09T00:00:00Z"}"#
private let fileGrant = #"{"grantId":"f1","displayName":"a.flac","kind":"file","expiresAt":"2026-11-09T00:00:00Z"}"#

private func selection(_ grants: [String], status: String = "selected") -> String {
    #"{"grants":[\#(grants.joined(separator: ","))],"status":"\#(status)"}"#
}

private func rootsJSON(_ rootIDs: [String], revision: String) -> String {
    let roots = rootIDs.map { #"{"rootId":"\#($0)","grantId":"g1","displayName":"Music","available":true}"# }
    return #"{"revision":"\#(revision)","roots":[\#(roots.joined(separator: ","))]}"#
}

/// The operations sent, without the event subscription and the job reads the writer makes around them.
private func sentOperations(_ invoker: FakeInvoker) -> [String] {
    invoker.sent.compactMap { $0.request["operationId"] as? String }.filter { $0 != "subscribeEvents" && $0 != "getJob" && $0 != "listJobItems" }
}

private func sentBody(_ invoker: FakeInvoker, _ operation: String) -> [String: Any]? {
    let request = invoker.sent.last { ($0.request["operationId"] as? String) == operation }?.request
    return (request?["input"] as? [String: Any])?["body"] as? [String: Any]
}

struct ContractLibraryWriteTests {
    @Test func choosingAFolderMakesItTheOnlyRootAndScansIt() async throws {
        let invoker = FakeInvoker()
        let writer = libraryWriter(invoker) { (operation: String, _: [String: Any]) -> String? in
            switch operation {
            case "selectLocalFiles": return selection([folderGrant])
            case "getLibraryRoots": return rootsJSON([], revision: "7")
            case "setLibraryRoots": return rootsJSON(["r1"], revision: "8")
            default: return nil
            }
        }
        #expect(try await writer.chooseLibraryFolder())
        #expect(sentOperations(invoker) == ["selectLocalFiles", "getLibraryRoots", "setLibraryRoots", "scanLibrary"])
        #expect(sentBody(invoker, "selectLocalFiles")?["kind"] as? String == "folder")
        #expect(sentBody(invoker, "selectLocalFiles")?["purpose"] as? String == "libraryRoot")
        #expect(sentBody(invoker, "setLibraryRoots")?["expectedRevision"] as? String == "7")
        #expect(sentBody(invoker, "setLibraryRoots")?["grantIds"] as? [String] == ["g1"])
        #expect(sentBody(invoker, "scanLibrary")?["rootIds"] as? [String] == ["r1"])
    }

    @Test func aCancelledFolderChoiceChangesNothing() async throws {
        let invoker = FakeInvoker()
        let writer = libraryWriter(invoker) { operation, _ in
            operation == "selectLocalFiles" ? selection([], status: "cancelled") : nil
        }
        #expect(try await writer.chooseLibraryFolder() == false)
        #expect(sentOperations(invoker) == ["selectLocalFiles"])
    }

    @Test func aRescanScansTheCurrentRoots() async throws {
        let invoker = FakeInvoker()
        let writer = libraryWriter(invoker) { operation, _ in
            operation == "getLibraryRoots" ? rootsJSON(["r1", "r2"], revision: "7") : nil
        }
        try await writer.rescanLibrary()
        #expect(sentOperations(invoker) == ["getLibraryRoots", "scanLibrary"])
        #expect(sentBody(invoker, "scanLibrary")?["rootIds"] as? [String] == ["r1", "r2"])
        #expect(sentBody(invoker, "scanLibrary")?["grantIds"] == nil)
    }

    @Test func droppedAndTypedPathsAreGrantedByGoAndKeepTheirKind() async throws {
        let invoker = FakeInvoker()
        let writer = libraryWriter(invoker) { operation, _ in
            operation == "grantDroppedFiles" ? selection([folderGrant, fileGrant]) : nil
        }
        let grants = try await writer.grantPaths(["/m/Album", "/m/a.flac"])
        #expect(grants == [LibraryGrant(id: "g1", isDirectory: true), LibraryGrant(id: "f1", isDirectory: false)])
        #expect(sentBody(invoker, "grantDroppedFiles")?["paths"] as? [String] == ["/m/Album", "/m/a.flac"])

        // A typed network folder is granted the same way, then scanned by its grant.
        _ = try await writer.grantPaths(["/Volumes/share/Album"])
        #expect(sentBody(invoker, "grantDroppedFiles")?["paths"] as? [String] == ["/Volumes/share/Album"])
    }

    @Test func fileGrantsAreImportedAsTracksAndFolderGrantsAreScanned() async throws {
        let invoker = FakeInvoker()
        let writer = libraryWriter(invoker) { (_: String, _: [String: Any]) -> String? in nil }
        try await writer.importTracks(grantIDs: ["f1"])
        try await writer.scanFolders(grantIDs: ["g1"])
        #expect(sentOperations(invoker) == ["importLocalFiles", "scanLibrary"])
        #expect(sentBody(invoker, "importLocalFiles")?["grantIds"] as? [String] == ["f1"])
        #expect(sentBody(invoker, "importLocalFiles")?["purpose"] as? String == "track")
        #expect(sentBody(invoker, "scanLibrary")?["grantIds"] as? [String] == ["g1"])
        #expect(sentBody(invoker, "scanLibrary")?["rootIds"] == nil)
    }

    @Test func lyricsAreImportedByGrantAndUnmatchedFilesAreCounted() async throws {
        let invoker = FakeInvoker()
        let skipped = #"{"itemId":"i1","status":"skipped"}"#
        let succeeded = #"{"itemId":"i2","status":"succeeded"}"#
        // The job items come back from `listJobItems`: one skipped (no matching track) and one imported.
        let writer = libraryWriter(invoker) { operation, _ in
            operation == "listJobItems" ? #"{"items":[\#(skipped),\#(succeeded)],"revision":"1","snapshotCursor":"c","eventWatermark":"0"}"# : nil
        }
        #expect(try await writer.importLyrics(grantIDs: ["l1"]) == 1)
        #expect(sentOperations(invoker) == ["importLyrics"])
        let body = sentBody(invoker, "importLyrics")
        #expect((body?["mappings"] as? [Any])?.isEmpty == true)
        #expect(body?["grantIds"] as? [String] == ["l1"])
    }

    @Test func deletionSendsTheSelectedIdsWithTheLibraryRevisionAndTheMode() async throws {
        let invoker = FakeInvoker()
        let writer = libraryWriter(invoker) { operation, _ in
            operation == "listTracks" ? #"{"items":[],"revision":"9","snapshotCursor":"c","eventWatermark":"0"}"# : nil
        }
        try await writer.deleteTracks(ids: ["t1", "t2"], deleteFiles: false)
        #expect(sentOperations(invoker) == ["listTracks", "deleteTracks"])
        #expect(sentBody(invoker, "deleteTracks")?["trackIds"] as? [String] == ["t1", "t2"])
        #expect(sentBody(invoker, "deleteTracks")?["mode"] as? String == "removeMembership")
        #expect(sentBody(invoker, "deleteTracks")?["expectedRevision"] as? String == "9")

        try await writer.deleteTracks(ids: ["t1"], deleteFiles: true)
        #expect(sentBody(invoker, "deleteTracks")?["mode"] as? String == "trashLocalFile")
    }

    @Test func aFailedJobSurfacesItsError() async throws {
        let invoker = FakeInvoker()
        let writer = libraryWriter(invoker) { operation, _ in
            operation == "getJob" ? jobJSON("scanLibrary", status: "failed", error: "disk full") : nil
        }
        do {
            try await writer.scanFolders(grantIDs: ["g1"])
            Issue.record("a failed scan must throw")
        } catch {
            #expect(ContractError.failure(in: error)?.message == "disk full")
        }
    }
}

// MARK: - Playlists, album order and shuffle preferences (P4-K6-M3b)

private func playlistJSON(_ id: String, revision: String, entryCount: Int, title: String = "夜") -> String {
    #"{"id":"\#(id)","revision":"\#(revision)","title":"\#(title)","entryCount":\#(entryCount),"entriesPageRef":{"resource":"r","cursor":"c","snapshotRevision":"1"}}"#
}

private func albumJSON(_ id: String, revision: String) -> String {
    #"{"id":"\#(id)","revision":"\#(revision)","title":"Album","artists":[],"trackOrder":[],"trackCount":0,"tracksPageRef":{"resource":"r","cursor":"c","snapshotRevision":"1"},"artworkId":"art"}"#
}

private func preferencePageJSON(_ items: [String]) -> String {
    #"{"items":[\#(items.joined(separator: ","))],"revision":"9","snapshotCursor":"c","eventWatermark":"0"}"#
}

/// The bodies of every call to `operation`, in the order they were sent.
private func sentBodies(_ invoker: FakeInvoker, _ operation: String) -> [[String: Any]] {
    invoker.sent.filter { ($0.request["operationId"] as? String) == operation }
        .compactMap { (($0.request["input"] as? [String: Any])?["body"] as? [String: Any]) }
}

/// The `path.id` of the last call to `operation`.
private func sentPathID(_ invoker: FakeInvoker, _ operation: String) -> String? {
    let request = invoker.sent.last { ($0.request["operationId"] as? String) == operation }?.request
    return ((request?["input"] as? [String: Any])?["path"] as? [String: Any])?["id"] as? String
}

/// Counts the calls made to one operation by a fake reply.
private final class CallCounter: @unchecked Sendable {
    private let lock = NSLock()
    private var count = 0
    func next() -> Int { lock.withLock { count += 1; return count } }
}

struct ContractCollectionWriteTests {
    @Test func creatingAPlaylistSendsItsTitle() async throws {
        let invoker = FakeInvoker()
        let writer = libraryWriter(invoker) { operation, _ in
            operation == "createPlaylist" ? playlistJSON("p3", revision: "1", entryCount: 0) : nil
        }
        try await writer.createPlaylist(title: "夜")
        #expect(sentOperations(invoker) == ["createPlaylist"])
        #expect(sentBodies(invoker, "createPlaylist").first?["title"] as? String == "夜")
    }

    @Test func renameAndDeleteAddressThePlaylistByIdAndItsRevision() async throws {
        let invoker = FakeInvoker()
        let writer = libraryWriter(invoker) { operation, _ in
            switch operation {
            case "updatePlaylist": return playlistJSON("p2", revision: "8", entryCount: 0, title: "朝")
            case "deletePlaylist": return #"{"requestId":"r1","acceptedRevision":"4","commitId":"c1"}"#
            default: return nil
            }
        }
        // Two playlists with the same title stay apart: each is sent by its own id.
        let first = PlaylistSummary(id: "p1", revision: "3", name: "夜", songIds: [], pathsNotInLibrary: nil)
        let second = PlaylistSummary(id: "p2", revision: "7", name: "夜", songIds: [], pathsNotInLibrary: nil)
        try await writer.renamePlaylist(second, to: "朝")
        #expect(sentPathID(invoker, "updatePlaylist") == "p2")
        #expect(sentBodies(invoker, "updatePlaylist").first?["expectedRevision"] as? String == "7")
        #expect((sentBodies(invoker, "updatePlaylist").first?["title"] as? [String: Any])?["value"] as? String == "朝")

        try await writer.deletePlaylist(first)
        #expect(sentPathID(invoker, "deletePlaylist") == "p1")
        #expect(sentBodies(invoker, "deletePlaylist").first?["expectedRevision"] as? String == "3")
    }

    @Test func aRenameWithAStaleRevisionReadsThePlaylistOnceAndRetriesWithTheFreshRevision() async throws {
        let invoker = FakeInvoker()
        let updates = CallCounter()
        let writer = libraryWriter(invoker) { operation, _ in
            switch operation {
            case "updatePlaylist": return updates.next() == 1 ? "!revision_conflict" : playlistJSON("p1", revision: "9", entryCount: 0)
            case "getPlaylist": return playlistJSON("p1", revision: "8", entryCount: 0)
            default: return nil
            }
        }
        let playlist = PlaylistSummary(id: "p1", revision: "3", name: "夜", songIds: [], pathsNotInLibrary: nil)
        try await writer.renamePlaylist(playlist, to: "朝")
        #expect(sentOperations(invoker) == ["updatePlaylist", "getPlaylist", "updatePlaylist"])
        #expect(sentBodies(invoker, "updatePlaylist").compactMap { $0["expectedRevision"] as? String } == ["3", "8"])
    }

    @Test func aSecondRevisionConflictIsShownNotRetriedAgain() async throws {
        let invoker = FakeInvoker()
        let writer = libraryWriter(invoker) { operation, _ in
            switch operation {
            case "updatePlaylist": return "!revision_conflict"
            case "getPlaylist": return playlistJSON("p1", revision: "8", entryCount: 0)
            default: return nil
            }
        }
        let playlist = PlaylistSummary(id: "p1", revision: "3", name: "夜", songIds: [], pathsNotInLibrary: nil)
        do {
            try await writer.renamePlaylist(playlist, to: "朝")
            Issue.record("a second conflict must throw")
        } catch {
            #expect(ContractError.failure(in: error)?.isRevisionConflict == true)
        }
        #expect(sentOperations(invoker) == ["updatePlaylist", "getPlaylist", "updatePlaylist"])
    }

    @Test func addingSongsSendsTheSelectedIdsAndCountsWhatTheEntryCountGained() async throws {
        let invoker = FakeInvoker()
        let writer = libraryWriter(invoker) { operation, _ in
            switch operation {
            case "getPlaylist": return playlistJSON("p1", revision: "3", entryCount: 2)
            case "addPlaylistEntries": return playlistJSON("p1", revision: "4", entryCount: 5)
            default: return nil
            }
        }
        let playlist = PlaylistSummary(id: "p1", revision: "3", name: "夜", songIds: [], pathsNotInLibrary: nil)
        #expect(try await writer.addTracks(["t1", "t2", "t3"], to: playlist) == 3)
        #expect(sentPathID(invoker, "addPlaylistEntries") == "p1")
        #expect(sentBodies(invoker, "addPlaylistEntries").first?["expectedRevision"] as? String == "3")
        let source = sentBodies(invoker, "addPlaylistEntries").first?["source"] as? [String: Any]
        #expect(source?["kind"] as? String == "inlineTrackIds")
        #expect(source?["trackIds"] as? [String] == ["t1", "t2", "t3"])
    }

    @Test func addingAnAlbumSendsACollectionRefWithTheAlbumRevision() async throws {
        let invoker = FakeInvoker()
        let writer = libraryWriter(invoker) { operation, _ in
            switch operation {
            case "getAlbum": return albumJSON("alb1", revision: "4")
            case "getPlaylist": return playlistJSON("p1", revision: "3", entryCount: 1)
            case "addPlaylistEntries": return playlistJSON("p1", revision: "4", entryCount: 4)
            default: return nil
            }
        }
        let playlist = PlaylistSummary(id: "p1", revision: "3", name: "夜", songIds: [], pathsNotInLibrary: nil)
        #expect(try await writer.addAlbum("alb1", to: playlist) == 3)
        let source = sentBodies(invoker, "addPlaylistEntries").first?["source"] as? [String: Any]
        #expect(source?["kind"] as? String == "album")
        #expect(source?["id"] as? String == "alb1")
        #expect(source?["revision"] as? String == "4")
    }

    @Test func albumOrderSendsTheAlbumIdRevisionAndTheIdsInOrder() async throws {
        let invoker = FakeInvoker()
        let writer = libraryWriter(invoker) { operation, _ in
            switch operation {
            case "getAlbum", "setAlbumTrackOrder": return albumJSON("alb1", revision: "4")
            default: return nil
            }
        }
        try await writer.setAlbumTrackOrder(albumID: "alb1", trackIDs: ["t3", "t1"])
        #expect(sentOperations(invoker) == ["getAlbum", "setAlbumTrackOrder"])
        #expect(sentPathID(invoker, "setAlbumTrackOrder") == "alb1")
        #expect(sentBodies(invoker, "setAlbumTrackOrder").first?["expectedRevision"] as? String == "4")
        #expect(sentBodies(invoker, "setAlbumTrackOrder").first?["trackIds"] as? [String] == ["t3", "t1"])
    }

    @Test func shufflePreferencesAreReadByCollectionIdAndInheritIsUnset() async throws {
        let invoker = FakeInvoker()
        let page = preferencePageJSON([
            #"{"collectionId":"alb1","shuffle":"on","revision":"4"}"#,
            #"{"collectionId":"pl1","shuffle":"inherit","revision":"5"}"#,
        ])
        let writer = libraryWriter(invoker) { operation, _ in operation == "getCollectionPreferences" ? page : nil }
        #expect(try await writer.shufflePreferences() == ["alb1": .on, "pl1": .unset])
    }

    @Test func unsettingAPreferenceSendsInheritWithTheItemRevision() async throws {
        let invoker = FakeInvoker()
        let page = preferencePageJSON([#"{"collectionId":"alb1","shuffle":"on","revision":"4"}"#])
        let writer = libraryWriter(invoker) { operation, _ in
            operation == "getCollectionPreferences" || operation == "setCollectionPreferences" ? page : nil
        }
        try await writer.setShufflePreference(.unset, collectionID: "alb1")
        let body = sentBodies(invoker, "setCollectionPreferences").first
        #expect(body?["collectionId"] as? String == "alb1")
        #expect(body?["shuffle"] as? String == "inherit")
        #expect(body?["expectedRevision"] as? String == "4")
    }

    @Test func settingAnAbsentCollectionUsesThePageRevision() async throws {
        let invoker = FakeInvoker()
        let page = preferencePageJSON([])
        let writer = libraryWriter(invoker) { operation, _ in
            operation == "getCollectionPreferences" || operation == "setCollectionPreferences" ? page : nil
        }
        try await writer.setShufflePreference(.off, collectionID: "pl9")
        let body = sentBodies(invoker, "setCollectionPreferences").first
        #expect(body?["collectionId"] as? String == "pl9")
        #expect(body?["shuffle"] as? String == "off")
        #expect(body?["expectedRevision"] as? String == "9")
    }
}

// MARK: - Album artwork (P4-K6-M8)

private let imageGrant = #"{"grantId":"i1","displayName":"cover.png","kind":"file","expiresAt":"2026-11-09T00:00:00Z"}"#

/// The items of an artwork import: one `artworkImportItemResult` with the given id.
private func artworkItems(_ artworkID: String) -> String {
    #"{"items":[{"itemId":"art","status":"succeeded","result":{"kind":"artworkImportItemResult","artworkId":"\#(artworkID)","assetId":"0123456789abcdef0123456789abcdef","sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","byteSize":"10","mediaType":"image/png"}}],"revision":"1","snapshotCursor":"c","eventWatermark":"0"}"#
}

private let emptyItems = #"{"items":[],"revision":"1","snapshotCursor":"c","eventWatermark":"0"}"#

struct ContractAlbumArtworkWriteTests {
    @Test func aChosenImageIsImportedThenSetOnTheAlbumWithTheAlbumRevisionAndItsArtworkId() async throws {
        let invoker = FakeInvoker()
        let writer = libraryWriter(invoker) { operation, _ in
            switch operation {
            case "selectLocalFiles": return selection([imageGrant])
            case "listJobItems": return artworkItems("art1")
            case "getAlbum": return albumJSON("alb1", revision: "4")
            default: return nil
            }
        }
        #expect(try await writer.changeAlbumArtwork(albumID: "alb1") == "art1")
        #expect(sentOperations(invoker) == ["selectLocalFiles", "importLocalFiles", "getAlbum", "setAlbumArtwork"])
        let chosen = sentBody(invoker, "selectLocalFiles")
        #expect(chosen?["purpose"] as? String == "artwork")
        #expect(chosen?["kind"] as? String == "file")
        #expect(sentBody(invoker, "importLocalFiles")?["grantIds"] as? [String] == ["i1"])
        #expect(sentBody(invoker, "importLocalFiles")?["purpose"] as? String == "artwork")
        #expect(sentPathID(invoker, "setAlbumArtwork") == "alb1")
        #expect(sentBodies(invoker, "setAlbumArtwork").first?["expectedRevision"] as? String == "4")
        let artwork = sentBodies(invoker, "setAlbumArtwork").first?["artworkId"] as? [String: Any]
        #expect(artwork?["kind"] as? String == "set")
        #expect(artwork?["value"] as? String == "art1")
    }

    @Test func aCancelledChoiceChangesNothing() async throws {
        let invoker = FakeInvoker()
        let writer = libraryWriter(invoker) { operation, _ in
            operation == "selectLocalFiles" ? selection([], status: "cancelled") : nil
        }
        #expect(try await writer.changeAlbumArtwork(albumID: "alb1") == nil)
        #expect(sentOperations(invoker) == ["selectLocalFiles"])
    }

    @Test func aStaleRevisionReadsTheAlbumOnceAndSetsTheArtworkAgain() async throws {
        let invoker = FakeInvoker()
        let sets = CallCounter()
        let reads = CallCounter()
        let writer = libraryWriter(invoker) { operation, _ in
            switch operation {
            case "selectLocalFiles": return selection([imageGrant])
            case "listJobItems": return artworkItems("art1")
            case "getAlbum": return albumJSON("alb1", revision: reads.next() == 1 ? "4" : "5")
            case "setAlbumArtwork": return sets.next() == 1 ? "!revision_conflict" : nil
            default: return nil
            }
        }
        #expect(try await writer.changeAlbumArtwork(albumID: "alb1") == "art1")
        #expect(sentOperations(invoker) == ["selectLocalFiles", "importLocalFiles", "getAlbum", "setAlbumArtwork", "getAlbum", "setAlbumArtwork"])
        #expect(sentBodies(invoker, "setAlbumArtwork").compactMap { $0["expectedRevision"] as? String } == ["4", "5"])
        // The image is imported once; the retry sends the same artwork id.
        #expect(sentOperations(invoker).filter { $0 == "importLocalFiles" }.count == 1)
    }

    @Test func aSecondRevisionConflictIsShownNotRetriedAgain() async throws {
        let invoker = FakeInvoker()
        let writer = libraryWriter(invoker) { operation, _ in
            switch operation {
            case "selectLocalFiles": return selection([imageGrant])
            case "listJobItems": return artworkItems("art1")
            case "getAlbum": return albumJSON("alb1", revision: "4")
            case "setAlbumArtwork": return "!revision_conflict"
            default: return nil
            }
        }
        do {
            _ = try await writer.changeAlbumArtwork(albumID: "alb1")
            Issue.record("a second conflict must throw")
        } catch {
            #expect(ContractError.failure(in: error)?.isRevisionConflict == true)
        }
        #expect(sentOperations(invoker) == ["selectLocalFiles", "importLocalFiles", "getAlbum", "setAlbumArtwork", "getAlbum", "setAlbumArtwork"])
    }

    @Test func aFailedImportThrowsAndSetsNothing() async throws {
        let invoker = FakeInvoker()
        let writer = libraryWriter(invoker) { operation, _ in
            switch operation {
            case "selectLocalFiles": return selection([imageGrant])
            case "getJob": return jobJSON("importLocalFiles", status: "failed", error: "bad image")
            case "listJobItems": return emptyItems
            default: return nil
            }
        }
        do {
            _ = try await writer.changeAlbumArtwork(albumID: "alb1")
            Issue.record("a failed import must throw")
        } catch {
            #expect(ContractError.failure(in: error)?.message == "bad image")
        }
        #expect(sentOperations(invoker) == ["selectLocalFiles", "importLocalFiles"])
    }
}

// MARK: - Cursor expiry and coalesced reloads (P4-K6-M9)

/// Forwards every list to `base`, except that the track list's page with cursor "1" fails with `code` while `failures` lasts.
private final class FailingPageBackend: ContractLibraryBackend, @unchecked Sendable {
    let base: FakeContractLibrary
    let code: String
    private let lock = NSLock()
    private var failuresLeft: Int
    private var requestedCursors: [String?] = []

    init(base: FakeContractLibrary, code: String, failures: Int) {
        self.base = base
        self.code = code
        self.failuresLeft = failures
    }

    /// Every cursor the track list was asked for, in order.
    var trackCursors: [String?] { lock.withLock { requestedCursors } }

    func trackPage(cursor: String?) async throws -> ContractLibraryPage<Components.Schemas.Track> {
        let fails = lock.withLock { () -> Bool in
            requestedCursors.append(cursor)
            guard cursor == "1", failuresLeft > 0 else { return false }
            failuresLeft -= 1
            return true
        }
        if fails { throw ContractError.failure(ContractFailure(code: code, message: "test failure", retryable: false)) }
        return try await base.trackPage(cursor: cursor)
    }

    func albumPage(cursor: String?) async throws -> ContractLibraryPage<Components.Schemas.Album> { try await base.albumPage(cursor: cursor) }
    func artistPage(cursor: String?) async throws -> ContractLibraryPage<Components.Schemas.Artist> { try await base.artistPage(cursor: cursor) }
    func playlistPage(cursor: String?) async throws -> ContractLibraryPage<Components.Schemas.Playlist> { try await base.playlistPage(cursor: cursor) }
    func playlistEntryPage(playlistID: String, cursor: String?) async throws -> ContractLibraryPage<Components.Schemas.PlaylistEntry> {
        try await base.playlistEntryPage(playlistID: playlistID, cursor: cursor)
    }
}

struct ContractLibraryCursorExpiryTests {
    @Test func aListRestartsFromItsFirstPageWhenACursorExpires() async throws {
        let backend = FailingPageBackend(base: sampleLibrary(), code: "cursor_expired", failures: 1)
        let model = try await ContractLibraryReader(backend: backend).read()
        #expect(model.songs.map(\.id) == ["t2", "t1", "t3"])
        #expect(backend.trackCursors == [nil, "1", nil, "1"])
    }

    @Test func aListGivesUpAfterThreeRestarts() async throws {
        let backend = FailingPageBackend(base: sampleLibrary(), code: "cursor_expired", failures: 4)
        do {
            _ = try await ContractLibraryReader(backend: backend).read()
            Issue.record("the read should have failed after three restarts")
        } catch {
            #expect(ContractError.failure(in: error)?.code == "cursor_expired")
        }
        // The first attempt and three restarts: four attempts, each reading pages 0 and 1.
        #expect(backend.trackCursors == [nil, "1", nil, "1", nil, "1", nil, "1"])
    }

    @Test func otherFailuresAreNotRetried() async throws {
        let backend = FailingPageBackend(base: sampleLibrary(), code: "dependency_unavailable", failures: 1)
        do {
            _ = try await ContractLibraryReader(backend: backend).read()
            Issue.record("the read should have failed")
        } catch {
            #expect(ContractError.failure(in: error)?.code == "dependency_unavailable")
        }
        #expect(backend.trackCursors == [nil, "1"])
    }
}

/// Holds each read until the test releases it. `readCount` is bumped in the same step that parks the read.
private final class GatedReadSource: LibraryReadSource, @unchecked Sendable {
    private let lock = NSLock()
    private var reads = 0
    private var parked: [CheckedContinuation<Void, Never>] = []

    var readCount: Int { lock.withLock { reads } }

    func read() async throws -> LibraryReadModel {
        await withCheckedContinuation { continuation in
            lock.withLock {
                reads += 1
                parked.append(continuation)
            }
        }
        return LibraryReadModel(songs: [], collections: LibraryCollections(albums: [], artists: []), playlists: [], playCounts: [:])
    }

    func readPlayCounts() async throws -> [String: Int] { [:] }

    /// Lets every parked read finish.
    func releaseParked() {
        let waiting = lock.withLock { () -> [CheckedContinuation<Void, Never>] in
            let current = parked
            parked = []
            return current
        }
        waiting.forEach { $0.resume() }
    }
}

@MainActor
struct LibraryReloadCoalescingTests {
    private func settle() async {
        for _ in 0..<20 { await Task.yield() }
    }

    @Test func reloadsAskedForWhileAReadIsRunningShareOneMoreRead() async throws {
        let store = LibraryStore()
        let source = GatedReadSource()
        store.reader = source

        let first = Task { await store.reload() }
        while source.readCount < 1 { await settle() }
        let second = Task { await store.reload() }
        let third = Task { await store.reload() }
        await settle()
        #expect(source.readCount == 1)

        source.releaseParked()
        while source.readCount < 2 { await settle() }
        source.releaseParked()
        await first.value
        await second.value
        await third.value
        #expect(source.readCount == 2)
        #expect(store.phase == .loaded)
    }
}

private final class GatedOrderAPI: LibraryOrderAPI, @unchecked Sendable {
    private let lock = NSLock()
    private var parked: [CheckedContinuation<[String], Never>] = []
    private var calls = 0

    var callCount: Int { lock.withLock { calls } }

    func trackOrder() async throws -> [String] { [] }

    func albumTrackOrder(containingTrackID trackID: String) async throws -> [String] {
        await withCheckedContinuation { continuation in
            lock.withLock {
                calls += 1
                parked.append(continuation)
            }
        }
    }

    func release(with ids: [String]) {
        let waiting = lock.withLock { () -> [CheckedContinuation<[String], Never>] in
            let current = parked
            parked = []
            return current
        }
        waiting.forEach { $0.resume(returning: ids) }
    }
}

@MainActor
struct LibraryAlbumOrderGenerationTests {
    private func song(_ id: String) -> Song {
        Song(id: id, path: "/\(id).flac", title: id, artist: "A", album: "Alb", albumArtist: "A",
             year: nil, genre: "", duration: 100, trackNumber: nil, discNumber: nil,
             fileSize: 0, fileType: "flac", sampleRate: nil, bitDepth: nil, artworkId: "",
             sourceType: .local, sourceURL: nil, hasLocalAudio: true, customOrder: nil, isHiRes: nil)
    }

    /// N-11: an album order read that started before a library reload must not be cached into the new generation.
    @Test func aStaleAlbumOrderReadFinishingAfterReloadIsDropped() async {
        let s1 = song("s1")
        let s2 = song("s2")
        let album = LibraryAlbum(key: "alb", title: "Alb", artist: "A", artworkId: "", songIds: ["s1", "s2"])
        let readSource = StaticReadSource(model: LibraryReadModel(
            songs: [s1, s2],
            collections: LibraryCollections(albums: [album], artists: []),
            playlists: [],
            playCounts: [:]
        ))
        let orderAPI = GatedOrderAPI()
        let store = LibraryStore()
        store.reader = readSource
        store.order = orderAPI
        await store.reload()

        let loadingOrder = Task { await store.loadAlbumOrder(album) }
        for _ in 0..<400 where orderAPI.callCount == 0 { try? await Task.sleep(for: .milliseconds(2)) }

        // A full reload happens while `albumTrackOrder` is in flight.
        await store.reload()
        let generationAfterReload = store.generation

        // The stale order ["s2", "s1"] arrives late and must be ignored.
        orderAPI.release(with: ["s2", "s1"])
        await loadingOrder.value

        #expect(store.generation == generationAfterReload)
        #expect(store.albumSongs(album).map(\.id) == ["s1", "s2"])
    }
}

private struct StaticReadSource: LibraryReadSource, Sendable {
    let model: LibraryReadModel
    func read() async throws -> LibraryReadModel { model }
    func readPlayCounts() async throws -> [String: Int] { model.playCounts }
}
