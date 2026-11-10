import Foundation

/// Result of `startPairingSession`. `code` is empty: the desktop shows the confirmation code and
/// the person types it on the TV.
struct TVPairingStart: Equatable, Sendable {
    let sessionId: String
    let code: String
    let expiresAt: String
}

/// Result of `confirmPairingSession`. `token` is the one the TV chose itself.
struct TVPairingConfirmed: Equatable, Sendable {
    let deviceId: String
    let token: String
}

enum TVPairingError: Error, Equatable {
    case network(String)
    case invalidResponse
}

/// Network seam for the pairing calls, so the state machine and `TVAppModel` can be exercised
/// with a stub in tests without touching a real host. The real implementation
/// (`URLSessionTVPairingClient`) calls the contract's `startPairingSession` and
/// `confirmPairingSession`.
protocol TVPairingClient: Sendable {
    /// `spkiFingerprint` is the pin the probe verified; the call must travel over a session pinned to it.
    func start(baseURL: String, spkiFingerprint: String, invitationId: String, deviceId: String, displayName: String) async throws -> TVPairingStart
    func confirm(baseURL: String, spkiFingerprint: String, sessionId: String, code: String, replacementToken: String) async throws -> TVPairingConfirmed
}

/// States of the TV pairing flow (Phase 1-2). Unlike the mobile QR flow, the TV is the
/// *initiator*: it discovers a host via mDNS, calls `start` itself, and displays the returned
/// 6-digit code full-screen.
///
/// Trust-model note (see `progress/tvos-pairing.md`): the existing desktop-to-desktop flow does
/// not require a separate host-side human approval step — `startPairingSession` returns the code
/// directly to whoever calls it, and that caller can immediately call `confirmPairingSession` with
/// it. The TV flow reuses this unchanged: after `start` succeeds the code is shown on screen and
/// `confirm` is issued automatically with the same code, exactly mirroring what the desktop
/// settings UI does when a human clicks 開始 followed immediately by 確定.
enum TVPairingState: Equatable {
    case idle
    case starting(hostDisplayName: String)
    case awaitingConfirmation(hostDisplayName: String, start: TVPairingStart)
    case confirming(hostDisplayName: String, start: TVPairingStart)
    case paired(hostDisplayName: String, deviceId: String)
    case failed(message: String)
    /// Probing the host's identity to read its pin. Nothing is sent that carries a secret.
    case probing(hostDisplayName: String)
    /// The probed phrase is on screen; the person must match it with the desktop before anything is sent.
    case awaitingVerification(hostDisplayName: String, phrase: String)
}

/// Pure reducer for the pairing state machine — no networking, fully unit-testable.
enum TVPairingReducer {
    enum Event {
        case selectedHost(displayName: String)
        case probeStarted(displayName: String)
        case probeSucceeded(phrase: String)
        case probeFailed(String)
        case verified
        case verificationCancelled
        case startSucceeded(TVPairingStart)
        case startFailed(String)
        case confirmSucceeded(deviceId: String)
        case confirmFailed(String)
        case reset
    }

    static func reduce(_ state: TVPairingState, _ event: Event) -> TVPairingState {
        switch event {
        case .selectedHost(let displayName):
            return .starting(hostDisplayName: displayName)

        case .probeStarted(let displayName):
            return .probing(hostDisplayName: displayName)

        case .probeSucceeded(let phrase):
            guard case .probing(let hostDisplayName) = state else { return state }
            return .awaitingVerification(hostDisplayName: hostDisplayName, phrase: phrase)

        case .probeFailed(let message):
            guard case .probing = state else { return state }
            return .failed(message: message)

        case .verified:
            guard case .awaitingVerification(let hostDisplayName, _) = state else { return state }
            return .starting(hostDisplayName: hostDisplayName)

        case .verificationCancelled:
            switch state {
            case .probing, .awaitingVerification: return .idle
            default: return state
            }

        case .startSucceeded(let start):
            guard case .starting(let hostDisplayName) = state else { return state }
            return .awaitingConfirmation(hostDisplayName: hostDisplayName, start: start)

        case .startFailed(let message):
            guard case .starting = state else { return state }
            return .failed(message: message)

        case .confirmSucceeded(let deviceId):
            guard case .confirming(let hostDisplayName, _) = state else { return state }
            return .paired(hostDisplayName: hostDisplayName, deviceId: deviceId)

        case .confirmFailed(let message):
            guard case .confirming = state else { return state }
            return .failed(message: message)

        case .reset:
            return .idle
        }
    }

    /// Transitions `awaitingConfirmation` into `confirming` once the automatic confirm call is
    /// issued. Split from `startSucceeded` because the TV app model drives this transition itself
    /// (it needs the `TVPairingStart` payload to make the network call in between).
    static func beginConfirming(_ state: TVPairingState) -> TVPairingState {
        guard case .awaitingConfirmation(let hostDisplayName, let start) = state else { return state }
        return .confirming(hostDisplayName: hostDisplayName, start: start)
    }
}
