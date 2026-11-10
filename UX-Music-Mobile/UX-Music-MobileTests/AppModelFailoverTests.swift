import XCTest
@testable import UX_Music_Mobile

private final class FailoverMockURLProtocol: URLProtocol {
    static var handler: ((URLRequest) throws -> (Data, URLResponse))?

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        guard let handler = FailoverMockURLProtocol.handler else {
            client?.urlProtocolDidFinishLoading(self)
            return
        }
        do {
            let (data, response) = try handler(request)
            client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
            client?.urlProtocol(self, didLoad: data)
            client?.urlProtocolDidFinishLoading(self)
        } catch {
            client?.urlProtocol(self, didFailWithError: error)
        }
    }

    override func stopLoading() {}
}

@MainActor
final class AppModelFailoverTests: XCTestCase {
    override func tearDown() {
        FailoverMockURLProtocol.handler = nil
        super.tearDown()
    }

    private func sessionWithMock() -> URLSession {
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [FailoverMockURLProtocol.self]
        return URLSession(configuration: config)
    }

    /// Primary host is unreachable (`URLError`); the fallback host succeeds and is promoted to primary.
    func testWithFailover_promotesFallbackHostOnURLError() async throws {
        let model = AppModel()
        model.urlSession = sessionWithMock()
        model.serverConfig = ServerConfig(host: "primary.invalid", port: 8765)
        model.serverConfig.spkiFingerprint = "-zYmWDlmX5OgHENRZDNt6S_TQj4h3KlpDKHBjjJ3BwU"
        model.serverConfig.fallbackHosts = ["fallback.invalid"]

        FailoverMockURLProtocol.handler = { req in
            if req.url?.host == "primary.invalid" {
                throw URLError(.cannotConnectToHost)
            }
            let data = Data(ContractJSON.identity(deviceId: "dev_desktop", displayName: "desk").utf8)
            let res = HTTPURLResponse(url: req.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!
            return (data, res)
        }

        let hostname = try await model.withFailover { client in try await client.ping() }

        XCTAssertEqual(hostname, "desk")
        XCTAssertEqual(model.serverConfig.host, "fallback.invalid")
        XCTAssertEqual(model.serverConfig.fallbackHosts, ["primary.invalid"])
    }

    /// An HTTP-status error means the server was reached — failover must not kick in.
    func testWithFailover_doesNotFailoverOnHTTPStatusError() async throws {
        let model = AppModel()
        model.urlSession = sessionWithMock()
        model.serverConfig = ServerConfig(host: "primary.invalid", port: 8765)
        model.serverConfig.spkiFingerprint = "-zYmWDlmX5OgHENRZDNt6S_TQj4h3KlpDKHBjjJ3BwU"
        model.serverConfig.fallbackHosts = ["fallback.invalid"]

        var attemptedHosts: [String] = []

        do {
            _ = try await model.withFailover { client in
                _ = client
                attemptedHosts.append("primary.invalid")
                throw RemoteAPIError.httpStatus(500)
            }
            XCTFail("Expected httpStatus error to propagate")
        } catch let error as RemoteAPIError {
            switch error {
            case .httpStatus(let code):
                XCTAssertEqual(code, 500)
            case .server:
                XCTFail("expected .httpStatus(500), got .server")
            }
        }

        XCTAssertEqual(attemptedHosts, ["primary.invalid"])
        XCTAssertEqual(model.serverConfig.host, "primary.invalid")
    }

    /// No fallback hosts configured and the primary fails: the error propagates.
    func testWithFailover_propagatesErrorWhenNoFallbackAvailable() async throws {
        let model = AppModel()
        model.urlSession = sessionWithMock()
        model.serverConfig = ServerConfig(host: "primary.invalid", port: 8765)
        model.serverConfig.spkiFingerprint = "-zYmWDlmX5OgHENRZDNt6S_TQj4h3KlpDKHBjjJ3BwU"

        FailoverMockURLProtocol.handler = { _ in
            throw URLError(.cannotConnectToHost)
        }

        do {
            _ = try await model.withFailover { client in try await client.ping() }
            XCTFail("Expected failure")
        } catch {
            XCTAssertEqual((error as? URLError)?.code, .cannotConnectToHost)
        }
        XCTAssertEqual(model.serverConfig.host, "primary.invalid")
    }

    func testWithFailover_recoversStalePortByMatchingServerIdentityAndPersistsPort() async throws {
        let previousData = UserDefaults.standard.data(forKey: AppConstants.serverConfigKey)
        defer {
            if let previousData {
                UserDefaults.standard.set(previousData, forKey: AppConstants.serverConfigKey)
            } else {
                UserDefaults.standard.removeObject(forKey: AppConstants.serverConfigKey)
            }
        }

        let model = AppModel()
        model.urlSession = sessionWithMock()
        model.serverConfig = ServerConfig(
            host: "desktop.invalid",
            port: 8765,
            token: "stored-token",
            serverDeviceId: "desktop-1"
        )
        model.serverConfig.spkiFingerprint = "-zYmWDlmX5OgHENRZDNt6S_TQj4h3KlpDKHBjjJ3BwU"

        FailoverMockURLProtocol.handler = { req in
            let port = req.url?.port
            if req.url?.path == "/v1/capabilities", port == 8765 {
                throw URLError(.cannotConnectToHost)
            }
            if req.url?.path == "/v1/identity", port == 8766 {
                let data = Data(ContractJSON.identity(deviceId: "desktop-1", displayName: "desk").utf8)
                let res = HTTPURLResponse(url: req.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!
                return (data, res)
            }
            if req.url?.path == "/v1/capabilities", port == 8766 {
                let persisted = UserDefaults.standard.data(forKey: AppConstants.serverConfigKey)
                    .flatMap { try? JSONDecoder().decode(ServerConfig.self, from: $0) }
                XCTAssertEqual(persisted?.port, 8766)
                let data = Data(ContractJSON.capabilities.utf8)
                let res = HTTPURLResponse(url: req.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!
                return (data, res)
            }
            throw URLError(.cannotConnectToHost)
        }

        _ = try await model.withFailover { try await $0.verifyAuthorised() }

        XCTAssertEqual(model.serverConfig.port, 8766)
        let persisted = try XCTUnwrap(UserDefaults.standard.data(forKey: AppConstants.serverConfigKey))
        let persistedConfig = try JSONDecoder().decode(ServerConfig.self, from: persisted)
        XCTAssertEqual(persistedConfig.port, 8766)
    }

    func testWithFailover_doesNotHuntPortsAfterUnauthorized() async throws {
        let model = AppModel()
        model.urlSession = sessionWithMock()
        model.serverConfig = ServerConfig(
            host: "desktop.invalid",
            port: 8765,
            token: "stored-token",
            serverDeviceId: "desktop-1"
        )
        model.serverConfig.spkiFingerprint = "-zYmWDlmX5OgHENRZDNt6S_TQj4h3KlpDKHBjjJ3BwU"
        var attemptedPorts: [Int] = []
        FailoverMockURLProtocol.handler = { req in
            attemptedPorts.append(req.url?.port ?? 0)
            let data = #"{"error":{"code":"unauthenticated","message":"Unauthorized","retryable":false}}"#.data(using: .utf8)!
            let res = HTTPURLResponse(url: req.url!, statusCode: 401, httpVersion: nil, headerFields: nil)!
            return (data, res)
        }

        do {
            _ = try await model.withFailover { try await $0.verifyAuthorised() }
            XCTFail("Expected unauthorized error")
        } catch RemoteAPIError.server(let code, _) {
            XCTAssertEqual(code, "unauthenticated")
        }

        XCTAssertEqual(attemptedPorts, [8765])
        XCTAssertEqual(model.serverConfig.port, 8765)
    }

    // MARK: - Fixed connection mode (preferredHost)

    /// Fixed mode (`preferredHost` set): a failure on that host must propagate as an error rather
    /// than trying any `fallbackHosts` entry, even though some exist.
    func testWithFailover_fixedModeDoesNotTryFallbackHosts() async throws {
        let model = AppModel()
        model.urlSession = sessionWithMock()
        model.serverConfig = ServerConfig(host: "192.168.1.182", port: 8765)
        model.serverConfig.spkiFingerprint = "-zYmWDlmX5OgHENRZDNt6S_TQj4h3KlpDKHBjjJ3BwU"
        model.serverConfig.fallbackHosts = ["192.168.0.140"]
        model.serverConfig.preferredHost = "100.116.252.72"

        var attemptedHosts: [String] = []
        FailoverMockURLProtocol.handler = { req in
            attemptedHosts.append(req.url?.host ?? "")
            throw URLError(.cannotConnectToHost)
        }

        do {
            _ = try await model.withFailover { client in try await client.ping() }
            XCTFail("Expected failure")
        } catch {
            XCTAssertEqual((error as? URLError)?.code, .cannotConnectToHost)
        }

        XCTAssertEqual(Set(attemptedHosts), Set(["100.116.252.72"]))
        // Fixed mode must not rewrite `host`/`fallbackHosts` on failure.
        XCTAssertEqual(model.serverConfig.host, "192.168.1.182")
        XCTAssertEqual(model.serverConfig.fallbackHosts, ["192.168.0.140"])
    }

    /// Fixed mode may recover a changed port, but every initial and recovery request must stay on
    /// the explicitly selected host.
    func testWithFailover_fixedModePortRecoveryOnlyProbesPreferredHost() async throws {
        let model = AppModel()
        model.urlSession = sessionWithMock()
        model.serverConfig = ServerConfig(
            host: "192.168.1.182",
            port: 8765,
            token: "stored-token",
            preferredHost: "100.116.252.72"
        )
        model.serverConfig.spkiFingerprint = "-zYmWDlmX5OgHENRZDNt6S_TQj4h3KlpDKHBjjJ3BwU"
        model.serverConfig.fallbackHosts = ["192.168.0.140"]

        var attemptedHosts: [String] = []
        FailoverMockURLProtocol.handler = { req in
            attemptedHosts.append(req.url?.host ?? "")
            let port = req.url?.port
            if req.url?.path == "/v1/capabilities", port == 8765 {
                throw URLError(.cannotConnectToHost)
            }
            if req.url?.path == "/v1/identity", port == 8766 {
                let data = Data(ContractJSON.identity(deviceId: "desktop-1", displayName: "desk").utf8)
                let res = HTTPURLResponse(url: req.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!
                return (data, res)
            }
            if req.url?.path == "/v1/capabilities", port == 8766 {
                let res = HTTPURLResponse(url: req.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!
                return (Data(ContractJSON.capabilities.utf8), res)
            }
            throw URLError(.cannotConnectToHost)
        }

        _ = try await model.withFailover { try await $0.verifyAuthorised() }

        XCTAssertEqual(Set(attemptedHosts), Set(["100.116.252.72"]))
        XCTAssertEqual(model.serverConfig.port, 8766)
        XCTAssertEqual(model.serverConfig.host, "192.168.1.182")
        XCTAssertEqual(model.serverConfig.fallbackHosts, ["192.168.0.140"])
    }

    /// Fixed mode succeeding must not promote the preferred host into `host` — there is nothing to
    /// fail over to, so `host`/`fallbackHosts` stay untouched.
    func testWithFailover_fixedModeSucceedsWithoutRewritingHost() async throws {
        let model = AppModel()
        model.urlSession = sessionWithMock()
        model.serverConfig = ServerConfig(host: "192.168.1.182", port: 8765)
        model.serverConfig.spkiFingerprint = "-zYmWDlmX5OgHENRZDNt6S_TQj4h3KlpDKHBjjJ3BwU"
        model.serverConfig.fallbackHosts = ["192.168.0.140"]
        model.serverConfig.preferredHost = "100.116.252.72"

        FailoverMockURLProtocol.handler = { req in
            XCTAssertEqual(req.url?.host, "100.116.252.72")
            let data = Data(ContractJSON.identity(deviceId: "dev_desktop", displayName: "desk").utf8)
            let res = HTTPURLResponse(url: req.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!
            return (data, res)
        }

        let hostname = try await model.withFailover { client in try await client.ping() }

        XCTAssertEqual(hostname, "desk")
        XCTAssertEqual(model.serverConfig.host, "192.168.1.182")
        XCTAssertEqual(model.serverConfig.fallbackHosts, ["192.168.0.140"])
    }

    // MARK: - Multi-NIC QR pairing (uxmusic://pair?host=&hosts=&port=&secret=)

    /// The primary `host=` is unreachable but a `hosts=` candidate is: `applyPairingURL` must probe
    /// every candidate (like Discovery/`withFailover` do) rather than only trying the first one, and
    /// must save the reachable host as primary with the rest tucked into `fallbackHosts`.
    func testApplyPairingURL_probesHostsListAndSavesReachableHostAsPrimary() async throws {
        let model = AppModel()
        model.urlSession = sessionWithMock()

        FailoverMockURLProtocol.handler = { req in
            if req.url?.host == "192.168.1.182" {
                throw URLError(.cannotConnectToHost)
            }
            if req.url?.path == "/v1/pairing/redeem" {
                XCTAssertEqual(req.url?.host, "192.168.0.140")
                let data = Data(ContractJSON.envelope("redeemPairingInvitation", result: #"{"deviceId":"dev_phone","scopes":["library.read"],"createdAt":"2026-11-04T10:00:00Z","expiresAt":"2027-11-04T10:00:00Z","credentialGeneration":"1"}"#).utf8)
                let res = HTTPURLResponse(url: req.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!
                return (data, res)
            }
            let data = Data(ContractJSON.identity(deviceId: "desktop-1", displayName: "desk").utf8)
            let res = HTTPURLResponse(url: req.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!
            return (data, res)
        }

        let url = try XCTUnwrap(URL(string: "uxmusic://pair?v=2&hosts=192.168.1.182,192.168.0.140&port=8765&invitation=invite_abc&secret=abc123&spki=-zYmWDlmX5OgHENRZDNt6S_TQj4h3KlpDKHBjjJ3BwU"))
        let ok = await model.applyPairingURL(url)

        XCTAssertTrue(ok)
        XCTAssertEqual(model.serverConfig.host, "192.168.0.140")
        XCTAssertFalse(model.serverConfig.token.isEmpty, "the device-chosen token is kept for the session")
        XCTAssertEqual(KeychainDeviceTokenStore().load(), model.serverConfig.token, "and stored in the Keychain")
        XCTAssertEqual(model.serverConfig.serverDeviceId, "desktop-1")
        XCTAssertEqual(model.serverConfig.fallbackHosts, ["192.168.1.182"])
        XCTAssertNil(model.pairingError)
    }

    /// None of the QR's candidate hosts are reachable: `pairingError` must tell the user to check
    /// their network rather than failing silently.
    func testApplyPairingURL_allHostsUnreachableSetsNetworkError() async throws {
        let model = AppModel()
        model.urlSession = sessionWithMock()

        FailoverMockURLProtocol.handler = { _ in
            throw URLError(.cannotConnectToHost)
        }

        let url = try XCTUnwrap(URL(string: "uxmusic://pair?v=2&hosts=192.168.1.182,192.168.0.140&port=8765&invitation=invite_abc&secret=abc123&spki=-zYmWDlmX5OgHENRZDNt6S_TQj4h3KlpDKHBjjJ3BwU"))
        let ok = await model.applyPairingURL(url)

        XCTAssertFalse(ok)
        XCTAssertEqual(model.pairingError, localizedString("Could not reach the desktop app. Check that you are on the same Wi-Fi network."))
    }

    /// A malformed or outdated QR (fails `ServerConfig.pairingRequest`) must not fail silently —
    /// `pairingError` must be set so the UI can surface it.
    func testApplyPairingURL_parseFailureSetsPairingError() async throws {
        let model = AppModel()
        model.urlSession = sessionWithMock()

        let url = try XCTUnwrap(URL(string: "uxmusic://pair?host=192.168.1.182"))
        let ok = await model.applyPairingURL(url)

        XCTAssertFalse(ok)
        XCTAssertEqual(model.pairingError, localizedString("Could not read the QR code. Please update the desktop app to the latest version."))
    }

    /// A saved desktop without an SPKI pin (saved before pinning) is never contacted: the caller
    /// gets the re-pair error instead of a connection attempt.
    func testWithFailover_savedHostWithoutPinRequiresRepairing() async {
        let model = AppModel()
        model.serverConfig = ServerConfig(host: "192.168.1.182", port: 8765, token: "tok")
        var contacted = false
        do {
            _ = try await model.withFailover { _ -> Bool in
                contacted = true
                return true
            }
            XCTFail("expected re-pair error")
        } catch is RemoteRepairRequiredError {
            XCTAssertFalse(contacted)
        } catch {
            XCTFail("unexpected error \(error)")
        }
    }
}
