import CryptoKit
import Foundation
import Security

/// What a server-trust challenge should do after the leaf certificate's pin was compared.
enum LANPinningDisposition: Equatable {
    case useCredential
    case cancel
}

/// SPKI pinning for the desktop's LAN HTTPS listener. The desktop serves a self-signed certificate
/// and hands its pin out in the pairing QR (`spki=`); the pin is `base64url(no padding)` of the
/// SHA-256 of the certificate's SubjectPublicKeyInfo, exactly as the Go host computes it.
enum LANPinning {
    /// DER prefix of a SubjectPublicKeyInfo for an uncompressed P-256 public key
    /// (id-ecPublicKey + prime256v1). The 65-byte uncompressed point follows it.
    static let p256SPKIHeader: [UInt8] = [
        0x30, 0x59, 0x30, 0x13, 0x06, 0x07, 0x2a, 0x86, 0x48, 0xce, 0x3d, 0x02, 0x01,
        0x06, 0x08, 0x2a, 0x86, 0x48, 0xce, 0x3d, 0x03, 0x01, 0x07, 0x03, 0x42, 0x00,
    ]

    /// Pin of the certificate's public key, or `nil` when the key is not an ECDSA P-256 key
    /// (the only kind the desktop issues). `SecKeyCopyExternalRepresentation` yields the raw point,
    /// not the SPKI, so the fixed header is prepended before hashing.
    static func spkiPin(of certificate: SecCertificate) -> String? {
        guard let key = SecCertificateCopyKey(certificate),
              let attributes = SecKeyCopyAttributes(key) as? [String: Any],
              attributes[kSecAttrKeyType as String] as? String == kSecAttrKeyTypeECSECPrimeRandom as String,
              attributes[kSecAttrKeySizeInBits as String] as? Int == 256,
              let point = SecKeyCopyExternalRepresentation(key, nil) as Data?,
              point.count == 65,
              point.first == 0x04
        else { return nil }
        let spki = Data(p256SPKIHeader) + point
        let digest = Data(SHA256.hash(data: spki))
        return digest.base64EncodedString()
            .replacingOccurrences(of: "+", with: "-")
            .replacingOccurrences(of: "/", with: "_")
            .replacingOccurrences(of: "=", with: "")
    }

    /// Accepts only an exact match against a configured pin. A missing pin on either side cancels:
    /// there is never a fallback to plain HTTP or to unpinned trust.
    static func disposition(presentedPin: String?, expectedPin: String?) -> LANPinningDisposition {
        guard let presentedPin, let expectedPin, !expectedPin.isEmpty, presentedPin == expectedPin else {
            return .cancel
        }
        return .useCredential
    }
}

/// `URLSessionDelegate` that trusts a LAN host only when its leaf certificate's SPKI pin matches
/// `expectedSPKIPin`. Built without a pin (`nil`) it rejects every server, so an unpaired or
/// legacy configuration cannot connect.
final class LANPinningDelegate: NSObject, URLSessionDelegate {
    let expectedSPKIPin: String?

    init(expectedSPKIPin: String?) {
        self.expectedSPKIPin = expectedSPKIPin
        super.init()
    }

    func urlSession(
        _ session: URLSession,
        didReceive challenge: URLAuthenticationChallenge,
        completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void
    ) {
        guard challenge.protectionSpace.authenticationMethod == NSURLAuthenticationMethodServerTrust,
              let trust = challenge.protectionSpace.serverTrust
        else {
            completionHandler(.cancelAuthenticationChallenge, nil)
            return
        }
        let leaf = (SecTrustCopyCertificateChain(trust) as? [SecCertificate])?.first
        let presentedPin = leaf.flatMap(LANPinning.spkiPin(of:))
        switch LANPinning.disposition(presentedPin: presentedPin, expectedPin: expectedSPKIPin) {
        case .useCredential:
            completionHandler(.useCredential, URLCredential(trust: trust))
        case .cancel:
            completionHandler(.cancelAuthenticationChallenge, nil)
        }
    }
}

