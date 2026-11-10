import Foundation

struct ServerConfig: Codable, Sendable {
    var host: String
    var port: Int
    /// Other reachable hosts for the same desktop (e.g. from mDNS discovery or a promoted failover
    /// host), tried in order when `host` becomes unreachable. Not part of `Equatable` — see below.
    var fallbackHosts: [String] = []
    /// Device-specific bearer token, chosen by this device and registered with the desktop when the
    /// pairing invitation is redeemed. Required (as `Authorization: Bearer <token>`) by every LAN
    /// API operation except `getIdentity` and the pairing operations. It is a secret, so it is not
    /// part of the Codable JSON: `ServerConfigStore` keeps it in the Keychain. Not part of
    /// `Equatable` — see below.
    var token: String = ""
    /// The paired desktop's stable identity from `GET /v1/identity`. The pairing redeem response's
    /// `deviceId` identifies this client, so it is intentionally not used here.
    var serverDeviceId: String?
    /// User's fixed-host choice from Settings: when set (non-blank), only this host is tried —
    /// `AppModel.withFailover` does not fail over to `fallbackHosts` — so a deliberately chosen
    /// address (e.g. a Tailscale IP while away from home) never gets silently swapped out. `nil`
    /// (the default) means "auto": try `host`, then each `fallbackHosts` entry in order. Not part
    /// of `Equatable` — see below.
    var preferredHost: String?
    /// SPKI pin of the desktop's LAN HTTPS certificate (`base64url`, no padding, SHA-256 of the
    /// SubjectPublicKeyInfo), taken from the pairing QR's `spki=`. Every LAN connection is judged
    /// against it. `nil` for data saved before pinning existed: such a host must be paired again.
    /// It is never updated from mDNS.
    var spkiFingerprint: String?

    init(
        host: String = "",
        port: Int = AppConstants.defaultServerPort,
        fallbackHosts: [String] = [],
        token: String = "",
        preferredHost: String? = nil,
        serverDeviceId: String? = nil,
        spkiFingerprint: String? = nil
    ) {
        self.host = host
        self.port = port
        self.fallbackHosts = fallbackHosts
        self.token = token
        self.preferredHost = preferredHost
        self.serverDeviceId = serverDeviceId
        self.spkiFingerprint = spkiFingerprint
    }

    /// The host actually used for connections: `preferredHost` when fixed mode is on (non-blank),
    /// otherwise `host`.
    var activeHost: String {
        let trimmed = preferredHost?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return trimmed.isEmpty ? host : trimmed
    }

    /// Base URL without trailing slash. The LAN listener is HTTPS only; there is no plain-HTTP form.
    var baseURLString: String {
        let h = activeHost.isEmpty ? "localhost" : activeHost
        return "https://\(h):\(port)"
    }

    var isConfigured: Bool { !host.isEmpty }

    /// A configured host with no pin (saved before pinning) cannot be reached safely: the user must
    /// pair again by QR to obtain the pin.
    var requiresRepairing: Bool {
        isConfigured && (spkiFingerprint?.isEmpty ?? true)
    }

    /// `token` is intentionally absent: it is stored in the Keychain, never in `UserDefaults`.
    private enum CodingKeys: String, CodingKey {
        case host, port, fallbackHosts, preferredHost, serverDeviceId, spkiFingerprint
    }

    /// Custom decode so older persisted JSON (missing any of these keys) still decodes: the
    /// synthesised `Codable` conformance ignores a property's default value and requires the key
    /// to be present.
    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        host = try container.decode(String.self, forKey: .host)
        port = try container.decode(Int.self, forKey: .port)
        fallbackHosts = try container.decodeIfPresent([String].self, forKey: .fallbackHosts) ?? []
        preferredHost = try container.decodeIfPresent(String.self, forKey: .preferredHost)
        serverDeviceId = try container.decodeIfPresent(String.self, forKey: .serverDeviceId)
        spkiFingerprint = try container.decodeIfPresent(String.self, forKey: .spkiFingerprint)
    }

}

