import Foundation
import Testing
@testable import UX_Music

// P4-K6-M7: For You through the contract. Go's order, titles and descriptions are kept as given; each card's tracks are read
// from `listPlaylistRecommendationTracks` by the recommendation's id.

struct ContractSituationBackendTests {
    private func track(_ id: String) -> String {
        #"{"id":"\#(id)","revision":"1","title":"T\#(id)","artists":[],"metadata":{"artistText":"","albumArtistText":"","genreText":"","composerText":"","genres":[],"composers":[],"originalTechnicalMetadata":{"format":"flac","formatLabel":"FLAC"}},"source":{"kind":"file"},"availability":{"state":"local","localAudio":true,"remoteDeviceIds":[],"playable":true,"revision":"1"},"statistics":{"playCount":"0"}}"#
    }

    private func recommendation(_ id: String, title: String, description: String?) -> String {
        let descriptionPart = description.map { #","description":"\#($0)""# } ?? ""
        return #"{"id":"\#(id)","kind":"analysed","title":"\#(title)"\#(descriptionPart),"selectionVersion":"v\#(id)","tracksPageRef":{"cursor":"c","resource":"r","snapshotRevision":"1"}}"#
    }

    private func backend(_ invoker: FakeInvoker, recommendations: [String], tracks: [String: [String]]) -> ContractSituationBackend {
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { request, handle in
            let id = request["requestId"] as? String ?? ""
            let operation = request["operationId"] as? String ?? ""
            let result: String
            switch operation {
            case "listPlaylistRecommendations":
                result = #"{"items":[\#(recommendations.joined(separator: ","))],"revision":"1","snapshotCursor":"c","eventWatermark":"0"}"#
            case "listPlaylistRecommendationTracks":
                let path = (request["input"] as? [String: Any])?["path"] as? [String: String] ?? [:]
                let ids = tracks[path["id"] ?? ""] ?? []
                result = #"{"items":[\#(ids.map(track).joined(separator: ","))],"revision":"1","snapshotCursor":"c","eventWatermark":"0"}"#
            default:
                result = "{}"
            }
            let envelope = #"{"requestId":"\#(id)","ok":true,"status":200,"result":{"apiMajor":1,"requestId":"\#(id)","operation":"\#(operation)","result":\#(result),"snapshotCursor":"c","eventWatermark":"0"}}"#
            transport.deliver(completion: ContractCompletion(handle: handle, status: 0, json: contractJSON(envelope)))
        }
        return ContractSituationBackend(transport: transport)
    }

    @Test func cardsKeepGosOrderTitlesAndDescriptions() async throws {
        let invoker = FakeInvoker()
        let cards = try await backend(invoker,
                                      recommendations: [recommendation("rb", title: "X の特集", description: "説明です"),
                                                        recommendation("ra", title: "最近追加した曲", description: nil)],
                                      tracks: ["rb": ["t1", "t2"], "ra": ["t3"]]).playlists()
        #expect(cards.map(\.key) == ["rb", "ra"])
        #expect(cards.map(\.title) == ["X の特集", "最近追加した曲"])
        #expect(cards.map(\.description) == ["説明です", nil])
        #expect(cards.map(\.songIDs) == [["t1", "t2"], ["t3"]])
        #expect(cards.map(\.revision) == ["vrb", "vra"])
    }

    /// A backend whose pages always hand back the same next cursor: the scan must end, not loop.
    private func loopingBackend(_ invoker: FakeInvoker) -> ContractSituationBackend {
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { request, handle in
            let id = request["requestId"] as? String ?? ""
            let operation = request["operationId"] as? String ?? ""
            let result: String
            switch operation {
            case "listPlaylistRecommendations":
                result = #"{"items":[\#(recommendation("ra", title: "a", description: nil))],"revision":"1","snapshotCursor":"c","eventWatermark":"0","nextCursor":"c1"}"#
            case "listPlaylistRecommendationTracks":
                result = #"{"items":[\#(track("t1"))],"revision":"1","snapshotCursor":"c","eventWatermark":"0","nextCursor":"c1"}"#
            default:
                result = "{}"
            }
            let envelope = #"{"requestId":"\#(id)","ok":true,"status":200,"result":{"apiMajor":1,"requestId":"\#(id)","operation":"\#(operation)","result":\#(result),"snapshotCursor":"c","eventWatermark":"0"}}"#
            transport.deliver(completion: ContractCompletion(handle: handle, status: 0, json: contractJSON(envelope)))
        }
        return ContractSituationBackend(transport: transport)
    }

    @Test func aCursorThatNeverAdvancesEndsTheScanInsteadOfLooping() async throws {
        let invoker = FakeInvoker()
        let cards = try await loopingBackend(invoker).playlists()
        // The first page and the one repeated-cursor page, then the scan stops.
        #expect(cards.map(\.key) == ["ra", "ra"])
        #expect(cards.first?.songIDs == ["t1", "t1"])
    }

    @Test func eachCardsTracksAreReadByItsRecommendationID() async throws {
        let invoker = FakeInvoker()
        _ = try await backend(invoker, recommendations: [recommendation("ra", title: "a", description: nil)], tracks: ["ra": []]).playlists()
        let operations = invoker.sent.compactMap { $0.request["operationId"] as? String }
        #expect(operations == ["listPlaylistRecommendations", "listPlaylistRecommendationTracks"])
        let tracksRequest = try #require(invoker.sent.last?.request)
        #expect(((tracksRequest["input"] as? [String: Any])?["path"] as? [String: String])?["id"] == "ra")
    }
}
