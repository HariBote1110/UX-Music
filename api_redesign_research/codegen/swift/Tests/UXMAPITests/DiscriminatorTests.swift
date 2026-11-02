import Foundation
import OpenAPIRuntime
import Testing
import UXMAPITypes

@Suite("oneOf discriminator dispatch")
struct DiscriminatorTests {
    private func decode<T: Decodable>(_ type: T.Type, _ file: String) throws -> T {
        try makeDecoder().decode(type, from: Fixtures.data(file))
    }

    @Test func trackSource() throws {
        guard case let .file(f) = try decode(S.Track.self, "valid/Track.local.json").source else { Issue.record("file"); return }
        #expect(f.fileExtension == "flac")
        guard case let .youtube(y) = try decode(S.Track.self, "valid/Track.youtube.json").source else { Issue.record("youtube"); return }
        #expect(!y.videoId.isEmpty)
        #expect(type(of: y.canonicalUrl) == String.self) // format: uri stays String, not URL
    }

    @Test func errorDetails() throws {
        guard case .validation = try decode(S.ApiError.self, "valid/ApiError.validation.json").details else { Issue.record("validation"); return }
        guard case .capability = try decode(S.ApiError.self, "valid/ApiError.capability.json").details else { Issue.record("capability"); return }
    }

    @Test func callResponse() throws {
        guard case .success = try decode(S.CallResponse.self, "valid/CallResponse.success.json") else { Issue.record("success"); return }
        guard case .failure = try decode(S.CallResponse.self, "valid/CallResponse.failure.json") else { Issue.record("failure"); return }
    }

    @Test func eventPayload() throws {
        guard case .queue_period_changed = try decode(S.EventEnvelope.self, "valid/EventEnvelope.queue.json").payload else { Issue.record("queue.changed"); return }
        guard case .job_period_progressed = try decode(S.EventEnvelope.self, "valid/EventEnvelope.job.json").payload else { Issue.record("job.progressed"); return }
    }

    @Test func jobResult() throws {
        guard case .scan = try decode(S.Job.self, "valid/Job.scan.json").result else { Issue.record("scan"); return }
        guard case .discRip = try decode(S.Job.self, "valid/Job.discRip.json").result else { Issue.record("discRip"); return }
    }

    @Test func mediaResolution() throws {
        guard case let .ready(r) = try decode(S.MediaResolution.self, "valid/MediaResolution.ready.json") else { Issue.record("ready"); return }
        #expect(type(of: r.byteSize) == String.self)
        guard case .preparing = try decode(S.MediaResolution.self, "valid/MediaResolution.preparing.json") else { Issue.record("preparing"); return }
        guard case .unavailable = try decode(S.MediaResolution.self, "valid/MediaResolution.unavailable.json") else { Issue.record("unavailable"); return }
    }

    @Test("unknown discriminator value throws, missing discriminator throws")
    func unknownAndMissingDiscriminator() throws {
        #expect(throws: DecodingError.self) {
            _ = try makeDecoder().decode(S.TrackSource.self, from: Data(#"{"kind":"vinyl"}"#.utf8))
        }
        #expect(throws: DecodingError.self) {
            _ = try makeDecoder().decode(S.TrackSource.self, from: Data(#"{"fileExtension":"flac"}"#.utf8))
        }
    }

    @Test("CallRequest.payload is an open object container")
    func callRequestPayload() throws {
        let request = try decode(S.CallRequest.self, "valid/CallRequest.invoke.json")
        #expect(request.payload.additionalProperties.value["limit"] as? Int == 2)
    }
}
