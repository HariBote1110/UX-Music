import Foundation
import OpenAPIRuntime
import Testing
import UXMAPIClient
import UXMAPITypes

@Suite("Operation shapes")
struct OperationShapeTests {
    @Test("readMedia 200 and 206 bodies are streamed HTTPBody, not base64 Data")
    func readMediaIsHTTPBody() {
        let body: Operations.readMedia.Output.Ok.Body = .audio__ast_(HTTPBody("abc"))
        let partial: Operations.readMedia.Output.PartialContent.Body = .audio__ast_(HTTPBody("abc"))
        #expect(type(of: try! body.audio__ast_) == HTTPBody.self)
        #expect(type(of: try! partial.audio__ast_) == HTTPBody.self)
        // Range / ETag / Content-Range / Accept-Ranges are typed headers.
        let headers = Operations.readMedia.Output.PartialContent.Headers(Content_hyphen_Range: "bytes 0-2/10", ETag: "\"x\"", Accept_hyphen_Ranges: "bytes")
        #expect(headers.Content_hyphen_Range == "bytes 0-2/10")
        _ = Operations.readMedia.Input.Headers(Range: "bytes=0-1")
    }

    @Test("readMedia body streams bytes without buffering semantics changes")
    func readMediaStreams() async throws {
        let payload = Data((0..<4096).map { UInt8($0 & 0xFF) })
        let body = HTTPBody(payload)
        var collected = Data()
        for try await chunk in body { collected.append(contentsOf: chunk) }
        #expect(collected == payload)
    }

    @Test("subscribeEvents 200 is an opaque text/event-stream HTTPBody; the runtime SSE decoder can type it")
    func sseShape() async throws {
        let body: Operations.subscribeEvents.Output.Ok.Body = .text_event_hyphen_stream(HTTPBody(
            "id: 1\ndata: {\"apiMajor\":1,\"eventId\":\"e\",\"topic\":\"queue\",\"cursor\":\"c\",\"occurredAt\":\"2026-11-02T01:02:03Z\",\"payload\":{\"kind\":\"queue.changed\",\"queueRevision\":\"27\"}}\n\n"))
        let stream = try body.text_event_hyphen_stream
        // The generator does not decode SSE: the element type is raw bytes.
        let decoder = makeDecoder()
        var count = 0
        for try await event in stream.asDecodedServerSentEventsWithJSONData(of: S.EventEnvelope.self, decoder: decoder) {
            #expect(event.id == "1")
            guard case .queue_period_changed = event.data?.payload else { Issue.record("payload"); return }
            count += 1
        }
        #expect(count == 1)
    }

    @Test("generated Client conforms to APIProtocol and exposes the five operations")
    func clientShape() {
        let client = makeClient(serverURL: URL(string: "https://localhost:1")!)
        let proto: any APIProtocol = client
        _ = proto
        #expect(Operations.listTracks.id == "listTracks")
        #expect(Operations.updateTrackMetadata.id == "updateTrackMetadata")
        #expect(Operations.subscribeEvents.id == "subscribeEvents")
        #expect(Operations.readMedia.id == "readMedia")
        #expect(Operations.invoke.id == "invoke")
    }
}
