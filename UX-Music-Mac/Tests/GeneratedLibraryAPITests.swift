import Foundation
import Testing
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

    @Test func aPlaylistCollectionIsFoundByItsTitleOnAnyPage() async throws {
        let invoker = FakeInvoker()
        @Sendable func playlist(_ id: String, _ title: String) -> String {
            #"{"id":"\#(id)","revision":"4","title":"\#(title)","entryCount":0,"entriesPageRef":{"resource":"r","cursor":"c","snapshotRevision":"4"}}"#
        }
        let collection = try await api(invoker) { request in
            query(request)["cursor"] as? String == "p2" ? page([playlist("pl2", "Mix")]) : page([playlist("pl1", "Other")], next: "p2")
        }.collection(for: CollectionRef(kind: .playlist, key: "Mix"), firstTrackID: nil)
        #expect(collection == PlaybackCollection(kind: .playlist, id: "pl2", revision: "4"))
    }

    @Test func anUnknownPlaylistResolvesToNothing() async throws {
        let invoker = FakeInvoker()
        let collection = try await api(invoker) { _ in page([]) }.collection(for: CollectionRef(kind: .playlist, key: "Nope"), firstTrackID: nil)
        #expect(collection == nil)
    }
}