extension LANPinning {
    /// Verification phrase shown on both screens for code-mode pairing. The first six bytes of the
    /// 32-byte pin, read big-endian, mod 10^12, as twelve zero-padded digits in groups of four.
    /// Nil when `pin` does not decode to 32 bytes. Go computes the same value.
    static func verificationPhrase(pin: String) -> String? {
        guard let raw = decodeBase64URL(pin), raw.count == 32 else { return nil }
        var value: UInt64 = 0
        for byte in raw.prefix(6) {
            value = value << 8 | UInt64(byte)
        }
        let digits = String(value % 1_000_000_000_000)
        let padded = String(repeating: "0", count: 12 - digits.count) + digits
        let chars = Array(padded)
        return "\(String(chars[0..<4])) \(String(chars[4..<8])) \(String(chars[8..<12]))"
    }

    /// Unpadded base64url to bytes; rejects anything outside the base64url alphabet.
    private static func decodeBase64URL(_ value: String) -> Data? {
        guard value.allSatisfy({ $0.isASCII && ($0.isLetter || $0.isNumber || $0 == "-" || $0 == "_") }) else {
            return nil
        }
        var standard = value
            .replacingOccurrences(of: "-", with: "+")
            .replacingOccurrences(of: "_", with: "/")
        while standard.count % 4 != 0 {
            standard += "="
        }
        return Data(base64Encoded: standard)
    }
}

/// Records the leaf pin a server presents. Used only by `LANIdentityProbe`, never for a request that
/// carries a credential: it accepts the presented certificate so the person can compare its phrase.
final class LANPinCapturingDelegate: NSObject, URLSessionDelegate {
    private let lock = NSLock()
    private var pin: String?

    var capturedPin: String? {
        lock.lock()
        defer { lock.unlock() }
        return pin
    }

    /// Records the SPKI pin of `leaf`, returning it when the key is an ECDSA P-256 key.
    @discardableResult
    func record(leaf: SecCertificate) -> String? {
        guard let presented = LANPinning.spkiPin(of: leaf) else { return nil }
        lock.lock()
        pin = presented
        lock.unlock()
        return presented
    }

    func urlSession(
        _ session: URLSession,
        didReceive challenge: URLAuthenticationChallenge,
        completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void
    ) {
        guard challenge.protectionSpace.authenticationMethod == NSURLAuthenticationMethodServerTrust,
              let trust = challenge.protectionSpace.serverTrust,
              let leaf = (SecTrustCopyCertificateChain(trust) as? [SecCertificate])?.first,
              record(leaf: leaf) != nil
        else {
            completionHandler(.cancelAuthenticationChallenge, nil)
            return
        }
        completionHandler(.useCredential, URLCredential(trust: trust))
    }
}

/// What the identity probe learnt about a host before any secret is sent.
struct LANPinProbeResult: Equatable, Sendable {
    let spkiPin: String
    let deviceId: String
}

enum LANIdentityProbeError: LocalizedError, Equatable {
    /// The host answered but presented no P-256 certificate to pin.
    case noPresentedPin

    var errorDescription: String? {
        String(localized: "Could not verify the desktop's certificate. Nothing was saved.")
    }
}

/// The only network call available before a code is confirmed: the public `GET /v1/identity`, sent with
/// no token, no secret and no body. Its session is discarded after the single request.
struct LANIdentityProbe {
    let configuration: URLSessionConfiguration

    init(configuration: URLSessionConfiguration = RemoteLANURLSession.makeConfiguration(requestTimeout: 5, resourceTimeout: 10)) {
        self.configuration = configuration
    }

    func probe(baseURLString: String) async throws -> LANPinProbeResult {
        let delegate = LANPinCapturingDelegate()
        let session = URLSession(configuration: configuration, delegate: delegate, delegateQueue: nil)
        defer { session.finishTasksAndInvalidate() }
        let identity = try await RemoteAPIClient(baseURLString: baseURLString, token: "", session: session).fetchIdentity()
        guard let pin = delegate.capturedPin else { throw LANIdentityProbeError.noPresentedPin }
        return LANPinProbeResult(spkiPin: pin, deviceId: identity.deviceId)
    }
}

