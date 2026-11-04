import Foundation
import Security

/// Where the paired device's bearer token lives. The token is a secret, so it never goes into
/// `UserDefaults`; only the non-secret connection settings (host, port, device ids) do.
protocol DeviceTokenStoring: Sendable {
    func load() -> String
    /// Stores `token`; an empty token removes the stored one.
    func save(_ token: String)
    func delete()
}

/// Keychain-backed token storage (`kSecClassGenericPassword`). The item is readable after the first
/// unlock so background refreshes work, and it is bound to this device (no backup migration),
/// because the token is registered on the desktop against this device's id.
struct KeychainDeviceTokenStore: DeviceTokenStoring {
    static var defaultService: String {
        (Bundle.main.bundleIdentifier ?? "jp.ux-labs.UXMusicMobile") + ".device-token"
    }

    private let service: String
    private let account = "paired-desktop"

    init(service: String = KeychainDeviceTokenStore.defaultService) {
        self.service = service
    }

    private var identity: [String: Any] {
        [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account,
        ]
    }

    func load() -> String {
        var query = identity
        query[kSecReturnData as String] = true
        query[kSecMatchLimit as String] = kSecMatchLimitOne
        var item: CFTypeRef?
        guard SecItemCopyMatching(query as CFDictionary, &item) == errSecSuccess,
              let data = item as? Data,
              let token = String(data: data, encoding: .utf8)
        else { return "" }
        return token
    }

    func save(_ token: String) {
        guard !token.isEmpty else {
            delete()
            return
        }
        let data = Data(token.utf8)
        let update = SecItemUpdate(
            identity as CFDictionary,
            [kSecValueData as String: data] as CFDictionary
        )
        if update == errSecItemNotFound {
            var add = identity
            add[kSecValueData as String] = data
            add[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
            SecItemAdd(add as CFDictionary, nil)
        }
    }

    func delete() {
        SecItemDelete(identity as CFDictionary)
    }
}

/// Persists `ServerConfig` with its token split out: the Codable JSON (host, port, hosts, device
/// ids) lives in `UserDefaults`, the token lives in `DeviceTokenStoring`. Shared by iOS and tvOS.
struct ServerConfigStore {
    let defaults: UserDefaults
    let tokens: any DeviceTokenStoring

    init(
        defaults: UserDefaults = .standard,
        tokens: any DeviceTokenStoring = KeychainDeviceTokenStore()
    ) {
        self.defaults = defaults
        self.tokens = tokens
    }

    /// Loads the config and removes any plaintext token that an older build left in
    /// `UserDefaults`. That token is deliberately not migrated: the device re-pairs.
    func load() -> ServerConfig {
        scrubLegacyPlaintextToken()
        guard let data = defaults.data(forKey: AppConstants.serverConfigKey),
              var config = try? JSONDecoder().decode(ServerConfig.self, from: data)
        else { return ServerConfig() }
        config.token = tokens.load()
        return config
    }

    func save(_ config: ServerConfig) {
        guard let data = try? JSONEncoder().encode(config) else { return }
        defaults.set(data, forKey: AppConstants.serverConfigKey)
        tokens.save(config.token)
    }

    func clear() {
        defaults.removeObject(forKey: AppConstants.serverConfigKey)
        tokens.delete()
    }

    private func scrubLegacyPlaintextToken() {
        guard let data = defaults.data(forKey: AppConstants.serverConfigKey),
              var object = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any],
              object.removeValue(forKey: "token") != nil,
              let scrubbed = try? JSONSerialization.data(withJSONObject: object)
        else { return }
        defaults.set(scrubbed, forKey: AppConstants.serverConfigKey)
    }
}
