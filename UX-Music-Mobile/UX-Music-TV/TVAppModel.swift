import Combine
import Foundation

/// Persists the paired `ServerConfig` for the TV app: host settings in `UserDefaults`, the device
/// token in the Keychain (`ServerConfigStore`, shared with the iOS app). `defaults` and `tokens` are
/// injectable so tests never touch the real `UserDefaults.standard` or Keychain.
typealias TVServerConfigStore = ServerConfigStore

/// Lightweight observable coordinator for the TV app's discovery + pairing screens
/// (Phase 1-2). Deliberately not a port of the iOS `AppModel` — only the state this app's
/// current screens need.
@MainActor
final class TVAppModel: ObservableObject {
    @Published private(set) var pairingState: TVPairingState = .idle
    @Published private(set) var serverConfig: ServerConfig
    @Published private(set) var isStoredConnectionReady: Bool

    let discovery: LANDiscoveryService
    /// Test seam: when set, every LAN request uses this session instead of the pinned one.
    var urlSession: URLSession?

    /// The session for a LAN request to the desktop pinned by `spkiFingerprint`.
    func lanSession(spkiFingerprint: String?) -> URLSession {
        urlSession ?? RemoteLANURLSession.pinned(spkiFingerprint: spkiFingerprint)
    }
    private let pairingClient: TVPairingClient
    private let store: TVServerConfigStore
    private var discoveryForwarding: AnyCancellable?
    /// Delay before `.paired` auto-advances to `.idle` (see `pair(with:)`). Injectable so tests
    /// can pass `0` and observe the transition without waiting on a real clock.
    private let successAdvanceDelayNanoseconds: UInt64

    init(
        discovery: LANDiscoveryService = LANDiscoveryService(),
        pairingClient: TVPairingClient = URLSessionTVPairingClient(),
        store: TVServerConfigStore = TVServerConfigStore(),
        urlSession: URLSession? = nil,
        successAdvanceDelayNanoseconds: UInt64 = 1_500_000_000
    ) {
        self.discovery = discovery
        self.pairingClient = pairingClient
        self.store = store
        self.urlSession = urlSession
        self.successAdvanceDelayNanoseconds = successAdvanceDelayNanoseconds
        let loadedConfig = store.load()
        self.serverConfig = loadedConfig
        self.isStoredConnectionReady = loadedConfig.token.isEmpty || !loadedConfig.isConfigured
        // `discovery` is its own `ObservableObject` — views that only hold `@ObservedObject var
        // model: TVAppModel` do not re-render on `discovery.peers` changes unless this forwards
        // them, since SwiftUI only tracks the object it directly wraps. Without this, discovered
        // peers land in `discovery.peers` but `TVHostDiscoveryView` never redraws past the
        // spinner — confirmed live in the tvOS simulator (see `progress/tvos-pairing.md`).
        discoveryForwarding = discovery.objectWillChange.sink { [weak self] _ in
            self?.objectWillChange.send()
        }
    }

    var isPaired: Bool { !serverConfig.token.isEmpty && serverConfig.isConfigured }

    func startDiscovery() {
        discovery.start()
    }

    func stopDiscovery() {
        discovery.stop()
    }

    /// Verifies the stored desktop connection before `TVConnectedView` constructs its long-lived
    /// clients. This makes a recovered port available to every TV feature, including stream and
    /// artwork clients that receive a value-type `RemoteAPIClient` at view construction time.
    func prepareStoredConnection() async {
        guard isPaired else {
            isStoredConnectionReady = true
            return
        }
        isStoredConnectionReady = false
        do {
            try await withFailover { try await $0.verifyAuthorised() }
        } catch {
            // Keep the connected screen available so its existing error handling can surface
            // endpoint failures. Authentication errors deliberately do not trigger port hunting.
        }
        isStoredConnectionReady = true
    }

    /// Executes one desktop request against the stored config. Port recovery is shared with the
    /// iOS client through `RemoteConnectionResolver`.
    func withFailover<T>(_ operation: @Sendable (RemoteAPIClient) async throws -> T) async throws -> T {
        let storedConfig = serverConfig
        let outcome = try await RemoteConnectionResolver.withFailover(
            config: storedConfig,
            session: lanSession(spkiFingerprint: storedConfig.spkiFingerprint),
            discover: { await self.storedDesktopEndpoint(for: storedConfig) },
            persistRecoveredConfig: {
                self.serverConfig = $0
                self.store.save($0)
            },
            operation: operation
        )
        if let updatedConfig = outcome.updatedConfig {
            serverConfig = updatedConfig
            store.save(updatedConfig)
        }
        return outcome.value
    }

