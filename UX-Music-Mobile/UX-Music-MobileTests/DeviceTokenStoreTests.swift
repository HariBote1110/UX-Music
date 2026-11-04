import XCTest
@testable import UX_Music_Mobile

/// In-memory stand-in so `ServerConfigStore` tests never touch the real Keychain.
final class InMemoryDeviceTokenStore: DeviceTokenStoring, @unchecked Sendable {
    private let lock = NSLock()
    private var token = ""

    func load() -> String { lock.lock(); defer { lock.unlock() }; return token }
    func save(_ token: String) { lock.lock(); defer { lock.unlock() }; self.token = token }
    func delete() { save("") }
}

final class KeychainDeviceTokenStoreTests: XCTestCase {
    private var store: KeychainDeviceTokenStore!

    override func setUp() {
        super.setUp()
        store = KeychainDeviceTokenStore(service: "jp.ux-labs.tests.device-token.\(UUID().uuidString)")
    }

    override func tearDown() {
        store.delete()
        store = nil
        super.tearDown()
    }

    func testStartsEmpty() {
        XCTAssertEqual(store.load(), "")
    }

    func testSavesAndLoadsTheToken() {
        store.save("secret-token")
        XCTAssertEqual(store.load(), "secret-token")
    }

    func testSavingAgainReplacesTheToken() {
        store.save("first")
        store.save("second")
        XCTAssertEqual(store.load(), "second")
    }

    func testSavingAnEmptyTokenRemovesIt() {
        store.save("secret-token")
        store.save("")
        XCTAssertEqual(store.load(), "")
    }

    func testDeleteRemovesTheToken() {
        store.save("secret-token")
        store.delete()
        XCTAssertEqual(store.load(), "")
    }
}

final class ServerConfigStoreTests: XCTestCase {
    private var defaults: UserDefaults!
    private var suiteName: String!
    private var tokens: InMemoryDeviceTokenStore!

    override func setUp() {
        super.setUp()
        suiteName = "ServerConfigStoreTests.\(UUID().uuidString)"
        defaults = UserDefaults(suiteName: suiteName)
        tokens = InMemoryDeviceTokenStore()
    }

    override func tearDown() {
        defaults.removePersistentDomain(forName: suiteName)
        super.tearDown()
    }

    private func makeStore() -> ServerConfigStore {
        ServerConfigStore(defaults: defaults, tokens: tokens)
    }

    func testSaveKeepsTheTokenOutOfUserDefaults() throws {
        makeStore().save(ServerConfig(host: "192.168.1.5", port: 8765, token: "device-token", serverDeviceId: "dev_host"))

        let data = try XCTUnwrap(defaults.data(forKey: AppConstants.serverConfigKey))
        let json = try XCTUnwrap(JSONSerialization.jsonObject(with: data) as? [String: Any])
        XCTAssertNil(json["token"])
        XCTAssertFalse(String(decoding: data, as: UTF8.self).contains("device-token"))
        XCTAssertEqual(json["host"] as? String, "192.168.1.5")
        XCTAssertEqual(json["serverDeviceId"] as? String, "dev_host")
        XCTAssertEqual(tokens.load(), "device-token")
    }

    func testLoadRestoresHostFromDefaultsAndTokenFromTheTokenStore() {
        let store = makeStore()
        store.save(ServerConfig(host: "192.168.1.5", port: 9000, token: "device-token", serverDeviceId: "dev_host"))

        let loaded = makeStore().load()

        XCTAssertEqual(loaded.host, "192.168.1.5")
        XCTAssertEqual(loaded.port, 9000)
        XCTAssertEqual(loaded.serverDeviceId, "dev_host")
        XCTAssertEqual(loaded.token, "device-token")
    }

    func testLoadDeletesALegacyPlaintextTokenWithoutMigratingIt() throws {
        let legacy = #"{"host":"10.0.0.2","port":8765,"fallbackHosts":[],"token":"old-plaintext","serverDeviceId":"dev_host"}"#
        defaults.set(Data(legacy.utf8), forKey: AppConstants.serverConfigKey)

        let loaded = makeStore().load()

        XCTAssertEqual(loaded.host, "10.0.0.2")
        XCTAssertEqual(loaded.token, "", "the old token is not migrated: the device must pair again")
        XCTAssertEqual(tokens.load(), "")
        let data = try XCTUnwrap(defaults.data(forKey: AppConstants.serverConfigKey))
        XCTAssertFalse(String(decoding: data, as: UTF8.self).contains("old-plaintext"))
        let json = try XCTUnwrap(JSONSerialization.jsonObject(with: data) as? [String: Any])
        XCTAssertNil(json["token"])
        XCTAssertEqual(json["host"] as? String, "10.0.0.2")
    }

    func testClearRemovesBothTheConfigAndTheToken() {
        let store = makeStore()
        store.save(ServerConfig(host: "192.168.1.5", port: 8765, token: "device-token"))

        store.clear()

        XCTAssertNil(defaults.data(forKey: AppConstants.serverConfigKey))
        XCTAssertEqual(tokens.load(), "")
        XCTAssertFalse(makeStore().load().isConfigured)
    }

    func testSavingAConfigWithoutATokenRemovesTheStoredToken() {
        let store = makeStore()
        store.save(ServerConfig(host: "192.168.1.5", port: 8765, token: "device-token"))
        store.save(ServerConfig(host: "192.168.1.5", port: 8765, token: ""))
        XCTAssertEqual(tokens.load(), "")
    }
}
