import XCTest
@testable import UX_Music_Mobile

final class LANPinningDelegateTests: XCTestCase {
    /// Throwaway self-signed P-256 certificate (CN=UX Music, 10 years), DER, base64.
    /// Its pin was computed by a Go program that mirrors `pinOf` in
    /// internal/pairingservice/tls.go (base64url, no padding, SHA-256 of RawSubjectPublicKeyInfo),
    /// not by the Swift code under test.
    static let certificateDERBase64 = "MIIBWTCCAQCgAwIBAgIUMqzH+Bl1cUAmRCoRzP/xVMRg6dkwCgYIKoZIzj0EAwIwEzERMA8GA1UEAwwIVVggTXVzaWMwHhcNMjYxMTEwMTYzOTI1WhcNMzYxMTA3MTYzOTI1WjATMREwDwYDVQQDDAhVWCBNdXNpYzBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABCEtP5IFJwe9wxE66cM3FIofpb687i9tTiWaJ5v90A7v5lUZr0f2yJoxni4j8davjwq01Mljwexu24v6lKGVKD6jMjAwMB0GA1UdDgQWBBQc886C/vN5OYKc+mHUQML9hiq2pDAPBgNVHRMBAf8EBTADAQH/MAoGCCqGSM49BAMCA0cAMEQCIChW6ahJwmk+JAf/k9RZ8Tr/X1QZpnMtfT/9b30W2wM+AiAfCyDFk3bQ0faxNEpsdA4EaJM7fAXQSvFDJBQD+6GQLA=="
    static let goComputedPin = "-zYmWDlmX5OgHENRZDNt6S_TQj4h3KlpDKHBjjJ3BwU"

    private func certificate() throws -> SecCertificate {
        let der = try XCTUnwrap(Data(base64Encoded: Self.certificateDERBase64))
        return try XCTUnwrap(SecCertificateCreateWithData(nil, der as CFData))
    }

    func testSPKIPinOfCertificateMatchesGoComputedPin() throws {
        XCTAssertEqual(try LANPinning.spkiPin(of: certificate()), Self.goComputedPin)
    }

    func testMatchingPinUsesCredential() {
        XCTAssertEqual(
            LANPinning.disposition(presentedPin: Self.goComputedPin, expectedPin: Self.goComputedPin),
            .useCredential
        )
    }

