import Foundation

/// The pure functions behind the UX Sync sheet's 保存 and 同期 tabs and the 連携 page's LAN status.
enum UXSyncSettings {
    // MARK: - Storage settings (保存 tab)

    private static let maxMinFreeSpaceGB = 1024.0

    static func normaliseMinFreeSpaceGB(_ value: Double) -> Double {
        guard value.isFinite, value > 0 else { return 0 }
        return min(maxMinFreeSpaceGB, (value * 10).rounded() / 10)
    }

    /// The number field's text (`Number(raw)` in the web: blank and unreadable text read as 0).
    static func normaliseMinFreeSpaceGB(_ text: String) -> Double {
        normaliseMinFreeSpaceGB(Double(text.trimmingCharacters(in: .whitespacesAndNewlines)) ?? 0)
    }

    static func freeSpaceSafetyStatus(_ minFreeSpaceGB: Double) -> String {
        let value = normaliseMinFreeSpaceGB(minFreeSpaceGB)
        guard value > 0 else { return "空き容量による同期停止は無効です。" }
        return "空き容量が \(value == value.rounded() ? String(Int(value)) : String(value)) GB 未満の場合は同期を停止します。"
    }

    /// The 保存 tab's two cache choices. `mirror` is the contract's `manual` eviction; `selective` is `lru`.
    enum CachePolicy: String, CaseIterable, Identifiable, Sendable {
        case mirror, selective
        /// `leastPlayed` reads as `selective`: the tab offers no third choice.
        init(evictionPolicy: String) { self = evictionPolicy == "manual" ? .mirror : .selective }
        var evictionPolicy: String { self == .mirror ? "manual" : "lru" }
        var id: String { rawValue }
        var label: String { self == .mirror ? "全曲ミラー" : "最近再生＋キュー先読み" }
    }

    /// The preferred media profile of the 保存 tab: the contract's `original` or `mp3_320`.
    enum PreferredFormat: String, CaseIterable, Identifiable, Sendable {
        case original, mp3_320
        init(profile: String) { self = profile == "mp3_320" ? .mp3_320 : .original }
        var profile: String { rawValue }
        var id: String { rawValue }
        var label: String { self == .original ? "原本" : "MP3 320kbps" }
    }

    /// 転送時の音質 of the 同期 tab, as the `DiscEncoding` of a `runSync` request.
    enum EncodingMode: String, CaseIterable, Identifiable, Sendable {
        case original, mp3_320
        var id: String { rawValue }
        var label: String { self == .original ? "原本のまま" : "MP3 320kbps" }
        var format: String { self == .original ? "flac" : "mp3" }
        var bitrateKbps: Int? { self == .original ? nil : 320 }
    }

    /// The minimum free space as the contract sends it: decimal bytes, from a value rounded to a tenth of a GB.
    static func minimumFreeBytes(gb: Double) -> String {
        String(Int64((normaliseMinFreeSpaceGB(gb) * 1_000_000_000).rounded()))
    }

    /// The contract's decimal byte count back in GB; unreadable text reads as 0.
    static func minimumFreeSpaceGB(bytes: String) -> Double {
        guard let value = Int64(bytes.trimmingCharacters(in: .whitespacesAndNewlines)) else { return 0 }
        return normaliseMinFreeSpaceGB(Double(value) / 1_000_000_000)
    }

    // MARK: - LAN server status (連携 page)

    struct LANStatusView: Equatable, Sendable {
        /// quiet: listening as usual; info: listening on another port; error: not listening; none: unknown.
        enum Kind: Sendable { case none, quiet, info, error }
        var kind: Kind
        var addressText: String
        var message: String
        var detail: String
    }

    static func describe(_ status: LANServerStatus?) -> LANStatusView {
        guard let status else { return LANStatusView(kind: .none, addressText: "", message: "", detail: "") }
        if !status.listening {
            return LANStatusView(
                kind: .error, addressText: "",
                message: "LAN サーバーを起動できませんでした（ポート \(status.preferredPort)〜\(status.preferredPort + 9) がすべて使用中）。iPhone・Apple Watch・TV から接続できません。ポートを使っている他のアプリを終了し、UX Music Native を再起動してください。",
                detail: status.error)
        }
        if status.hopped {
            return LANStatusView(
                kind: .info, addressText: status.address,
                message: "ポート \(status.preferredPort) は他のアプリが使用中のため、\(status.port) で待ち受けています。ペア済みの端末は自動で再接続します。",
                detail: "")
        }
        return LANStatusView(kind: .quiet, addressText: status.address, message: "", detail: "")
    }
}