/// Code-mode pairing, shared by the iPhone manual entry and the TV:
/// probe the host's pin → show the phrase → the person matches it → `startPairingSession` under that
/// pin (no invitation id: the desktop picks its single open code invitation) → the person types the
/// code the Mac shows → `confirmPairingSession`, retried while the Mac has not approved yet →
/// `paired`. Nothing is saved unless the step reaches `paired`.
enum LANCodePairingStep: Equatable, Sendable {
    case idle
    case probing
    case awaitingPhraseConfirmation(spkiPin: String, phrase: String)
    case starting(spkiPin: String)
    case awaitingCode(spkiPin: String, sessionId: String, expiresAt: Date)
    case confirming(spkiPin: String, sessionId: String, expiresAt: Date)
    case awaitingApproval(spkiPin: String, sessionId: String, expiresAt: Date)
    case paired(spkiPin: String)
    case failed(message: String)
    case cancelled
}

enum LANCodePairingEvent: Equatable, Sendable {
    case begin
    case probed(spkiPin: String)
    case probeFailed(message: String)
    case phraseMatched
    case sessionStarted(sessionId: String, expiresAt: Date)
    case startFailed(message: String)
    case codeSubmitted
    case confirmSucceeded
    /// The Mac has not approved the session yet (`resource_busy`); the caller waits and retries.
    case approvalPending
    case retryDue
    case confirmFailed(message: String)
    /// The session's expiry passed before the code was approved.
    case expired(message: String)
    case cancel
    case reset
}

enum LANCodePairingReducer {
    static func reduce(_ step: LANCodePairingStep, _ event: LANCodePairingEvent) -> LANCodePairingStep {
        switch (step, event) {
        case (_, .reset):
            return .idle
        case (.paired, _):
            // Final: a late cancel or retry cannot undo a completed pairing (only `reset` leaves it).
            return step
        case (_, .cancel):
            return .cancelled
        case (.idle, .begin), (.failed, .begin), (.cancelled, .begin):
            return .probing

        case (.probing, .probed(let pin)):
            guard let phrase = LANPinning.verificationPhrase(pin: pin) else {
                return .failed(message: LANIdentityProbeError.noPresentedPin.localizedDescription)
            }
            return .awaitingPhraseConfirmation(spkiPin: pin, phrase: phrase)
        case (.probing, .probeFailed(let message)):
            return .failed(message: message)

        case (.awaitingPhraseConfirmation(let pin, _), .phraseMatched):
            return .starting(spkiPin: pin)

        case (.starting(let pin), .sessionStarted(let sessionId, let expiresAt)):
            return .awaitingCode(spkiPin: pin, sessionId: sessionId, expiresAt: expiresAt)
        case (.starting, .startFailed(let message)):
            return .failed(message: message)

        case (.awaitingCode(let pin, let sessionId, let expiresAt), .codeSubmitted),
             (.awaitingApproval(let pin, let sessionId, let expiresAt), .retryDue):
            return .confirming(spkiPin: pin, sessionId: sessionId, expiresAt: expiresAt)
        case (.confirming(let pin, _, _), .confirmSucceeded):
            return .paired(spkiPin: pin)
        case (.confirming(let pin, let sessionId, let expiresAt), .approvalPending):
            return .awaitingApproval(spkiPin: pin, sessionId: sessionId, expiresAt: expiresAt)
        case (.confirming, .confirmFailed(let message)), (.awaitingApproval, .confirmFailed(let message)):
            return .failed(message: message)

        case (.awaitingCode, .expired(let message)),
             (.confirming, .expired(let message)),
             (.awaitingApproval, .expired(let message)):
            return .failed(message: message)

        default:
            return step
        }
    }

    /// The pin a secret may be saved under. Only a paired step yields one.
    static func pairedPin(_ step: LANCodePairingStep) -> String? {
        if case .paired(let pin) = step { return pin }
        return nil
    }

    /// The phrase to match with the desktop, while the person is asked to match it.
    static func phrase(_ step: LANCodePairingStep) -> String? {
        if case .awaitingPhraseConfirmation(_, let phrase) = step { return phrase }
        return nil
    }
}

/// A saved desktop has no SPKI pin (saved before pinning existed): it must be paired again by QR.
struct RemoteRepairRequiredError: LocalizedError {
    var errorDescription: String? { String(localized: "Re-pairing is required.") }
}
