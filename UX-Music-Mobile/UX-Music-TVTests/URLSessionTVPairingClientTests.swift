import XCTest
@testable import UX_Music_TV

/// Exercises `URLSessionTVPairingClient` against stubbed `startPairingSession` /
/// `confirmPairingSession` responses.
final class URLSessionTVPairingClientTests: XCTestCase {
    static let pin = "-zYmWDlmX5OgHENRZDNt6S_TQj4h3KlpDKHBjjJ3BwU"
    private final class Stub: URLProtocol {
        nonisolated(unsafe) static var handler: ((URLRequest, Data) -> (Int, String))?
        nonisolated(unsafe) static var seen: [(request: URLRequest, body: Data)] = []

        override class func canInit(with request: URLRequest) -> Bool { true }
        override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

        override func startLoading() {
            var body = request.httpBody ?? Data()
            if body.isEmpty, let stream = request.httpBodyStream {
                stream.open()
                var buffer = [UInt8](repeating: 0, count: 4096)
                while stream.hasBytesAvailable {
                    let n = stream.read(&buffer, maxLength: buffer.count)
                    if n <= 0 { break }
                    body.append(buffer, count: n)
                }
                stream.close()
            }
            Stub.seen.append((request, body))
            let (status, json) = Stub.handler?(request, body) ?? (500, "{}")
            let response = HTTPURLResponse(url: request.url!, statusCode: status, httpVersion: nil, headerFields: ["Content-Type": "application/json"])!
            client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
            client?.urlProtocol(self, didLoad: Data(json.utf8))
            client?.urlProtocolDidFinishLoading(self)
        }

        override func stopLoading() {}
    }

    private func makeClient() -> URLSessionTVPairingClient {
        let configuration = URLSessionConfiguration.ephemeral
        configuration.protocolClasses = [Stub.self]
        return URLSessionTVPairingClient(session: URLSession(configuration: configuration))
    }

    override func setUp() {
        super.setUp()
        Stub.handler = nil
        Stub.seen = []
    }

    func testStartPostsCandidateAndNonceWithoutAnInvitationId() async throws {
        Stub.handler = { _, _ in
            (200, #"{"apiMajor":1,"requestId":"r","operation":"startPairingSession","result":{"sessionId":"pair_1","state":"awaitingCode","expiresAt":"2026-11-04T10:02:00Z"},"snapshotCursor":"s","eventWatermark":"0"}"#)
        }

        let started = try await makeClient().start(
            baseURL: "http://192.168.1.5:8765",
            spkiFingerprint: Self.pin,
            deviceId: "dev_tv",
            displayName: "Living room"
        )

        XCTAssertEqual(started.sessionId, "pair_1")
        XCTAssertEqual(started.expiresAt, ISO8601DateFormatter().date(from: "2026-11-04T10:02:00Z"))
        let seen = try XCTUnwrap(Stub.seen.first)
        XCTAssertEqual(seen.request.httpMethod, "POST")
        XCTAssertEqual(seen.request.url?.path, "/v1/pairing/sessions")
        XCTAssertNil(seen.request.value(forHTTPHeaderField: "Authorization"))
        let body = try XCTUnwrap(JSONSerialization.jsonObject(with: seen.body) as? [String: Any])
        XCTAssertNil(body["invitationId"], "the desktop picks the single open code invitation")
        XCTAssertFalse((body["nonce"] as? String ?? "").isEmpty)
        let candidate = try XCTUnwrap(body["candidate"] as? [String: Any])
        XCTAssertEqual(candidate["deviceId"] as? String, "dev_tv")
        XCTAssertEqual(candidate["displayName"] as? String, "Living room")
        XCTAssertEqual(candidate["roles"] as? [String], ["receiver"])
    }

    func testConfirmSendsCodeAndTheDeviceChosenTokenAndReturnsThatToken() async throws {
        Stub.handler = { _, _ in
            (200, #"{"apiMajor":1,"requestId":"r","operation":"confirmPairingSession","result":{"deviceId":"dev_tv","scopes":["library.read"],"createdAt":"2026-11-04T10:00:00Z","expiresAt":"2027-11-04T10:00:00Z","credentialGeneration":"1"},"snapshotCursor":"s","eventWatermark":"0"}"#)
        }
        let token = String(repeating: "A", count: 43)

        let confirmed = try await makeClient().confirm(
            baseURL: "http://192.168.1.5:8765",
            spkiFingerprint: Self.pin,
            sessionId: "pair_1",
            code: "654321",
            replacementToken: token
        )

        XCTAssertEqual(confirmed, TVPairingConfirmed(deviceId: "dev_tv", token: token))
        let seen = try XCTUnwrap(Stub.seen.first)
        XCTAssertEqual(seen.request.url?.path, "/v1/pairing/sessions/pair_1/confirm")
        let body = try XCTUnwrap(JSONSerialization.jsonObject(with: seen.body) as? [String: Any])
        XCTAssertEqual(body["sessionId"] as? String, "pair_1")
        XCTAssertEqual(body["code"] as? String, "654321")
        XCTAssertEqual(body["replacementToken"] as? String, token)
    }

    func testResourceBusyAnswerBecomesBusy() async {
        Stub.handler = { _, _ in
            (409, #"{"error":{"code":"resource_busy","message":"Approve on the Mac.","retryable":true}}"#)
        }
        do {
            _ = try await makeClient().confirm(baseURL: "http://192.168.1.5:8765", spkiFingerprint: Self.pin, sessionId: "pair_1", code: "1", replacementToken: "t")
            XCTFail("expected a failure")
        } catch {
            XCTAssertEqual(error as? LANPairingSessionError, .busy)
        }
    }

    func testNotFoundAnswerBecomesNotFound() async {
        Stub.handler = { _, _ in
            (404, #"{"error":{"code":"not_found","message":"Invitation expired.","retryable":false}}"#)
        }
        do {
            _ = try await makeClient().start(baseURL: "http://192.168.1.5:8765", spkiFingerprint: Self.pin, deviceId: "dev_tv", displayName: "TV")
            XCTFail("expected a failure")
        } catch {
            XCTAssertEqual(error as? LANPairingSessionError, .notFound)
        }
    }

    func testOtherFailureResponseCarriesTheServerMessage() async {
        Stub.handler = { _, _ in
            (400, #"{"error":{"code":"invalid_request","message":"Bad candidate.","retryable":false}}"#)
        }
        do {
            _ = try await makeClient().start(baseURL: "http://192.168.1.5:8765", spkiFingerprint: Self.pin, deviceId: "dev_tv", displayName: "TV")
            XCTFail("expected a failure")
        } catch {
            XCTAssertEqual(error as? LANPairingSessionError, .rejected("Bad candidate."))
        }
    }

    func testMalformedSuccessBodyIsAnInvalidResponse() async {
        Stub.handler = { _, _ in (200, #"{"unexpected":true}"#) }
        do {
            _ = try await makeClient().start(baseURL: "http://192.168.1.5:8765", spkiFingerprint: Self.pin, deviceId: "dev_tv", displayName: "TV")
            XCTFail("expected a failure")
        } catch {
            XCTAssertEqual(error as? LANPairingSessionError, .invalidResponse)
        }
    }
}
