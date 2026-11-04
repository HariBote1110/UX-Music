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

    init(
        host: String = "",
        port: Int = AppConstants.defaultServerPort,
        fallbackHosts: [String] = [],
        token: String = "",
        preferredHost: String? = nil,
        serverDeviceId: String? = nil
    ) {
        self.host = host
        self.port = port
        self.fallbackHosts = fallbackHosts
        self.token = token
        self.preferredHost = preferredHost
        self.serverDeviceId = serverDeviceId
    }

    /// The host actually used for connections: `preferredHost` when fixed mode is on (non-blank),
    /// otherwise `host`.
    var activeHost: String {
        let trimmed = preferredHost?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return trimmed.isEmpty ? host : trimmed
    }

    /// Base URL without trailing slash (matches Flutter `ServerConfig.baseUrl`).
    var baseURLString: String {
        let h = activeHost.isEmpty ? "localhost" : activeHost
        return "http://\(h):\(port)"
    }

    var isConfigured: Bool { !host.isEmpty }

    /// `token` is intentionally absent: it is stored in the Keychain, never in `UserDefaults`.
    private enum CodingKeys: String, CodingKey {
        case host, port, fallbackHosts, preferredHost, serverDeviceId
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
}

extension ServerConfig {
    /// Parses `uxmusic://pair?host=&hosts=&port=&invitation=&secret=` (QR from desktop). A scanned
    /// secret must be redeemed via `RemoteAPIClient.redeemPairingSecret`. A combined
    /// `<invitationId>.<secret>` value in `secret=` is accepted when `invitation=` is absent.
    static func pairingRequest(fromPairingURL url: URL) -> PairingRequest? {
        guard (url.scheme ?? "").lowercased() == "uxmusic" else { return nil }
        guard url.host?.lowercased() == "pair" else { return nil }
        let items = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems ?? []
        let host = (items.first { $0.name == "host" }?.value ?? "")
            .trimmingCharacters(in: .whitespacesAndNewlines)
        let port = items.first { $0.name == "port" }?.value.flatMap { Int($0) } ?? AppConstants.defaultServerPort
        let rawSecret = (items.first { $0.name == "secret" }?.value ?? "")
            .trimmingCharacters(in: .whitespacesAndNewlines)
        let rawInvitation = (items.first { $0.name == "invitation" }?.value ?? "")
            .trimmingCharacters(in: .whitespacesAndNewlines)
        guard !host.isEmpty,
              let credential = PairingCredential.parse(invitationId: rawInvitation, secret: rawSecret)
        else { return nil }
        let hostsRaw = items.first { $0.name == "hosts" }?.value ?? ""
        let hosts = hostsRaw
            .split(separator: ",")
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        return PairingRequest(
            host: host,
            port: port,
            invitationId: credential.invitationId,
            secret: credential.secret,
            hosts: hosts.isEmpty ? [host] : hosts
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
