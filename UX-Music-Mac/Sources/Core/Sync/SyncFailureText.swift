import Foundation

/// An action the UX Sync sheet runs, for the words its failure sentence names.
enum SyncAction: Equatable, Sendable {
    case pairing, discovery, deviceList, revoke, runSync, cacheLoad, cacheSave

    /// The sentence's subject and verb, before the period or the code in brackets.
    fileprivate var failureLead: String {
        switch self {
        case .pairing: "ペアリングできませんでした"
        case .discovery: "端末を探せませんでした"
        case .deviceList: "端末の一覧を取得できませんでした"
        case .revoke: "解除できませんでした"
        case .runSync: "同期できませんでした"
        case .cacheLoad: "保存設定を読み込めませんでした"
        case .cacheSave: "保存設定を保存できませんでした"
        }
    }

    /// The actions that talk to another device, so an unreachable dependency means that device is out of reach.
    fileprivate var involvesPeer: Bool {
        switch self {
        case .pairing, .revoke, .runSync: true
        case .discovery, .deviceList, .cacheLoad, .cacheSave: false
        }
    }
}

/// The Japanese sentences the UX Sync sheet shows for a failed action. Go's English messages are not shown: the contract
/// failure code picks the sentence, and an unknown code keeps the code in brackets so support can read it.
enum SyncFailureText {
    /// Shown when the pasted text is not a version 2 pairing URI (`PeerPairingURI.parse` returned nil).
    static let invalidPairingURI = "URI の形式が正しくありません。相手の画面の「URI をコピー」で得た文字列を貼り付けてください。"

    static func message(for error: any Error, action: SyncAction) -> String {
        if ContractError.isCancellation(error) { return "取り消しました。" }
        guard let failure = ContractError.failure(in: error) else { return "\(action.failureLead)。" }
        switch failure.code {
        case "dependency_unavailable" where action.involvesPeer:
            return "相手の端末につながりませんでした。同じネットワークにいて、相手の UX Music が起動しているか確かめてください。"
        case "precondition_failed" where action == .pairing:
            return "相手の端末を確かめられませんでした。相手の画面で新しい URI を出し直してください。"
        case "not_found" where action == .pairing:
            return "この URI は使えません。期限切れか、すでに使われています。相手の画面で新しい URI を出し直してください。"
        case "revision_conflict":
            return "設定がほかで変わりました。読み込み直しました。"
        case "insufficient_storage":
            return "空き容量が足りないため止めました。"
        case "cancelled":
            return "取り消しました。"
        case "dependency_unavailable":
            return "\(action.failureLead)（dependency_unavailable）。少し待ってからもう一度お試しください。"
        default:
            return "\(action.failureLead)（\(failure.code)）。"
        }
    }
}
