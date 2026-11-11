import Foundation

/// How the 連携 page asks Go for an invitation: a QR the mobile app scans, or a code the other device types in.
enum PairingMode: Equatable, Sendable {
    case qr, code
}

/// What the 連携 page shows for a code-mode invitation: the code the other device needs, and the confirmation
/// phrase both screens must show. Both come from the `createPairingInvitation` result; nothing is derived here.
struct PairingCodePresentation: Equatable, Sendable {
    static let instruction = "相手の画面に同じ確認コードが出ていることを確かめてください"

    let code: String
    let verificationPhrase: String

    init?(code: String?, verificationPhrase: String) {
        guard let code, !code.isEmpty, !verificationPhrase.isEmpty else { return nil }
        self.code = code
        self.verificationPhrase = verificationPhrase
    }
}

/// A session as the code-mode list needs it: `PairingSession` reduced to the id, its state and the candidate's name.
struct PairingSessionSnapshot: Equatable, Sendable {
    let sessionId: String
    let state: String
    let candidateName: String
}

/// One line of the code-mode list: a device waiting for this Mac's approval, or one this Mac approved.
struct PairingSessionRow: Equatable, Sendable, Identifiable {
    enum Phase: Equatable, Sendable {
        case awaitingApproval, approved
    }

    static let approvedMessage = "承認済み — 相手の端末でコードを入力してください"

    let id: String
    let deviceName: String
    let phase: Phase

    var message: String {
        switch phase {
        case .awaitingApproval: "\(deviceName) からのペアリング要求"
        case .approved: Self.approvedMessage
        }
    }
}

/// Maps `listPairingSessions` results to the rows the code-mode list shows. The list only returns sessions still
/// awaiting approval, so the sessions this Mac approved are remembered here and stay on screen until the
/// invitation is recreated.
struct PairingSessionBoard: Equatable, Sendable {
    private var approved: [PairingSessionRow] = []

    /// Rows for one poll: sessions awaiting approval in the order given, then approved sessions.
    func rows(for sessions: [PairingSessionSnapshot]) -> [PairingSessionRow] {
        let waiting = sessions.filter { $0.state == "awaitingCode" }.map {
            PairingSessionRow(id: $0.sessionId, deviceName: $0.candidateName, phase: .awaitingApproval)
        }
        var approvedRows = sessions.filter { $0.state == "approved" }.map {
            PairingSessionRow(id: $0.sessionId, deviceName: $0.candidateName, phase: .approved)
        }
        for row in approved where !approvedRows.contains(where: { $0.id == row.id }) {
            approvedRows.append(row)
        }
        return waiting + approvedRows
    }

    /// Remembers a session this Mac approved, from the `approvePairingSession` result.
    mutating func approve(_ session: PairingSessionSnapshot) {
        guard !approved.contains(where: { $0.id == session.sessionId }) else { return }
        approved.append(PairingSessionRow(id: session.sessionId, deviceName: session.candidateName, phase: .approved))
    }

    mutating func reset() { approved = [] }
}
