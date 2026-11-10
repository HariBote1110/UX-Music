import Foundation
import UXMAPIClient
import UXMAPITypes

/// Real `TVPairingClient` on the generated contract client: `startPairingSession` opens a session
/// against a desktop invitation and `confirmPairingSession` finishes it with the code the person
/// reads off the desktop, registering the TV's own device-chosen token.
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

    func start(baseURL: String, spkiFingerprint: String, invitationId: String, deviceId: String, displayName: String) async throws -> TVPairingStart {
        let api = try client(baseURL: baseURL, spkiFingerprint: spkiFingerprint)
        let pairing = try await perform {
            try await api.startPairingSession(.init(body: .json(.init(
                invitationId: invitationId,
                candidate: .init(deviceId: deviceId, displayName: displayName, roles: [.receiver]),
                nonce: UUID().uuidString
            )))).ok.body.json.result
        }
        return TVPairingStart(
            sessionId: pairing.sessionId,
            // The contract has no code on this leg: the desktop displays it and the person types it.
            code: "",
            expiresAt: ISO8601DateFormatter().string(from: pairing.expiresAt)
        )
    }

    func confirm(baseURL: String, spkiFingerprint: String, sessionId: String, code: String, replacementToken: String) async throws -> TVPairingConfirmed {
        let api = try client(baseURL: baseURL, spkiFingerprint: spkiFingerprint)
        let credential = try await perform {
            try await api.confirmPairingSession(.init(
                path: .init(id: sessionId),
                body: .json(.init(sessionId: sessionId, code: code, replacementToken: replacementToken))
            )).ok.body.json.result
        }
        return TVPairingConfirmed(deviceId: credential.deviceId, token: replacementToken)
    }

    private func client(baseURL: String, spkiFingerprint: String) throws -> UXMAPIClient.Client {
        do {
            return try ContractAPI.client(baseURLString: baseURL, token: "", session: sessionFor(spkiFingerprint))
        } catch {
            throw TVPairingError.invalidResponse
        }
    }

    /// Maps transport and contract failures onto `TVPairingError`: a server answer keeps its
    /// message, connection problems keep the system description, anything undecodable is an
    /// invalid response.
    private func perform<T>(_ operation: () async throws -> T) async throws -> T {
        do {
            return try await ContractAPI.run(operation)
        } catch let error as RemoteAPIError {
            switch error {
            case .server(_, let message): throw TVPairingError.network(message)
            case .httpStatus(let status): throw TVPairingError.network("HTTP \(status)")
            }
        } catch let error as URLError {
            throw TVPairingError.network(error.localizedDescription)
        } catch {
            throw TVPairingError.invalidResponse
        }
    }
}