    /// Drives the start→confirm flow for a selected host: `invitationId` and `code` are what the
    /// person read off the desktop's pairing screen. The TV chooses its own device token and
    /// registers it at confirmation.
    func pair(with peer: LANDiscoveryPeer, invitationId: String, code: String) async {
        pairingState = TVPairingReducer.reduce(pairingState, .selectedHost(displayName: peer.displayName))
        // A discovered peer carries no certificate pin (mDNS is never a source of trust), so this
        // connection fails closed until the pin comes from the desktop's pairing QR.
        let baseURL = ServerConfig(host: peer.host, port: peer.port).baseURLString

        do {
            let started = try await pairingClient.start(
                baseURL: baseURL,
                invitationId: invitationId,
                deviceId: DeviceIdentity.deviceId,
                displayName: DeviceIdentity.displayName
            )
            pairingState = TVPairingReducer.reduce(pairingState, .startSucceeded(started))
            pairingState = TVPairingReducer.beginConfirming(pairingState)

            let confirmed = try await pairingClient.confirm(
                baseURL: baseURL,
                sessionId: started.sessionId,
                code: code,
                replacementToken: DeviceTokenGenerator.make()
            )
            persistPairedConfig(peer: peer, token: confirmed.token)
            isStoredConnectionReady = true
            pairingState = TVPairingReducer.reduce(pairingState, .confirmSucceeded(deviceId: confirmed.deviceId))
            scheduleAutoAdvanceFromPairedState()
        } catch {
            if case .confirming = pairingState {
                pairingState = TVPairingReducer.reduce(pairingState, .confirmFailed(errorMessage(error)))
            } else {
                pairingState = TVPairingReducer.reduce(pairingState, .startFailed(errorMessage(error)))
            }
        }
    }

    func resetPairingFlow() {
        pairingState = TVPairingReducer.reduce(pairingState, .reset)
    }

    /// Success is otherwise a dead end: `TVPairingResultView`'s `.paired` case shows only a
    /// checkmark, and `TVRootView` only switches to `TVConnectedView` once `pairingState` is back
    /// to `.idle`. Give the user a short beat to see the confirmation, then advance automatically.
    /// Runs as its own `Task` (rather than being awaited inline in `pair(with:)`) so `pair(with:)`
    /// still returns as soon as `.paired` is reached — matching the belt-and-braces "開始" button
    /// in `TVPairingResultView`, which can also drive this same transition immediately.
    private func scheduleAutoAdvanceFromPairedState() {
        Task { [weak self] in
            guard let self else { return }
            try? await Task.sleep(nanoseconds: self.successAdvanceDelayNanoseconds)
            if case .paired = self.pairingState {
                self.resetPairingFlow()
            }
        }
    }

    func forgetPairing() {
        store.clear()
        serverConfig = ServerConfig()
        isStoredConnectionReady = true
        pairingState = .idle
    }

    private func persistPairedConfig(peer: LANDiscoveryPeer, token: String) {
        var config = ServerConfig(
            host: peer.host,
            port: peer.port,
            token: token,
            serverDeviceId: peer.deviceId.isEmpty ? nil : peer.deviceId
        )
        config.fallbackHosts = peer.connectionHosts.filter { $0 != peer.host }
        serverConfig = config
        store.save(config)
    }

    private func storedDesktopEndpoint(for config: ServerConfig) async -> RemoteConnectionEndpoint? {
        guard let deviceId = config.serverDeviceId,
              let peer = await discovery.resolvePairedPeer(deviceId: deviceId)
        else { return nil }
        return RemoteConnectionEndpoint(host: peer.host, port: peer.port)
    }

    private func errorMessage(_ error: Error) -> String {
        switch error {
        case TVPairingError.network(let message): return message
        case TVPairingError.invalidResponse: return "サーバーからの応答が不正です。"
        default: return error.localizedDescription
        }
    }
}