    func testMismatchedPinCancelsChallenge() {
        XCTAssertEqual(
            LANPinning.disposition(presentedPin: Self.goComputedPin, expectedPin: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"),
            .cancel
        )
    }

    func testMissingExpectedPinCancelsChallenge() {
        XCTAssertEqual(LANPinning.disposition(presentedPin: Self.goComputedPin, expectedPin: nil), .cancel)
    }

    func testMissingPresentedPinCancelsChallenge() {
        XCTAssertEqual(LANPinning.disposition(presentedPin: nil, expectedPin: Self.goComputedPin), .cancel)
    }

    func testDelegateCarriesExpectedPin() {
        let delegate = LANPinningDelegate(expectedSPKIPin: Self.goComputedPin)
        XCTAssertEqual(delegate.expectedSPKIPin, Self.goComputedPin)
        XCTAssertNil(LANPinningDelegate(expectedSPKIPin: nil).expectedSPKIPin)
    }

    /// Vector computed by a throwaway Go `math/big` program (outside the repo) from the same pin.
    func testVerificationPhraseMatchesGoVector() {
        XCTAssertEqual(LANPinning.verificationPhrase(pin: Self.goComputedPin), "2099 9012 1830")
    }

    /// Leading value 5 (< 10^11): the twelve digits must be zero-padded, not shortened.
    func testVerificationPhrasePadsSmallValuesWithZeros() {
        XCTAssertEqual(LANPinning.verificationPhrase(pin: "AAAAAAAFERERERERERERERERERERERERERERERERERE"), "0000 0000 0005")
    }

    func testVerificationPhraseRejectsMalformedPins() {
        XCTAssertNil(LANPinning.verificationPhrase(pin: ""))
        XCTAssertNil(LANPinning.verificationPhrase(pin: "not-a-pin"))
    }

    func testCapturingDelegateRecordsPresentedLeafPin() throws {
        let delegate = LANPinCapturingDelegate()
        XCTAssertNil(delegate.capturedPin)
        XCTAssertEqual(delegate.record(leaf: try certificate()), Self.goComputedPin)
        XCTAssertEqual(delegate.capturedPin, Self.goComputedPin)
    }

    /// The probe sends only the public identity request: GET /v1/identity, no Authorization, no body.
    /// A stub presents no TLS challenge, so no pin is recorded and the probe must refuse to report one.
    func testIdentityProbeSendsOnlyAnUnauthenticatedIdentityRequest() async {
        ProbeStubProtocol.seen = []
        ProbeStubProtocol.responseBody = ContractJSON.identity(deviceId: "desktop-1", displayName: "desk")
        let configuration = URLSessionConfiguration.ephemeral
        configuration.protocolClasses = [ProbeStubProtocol.self]
        do {
            _ = try await LANIdentityProbe(configuration: configuration).probe(baseURLString: "https://192.168.1.5:8765")
            XCTFail("a probe without a presented pin must not succeed")
        } catch {
            XCTAssertEqual(error as? LANIdentityProbeError, .noPresentedPin)
        }
        XCTAssertEqual(ProbeStubProtocol.seen.count, 1)
        let request = ProbeStubProtocol.seen.first
        XCTAssertEqual(request?.httpMethod, "GET")
        XCTAssertEqual(request?.url?.path, "/v1/identity")
        XCTAssertNil(request?.value(forHTTPHeaderField: "Authorization"))
        XCTAssertNil(request?.httpBody)
    }

    /// The full transition table is in the TV target's `TVPairingReducerTests` (the reducer is shared);
    /// these pin the iPhone-facing gate: no session starts before the phrase is matched.
    func testCodePairingReducerAwaitsPhraseAfterProbeAndStartsOnlyAfterMatch() {
        let probed = LANCodePairingReducer.reduce(.probing, .probed(spkiPin: Self.goComputedPin))
        XCTAssertEqual(probed, .awaitingPhraseConfirmation(spkiPin: Self.goComputedPin, phrase: "2099 9012 1830"))
        XCTAssertEqual(LANCodePairingReducer.reduce(probed, .phraseMatched), .starting(spkiPin: Self.goComputedPin))
        XCTAssertNil(LANCodePairingReducer.pairedPin(probed), "nothing is saved before the code is approved")
    }

    func testCodePairingCancelSavesNothingAndIgnoresLaterEvents() {
        let awaiting = LANCodePairingReducer.reduce(.probing, .probed(spkiPin: Self.goComputedPin))
        let cancelled = LANCodePairingReducer.reduce(awaiting, .cancel)
        XCTAssertEqual(cancelled, .cancelled)
        XCTAssertEqual(LANCodePairingReducer.reduce(cancelled, .phraseMatched), .cancelled)
        XCTAssertNil(LANCodePairingReducer.pairedPin(LANCodePairingReducer.reduce(cancelled, .confirmSucceeded)))
    }

    func testCodePairingPhraseMatchBeforeProbeCompletesIsIgnored() {
        XCTAssertEqual(LANCodePairingReducer.reduce(.idle, .phraseMatched), .idle)
        XCTAssertEqual(LANCodePairingReducer.reduce(.probing, .phraseMatched), .probing)
    }

    func testCodePairingProbeFailureOrMalformedPinFails() {
        XCTAssertEqual(LANCodePairingReducer.reduce(.probing, .probeFailed(message: "offline")), .failed(message: "offline"))
        guard case .failed = LANCodePairingReducer.reduce(.probing, .probed(spkiPin: "bad")) else {
            return XCTFail("a malformed pin must fail the probe")
        }
    }

    func testPinnedSessionUsesPinningDelegateAndIsCachedPerPin() {
        let first = RemoteLANURLSession.pinned(spkiFingerprint: Self.goComputedPin)
        let delegate = first.delegate as? LANPinningDelegate
        XCTAssertEqual(delegate?.expectedSPKIPin, Self.goComputedPin)
        XCTAssertTrue(first === RemoteLANURLSession.pinned(spkiFingerprint: Self.goComputedPin))
        XCTAssertFalse(first === RemoteLANURLSession.pinned(spkiFingerprint: nil))
    }
}

/// Records requests and answers `/v1/identity` only; used to prove the probe's request shape.
private final class ProbeStubProtocol: URLProtocol {
    nonisolated(unsafe) static var seen: [URLRequest] = []
    nonisolated(unsafe) static var responseBody = ""

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        ProbeStubProtocol.seen.append(request)
        let response = HTTPURLResponse(url: request.url!, statusCode: 200, httpVersion: nil, headerFields: ["Content-Type": "application/json"])!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(Self.responseBody.utf8))
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}
}

