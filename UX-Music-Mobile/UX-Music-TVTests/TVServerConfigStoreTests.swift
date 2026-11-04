import XCTest
@testable import UX_Music_TV

private final class TVFailoverMockURLProtocol: URLProtocol {
    static var handler: ((URLRequest) throws -> (Data, URLResponse))?

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        guard let handler = Self.handler else {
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

/// Token persistence tests, using an isolated `UserDefaults` suite (never the real
/// `UserDefaults.standard`) so they can run repeatedly without leaking state.
final class TVServerConfigStoreTests: XCTestCase {
    private var defaults: UserDefaults!
    private var suiteName: String!
    private var tokens: TVInMemoryTokenStore!

    override func setUp() {
        super.setUp()
        tokens = TVInMemoryTokenStore()
        suiteName = "TVServerConfigStoreTests.\(UUID().uuidString)"
        defaults = UserDefaults(suiteName: suiteName)
    }

    override func tearDown() {
        TVFailoverMockURLProtocol.handler = nil
        defaults.removePersistentDomain(forName: suiteName)
        defaults = nil
        super.tearDown()
    }

    func testLoadWithoutPriorSaveReturnsUnconfiguredDefault() {
        let store = TVServerConfigStore(defaults: defaults, tokens: tokens)
        let config = store.load()
        XCTAssertFalse(config.isConfigured)
        XCTAssertEqual(config.token, "")
    }

    func testSaveThenLoadRoundTripsHostPortAndToken() {
        let store = TVServerConfigStore(defaults: defaults, tokens: tokens)
        let config = ServerConfig(
            host: "192.168.1.10",
            port: 8765,
            token: "tv-token-abc",
            serverDeviceId: "desktop-1"
        )

        store.save(config)
        let loaded = store.load()

        XCTAssertEqual(loaded.host, "192.168.1.10")
        XCTAssertEqual(loaded.port, 8765)
        XCTAssertEqual(loaded.token, "tv-token-abc")
        XCTAssertEqual(loaded.serverDeviceId, "desktop-1")
    }

    func testClearRemovesPersistedConfig() {
        let store = TVServerConfigStore(defaults: defaults, tokens: tokens)
        store.save(ServerConfig(host: "192.168.1.10", port: 8765, token: "tv-token-abc"))

        store.clear()

        XCTAssertFalse(store.load().isConfigured)
    }

    @MainActor
    func testTVWithFailoverRecoversStalePortAndPersistsIt() async throws {
        let store = TVServerConfigStore(defaults: defaults, tokens: tokens)
        store.save(ServerConfig(
            host: "desktop.invalid",
            port: 8765,
            token: "stored-token",
            serverDeviceId: "desktop-1"
        ))
        let sessionConfiguration = URLSessionConfiguration.ephemeral
        sessionConfiguration.protocolClasses = [TVFailoverMockURLProtocol.self]
        let session = URLSession(configuration: sessionConfiguration)
        let model = TVAppModel(store: store, urlSession: session)

        TVFailoverMockURLProtocol.handler = { request in
            let port = request.url?.port
            if request.url?.path == "/v1/capabilities", port == 8765 {
                throw URLError(.cannotConnectToHost)
            }
            if request.url?.path == "/v1/identity", port == 8766 {
                let data = #"{"deviceId":"desktop-1","hostname":"desk","roles":["gui"]}"#.data(using: .utf8)!
                let response = HTTPURLResponse(url: request.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!
                return (data, response)
            }
            if request.url?.path == "/v1/capabilities", port == 8766 {
                XCTAssertEqual(store.load().port, 8766)
                let response = HTTPURLResponse(url: request.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!
                return (Data(TVContractJSON.capabilities.utf8), response)
            }
            throw URLError(.cannotConnectToHost)
        }

        await model.prepareStoredConnection()

        XCTAssertEqual(model.serverConfig.port, 8766)
        XCTAssertEqual(store.load().port, 8766)
        XCTAssertTrue(model.isStoredConnectionReady)
    }
}

/// In-memory token storage so TV tests never touch the real Keychain.
final class TVInMemoryTokenStore: DeviceTokenStoring, @unchecked Sendable {
    private let lock = NSLock()
    private var token = ""
    func load() -> String { lock.lock(); defer { lock.unlock() }; return token }
    func save(_ token: String) { lock.lock(); defer { lock.unlock() }; self.token = token }
    func delete() { save("") }
}

/// Minimal contract envelopes for TV tests.
enum TVContractJSON {
    static func identity(deviceId: String, displayName: String) -> String {
        #"{"apiMajor":1,"requestId":"r","operation":"getIdentity","result":{"deviceId":"\#(deviceId)","displayName":"\#(displayName)","roles":["host"],"apiMajor":1,"contractVersion":"1.0.0","contractFingerprint":"\#(String(repeating: "a", count: 64))"},"snapshotCursor":"s","eventWatermark":"0"}"#
    }

    static let capabilities = #"{"apiMajor":1,"requestId":"r","operation":"getCapabilities","result":{"operations":[],"limits":{"maxQueueEntries":5000,"maxInlineTrackIds":5000,"maxPageSize":200,"maxBatchItems":200,"maxJsonBytes":1048576,"maxOfflineBytes":"0"},"revision":"1"},"snapshotCursor":"s","eventWatermark":"0"}"#
}
