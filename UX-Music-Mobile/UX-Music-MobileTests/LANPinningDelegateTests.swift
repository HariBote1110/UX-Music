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

    func testCodePairingReducerAwaitsPhraseAfterProbeAndRedeemsOnlyAfterMatch() {
        let probed = LANCodePairingReducer.reduce(.probing, .probed(spkiPin: Self.goComputedPin))
        XCTAssertEqual(probed, .awaitingConfirmation(spkiPin: Self.goComputedPin, phrase: "2099 9012 1830"))
        XCTAssertNil(LANCodePairingReducer.redeemPin(probed), "no secret may be sent before the match")

        let confirmed = LANCodePairingReducer.reduce(probed, .confirm)
        XCTAssertEqual(LANCodePairingReducer.redeemPin(confirmed), Self.goComputedPin)
    }

    func testCodePairingCancelSavesNothingAndIgnoresLaterConfirm() {
        let awaiting = LANCodePairingReducer.reduce(.probing, .probed(spkiPin: Self.goComputedPin))
        let cancelled = LANCodePairingReducer.reduce(awaiting, .cancel)
        XCTAssertEqual(cancelled, .cancelled)
        XCTAssertNil(LANCodePairingReducer.redeemPin(LANCodePairingReducer.reduce(cancelled, .confirm)))
    }

    func testCodePairingConfirmBeforeProbeCompletesIsIgnored() {
        XCTAssertEqual(LANCodePairingReducer.reduce(.idle, .confirm), .idle)
        XCTAssertEqual(LANCodePairingReducer.reduce(.probing, .confirm), .probing)
        XCTAssertNil(LANCodePairingReducer.redeemPin(.probing))
    }

    func testCodePairingProbeFailureOrMalformedPinReturnsToIdle() {
        XCTAssertEqual(LANCodePairingReducer.reduce(.probing, .probeFailed), .idle)
        XCTAssertEqual(LANCodePairingReducer.reduce(.probing, .probed(spkiPin: "bad")), .idle)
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

/// Answers every request with a fixed pairing identity or credential and records each path, so the
/// tests can prove when the secret-bearing redeem request is (not) sent.
private final class CodePairingStubProtocol: URLProtocol {
    nonisolated(unsafe) static var paths: [String] = []
    nonisolated(unsafe) static var redeemBody = ""

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        let path = request.url?.path ?? ""
        CodePairingStubProtocol.paths.append(path)
        let json: String
        if path == "/v1/pairing/redeem" {
            json = CodePairingStubProtocol.redeemBody
        } else {
            json = ContractJSON.identity(deviceId: "desktop-1", displayName: "desk")
        }
        let response = HTTPURLResponse(url: request.url!, statusCode: 200, httpVersion: nil, headerFields: ["Content-Type": "application/json"])!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(json.utf8))
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}
}

@MainActor
final class AppModelCodePairingTests: XCTestCase {
    private static let goComputedPin = "-zYmWDlmX5OgHENRZDNt6S_TQj4h3KlpDKHBjjJ3BwU"

    private func makeModel() -> AppModel {
        CodePairingStubProtocol.paths = []
        CodePairingStubProtocol.redeemBody = #"{"apiMajor":1,"requestId":"r","operation":"redeemPairingInvitation","result":{"deviceId":"dev_phone","scopes":["library.read"],"createdAt":"2026-11-04T10:00:00Z","expiresAt":"2027-11-04T10:00:00Z","credentialGeneration":"1"},"snapshotCursor":"s","eventWatermark":"0"}"#
        let configuration = URLSessionConfiguration.ephemeral
        configuration.protocolClasses = [CodePairingStubProtocol.self]
        let model = AppModel()
        model.urlSession = URLSession(configuration: configuration)
        model.codePairingProbe = { _ in LANPinProbeResult(spkiPin: AppModelCodePairingTests.goComputedPin, deviceId: "desktop-1") }
        return model
    }

    func testBeginCodePairingAwaitsPhraseAndSendsNoSecret() async {
        let model = makeModel()
        let before = model.serverConfig

        await model.beginCodePairing(host: "192.168.1.5", port: 8765, invitationId: "invite_abc", secret: "abc123")

        XCTAssertEqual(model.pendingCodePairing?.step, .awaitingConfirmation(spkiPin: Self.goComputedPin, phrase: "2099 9012 1830"))
        XCTAssertNil(model.pairingError)
        XCTAssertFalse(CodePairingStubProtocol.paths.contains("/v1/pairing/redeem"))
        XCTAssertEqual(model.serverConfig, before, "a rejected or cancelled pairing must not change the saved host")
    }

    func testCancelCodePairingSavesNothing() async {
        let model = makeModel()
        let before = model.serverConfig
        await model.beginCodePairing(host: "192.168.1.5", port: 8765, invitationId: "invite_abc", secret: "abc123")

        model.cancelCodePairing()

        XCTAssertNil(model.pendingCodePairing)
        XCTAssertFalse(CodePairingStubProtocol.paths.contains("/v1/pairing/redeem"))
        XCTAssertEqual(model.serverConfig, before, "a rejected or cancelled pairing must not change the saved host")
        let confirmed = await model.confirmCodePairing()
        XCTAssertFalse(confirmed)
    }

    func testConfirmCodePairingRedeemsAndSavesTheProbedPin() async {
        let model = makeModel()
        let before = model.serverConfig
        await model.beginCodePairing(host: "192.168.1.5", port: 8765, invitationId: "invite_abc", secret: "abc123")

        let ok = await model.confirmCodePairing()

        XCTAssertTrue(ok)
        XCTAssertEqual(CodePairingStubProtocol.paths.filter { $0 == "/v1/pairing/redeem" }.count, 1)
        XCTAssertEqual(model.serverConfig.spkiFingerprint, Self.goComputedPin)
        XCTAssertFalse(model.serverConfig.token.isEmpty)
        XCTAssertNil(model.pendingCodePairing)
    }

    func testProbeFailureSavesNothingAndReportsNetworkError() async {
        let model = makeModel()
        let before = model.serverConfig
        model.codePairingProbe = { _ in throw URLError(.cannotConnectToHost) }

        await model.beginCodePairing(host: "192.168.1.5", port: 8765, invitationId: "invite_abc", secret: "abc123")

        XCTAssertNil(model.pendingCodePairing)
        XCTAssertEqual(model.pairingError, localizedString("Could not reach the desktop app. Check that you are on the same Wi-Fi network."))
        XCTAssertFalse(CodePairingStubProtocol.paths.contains("/v1/pairing/redeem"))
        XCTAssertEqual(model.serverConfig, before, "a rejected or cancelled pairing must not change the saved host")
    }

    func testUnpinnedProbeSavesNothingAndReportsVerificationError() async {
        let model = makeModel()
        let before = model.serverConfig
        model.codePairingProbe = { _ in throw LANIdentityProbeError.noPresentedPin }

        await model.beginCodePairing(host: "192.168.1.5", port: 8765, invitationId: "invite_abc", secret: "abc123")

        XCTAssertNil(model.pendingCodePairing)
        XCTAssertEqual(model.pairingError, localizedString("Could not verify the desktop's certificate. Nothing was saved."))
        XCTAssertFalse(CodePairingStubProtocol.paths.contains("/v1/pairing/redeem"))
    }
}
