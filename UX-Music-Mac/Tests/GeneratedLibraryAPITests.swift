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
