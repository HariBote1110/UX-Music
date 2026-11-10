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

/// One peer's pairing steps (`renderUxSyncPairingStart` / `renderUxSyncPairingConfirm`): ask Go for the
/// 6-digit code, let the user compare it with the other device, then confirm. Only the wording and the
/// transitions live here; the calls into Go are made by `SyncStore`.
struct PairingFlow: Equatable, Sendable {
    enum Phase: Equatable, Sendable {
        case idle, starting
        case awaitingConfirmation(SyncPairingStart)
        case confirming(SyncPairingStart)
        case done
    }

    private(set) var phase = Phase.idle
    private(set) var status: String
    private let isPaired: Bool
    private let hasEndpoint: Bool
    private let idleStatus: String

    init(peer: SyncPeer) {
        isPaired = peer.paired
        hasEndpoint = !UXSyncSettings.pairingBaseURL(peer).isEmpty
        if peer.paired {
            idleStatus = "この端末とはペアリング済みです。"
        } else if !hasEndpoint {
            idleStatus = "到達URL未確認"
        } else {
            idleStatus = ""
        }
        status = idleStatus
    }

    var connectTitle: String {
        if isPaired { return "接続済み" }
        return phase == .starting ? "開始中..." : "接続"
    }
    var canStart: Bool { phase == .idle && !isPaired && hasEndpoint }
    var isBusy: Bool {
        switch phase {
        case .starting, .confirming: true
        default: false
        }
    }

    mutating func begin() {
        phase = .starting
        status = "6桁コードを取得しています。"
    }

    mutating func started(_ started: SyncPairingStart, peerName: String) {
        phase = .awaitingConfirmation(started)
        status = "\(started.remoteDisplayName.isEmpty ? peerName : started.remoteDisplayName) のコードを確認してください。"
    }

    mutating func startFailed(_ message: String) {
        phase = .idle
        status = "接続開始に失敗しました: \(message)"
    }

    mutating func confirm() {
        guard case .awaitingConfirmation(let started) = phase else { return }
        phase = .confirming(started)
        status = "ペアリングを確定しています。"
    }

    mutating func confirmed(_ confirmed: SyncPairingConfirm, started: SyncPairingStart, peerName: String) {
        let name = [confirmed.remoteDisplayName, started.remoteDisplayName, peerName].first { !$0.isEmpty } ?? peerName
        phase = .done
        status = "\(name) とペアリングしました。"
    }

    /// The code stays on screen so the user can retry.
    mutating func confirmFailed(_ message: String) {
        if case .confirming(let started) = phase { phase = .awaitingConfirmation(started) }
        status = "ペアリングに失敗しました: \(message)"
    }

    mutating func cancel() {
        phase = .idle
        status = idleStatus
    }
}
