import Network
import XCTest
@testable import UX_Music_TV

final class TVRemoteHTTPMessageTests: XCTestCase {
    func testParsesGETWithoutBody() {
        let raw = "GET /v1/remote/state?x=1 HTTP/1.1\r\nHost: tv.local\r\nAuthorization: Bearer abc\r\n\r\n"
        let request = TVRemoteHTTPRequest.parse(Data(raw.utf8))
        XCTAssertEqual(request?.method, "GET")
        XCTAssertEqual(request?.path, "/v1/remote/state")
        XCTAssertEqual(request?.header("Authorization"), "Bearer abc")
        XCTAssertEqual(request?.body, Data())
    }

    func testParsesPOSTWithBody() {
        let bodyJSON = "{\"action\":\"seek\",\"value\":12.5}"
        let raw = "POST /v1/remote/command HTTP/1.1\r\nContent-Type: application/json\r\nContent-Length: \(bodyJSON.utf8.count)\r\n\r\n\(bodyJSON)"
        let request = TVRemoteHTTPRequest.parse(Data(raw.utf8))
        XCTAssertEqual(request?.method, "POST")
        XCTAssertEqual(request?.path, "/v1/remote/command")
        XCTAssertEqual(request.map { String(data: $0.body, encoding: .utf8) ?? "" }, bodyJSON)
    }

    func testReturnsNilWhenHeadersIncomplete() {
        let raw = "GET /v1/identity HTTP/1.1\r\nHost: tv.local\r\n"
        XCTAssertNil(TVRemoteHTTPRequest.parse(Data(raw.utf8)))
    }

    func testReturnsNilWhenBodyShorterThanContentLength() {
        let raw = "POST /v1/remote/command HTTP/1.1\r\nContent-Length: 20\r\n\r\n{\"action\":\"toggle\"}"
        XCTAssertNil(TVRemoteHTTPRequest.parse(Data(raw.utf8)))
    }

    func testResponseJSONIncludesStatusLineAndContentLength() {
        let data = TVRemoteHTTPResponse.json(["ok": true])
        let text = String(data: data, encoding: .utf8) ?? ""
        XCTAssertTrue(text.hasPrefix("HTTP/1.1 200 OK\r\n"))
        XCTAssertTrue(text.contains("Content-Type: application/json"))
        XCTAssertTrue(text.contains("\"ok\":true") || text.contains("\"ok\" : true"))
    }

    func testUnauthorizedResponseUses401() {
        let data = TVRemoteHTTPResponse.unauthorized()
        let text = String(data: data, encoding: .utf8) ?? ""
        XCTAssertTrue(text.hasPrefix("HTTP/1.1 401 Unauthorized\r\n"))
    }

    func testPayloadTooLargeResponseUses413() {
        let data = TVRemoteHTTPResponse.payloadTooLarge()
        let text = String(data: data, encoding: .utf8) ?? ""
        XCTAssertTrue(text.hasPrefix("HTTP/1.1 413 Payload Too Large\r\n"))
        XCTAssertTrue(text.contains("Content-Type: application/json"))
    }

    func testEvaluateBufferEnforcesMaxBytesBeforeAndAfterCompletion() {
        let smallValid = Data("GET /v1/identity HTTP/1.1\r\n\r\n".utf8)
        let smallIncomplete = Data("GET /v1/identity HTTP/1.1\r\n".utf8)
        let oversizedIncomplete = Data(repeating: 0x41, count: 65)
        let oversizedValid = Data("POST /v1/remote/command HTTP/1.1\r\nContent-Length: 40\r\n\r\n".utf8)
            + Data(repeating: 0x41, count: 40)

        XCTAssertEqual(
            TVRemoteHTTPRequest.evaluateBuffer(smallIncomplete, maxBytes: 64),
            .incomplete
        )
        XCTAssertEqual(
            TVRemoteHTTPRequest.evaluateBuffer(smallValid, maxBytes: 64),
            .complete(TVRemoteHTTPRequest(method: "GET", path: "/v1/identity", headers: [:], body: Data()))
        )
        XCTAssertEqual(
            TVRemoteHTTPRequest.evaluateBuffer(oversizedIncomplete, maxBytes: 64),
            .payloadTooLarge
        )
        XCTAssertEqual(
            TVRemoteHTTPRequest.evaluateBuffer(oversizedValid, maxBytes: 64),
            .payloadTooLarge
        )
    }
}

