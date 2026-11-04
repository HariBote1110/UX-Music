import Foundation
import Testing
import UXMAPIClient
@testable import UX_Music

/// The generated-client-backed `PlaybackAPI` against a fake `uxm_invoke`: what goes over the wire and how replies are read.
struct GeneratedPlaybackAPITests {
    private func api(_ invoker: FakeInvoker, reply: @escaping @Sendable (_ operation: String) -> String) -> GeneratedPlaybackAPI {
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { request, handle in
            let id = request["requestId"] as? String ?? ""
            let operation = request["operationId"] as? String ?? ""
            transport.deliver(completion: ContractCompletion(handle: handle, status: 0, json: successCompletion(id, operation: operation, result: reply(operation))))
        }
        return GeneratedPlaybackAPI(transport: transport)
    }

    private let sessionWithEntry = #"""
    {"sessionId":"s1","revision":"3","state":"open","phase":"playing","authorityDeviceId":"dev","targetDeviceId":"dev","engineInstanceId":"eng","authorityEpoch":"1","bootEpoch":"boot","queueRevision":"2","executionMode":"online","directiveWatermark":"0","ackedDirectiveWatermark":"0","pendingDirectiveCount":0,"resolvedPolicy":{"shuffle":true,"repeat":"all","analysed":false},"currentEntryId":"e7","volume":0.4,"positionAnchor":{"positionMs":1500,"anchoredAt":"2026-11-05T00:00:00Z","playing":true,"rate":1}}
    """#

    @Test func theSessionCarriesTheCurrentEntryAndTheVolume() async throws {
        let invoker = FakeInvoker()
        let state = try await api(invoker) { _ in sessionWithEntry }.session(id: "s1")
        #expect(state.currentEntryID == "e7")
        #expect(state.volume == 0.4)
    }

    @Test func aSessionWithoutACurrentEntryHasNone() async throws {
        let invoker = FakeInvoker()
        let bare = sessionWithEntry.replacingOccurrences(of: #","currentEntryId":"e7","volume":0.4"#, with: "")
        let state = try await api(invoker) { _ in bare }.session(id: "s1")
        #expect(state.currentEntryID == nil)
        #expect(state.volume == nil)
    }

    @Test func theHostSessionIsReadWithTargetHost() async throws {
        let invoker = FakeInvoker()
        let page = #"{"items":[\#(sessionWithEntry)],"revision":"1","snapshotCursor":"c","eventWatermark":"0"}"#
        let state = try await api(invoker) { _ in page }.hostSession()
        #expect(state?.sessionID == "s1")
        #expect(state?.currentEntryID == "e7")
        let request = try #require(invoker.sent.first?.request)
        #expect(request["operationId"] as? String == "listPlaybackSessions")
        let query = try #require((request["input"] as? [String: Any])?["query"] as? [String: Any])
        #expect(query["target"] as? String == "host")
    }

    @Test func noHostSessionReadsAsNil() async throws {
        let invoker = FakeInvoker()
        let page = #"{"items":[],"revision":"1","snapshotCursor":"c","eventWatermark":"0"}"#
        #expect(try await api(invoker) { _ in page }.hostSession() == nil)
    }

    @Test func theQueueIsRequestedInPlayOrderAndKeptAsReturned() async throws {
        let invoker = FakeInvoker()
        let page = #"{"items":[{"entryId":"e2","trackId":"t2","position":1,"playPosition":0},{"entryId":"e1","trackId":"t1","position":0,"playPosition":1}],"revision":"1","snapshotCursor":"c","eventWatermark":"0","queueRevision":"2"}"#
        let entries = try await api(invoker) { _ in page }.queueEntries(sessionID: "s1")
        #expect(entries.map(\.entryID) == ["e2", "e1"])
        let query = try #require((invoker.sent.first?.request["input"] as? [String: Any])?["query"] as? [String: Any])
        #expect(query["order"] as? String == "play")
    }

    @Test func anAlbumIsSentAsACollectionRefWithItsRevision() async throws {
        let invoker = FakeInvoker()
        let receipt = #"{"commandId":"c1","acceptedRevision":"4","status":"applied","requestId":"r"}"#
        try await api(invoker) { _ in receipt }.replaceQueue(sessionID: "s1", expectedRevision: "3",
                                                              source: .collection(PlaybackCollection(kind: .album, id: "alb1", revision: "7")), startIndex: 2)
        let body = try #require((invoker.sent.first?.request["input"] as? [String: Any])?["body"] as? [String: Any])
        let source = try #require(body["source"] as? [String: Any])
        #expect(source["kind"] as? String == "album")
        #expect(source["id"] as? String == "alb1")
        #expect(source["revision"] as? String == "7")
        #expect(source["trackIds"] == nil)
        #expect(body["startTrackIndex"] as? Int == 2)
    }

    @Test func aPlaylistIsSentAsACollectionRef() async throws {
        let invoker = FakeInvoker()
        let receipt = #"{"commandId":"c1","acceptedRevision":"4","status":"applied","requestId":"r"}"#
        try await api(invoker) { _ in receipt }.replaceQueue(sessionID: "s1", expectedRevision: "3",
                                                              source: .collection(PlaybackCollection(kind: .playlist, id: "pl1", revision: "2")), startIndex: 0)
        let source = try #require(((invoker.sent.first?.request["input"] as? [String: Any])?["body"] as? [String: Any])?["source"] as? [String: Any])
        #expect(source["kind"] as? String == "playlist")
        #expect(source["id"] as? String == "pl1")
    }

    @Test func inlineTracksStillGoAsInlineTrackIds() async throws {
        let invoker = FakeInvoker()
        let receipt = #"{"commandId":"c1","acceptedRevision":"4","status":"applied","requestId":"r"}"#
        try await api(invoker) { _ in receipt }.replaceQueue(sessionID: "s1", expectedRevision: "3", source: .tracks(["a", "b"]), startIndex: 1)
        let source = try #require(((invoker.sent.first?.request["input"] as? [String: Any])?["body"] as? [String: Any])?["source"] as? [String: Any])
        #expect(source["kind"] as? String == "inlineTrackIds")
        #expect(source["trackIds"] as? [String] == ["a", "b"])
    }
}