/// Answers the code-pairing requests from a queue, and records each path and request body, so the
/// tests can prove when the session is (not) started and confirmed, and that no invitation id is sent.
private final class CodePairingStubProtocol: URLProtocol {
    nonisolated(unsafe) static var paths: [String] = []
    nonisolated(unsafe) static var startBodies: [String] = []
    /// Answers for `POST /v1/pairing/sessions`.
    nonisolated(unsafe) static var startResponses: [(status: Int, json: String)] = []
    /// Answers for `POST /v1/pairing/sessions/{id}/confirm`, consumed in order; the last one repeats.
    nonisolated(unsafe) static var confirmResponses: [(status: Int, json: String)] = []
    nonisolated(unsafe) static var confirmBodies: [String] = []

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        let path = request.url?.path ?? ""
        CodePairingStubProtocol.paths.append(path)
        let body = Self.readBody(request)
        var status = 200
        var json = ContractJSON.identity(deviceId: "desktop-1", displayName: "desk")
        if path == "/v1/pairing/sessions" {
            CodePairingStubProtocol.startBodies.append(body)
            let answer = CodePairingStubProtocol.startResponses.first ?? (200, ContractJSON.envelope("startPairingSession", result: #"{"sessionId":"pair_1","state":"awaitingCode","expiresAt":"2030-11-04T10:02:00Z"}"#))
            status = answer.status
            json = answer.json
            if CodePairingStubProtocol.startResponses.count > 1 { CodePairingStubProtocol.startResponses.removeFirst() }
        } else if path.hasSuffix("/confirm") {
            CodePairingStubProtocol.confirmBodies.append(body)
            let answer = CodePairingStubProtocol.confirmResponses.first ?? (200, ContractJSON.envelope("confirmPairingSession", result: #"{"deviceId":"dev_phone","scopes":["library.read"],"createdAt":"2026-11-04T10:00:00Z","expiresAt":"2027-11-04T10:00:00Z","credentialGeneration":"1"}"#))
            status = answer.status
            json = answer.json
            if CodePairingStubProtocol.confirmResponses.count > 1 { CodePairingStubProtocol.confirmResponses.removeFirst() }
        }
        let response = HTTPURLResponse(url: request.url!, statusCode: status, httpVersion: nil, headerFields: ["Content-Type": "application/json"])!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(json.utf8))
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}

    private static func readBody(_ request: URLRequest) -> String {
        if let data = request.httpBody { return String(decoding: data, as: UTF8.self) }
        guard let stream = request.httpBodyStream else { return "" }
        stream.open()
        defer { stream.close() }
        var data = Data()
        var buffer = [UInt8](repeating: 0, count: 4096)
        while stream.hasBytesAvailable {
            let n = stream.read(&buffer, maxLength: buffer.count)
            if n <= 0 { break }
            data.append(buffer, count: n)
        }
        return String(decoding: data, as: UTF8.self)
    }
}

/// A `failure` answer as the contract sends it.
private func failureJSON(code: String, message: String) -> String {
    #"{"error":{"code":"\#(code)","message":"\#(message)","retryable":false}}"#
}

@MainActor
final class AppModelCodePairingTests: XCTestCase {
    private static let goComputedPin = "-zYmWDlmX5OgHENRZDNt6S_TQj4h3KlpDKHBjjJ3BwU"

    private func makeModel() -> AppModel {
        CodePairingStubProtocol.paths = []
        CodePairingStubProtocol.startBodies = []
        CodePairingStubProtocol.confirmBodies = []
        CodePairingStubProtocol.startResponses = []
        CodePairingStubProtocol.confirmResponses = []
        let configuration = URLSessionConfiguration.ephemeral
        configuration.protocolClasses = [CodePairingStubProtocol.self]
        let model = AppModel()
        model.urlSession = URLSession(configuration: configuration)
        model.codePairingProbe = { _ in LANPinProbeResult(spkiPin: AppModelCodePairingTests.goComputedPin, deviceId: "desktop-1") }
        model.codePairingRetryNanoseconds = 0
        return model
    }

    private var sessionPaths: [String] { CodePairingStubProtocol.paths.filter { $0 == "/v1/pairing/sessions" } }
    private var confirmPaths: [String] { CodePairingStubProtocol.paths.filter { $0.hasSuffix("/confirm") } }

    private func beginAndMatch(_ model: AppModel) async {
        await model.beginCodePairing(host: "192.168.1.5", port: 8765)
        await model.confirmCodePhrase()
    }

    func testBeginCodePairingAwaitsPhraseAndStartsNoSession() async {
        let model = makeModel()
        let before = model.serverConfig

        await model.beginCodePairing(host: "192.168.1.5", port: 8765)

        XCTAssertEqual(model.pendingCodePairing?.step, .awaitingPhraseConfirmation(spkiPin: Self.goComputedPin, phrase: "2099 9012 1830"))
        XCTAssertNil(model.pairingError)
        XCTAssertTrue(sessionPaths.isEmpty, "no session may be opened before the phrase is matched")
        XCTAssertEqual(model.serverConfig, before, "a rejected or cancelled pairing must not change the saved host")
    }

    func testPhraseMatchStartsAPinnedSessionWithoutInvitationIdAndAwaitsTheCode() async {
        let model = makeModel()

        await beginAndMatch(model)

        XCTAssertEqual(sessionPaths.count, 1)
        XCTAssertEqual(confirmPaths.count, 0, "nothing is confirmed before the code is typed")
        let body = try? JSONSerialization.jsonObject(with: Data(CodePairingStubProtocol.startBodies.first?.utf8 ?? "{}".utf8)) as? [String: Any]
        XCTAssertNil(body?["invitationId"], "the desktop picks the single open code invitation")
        XCTAssertNotNil(body?["candidate"])
        if case .awaitingCode(let pin, let sessionId, _) = model.pendingCodePairing?.step {
            XCTAssertEqual(pin, Self.goComputedPin)
            XCTAssertEqual(sessionId, "pair_1")
        } else {
            XCTFail("expected awaitingCode, got \(String(describing: model.pendingCodePairing?.step))")
        }
    }

    func testSubmittedCodeConfirmsOverThePinnedSessionAndSavesTheProbedPin() async {
        let model = makeModel()
        await beginAndMatch(model)

        let ok = await model.submitPairingCode(" 123456 ")

        XCTAssertTrue(ok)
        XCTAssertEqual(confirmPaths.count, 1)
        let body = try? JSONSerialization.jsonObject(with: Data(CodePairingStubProtocol.confirmBodies.first?.utf8 ?? "{}".utf8)) as? [String: Any]
        XCTAssertEqual(body?["code"] as? String, "123456")
        XCTAssertEqual(model.serverConfig.spkiFingerprint, Self.goComputedPin)
        XCTAssertFalse(model.serverConfig.token.isEmpty)
        XCTAssertNil(model.pendingCodePairing)
        XCTAssertNil(model.pairingError)
    }

    func testResourceBusyAtConfirmRetriesUntilTheMacApproves() async {
        let model = makeModel()
        CodePairingStubProtocol.confirmResponses = [
            (409, failureJSON(code: "resource_busy", message: "Approve on the Mac.")),
            (409, failureJSON(code: "resource_busy", message: "Approve on the Mac.")),
            (200, ContractJSON.envelope("confirmPairingSession", result: #"{"deviceId":"dev_phone","scopes":["library.read"],"createdAt":"2026-11-04T10:00:00Z","expiresAt":"2027-11-04T10:00:00Z","credentialGeneration":"1"}"#)),
        ]
        await beginAndMatch(model)

        let ok = await model.submitPairingCode("123456")

        XCTAssertTrue(ok)
        XCTAssertEqual(confirmPaths.count, 3)
        XCTAssertEqual(model.serverConfig.spkiFingerprint, Self.goComputedPin)
    }

    func testResourceBusyAtStartReportsTheOtherDeviceMessageAndSavesNothing() async {
        let model = makeModel()
        let before = model.serverConfig
        CodePairingStubProtocol.startResponses = [(409, failureJSON(code: "resource_busy", message: "busy"))]

        await beginAndMatch(model)

        XCTAssertNil(model.pendingCodePairing)
        XCTAssertEqual(model.pairingError, LANPairingSessionError.busy.message)
        XCTAssertTrue(confirmPaths.isEmpty)
        XCTAssertEqual(model.serverConfig, before)
    }

    func testNotFoundAtStartTellsThePersonToOpenTheMacCodeScreen() async {
        let model = makeModel()
        CodePairingStubProtocol.startResponses = [(404, failureJSON(code: "not_found", message: "none"))]

        await beginAndMatch(model)

        XCTAssertNil(model.pendingCodePairing)
        XCTAssertEqual(model.pairingError, LANPairingSessionError.notFound.message)
        XCTAssertFalse(model.serverConfig.isConfigured)
    }

    func testCancelCodePairingSavesNothing() async {
        let model = makeModel()
        let before = model.serverConfig
        await beginAndMatch(model)

        model.cancelCodePairing()

        XCTAssertNil(model.pendingCodePairing)
        XCTAssertTrue(confirmPaths.isEmpty)
        XCTAssertEqual(model.serverConfig, before, "a cancelled pairing must not change the saved host")
        let ok = await model.submitPairingCode("123456")
        XCTAssertFalse(ok)
    }

    /// Cancel while the Mac has not approved yet stops the retry loop: no further confirm is sent.
    func testCancelDuringApprovalStopsTheRetry() async {
        let model = makeModel()
        model.codePairingRetryNanoseconds = 20_000_000
        CodePairingStubProtocol.confirmResponses = [(409, failureJSON(code: "resource_busy", message: "approve"))]
        await beginAndMatch(model)

        let submit = Task { await model.submitPairingCode("123456") }
        try? await Task.sleep(nanoseconds: 100_000_000)
        model.cancelCodePairing()
        let ok = await submit.value
        let callsAtCancel = confirmPaths.count
        try? await Task.sleep(nanoseconds: 120_000_000)

        XCTAssertFalse(ok)
        XCTAssertEqual(confirmPaths.count, callsAtCancel, "no confirm is sent after cancel")
        XCTAssertNil(model.pendingCodePairing)
        XCTAssertFalse(model.serverConfig.isConfigured)
    }

    /// Once the session's expiry passes, the retry stops and nothing is saved.
    func testExpiredSessionStopsTheRetry() async {
        let model = makeModel()
        model.codePairingRetryNanoseconds = 10_000_000
        let soon = ISO8601DateFormatter().string(from: Date(timeIntervalSinceNow: 0.3))
        CodePairingStubProtocol.startResponses = [(200, ContractJSON.envelope("startPairingSession", result: #"{"sessionId":"pair_1","state":"awaitingCode","expiresAt":"\#(soon)"}"#))]
        CodePairingStubProtocol.confirmResponses = [(409, failureJSON(code: "resource_busy", message: "approve"))]
        await beginAndMatch(model)

        let ok = await model.submitPairingCode("123456")

        XCTAssertFalse(ok)
        XCTAssertNil(model.pendingCodePairing)
        XCTAssertEqual(model.pairingError, LANPairingSessionError.expired.message)
        XCTAssertLessThan(confirmPaths.count, 1_000, "the retry stops at the session's expiry")
        XCTAssertFalse(model.serverConfig.isConfigured)
    }

    func testProbeFailureSavesNothingAndReportsNetworkError() async {
        let model = makeModel()
        let before = model.serverConfig
        model.codePairingProbe = { _ in throw URLError(.cannotConnectToHost) }

        await model.beginCodePairing(host: "192.168.1.5", port: 8765)

        XCTAssertNil(model.pendingCodePairing)
        XCTAssertEqual(model.pairingError, localizedString("Could not reach the desktop app. Check that you are on the same Wi-Fi network."))
        XCTAssertTrue(sessionPaths.isEmpty)
        XCTAssertEqual(model.serverConfig, before, "a rejected or cancelled pairing must not change the saved host")
    }

    func testUnpinnedProbeSavesNothingAndReportsVerificationError() async {
        let model = makeModel()
        let before = model.serverConfig
        model.codePairingProbe = { _ in throw LANIdentityProbeError.noPresentedPin }

        await model.beginCodePairing(host: "192.168.1.5", port: 8765)

        XCTAssertNil(model.pendingCodePairing)
        XCTAssertEqual(model.pairingError, localizedString("Could not verify the desktop's certificate. Nothing was saved."))
        XCTAssertTrue(sessionPaths.isEmpty)
        XCTAssertEqual(model.serverConfig, before)
    }
}
