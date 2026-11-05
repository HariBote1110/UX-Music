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
}
