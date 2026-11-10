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
    /// The code-mode pairing step (shared with the iPhone, see `LANCodePairingReducer`).
    @Published private(set) var pairingState: LANCodePairingStep = .idle
    /// The display name of the host being paired; shown on every pairing screen.
    @Published private(set) var pairingHostName = ""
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
    /// Reads a host's pin from its public identity before any pairing secret is sent. Injectable so
    /// tests never touch the network.
    private let identityProbe: (String) async throws -> LANPinProbeResult
    /// Pause between confirm attempts while the Mac has not approved the session yet.
    private let approvalRetryNanoseconds: UInt64
    /// The host and flow identity held while the pairing is in progress. Nothing here is saved.
    private var pendingPairing: TVPendingCodePairing?
    /// The approval wait, so cancelling the pairing also stops the retry loop.
    private var codePairingTask: Task<Void, Never>?

    init(
        discovery: LANDiscoveryService = LANDiscoveryService(),
        pairingClient: TVPairingClient = URLSessionTVPairingClient(),
        store: TVServerConfigStore = TVServerConfigStore(),
        urlSession: URLSession? = nil,
        identityProbe: @escaping (String) async throws -> LANPinProbeResult = { try await LANIdentityProbe().probe(baseURLString: $0) },
        successAdvanceDelayNanoseconds: UInt64 = 1_500_000_000,
        approvalRetryNanoseconds: UInt64 = 2_000_000_000
    ) {
        self.discovery = discovery
        self.pairingClient = pairingClient
        self.store = store
        self.urlSession = urlSession
        self.identityProbe = identityProbe
        self.successAdvanceDelayNanoseconds = successAdvanceDelayNanoseconds
        self.approvalRetryNanoseconds = approvalRetryNanoseconds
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

    /// Pairing step 1: probes the selected host's public identity for its pin and stops at
    /// `.awaitingPhraseConfirmation`. No session is opened and nothing is sent that carries a secret.
    func pair(with peer: LANDiscoveryPeer) async {
        let baseURL = ServerConfig(host: peer.host, port: peer.port).baseURLString
        let pending = TVPendingCodePairing(peer: peer, baseURL: baseURL, flow: UUID())
        codePairingTask?.cancel()
        codePairingTask = nil
        pendingPairing = pending
        pairingHostName = peer.displayName
        pairingState = LANCodePairingReducer.reduce(.idle, .begin)

        do {
            let probed = try await identityProbe(baseURL)
            apply(.probed(spkiPin: probed.spkiPin), flow: pending.flow)
        } catch {
            apply(.probeFailed(message: Self.failureMessage(error)), flow: pending.flow)
        }
    }

    /// Pairing step 2: the person matched the phrase. Opens the session under the probed pin, with no
    /// invitation id; the desktop picks its single open code invitation. Then waits for the code.
    func confirmPhrase() async {
        guard let pending = pendingPairing, case .awaitingPhraseConfirmation(let pin, _) = pairingState else { return }
        apply(.phraseMatched, flow: pending.flow)
        do {
            let session = try await pairingClient.start(
                baseURL: pending.baseURL,
                spkiFingerprint: pin,
                deviceId: DeviceIdentity.deviceId,
                displayName: DeviceIdentity.displayName
            )
            apply(.sessionStarted(sessionId: session.sessionId, expiresAt: session.expiresAt), flow: pending.flow)
        } catch {
            apply(.startFailed(message: Self.failureMessage(error)), flow: pending.flow)
        }
    }

    /// Pairing step 3: the person typed the code the Mac shows. Confirms over the pinned session and
    /// keeps retrying while the Mac has not approved, until success, a final failure, cancel, or the
    /// session's expiry. The host is saved only when the confirm succeeds.
    func submitPairingCode(_ code: String) async {
        guard let pending = pendingPairing,
              case .awaitingCode(let pin, let sessionId, let expiresAt) = pairingState
        else { return }
        apply(.codeSubmitted, flow: pending.flow)
        let trimmed = code.trimmingCharacters(in: .whitespacesAndNewlines)
        let replacementToken = DeviceTokenGenerator.make()
        let task = Task {
            await self.confirmUntilApproved(
                pending: pending,
                pin: pin,
                sessionId: sessionId,
                expiresAt: expiresAt,
                code: trimmed,
                replacementToken: replacementToken
            )
        }
        codePairingTask = task
        await task.value
    }

    /// Stops the pairing in progress: the approval retry, the pending host and the code. Nothing is saved.
    func cancelPairing() {
        codePairingTask?.cancel()
        codePairingTask = nil
        pendingPairing = nil
        pairingState = LANCodePairingReducer.reduce(pairingState, .cancel)
        resetPairingFlow()
    }

    func resetPairingFlow() {
        pairingState = LANCodePairingReducer.reduce(pairingState, .reset)
        pairingHostName = ""
    }

    private func confirmUntilApproved(
        pending: TVPendingCodePairing,
        pin: String,
        sessionId: String,
        expiresAt: Date,
        code: String,
        replacementToken: String
    ) async {
        let flow = pending.flow
        while true {
            guard isCurrent(flow), !Task.isCancelled else { return }
            if Date() >= expiresAt {
                apply(.expired(message: LANPairingSessionError.expired.message), flow: flow)
                return
            }
            do {
                let confirmed = try await pairingClient.confirm(
                    baseURL: pending.baseURL,
                    spkiFingerprint: pin,
                    sessionId: sessionId,
                    code: code,
                    replacementToken: replacementToken
                )
                guard isCurrent(flow) else { return }
                persistPairedConfig(peer: pending.peer, token: confirmed.token, spkiFingerprint: pin)
                isStoredConnectionReady = true
                apply(.confirmSucceeded, flow: flow)
                scheduleAutoAdvanceFromPairedState()
                return
            } catch LANPairingSessionError.busy {
                guard isCurrent(flow) else { return }
                apply(.approvalPending, flow: flow)
                do {
                    try await Task.sleep(nanoseconds: approvalRetryNanoseconds)
                } catch {
                    return
                }
                apply(.retryDue, flow: flow)
            } catch {
                apply(.confirmFailed(message: Self.failureMessage(error)), flow: flow)
                return
            }
        }
    }

    /// Applies an event to the pairing of `flow` only: a stale response from a cancelled or replaced
    /// pairing cannot change the current one. A finished pairing (failed, cancelled, paired) drops
    /// the pending host.
    private func apply(_ event: LANCodePairingEvent, flow: UUID) {
        guard isCurrent(flow) else { return }
        pairingState = LANCodePairingReducer.reduce(pairingState, event)
        switch pairingState {
        case .failed, .cancelled, .paired:
            pendingPairing = nil
        default:
            break
        }
    }

    private func isCurrent(_ flow: UUID) -> Bool {
        pendingPairing?.flow == flow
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
        codePairingTask?.cancel()
        codePairingTask = nil
        pendingPairing = nil
        store.clear()
        serverConfig = ServerConfig()
        isStoredConnectionReady = true
        pairingState = .idle
        pairingHostName = ""
    }

    private func persistPairedConfig(peer: LANDiscoveryPeer, token: String, spkiFingerprint: String) {
        var config = ServerConfig(
            host: peer.host,
            port: peer.port,
            token: token,
            serverDeviceId: peer.deviceId.isEmpty ? nil : peer.deviceId,
            spkiFingerprint: spkiFingerprint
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

    /// The message for a failed probe or pairing call. The probe's own pin error keeps its wording.
    private static func failureMessage(_ error: Error) -> String {
        if let probeError = error as? LANIdentityProbeError {
            return probeError.localizedDescription
        }
        return LANPairingSessionError.classify(error).message
    }
}

/// A code-mode pairing in progress: the host being paired and the flow it belongs to. Holds no code
/// and no token; the typed code lives only in the approval loop.
struct TVPendingCodePairing {
    let peer: LANDiscoveryPeer
    let baseURL: String
    let flow: UUID
}