/// A scanned-but-not-yet-redeemed QR pairing payload
/// (`uxmusic://pair?host=&port=&invitation=&secret=`). `invitationId` names the invitation the
/// desktop created and `secret` is its one-time value (good for 5 minutes); both are sent to
/// `redeemPairingInvitation` together with a device-chosen token.
struct PairingRequest: Equatable, Sendable {
    var host: String
    var port: Int
    var invitationId: String
    var secret: String
    /// All LAN addresses the desktop advertised for itself (from `hosts=`), primary `host` first.
    /// A desktop with several NICs (Wi-Fi/Ethernet/Tailscale) may only be reachable from the phone
    /// on one of these — falls back to `[host]` for older QR codes without `hosts=`.
    var hosts: [String]
    /// The desktop certificate's SPKI pin (`spki=`, QR v2). `nil` for legacy QR codes, which carry
    /// no pin, so the desktop cannot be reached over HTTPS until a v2 code is scanned.
    var spkiFingerprint: String? = nil
}

extension ServerConfig {
    /// Whether `value` has the shape of an SPKI pin: SHA-256 digest (32 bytes) as unpadded
    /// base64url, which is always 43 characters.
    static func isValidSPKIFingerprint(_ value: String) -> Bool {
        value.count == 43 && value.allSatisfy { $0.isASCII && ($0.isLetter || $0.isNumber || $0 == "-" || $0 == "_") }
    }

    /// Parses the desktop QR payloads. v2 (`uxmusic://pair?v=2&hosts=&port=&invitation=&secret=&spki=`)
    /// must carry a valid `spki=`; the primary host is the first of `hosts=`. The legacy form
    /// (`uxmusic://pair?host=&hosts=&port=&invitation=&secret=`, no `v=`) is still read but has no
    /// pin. A scanned secret must be redeemed via `RemoteAPIClient.redeemPairingSecret`. A combined
    /// `<invitationId>.<secret>` value in `secret=` is accepted when `invitation=` is absent.
    static func pairingRequest(fromPairingURL url: URL) -> PairingRequest? {
        guard (url.scheme ?? "").lowercased() == "uxmusic" else { return nil }
        guard url.host?.lowercased() == "pair" else { return nil }
        let items = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems ?? []
        func value(_ name: String) -> String {
            (items.first { $0.name == name }?.value ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        }
        let version = value("v")
        guard version.isEmpty || version == "2" else { return nil }

        let hosts = value("hosts")
            .split(separator: ",")
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        let host = value("host").isEmpty ? (hosts.first ?? "") : value("host")
        let port = items.first { $0.name == "port" }?.value.flatMap { Int($0) } ?? AppConstants.defaultServerPort
        let spki = value("spki")
        let spkiFingerprint: String? = spki.isEmpty ? nil : spki
        if version == "2" {
            guard let spkiFingerprint, isValidSPKIFingerprint(spkiFingerprint) else { return nil }
        } else if let spkiFingerprint, !isValidSPKIFingerprint(spkiFingerprint) {
            return nil
        }
        guard !host.isEmpty,
              let credential = PairingCredential.parse(invitationId: value("invitation"), secret: value("secret"))
        else { return nil }
        return PairingRequest(
            host: host,
            port: port,
            invitationId: credential.invitationId,
            secret: credential.secret,
            hosts: hosts.isEmpty ? [host] : hosts,
            spkiFingerprint: spkiFingerprint
        )
    }
}

/// An invitation id plus its one-time secret. People type or paste it as `<invitationId>.<secret>`
/// (invitation ids are base64url, so they never contain a dot).
struct PairingCredential: Equatable, Sendable {
    var invitationId: String
    var secret: String

    static func parse(invitationId: String, secret: String) -> PairingCredential? {
        let secret = secret.trimmingCharacters(in: .whitespacesAndNewlines)
        let invitationId = invitationId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !secret.isEmpty else { return nil }
        if !invitationId.isEmpty {
            return PairingCredential(invitationId: invitationId, secret: secret)
        }
        let parts = secret.split(separator: ".", maxSplits: 1, omittingEmptySubsequences: false)
        guard parts.count == 2, !parts[0].isEmpty, !parts[1].isEmpty else { return nil }
        return PairingCredential(invitationId: String(parts[0]), secret: String(parts[1]))
    }
}

extension ServerConfig: Equatable {
    /// Compares only `host`/`port`: `fallbackHosts` and `token` are bookkeeping, not identity —
    /// Settings uses `==` to show a checkmark next to the currently selected discovered peer, and
    /// that must keep matching after a failover promotes a different host into `fallbackHosts`, or
    /// after the token is re-entered/re-paired.
    static func == (lhs: ServerConfig, rhs: ServerConfig) -> Bool {
        lhs.host == rhs.host && lhs.port == rhs.port
    }
}
