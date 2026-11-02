import CryptoKit
import Foundation
import Security

/// SPKI pin: SHA-256 over the DER SubjectPublicKeyInfo of a certificate, as base64url without padding
/// (43 characters). This is what the pairing QR carries and what the Go server prints.
public enum SPKIPin {
    /// DER SubjectPublicKeyInfo prefix up to (and including) the BIT STRING header, for an uncompressed EC point.
    /// `SecKeyCopyExternalRepresentation` returns only the bare X9.63 point (04 || X || Y), which is NOT SPKI.
    private static let p256Header = Data([
        0x30, 0x59, 0x30, 0x13, 0x06, 0x07, 0x2A, 0x86, 0x48, 0xCE, 0x3D, 0x02, 0x01,
        0x06, 0x08, 0x2A, 0x86, 0x48, 0xCE, 0x3D, 0x03, 0x01, 0x07, 0x03, 0x42, 0x00,
    ])
    private static let p384Header = Data([
        0x30, 0x76, 0x30, 0x10, 0x06, 0x07, 0x2A, 0x86, 0x48, 0xCE, 0x3D, 0x02, 0x01,
        0x06, 0x05, 0x2B, 0x81, 0x04, 0x00, 0x22, 0x03, 0x62, 0x00,
    ])

    /// The DER SubjectPublicKeyInfo of an EC P-256 / P-384 certificate; nil for any other key type (fail closed).
    public static func spkiDER(of certificate: SecCertificate) -> Data? {
        guard let key = SecCertificateCopyKey(certificate),
              let point = SecKeyCopyExternalRepresentation(key, nil) as Data? else { return nil }
        switch point.count {
        case 65 where point.first == 0x04: return p256Header + point
        case 97 where point.first == 0x04: return p384Header + point
        default: return nil
        }
    }

    public static func fingerprint(of certificate: SecCertificate) -> String? {
        spkiDER(of: certificate).map(base64url(sha256:))
    }

    /// Diagnostic only: the (wrong) hash of the bare key representation.
    public static func rawKeyFingerprint(of certificate: SecCertificate) -> String? {
        guard let key = SecCertificateCopyKey(certificate),
              let point = SecKeyCopyExternalRepresentation(key, nil) as Data? else { return nil }
        return base64url(sha256: point)
    }

    public static func base64url(sha256 data: Data) -> String {
        Data(SHA256.hash(data: data)).base64EncodedString()
            .replacingOccurrences(of: "+", with: "-")
            .replacingOccurrences(of: "/", with: "_")
            .replacingOccurrences(of: "=", with: "")
    }
}
