import Foundation

/// Result of `confirmPairingSession`. `token` is the one the TV chose itself.
struct TVPairingConfirmed: Equatable, Sendable {
    let deviceId: String
    let token: String
}

/// Network seam for the pairing calls, so `TVAppModel` can be exercised with a stub in tests without
/// touching a real host. The real implementation (`URLSessionTVPairingClient`) delegates to the
/// shared `RemoteAPIClient` session calls, which both the TV and the iPhone use.
protocol TVPairingClient: Sendable {
    /// Opens a pairing session under the probed pin. Sends no invitation id: the desktop picks its
    /// single open code invitation.
    func start(baseURL: String, spkiFingerprint: String, deviceId: String, displayName: String) async throws -> LANPairingSession
    /// Confirms the code the Mac shows. `spkiFingerprint` is the pin the probe verified.
    func confirm(baseURL: String, spkiFingerprint: String, sessionId: String, code: String, replacementToken: String) async throws -> TVPairingConfirmed
}
