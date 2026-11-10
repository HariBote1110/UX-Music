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

/// A saved desktop has no SPKI pin (saved before pinning existed): it must be paired again by QR.
struct RemoteRepairRequiredError: LocalizedError {
    var errorDescription: String? { String(localized: "Re-pairing is required.") }
}
