import Foundation

/// The pairing URI a peer shows (`uxmusic://pair?v=2&hosts=&port=&invitation=&secret=&spki=`, `buildPairingURI` in Go).
/// The user pastes it on the 端末 tab; `pairPeer` is tried with each host in order. The legacy form without `v=2` is refused.
struct PeerPairingURI: Equatable, Sendable {
    let hosts: [String]
    let port: Int
    let invitationID: String
    let secret: String
    let spkiFingerprint: String

    /// `host:port` for each host, the form `pairPeer` takes; an IPv6 host goes in brackets.
    var addresses: [String] {
        hosts.map { host in
            let bracketed = host.contains(":") && !host.hasPrefix("[") ? "[\(host)]" : host
            return "\(bracketed):\(port)"
        }
    }

    /// Nil unless the text is a version 2 pairing URI with at least one host, a valid port, an invitation, a secret and a pin.
    static func parse(_ text: String) -> PeerPairingURI? {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let components = URLComponents(string: trimmed), components.scheme?.lowercased() == "uxmusic",
              components.host?.lowercased() == "pair" else { return nil }
        let items = components.queryItems ?? []
        func value(_ name: String) -> String {
            (items.first { $0.name == name }?.value ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        }
        guard value("v") == "2" else { return nil }
        let hosts = value("hosts").split(separator: ",")
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        guard !hosts.isEmpty else { return nil }
        let portText = value("port")
        guard !portText.isEmpty, portText.allSatisfy({ $0 >= "0" && $0 <= "9" }), let port = Int(portText), (1...65535).contains(port) else {
            return nil
        }
        let invitationID = value("invitation")
        let secret = value("secret")
        let spki = value("spki")
        guard !invitationID.isEmpty, !secret.isEmpty, isWellFormedPin(spki) else { return nil }
        return PeerPairingURI(hosts: hosts, port: port, invitationID: invitationID, secret: secret, spkiFingerprint: spki)
    }

    /// The SPKI pin Go writes: 43 characters of unpadded base64url.
    private static func isWellFormedPin(_ value: String) -> Bool {
        value.count == 43 && value.allSatisfy { $0.isASCII && ($0.isLetter || $0.isNumber || $0 == "-" || $0 == "_") }
    }
}
