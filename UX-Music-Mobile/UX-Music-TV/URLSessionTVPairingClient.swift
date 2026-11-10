import Foundation

/// Real `TVPairingClient`: a thin adapter over the shared `RemoteAPIClient` pairing calls, run over a
/// session pinned to the probed key. Failures arrive as `LANPairingSessionError`.
struct URLSessionTVPairingClient: TVPairingClient {
    /// Session for a host, given its verified pin. Production uses the pinned session; a test may fix one.
    private let sessionFor: (String) -> URLSession

    init(session: URLSession? = nil) {
        if let session {
            sessionFor = { _ in session }
        } else {
            sessionFor = { RemoteLANURLSession.pinned(spkiFingerprint: $0) }
        }
    }

    func start(baseURL: String, spkiFingerprint: String, deviceId: String, displayName: String) async throws -> LANPairingSession {
        try await RemoteAPIClient.startPairingSession(
            baseURLString: baseURL,
            deviceId: deviceId,
            displayName: displayName,
            session: sessionFor(spkiFingerprint)
        )
    }

    func confirm(baseURL: String, spkiFingerprint: String, sessionId: String, code: String, replacementToken: String) async throws -> TVPairingConfirmed {
        let deviceId = try await RemoteAPIClient.confirmPairingSession(
            baseURLString: baseURL,
            sessionId: sessionId,
            code: code,
            replacementToken: replacementToken,
            session: sessionFor(spkiFingerprint)
        )
        return TVPairingConfirmed(deviceId: deviceId, token: replacementToken)
    }
}
