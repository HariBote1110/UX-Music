import XCTest
@testable import UX_Music_Mobile

final class ServerConfigTests: XCTestCase {
    func testServerPortCandidatesPreferDefaultAndCoverHopRange() {
        XCTAssertEqual(AppConstants.serverPortCandidates, Array(8765...8774))
        XCTAssertEqual(AppConstants.serverPortCandidates.first, AppConstants.defaultServerPort)
    }

    func testBaseURLStringUsesHostWhenSet() {
        let cfg = ServerConfig(host: "192.168.0.5", port: 8765)
        XCTAssertEqual(cfg.baseURLString, "https://192.168.0.5:8765")
    }

    func testBaseURLStringUsesLocalhostWhenHostEmpty() {
        let cfg = ServerConfig(host: "", port: 9000)
        XCTAssertEqual(cfg.baseURLString, "https://localhost:9000")
    }

    func testIsConfigured() {
        XCTAssertFalse(ServerConfig(host: "", port: 8765).isConfigured)
        XCTAssertTrue(ServerConfig(host: "10.0.0.1", port: 8765).isConfigured)
    }

    /// Regression: older persisted `ServerConfig` JSON has no `fallbackHosts` key. Decoding must not fail.
    func testDecodeLegacyJSONWithoutFallbackHostsSucceeds() throws {
        let json = Data(#"{"host":"10.0.0.1","port":8765}"#.utf8)
        let cfg = try JSONDecoder().decode(ServerConfig.self, from: json)
        XCTAssertEqual(cfg.host, "10.0.0.1")
        XCTAssertEqual(cfg.port, 8765)
        XCTAssertEqual(cfg.fallbackHosts, [])
    }

    func testFallbackHostsEncodeDecodeRoundTrip() throws {
        var cfg = ServerConfig(host: "10.0.0.1", port: 8765)
        cfg.fallbackHosts = ["10.0.0.2", "desk.local"]
        let data = try JSONEncoder().encode(cfg)
        let decoded = try JSONDecoder().decode(ServerConfig.self, from: data)
        XCTAssertEqual(decoded.fallbackHosts, ["10.0.0.2", "desk.local"])
    }

    /// Equatable must ignore `fallbackHosts` so the "selected peer" checkmark in Settings keeps working
    /// after a failover promotes a different host into `fallbackHosts`.
    func testEquatableIgnoresFallbackHosts() {
        var a = ServerConfig(host: "10.0.0.1", port: 8765)
        var b = ServerConfig(host: "10.0.0.1", port: 8765)
        a.fallbackHosts = ["10.0.0.2"]
        b.fallbackHosts = []
        XCTAssertEqual(a, b)
    }

    /// The device token is a secret: it must never be written into the Codable JSON that goes to
    /// `UserDefaults` (`ServerConfigStore` keeps it in the Keychain instead).
    func testTokenIsNotPartOfTheCodableJSON() throws {
        var cfg = ServerConfig(host: "10.0.0.1", port: 8765)
        cfg.token = "secret-token"
        let data = try JSONEncoder().encode(cfg)
        XCTAssertFalse(String(decoding: data, as: UTF8.self).contains("secret-token"))
        let decoded = try JSONDecoder().decode(ServerConfig.self, from: data)
        XCTAssertEqual(decoded.token, "")
    }

    /// An old build stored the token in the JSON; decoding must ignore it rather than load it.
    func testDecodingIgnoresALegacyPlaintextToken() throws {
        let json = Data(#"{"host":"10.0.0.1","port":8765,"token":"legacy"}"#.utf8)
        let cfg = try JSONDecoder().decode(ServerConfig.self, from: json)
        XCTAssertEqual(cfg.token, "")
    }

    func testServerDeviceIdEncodeDecodeRoundTrip() throws {
        let config = ServerConfig(host: "10.0.0.1", port: 8766, serverDeviceId: "desktop-1")
        let data = try JSONEncoder().encode(config)
        let decoded = try JSONDecoder().decode(ServerConfig.self, from: data)
        XCTAssertEqual(decoded.serverDeviceId, "desktop-1")
    }

    /// Regression: older persisted JSON has no `token` key. Decoding must not fail and must default to "".
    func testDecodeLegacyJSONWithoutTokenSucceeds() throws {
        let json = Data(#"{"host":"10.0.0.1","port":8765}"#.utf8)
        let cfg = try JSONDecoder().decode(ServerConfig.self, from: json)
        XCTAssertEqual(cfg.token, "")
        XCTAssertNil(cfg.serverDeviceId)
    }

    /// Equatable must ignore `token` too — a manually re-entered or re-paired token must not break
    /// the "selected peer" checkmark comparison.
    func testEquatableIgnoresToken() {
        var a = ServerConfig(host: "10.0.0.1", port: 8765)
        var b = ServerConfig(host: "10.0.0.1", port: 8765)
        a.token = "one"
        b.token = "two"
        XCTAssertEqual(a, b)
    }

    // MARK: - preferredHost (fixed connection mode)

    /// nil by default: fresh/legacy configs stay in "auto" mode.
    func testPreferredHostDefaultsToNil() {
        XCTAssertNil(ServerConfig(host: "10.0.0.1", port: 8765).preferredHost)
    }

    func testPreferredHostEncodeDecodeRoundTrip() throws {
        var cfg = ServerConfig(host: "10.0.0.1", port: 8765)
        cfg.preferredHost = "100.116.252.72"
        let data = try JSONEncoder().encode(cfg)
        let decoded = try JSONDecoder().decode(ServerConfig.self, from: data)
        XCTAssertEqual(decoded.preferredHost, "100.116.252.72")
    }

    /// Regression: older persisted JSON has no `preferredHost` key. Decoding must not fail and must
    /// default to nil (auto mode), never accidentally lock a legacy install into fixed mode.
    func testDecodeLegacyJSONWithoutPreferredHostSucceeds() throws {
        let json = Data(#"{"host":"10.0.0.1","port":8765}"#.utf8)
        let cfg = try JSONDecoder().decode(ServerConfig.self, from: json)
        XCTAssertNil(cfg.preferredHost)
    }

    /// Equatable must ignore `preferredHost` — same rationale as `fallbackHosts`/`token`: it is a
    /// mode setting, not host identity.
    func testEquatableIgnoresPreferredHost() {
        var a = ServerConfig(host: "10.0.0.1", port: 8765)
        var b = ServerConfig(host: "10.0.0.1", port: 8765)
        a.preferredHost = "100.116.252.72"
        b.preferredHost = nil
        XCTAssertEqual(a, b)
    }

    /// `activeHost` is what `baseURLString`/connections should actually use: the preferred host
    /// when fixed mode is on, otherwise the regular `host`.
    func testActiveHostUsesPreferredHostWhenSet() {
        var cfg = ServerConfig(host: "192.168.1.182", port: 8765)
        cfg.preferredHost = "100.116.252.72"
        XCTAssertEqual(cfg.activeHost, "100.116.252.72")
        XCTAssertEqual(cfg.baseURLString, "https://100.116.252.72:8765")
    }

    func testActiveHostFallsBackToHostWhenPreferredHostNilOrBlank() {
        var cfg = ServerConfig(host: "192.168.1.182", port: 8765)
        XCTAssertEqual(cfg.activeHost, "192.168.1.182")
        cfg.preferredHost = "   "
        XCTAssertEqual(cfg.activeHost, "192.168.1.182")
    }

    // MARK: - Pairing QR (uxmusic://pair?host=&port=&secret=)

    func testPairingRequestFromPairingURL_parsesHostPortAndSecret() throws {
        let u = try XCTUnwrap(URL(string: "uxmusic://pair?host=10.0.0.2&port=8765&invitation=inv_1&secret=abc123"))
        let request = try XCTUnwrap(ServerConfig.pairingRequest(fromPairingURL: u))
        XCTAssertEqual(request.host, "10.0.0.2")
        XCTAssertEqual(request.port, 8765)
        XCTAssertEqual(request.secret, "abc123")
        XCTAssertEqual(request.invitationId, "inv_1")
    }

    func testPairingRequestFromPairingURL_defaultPort() throws {
        let u = try XCTUnwrap(URL(string: "uxmusic://pair?host=10.0.0.2&invitation=inv_1&secret=abc123"))
        let request = try XCTUnwrap(ServerConfig.pairingRequest(fromPairingURL: u))
        XCTAssertEqual(request.host, "10.0.0.2")
        XCTAssertEqual(request.port, AppConstants.defaultServerPort)
    }

    func testPairingRequestFromPairingURL_rejectsWrongHostComponent() {
        let u = URL(string: "uxmusic://other?host=1.1.1.1&port=8765&invitation=inv_1&secret=abc123")!
        XCTAssertNil(ServerConfig.pairingRequest(fromPairingURL: u))
    }

    func testPairingRequestFromPairingURL_rejectsMissingSecret() {
        let u = URL(string: "uxmusic://pair?host=10.0.0.2&port=8765")!
        XCTAssertNil(ServerConfig.pairingRequest(fromPairingURL: u))
    }

    /// The desktop no longer emits bare-token QR/URLs — only `uxmusic://pair?...&secret=` — so an
    /// `http(s)://` pairing link must not parse.
    func testPairingRequestFromPairingURL_rejectsHTTPScheme() {
        let u = URL(string: "http://192.168.1.1:8765/v1/identity?secret=abc123")!
        XCTAssertNil(ServerConfig.pairingRequest(fromPairingURL: u))
    }

    // MARK: - Multi-NIC hosts= (uxmusic://pair?host=&hosts=&port=&secret=)

    /// A desktop with several LAN NICs (Wi-Fi/Ethernet/Tailscale) embeds every reachable address in
    /// `hosts=` so the phone can probe each candidate rather than only the (possibly unreachable)
    /// primary `host=`.
    func testPairingRequestFromPairingURL_parsesHostsList() throws {
        let u = try XCTUnwrap(URL(string: "uxmusic://pair?host=192.168.1.182&hosts=192.168.1.182,192.168.0.140,100.116.252.72&port=8765&invitation=inv_1&secret=abc123"))
        let request = try XCTUnwrap(ServerConfig.pairingRequest(fromPairingURL: u))
        XCTAssertEqual(request.host, "192.168.1.182")
        XCTAssertEqual(request.hosts, ["192.168.1.182", "192.168.0.140", "100.116.252.72"])
    }

    /// Older desktop builds only emit `host=` — the candidate list must still contain that one host.
    func testPairingRequestFromPairingURL_missingHostsFallsBackToHostOnly() throws {
        let u = try XCTUnwrap(URL(string: "uxmusic://pair?host=10.0.0.2&port=8765&invitation=inv_1&secret=abc123"))
        let request = try XCTUnwrap(ServerConfig.pairingRequest(fromPairingURL: u))
        XCTAssertEqual(request.hosts, ["10.0.0.2"])
    }

    // MARK: - Invitation id

    /// A QR without an invitation id (and without a combined `<id>.<secret>`) cannot be redeemed.
    func testPairingRequestFromPairingURL_rejectsMissingInvitation() {
        let u = URL(string: "uxmusic://pair?host=10.0.0.2&port=8765&secret=abc123")!
        XCTAssertNil(ServerConfig.pairingRequest(fromPairingURL: u))
    }

    func testPairingRequestFromPairingURL_acceptsCombinedInvitationAndSecret() throws {
        let u = try XCTUnwrap(URL(string: "uxmusic://pair?host=10.0.0.2&port=8765&secret=invite_abc.s3cret"))
        let request = try XCTUnwrap(ServerConfig.pairingRequest(fromPairingURL: u))
        XCTAssertEqual(request.invitationId, "invite_abc")
        XCTAssertEqual(request.secret, "s3cret")
    }

    func testPairingCredentialParsesTypedCode() {
        XCTAssertEqual(PairingCredential.parse(invitationId: "", secret: " invite_abc.s3cret "),
                       PairingCredential(invitationId: "invite_abc", secret: "s3cret"))
        XCTAssertNil(PairingCredential.parse(invitationId: "", secret: "nodot"))
        XCTAssertNil(PairingCredential.parse(invitationId: "", secret: ".onlysecret"))
    }

    // MARK: - SPKI pin (saved host) and re-pair state

    func testDecodeLegacyJSONWithoutSPKIFingerprintHasNoPin() throws {
        let json = Data(#"{"host":"192.168.0.5","port":8765}"#.utf8)
        let cfg = try JSONDecoder().decode(ServerConfig.self, from: json)
        XCTAssertNil(cfg.spkiFingerprint)
        XCTAssertTrue(cfg.requiresRepairing)
    }

    func testSPKIFingerprintEncodeDecodeRoundTrip() throws {
        let cfg = ServerConfig(host: "192.168.0.5", port: 8765, spkiFingerprint: "-zYmWDlmX5OgHENRZDNt6S_TQj4h3KlpDKHBjjJ3BwU")
        let data = try JSONEncoder().encode(cfg)
        let decoded = try JSONDecoder().decode(ServerConfig.self, from: data)
        XCTAssertEqual(decoded.spkiFingerprint, "-zYmWDlmX5OgHENRZDNt6S_TQj4h3KlpDKHBjjJ3BwU")
        XCTAssertFalse(decoded.requiresRepairing)
    }

    func testRequiresRepairingOnlyWhenConfiguredWithoutPin() {
        XCTAssertFalse(ServerConfig().requiresRepairing)
        XCTAssertTrue(ServerConfig(host: "192.168.0.5", port: 8765).requiresRepairing)
        XCTAssertFalse(ServerConfig(host: "192.168.0.5", port: 8765, spkiFingerprint: "-zYmWDlmX5OgHENRZDNt6S_TQj4h3KlpDKHBjjJ3BwU").requiresRepairing)
    }

    func testBaseURLStringIsAlwaysHTTPS() {
        XCTAssertTrue(ServerConfig(host: "192.168.0.5", port: 8765, spkiFingerprint: "-zYmWDlmX5OgHENRZDNt6S_TQj4h3KlpDKHBjjJ3BwU").baseURLString.hasPrefix("https://"))
    }

    // MARK: - Pairing QR v2 (uxmusic://pair?v=2&hosts=&port=&invitation=&secret=&spki=)

    func testPairingRequestV2_parsesAllFieldsIncludingPin() throws {
        let u = try XCTUnwrap(URL(string: "uxmusic://pair?v=2&hosts=192.168.1.182,192.168.0.140&port=8765&invitation=invite_abc&secret=s3cret&spki=-zYmWDlmX5OgHENRZDNt6S_TQj4h3KlpDKHBjjJ3BwU"))
        let request = try XCTUnwrap(ServerConfig.pairingRequest(fromPairingURL: u))
        XCTAssertEqual(request.host, "192.168.1.182")
        XCTAssertEqual(request.hosts, ["192.168.1.182", "192.168.0.140"])
        XCTAssertEqual(request.port, 8765)
        XCTAssertEqual(request.invitationId, "invite_abc")
        XCTAssertEqual(request.secret, "s3cret")
        XCTAssertEqual(request.spkiFingerprint, "-zYmWDlmX5OgHENRZDNt6S_TQj4h3KlpDKHBjjJ3BwU")
    }

    func testPairingRequestV2_rejectsMissingPin() {
        let u = URL(string: "uxmusic://pair?v=2&hosts=192.168.1.182&port=8765&invitation=invite_abc&secret=s3cret")!
        XCTAssertNil(ServerConfig.pairingRequest(fromPairingURL: u))
    }

    func testPairingRequestV2_rejectsMalformedPin() {
        let u = URL(string: "uxmusic://pair?v=2&hosts=192.168.1.182&port=8765&invitation=invite_abc&secret=s3cret&spki=not-a-pin")!
        XCTAssertNil(ServerConfig.pairingRequest(fromPairingURL: u))
    }

    func testPairingRequestV2_rejectsUnknownVersion() {
        let u = URL(string: "uxmusic://pair?v=3&hosts=192.168.1.182&port=8765&invitation=invite_abc&secret=s3cret&spki=-zYmWDlmX5OgHENRZDNt6S_TQj4h3KlpDKHBjjJ3BwU")!
        XCTAssertNil(ServerConfig.pairingRequest(fromPairingURL: u))
    }

    /// Legacy QR (`host=`, no `v=`) still reads, but it carries no pin.
    func testPairingRequestLegacy_hasNoPin() throws {
        let u = try XCTUnwrap(URL(string: "uxmusic://pair?host=10.0.0.2&port=8765&invitation=inv_1&secret=abc123"))
        let request = try XCTUnwrap(ServerConfig.pairingRequest(fromPairingURL: u))
        XCTAssertNil(request.spkiFingerprint)
    }
}
