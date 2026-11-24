import Foundation
import Testing
@testable import UX_Music

/// The embed operations over a fake `uxm_invoke`: what goes over the wire, and how the descriptor is read.
struct GeneratedEmbedAPITests {
    private func api(_ invoker: FakeInvoker, reply: @escaping @Sendable (_ operation: String) -> String) -> GeneratedEmbedAPI {
        let transport = ContractTransport(invoker: invoker)
        invoker.respond = { request, handle in
            let id = request["requestId"] as? String ?? ""
            let operation = request["operationId"] as? String ?? ""
            transport.deliver(completion: ContractCompletion(handle: handle, status: 0, json: successCompletion(id, operation: operation, result: reply(operation))))
        }
        return GeneratedEmbedAPI(transport: transport)
    }

    private let descriptorJSON = #"{"sessionId":"embed_1","officialVideoId":"AAAAAAAAAAA","originPolicy":"officialOnly","engineInstanceId":"engine-9","authorityEpoch":"7","deviceSequence":"5","documentUrl":"http://127.0.0.1:5000/embed/secret","expiresAt":"2026-11-05T00:05:00Z"}"#
    private let ackJSON = #"{"kind":"onlineAck","acceptedThrough":"5","directiveWatermark":"0","observationReceipts":[]}"#

    private func track(source: String) -> String {
        #"{"id":"t1","revision":"1","title":"T","artists":[],"metadata":{"artistText":"","albumArtistText":"","genreText":"","composerText":"","genres":[],"composers":[],"originalTechnicalMetadata":{"format":"flac","formatLabel":"FLAC"}},"source":\#(source),"availability":{"state":"officialPlayerRequired","localAudio":false,"remoteDeviceIds":[],"playable":true,"revision":"1"},"statistics":{"playCount":"0"}}"#
    }

    private func body(_ request: [String: Any]) -> [String: Any] { (request["input"] as? [String: Any])?["body"] as? [String: Any] ?? [:] }
    private func path(_ request: [String: Any]) -> [String: String] { (request["input"] as? [String: Any])?["path"] as? [String: String] ?? [:] }