@MainActor
final class TVRemoteControlServerLimitsTests: XCTestCase {
    func testServerReturns413AndCancelsWhenAccumulatedChunksExceedMaxBytes() async throws {
        let player = MusicPlayerService()
        let server = TVRemoteControlServer(
            player: player,
            token: "secret",
            deviceName: "Living Room",
            maxRequestBytes: 64,
            receiveTimeout: 5
        )
        let connection = MockTVRemoteConnection()

        server.handleConnection(connection)
        XCTAssertEqual(connection.receiveCallCount, 1)

        connection.deliverChunk(Data("POST /v1/remote/command HTTP/1.1\r\nHost: ".utf8))
        try await Task.sleep(nanoseconds: 20_000_000)
        XCTAssertEqual(connection.receiveCallCount, 2)
        XCTAssertTrue(connection.sentResponses.isEmpty)

        connection.deliverChunk(Data(repeating: 0x41, count: 40))
        try await Task.sleep(nanoseconds: 50_000_000)

        XCTAssertEqual(connection.sentResponses.count, 1)
        let responseText = String(data: connection.sentResponses[0], encoding: .utf8) ?? ""
        XCTAssertTrue(responseText.hasPrefix("HTTP/1.1 413 Payload Too Large\r\n"), "got: \(responseText)")
        XCTAssertEqual(connection.cancelCallCount, 1)
        XCTAssertEqual(connection.receiveCallCount, 2, "must not keep reading after 413")
    }

    func testServerCancelsConnectionWhenReceiveTimesOut() async throws {
        let player = MusicPlayerService()
        let server = TVRemoteControlServer(
            player: player,
            token: "secret",
            deviceName: "Living Room",
            maxRequestBytes: 65_536,
            receiveTimeout: 0.08
        )
        let connection = MockTVRemoteConnection()

        server.handleConnection(connection)
        connection.deliverChunk(Data("GET /v1/identity HTTP/1.1\r\n".utf8)) // incomplete header

        try await Task.sleep(nanoseconds: 250_000_000)

        XCTAssertTrue(connection.sentResponses.isEmpty, "timed-out incomplete request must not send a response")
        XCTAssertGreaterThanOrEqual(connection.cancelCallCount, 1, "connection must be cancelled on receive timeout")
    }

    func testServerCancelsReceiveTimeoutAfterValidRequestCompletes() async throws {
        let player = MusicPlayerService()
        let server = TVRemoteControlServer(
            player: player,
            token: "secret",
            deviceName: "Living Room",
            maxRequestBytes: 65_536,
            receiveTimeout: 0.1
        )
        let connection = MockTVRemoteConnection()

        server.handleConnection(connection)
        connection.deliverChunk(Data("GET /v1/identity HTTP/1.1\r\n\r\n".utf8))
        try await Task.sleep(nanoseconds: 30_000_000)

        XCTAssertEqual(connection.sentResponses.count, 1)
        let responseText = String(data: connection.sentResponses[0], encoding: .utf8) ?? ""
        XCTAssertTrue(responseText.hasPrefix("HTTP/1.1 200 OK\r\n"))
        XCTAssertEqual(connection.cancelCallCount, 1)

        // Wait past receiveTimeout: the cancelled timer must not fire a second cancel().
        try await Task.sleep(nanoseconds: 200_000_000)
        XCTAssertEqual(connection.cancelCallCount, 1, "timeout timer must be cancelled once request finishes")
    }
}

private final class MockTVRemoteConnection: TVRemoteClientConnection, @unchecked Sendable {
    private let lock = NSLock()
    private var pendingReceive: (@Sendable (Data?, NWConnection.ContentContext?, Bool, NWError?) -> Void)?
    private(set) var receiveCallCount = 0
    private(set) var cancelCallCount = 0
    private(set) var sentResponses: [Data] = []

    func start(queue: DispatchQueue) {}

    func receive(
        minimumIncompleteLength: Int,
        maximumLength: Int,
        completion: @escaping @Sendable (Data?, NWConnection.ContentContext?, Bool, NWError?) -> Void
    ) {
        lock.lock()
        receiveCallCount += 1
        pendingReceive = completion
        lock.unlock()
    }

    func deliverChunk(_ data: Data, isComplete: Bool = false) {
        lock.lock()
        let handler = pendingReceive
        pendingReceive = nil
        lock.unlock()
        handler?(data, nil, isComplete, nil)
    }

    func sendResponse(_ content: Data, completion: @escaping @Sendable () -> Void) {
        lock.lock()
        sentResponses.append(content)
        lock.unlock()
        completion()
    }

    func cancel() {
        lock.lock()
        cancelCallCount += 1
        let handler = pendingReceive
        pendingReceive = nil
        lock.unlock()
        handler?(nil, nil, false, NWError.posix(.ECANCELED))
    }
}
