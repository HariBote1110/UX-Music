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

    func testPinnedSessionUsesPinningDelegateAndIsCachedPerPin() {
        let first = RemoteLANURLSession.pinned(spkiFingerprint: Self.goComputedPin)
        let delegate = first.delegate as? LANPinningDelegate
        XCTAssertEqual(delegate?.expectedSPKIPin, Self.goComputedPin)
        XCTAssertTrue(first === RemoteLANURLSession.pinned(spkiFingerprint: Self.goComputedPin))
        XCTAssertFalse(first === RemoteLANURLSession.pinned(spkiFingerprint: nil))
    }
}