    @Test func beginSendsTheVideoAndThePlaybackSessionAndReadsEveryDescriptorField() async throws {
        let invoker = FakeInvoker()
        let json = descriptorJSON
        let descriptor = try await api(invoker) { _ in json }.begin(videoID: "AAAAAAAAAAA", playbackSessionID: "ps_1")
        let request = try #require(invoker.sent.first?.request)
        #expect(request["operationId"] as? String == "beginEmbedSession")
        #expect(body(request)["videoId"] as? String == "AAAAAAAAAAA")
        #expect(body(request)["playbackSessionId"] as? String == "ps_1")
        #expect(descriptor == EmbedDescriptor(sessionID: "embed_1", videoID: "AAAAAAAAAAA", engineInstanceID: "engine-9", authorityEpoch: "7",
                                              deviceSequence: "5", documentURL: "http://127.0.0.1:5000/embed/secret"))
    }

    @Test func aReportIsAddressedToTheSessionAndCarriesTheEnginesIds() async throws {
        let invoker = FakeInvoker()
        let ack = ackJSON
        let report = EmbedEngineReport(sessionID: "embed_1", state: .active, kind: .position, engineInstanceID: "engine-9", authorityEpoch: "7",
                                       deviceSequence: "6", positionSeconds: 12.5, observation: nil, failureMessage: nil)
        try await api(invoker) { _ in ack }.report(report)
        let request = try #require(invoker.sent.first?.request)
        #expect(request["operationId"] as? String == "reportEmbedEngine")
        #expect(path(request) == ["id": "embed_1"])
        let sent = body(request)
        #expect(sent["sessionId"] as? String == "embed_1")
        #expect(sent["state"] as? String == "active")
        let inner = try #require(sent["report"] as? [String: Any])
        #expect(inner["kind"] as? String == "position")
        #expect(inner["engineInstanceId"] as? String == "engine-9")
        #expect(inner["authorityEpoch"] as? String == "7")
        #expect(inner["deviceSequence"] as? String == "6")
        #expect(inner["positionSeconds"] as? Double == 12.5)
        #expect(inner["observation"] == nil)
    }

    @Test func anEndedReportCarriesItsObservation() async throws {
        let invoker = FakeInvoker()
        let ack = ackJSON
        let observation = EmbedObservation(observationID: "obs_1", originDeviceID: "dev", deviceSequence: "8", playbackSessionID: "ps_1", entryID: "e3",
                                           trackID: "t3", occurredAt: Date(timeIntervalSince1970: 1_800_000_000), elapsedMilliseconds: 187_250, finishReason: "ended")
        let report = EmbedEngineReport(sessionID: "embed_1", state: .active, kind: .ended, engineInstanceID: "engine-9", authorityEpoch: "7",
                                       deviceSequence: "8", positionSeconds: 187, observation: observation, failureMessage: nil)
        try await api(invoker) { _ in ack }.report(report)
        let request = try #require(invoker.sent.first?.request)
        let inner = try #require(body(request)["report"] as? [String: Any])
        let sent = try #require(inner["observation"] as? [String: Any])
        #expect(sent["observationId"] as? String == "obs_1")
        #expect(sent["originDeviceId"] as? String == "dev")
        #expect(sent["deviceSequence"] as? String == "8")
        #expect(sent["playbackSessionId"] as? String == "ps_1")
        #expect(sent["entryId"] as? String == "e3")
        #expect(sent["trackId"] as? String == "t3")
        #expect(sent["elapsedMilliseconds"] as? Int == 187_250)
        #expect(sent["finishReason"] as? String == "ended")
    }

    @Test func aFailedReportCarriesAnError() async throws {
        let invoker = FakeInvoker()
        let ack = ackJSON
        let report = EmbedEngineReport(sessionID: "embed_1", state: .failed, kind: .failed, engineInstanceID: "engine-9", authorityEpoch: "7",
                                       deviceSequence: "9", positionSeconds: 0, observation: nil, failureMessage: "YouTube player error 150")
        try await api(invoker) { _ in ack }.report(report)
        let request = try #require(invoker.sent.first?.request)
        #expect(body(request)["state"] as? String == "failed")
        let inner = try #require(body(request)["report"] as? [String: Any])
        let error = try #require(inner["error"] as? [String: Any])
        #expect(error["message"] as? String == "YouTube player error 150")
        #expect(error["retryable"] as? Bool == false)
    }

    @Test func endingTheSessionNamesItInThePathAndTheBody() async throws {
        let invoker = FakeInvoker()
        try await api(invoker) { _ in #"{"requestId":"r","acceptedRevision":"7","commitId":"embed_1"}"# }.end(sessionID: "embed_1")
        let request = try #require(invoker.sent.first?.request)
        #expect(request["operationId"] as? String == "endEmbedSession")
        #expect(path(request) == ["id": "embed_1"])
        #expect(body(request)["id"] as? String == "embed_1")
    }

    @Test func aYouTubeTracksVideoComesFromTheContractsTrackSource() async throws {
        let invoker = FakeInvoker()
        let video = track(source: #"{"kind":"youtube","videoId":"AAAAAAAAAAA","canonicalUrl":"https://www.youtube.com/watch?v=AAAAAAAAAAA","presentationHint":"video","playback":"officialEmbed"}"#)
        let source = try await api(invoker) { _ in video }.youTubeSource(trackID: "t1")
        #expect(source == EmbedTrackSource(videoID: "AAAAAAAAAAA", hasVideo: true))
        let request = try #require(invoker.sent.first?.request)
        #expect(request["operationId"] as? String == "getTrack")
        #expect(path(request) == ["id": "t1"])
    }

    @Test func anAudioOnlyHintMeansNoVideoArea() async throws {
        let invoker = FakeInvoker()
        let audio = track(source: #"{"kind":"youtube","videoId":"BBBBBBBBBBB","canonicalUrl":"https://www.youtube.com/watch?v=BBBBBBBBBBB","presentationHint":"audioOnly","playback":"officialEmbed"}"#)
        let source = try await api(invoker) { _ in audio }.youTubeSource(trackID: "t1")
        #expect(source == EmbedTrackSource(videoID: "BBBBBBBBBBB", hasVideo: false))
    }

    @Test func aFileTrackHasNoYouTubeSource() async throws {
        let invoker = FakeInvoker()
        let file = track(source: #"{"kind":"file"}"#)
        #expect(try await api(invoker) { _ in file }.youTubeSource(trackID: "t1") == nil)
    }


    // MARK: Directives

    private func directiveJSON(_ id: String, engine: String, action: String) -> String {
        #"{"kind":"engine.directive","directiveId":"\#(id)","sessionId":"ps_1","authorityDeviceId":"a","targetDeviceId":"b","engineInstanceId":"\#(engine)","authorityEpoch":"7","directiveSequence":"3","action":\#(action)}"#
    }

    private func page(_ items: [String], next: String? = nil) -> String {
        #"{"items":[\#(items.joined(separator: ","))],"revision":"1","snapshotCursor":"c","eventWatermark":"0"\#(next.map { #","nextCursor":"\#($0)""# } ?? "")}"#
    }

    @Test func pendingDirectivesAreReadPageByPageAndKeepOnlyThisEnginesOwn() async throws {
        let invoker = FakeInvoker()
        let first = page([directiveJSON("d1", engine: "engine-9", action: #"{"kind":"play"}"#),
                          directiveJSON("x1", engine: "engine-OTHER", action: #"{"kind":"seek","positionSeconds":3}"#)], next: "n1")
        let second = page([directiveJSON("d3", engine: "engine-9", action: #"{"kind":"setVolume","volume":0.5}"#),
                           directiveJSON("d4", engine: "engine-9", action: #"{"kind":"seek","positionSeconds":8.5}"#)])
        let pages = [first, second]
        let counter = Counter()
        let directives = try await api(invoker) { _ in pages[min(counter.next(), 1)] }.pendingDirectives(playbackSessionID: "ps_1", engineInstanceID: "engine-9")
        #expect(directives.map(\.directiveID) == ["d1", "d3", "d4"])
        #expect(directives.map(\.action) == [.play, nil, .seek(8.5)])
        #expect(invoker.sent.count == 2)
        let firstRequest = try #require(invoker.sent.first?.request)
        #expect(firstRequest["operationId"] as? String == "listPlaybackDirectives")
        #expect(path(firstRequest) == ["id": "ps_1"])
        let secondQuery = try #require(((invoker.sent.last?.request["input"]) as? [String: Any])?["query"] as? [String: Any])
        #expect(secondQuery["cursor"] as? String == "n1")
    }

    @Test func pendingDirectivesStopWhenTheCursorDoesNotAdvance() async throws {
        let invoker = FakeInvoker()
        let stuck = page([directiveJSON("d1", engine: "engine-9", action: #"{"kind":"play"}"#)], next: "n1")
        let directives = try await api(invoker) { _ in stuck }.pendingDirectives(playbackSessionID: "ps_1", engineInstanceID: "engine-9")
        // The same page is read twice (the first cursor, then the repeated one is refused), never forever.
        #expect(invoker.sent.count == 2)
        #expect(directives.map(\.directiveID) == ["d1", "d1"])
    }

    @Test func pendingDirectivesStopAtAnEmptyCursor() async throws {
        let invoker = FakeInvoker()
        let emptyNext = page([directiveJSON("d1", engine: "engine-9", action: #"{"kind":"play"}"#)], next: "")
        let directives = try await api(invoker) { _ in emptyNext }.pendingDirectives(playbackSessionID: "ps_1", engineInstanceID: "engine-9")
        #expect(invoker.sent.count == 1)
        #expect(directives.map(\.directiveID) == ["d1"])
    }

    @Test func theDirectiveStreamIsScopedToTheEnginesDirectiveLane() async throws {
        let invoker = FakeInvoker()
        _ = try await api(invoker) { _ in #"{"subscriptionId":"s"}"# }.directiveFrames(engineInstanceID: "engine-9")
        let request = try #require(invoker.sent.first?.request)
        #expect(request["operationId"] as? String == "subscribeEvents")
        let query = try #require((request["input"] as? [String: Any])?["query"] as? [String: Any])
        #expect(query["topics"] as? [String] == ["engine"])
        #expect(query["lanes"] as? [String] == ["directive"])
        #expect(query["engineInstanceId"] as? String == "engine-9")
    }

    @Test func aDirectiveAckReportCarriesTheDirectiveIdSequenceAndOutcome() async throws {
        let invoker = FakeInvoker()
        let ack = ackJSON
        let applied = EmbedEngineReport(sessionID: "embed_1", state: .active, kind: .directiveAck, engineInstanceID: "engine-9", authorityEpoch: "7",
                                        deviceSequence: "9", positionSeconds: 0, observation: nil, failureMessage: nil,
                                        directiveAck: EmbedDirectiveAck(directiveID: "d1", directiveSequence: "3", outcome: .applied, failureMessage: nil))
        let failed = EmbedEngineReport(sessionID: "embed_1", state: .active, kind: .directiveAck, engineInstanceID: "engine-9", authorityEpoch: "7",
                                       deviceSequence: "10", positionSeconds: 0, observation: nil, failureMessage: nil,
                                       directiveAck: EmbedDirectiveAck(directiveID: "d2", directiveSequence: "4", outcome: .failed, failureMessage: "page gone"))
        let embed = api(invoker) { _ in ack }
        try await embed.report(applied)
        try await embed.report(failed)
        let first = try #require(body(invoker.sent[0].request)["report"] as? [String: Any])
        #expect(first["kind"] as? String == "directiveAck")
        let firstAck = try #require(first["directiveAck"] as? [String: Any])
        #expect(firstAck["directiveId"] as? String == "d1")
        #expect(firstAck["directiveSequence"] as? String == "3")
        #expect(firstAck["outcome"] as? String == "applied")
        #expect(firstAck["error"] == nil)
        let second = try #require(body(invoker.sent[1].request)["report"] as? [String: Any])
        let secondAck = try #require(second["directiveAck"] as? [String: Any])
        #expect(secondAck["outcome"] as? String == "failed")
        #expect((secondAck["error"] as? [String: Any])?["message"] as? String == "page gone")
    }

    final class Counter: @unchecked Sendable {
        private var value = -1
        func next() -> Int { value += 1; return value }
    }
}
