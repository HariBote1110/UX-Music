import Foundation

/// The pure functions of `ux-sync-settings.ts` that the UX Sync sheet and the 連携 page are built from.
enum UXSyncSettings {
    // MARK: - Storage settings (保存 tab)

    private static let maxMinFreeSpaceGB = 1024.0
    private static let defaultMinFreeSpaceGB = 5.0
    private static let defaultManualPort = "8765"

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

    enum CachePolicy: String, CaseIterable, Identifiable, Sendable {
        case mirror, selective
        init(raw: String?) { self = raw == "selective" ? .selective : .mirror }
        var id: String { rawValue }
        var label: String { self == .mirror ? "全曲ミラー" : "最近再生＋キュー先読み" }
    }

    enum PreferredFormat: String, CaseIterable, Identifiable, Sendable {
        case original, mp3_320
        init(raw: String?) { self = raw == "mp3_320" ? .mp3_320 : .original }
        var id: String { rawValue }
        var label: String { self == .original ? "原本" : "MP3 320kbps" }
    }

    /// 転送時の音質 of the 同期 tab.
    enum EncodingMode: String, CaseIterable, Identifiable, Sendable {
        case original, mp3_320
        var id: String { rawValue }
        var label: String { self == .original ? "原本のまま" : "MP3 320kbps" }
    }

    struct StorageSettings: Equatable, Sendable {
        var minFreeSpaceGB: Double
        var cachePolicy: CachePolicy
        var preferredFormat: PreferredFormat

        /// What `refreshUxSyncStorageSettings` reads out of the saved settings: 5 GB when unset.
        init(minFreeSpaceGB: Double, cachePolicy: CachePolicy, preferredFormat: PreferredFormat) {
            self.minFreeSpaceGB = minFreeSpaceGB
            self.cachePolicy = cachePolicy
            self.preferredFormat = preferredFormat
        }

        init(saved: [String: JSONValue]) {
            switch saved["syncMinFreeSpaceGB"] {
            case .number(let value)?: minFreeSpaceGB = UXSyncSettings.normaliseMinFreeSpaceGB(value)
            case .string(let text)?: minFreeSpaceGB = UXSyncSettings.normaliseMinFreeSpaceGB(text)
            default: minFreeSpaceGB = UXSyncSettings.defaultMinFreeSpaceGB
            }
            cachePolicy = CachePolicy(raw: saved["syncCachePolicy"]?.stringValue)
            preferredFormat = PreferredFormat(raw: saved["syncPreferredFormat"]?.stringValue)
        }
    }

    /// The patch the 保存 button sends through `SaveSettings`.
    static func storagePatch(minFreeSpaceGB: Double, cachePolicy: CachePolicy, preferredFormat: PreferredFormat) -> [String: JSONValue] {
        [
            "syncMinFreeSpaceGB": .number(normaliseMinFreeSpaceGB(minFreeSpaceGB)),
            "syncCachePolicy": .string(cachePolicy.rawValue),
            "syncPreferredFormat": .string(preferredFormat.rawValue)
        ]
    }

    // MARK: - Peers (端末 tab)

    /// Adds what Go remembers about each device to the Bonjour results, and appends remembered devices that were not found.
    static func mergePeers(_ peers: [SyncPeer], with devices: [SyncDevice]) -> [SyncPeer] {
        let deviceByID = Dictionary(devices.map { ($0.deviceId, $0) }, uniquingKeysWith: { _, later in later })
        var merged = peers.map { peer -> SyncPeer in
            guard let device = deviceByID[peer.deviceId] else { return peer }
            let endpoint = parseBaseURL(device.baseUrl)
            var result = peer
            result.displayName = device.displayName.isEmpty ? peer.displayName : device.displayName
            result.roles = peer.roles.isEmpty ? device.roles : peer.roles
            result.reachableBaseUrl = peer.reachableBaseUrl ?? device.baseUrl
            result.host = peer.host ?? endpoint?.host
            result.hosts = mergeHosts(peer.hosts, endpoint?.host)
            result.port = peer.port ?? endpoint?.port
            result.paired = device.paired || peer.paired
            return result
        }
        let existing = Set(merged.map(\.deviceId))
        for device in devices where !existing.contains(device.deviceId) {
            let endpoint = parseBaseURL(device.baseUrl)
            merged.append(SyncPeer(deviceId: device.deviceId, displayName: device.displayName.isEmpty ? device.deviceId : device.displayName,
                                   host: endpoint?.host, hosts: endpoint.map { [$0.host] } ?? [], port: endpoint?.port,
                                   roles: device.roles, reachableBaseUrl: device.baseUrl, paired: device.paired))
        }
        return merged
    }

    static func connectionLabel(_ peer: SyncPeer) -> String {
        if peer.paired { return "ペアリング済み" }
        return peer.reachableBaseUrl == nil ? "未確認" : "接続候補"
    }

    static let unknownEndpoint = "未確認"

    static func endpoint(_ peer: SyncPeer) -> String {
        if let url = peer.reachableBaseUrl { return url }
        if let host = peer.host, let port = peer.port { return "http://\(formatHost(host)):\(port)" }
        if let first = peer.hosts.first, let port = peer.port { return "http://\(formatHost(first)):\(port)" }
        return unknownEndpoint
    }

    /// The address pairing starts from; empty when none is known.
    static func pairingBaseURL(_ peer: SyncPeer) -> String {
        let value = endpoint(peer)
        return value == unknownEndpoint ? "" : value
    }

    static func roles(_ peer: SyncPeer) -> String {
        peer.roles.isEmpty ? "役割未取得" : peer.roles.joined(separator: " / ")
    }

    // MARK: - Manual connection

    /// `http://host:port` from the two text fields, or nil when they cannot be an address.
    static func manualBaseURL(host: String, port: String?) -> String? {
        let rawHost = host.trimmingCharacters(in: .whitespacesAndNewlines)
        let rawPort = (port ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !rawHost.isEmpty, !hasControlCharacter(rawHost), !hasControlCharacter(rawPort) else { return nil }
        if rawHost.range(of: "^https?://", options: [.regularExpression, .caseInsensitive]) != nil {
            guard let url = URL(string: rawHost), let urlHost = url.host, !urlHost.isEmpty else { return nil }
            return url.absoluteString.replacingOccurrences(of: "/+$", with: "", options: .regularExpression)
        }
        let hostHasPort = rawHost.contains(":") && !isBareIPv6Literal(rawHost)
        if hostHasPort { return "http://\(rawHost)" }
        guard let portText = normaliseManualPort(rawPort) else { return nil }
        return "http://\(formatHost(rawHost)):\(portText)"
    }

    /// The pseudo-peer a manual connection pairs with.
    static func manualPeer(baseUrl: String, rawHost: String) -> SyncPeer {
        let typed = rawHost.trimmingCharacters(in: .whitespacesAndNewlines)
        let endpoint = parseBaseURL(baseUrl)
        let host = endpoint?.host ?? typed
        return SyncPeer(deviceId: "manual:\(baseUrl)", displayName: typed.isEmpty ? baseUrl : typed,
                        host: host.isEmpty ? nil : host, hosts: host.isEmpty ? [] : [host],
                        port: endpoint?.port ?? Int(defaultManualPort), roles: [], reachableBaseUrl: baseUrl, paired: false)
    }

    /// Nil when the host field is unusable (nothing is sent to Go); throws when Go's answer is not a pairing start.
    static func startManualPairing(host: String, port: String?,
                                   startPairing: @Sendable (String) async throws -> JSONValue) async throws -> (peer: SyncPeer, started: SyncPairingStart)? {
        guard let baseURL = manualBaseURL(host: host, port: port) else { return nil }
        guard let started = UXSync.pairingStart(from: try await startPairing(baseURL)) else { throw UXSyncError.invalidPairingStart }
        return (manualPeer(baseUrl: baseURL, rawHost: host), started)
    }

    // MARK: - Transfers (同期 tab)

    struct TransferPeerOption: Equatable, Identifiable, Sendable {
        var value: String
        var label: String
        var id: String { value }
    }

    static func transferPeerOptions(peers: [SyncPeer]) -> [TransferPeerOption] {
        peers.compactMap { peer in
            let url = pairingBaseURL(peer)
            guard !url.isEmpty else { return nil }
            return TransferPeerOption(value: url, label: "\(peer.displayName)\(peer.paired ? " (ペアリング済み)" : "") - \(url)")
        }
    }

    /// Keeps the earlier choice while it is still listed; a single candidate is chosen for the user.
    static func resolveTransferSelection(previous: String, options: [TransferPeerOption]) -> String {
        if !previous.isEmpty, options.contains(where: { $0.value == previous }) { return previous }
        return options.count == 1 ? options[0].value : ""
    }

    static func transferPlaceholder(hasPeersOrDevices: Bool) -> String {
        hasPeersOrDevices ? "同期元を選択" : "検出済み端末なし"
    }

    struct ActionState: Equatable, Sendable {
        var canRun: Bool
        var status: String
    }

    static func pullActionState(selectedBaseURL: String) -> ActionState {
        selectedBaseURL.isEmpty ? ActionState(canRun: false, status: "同期元端末を選択してください") : ActionState(canRun: true, status: "待機中")
    }

    static func pushActionState(selectedBaseURL: String) -> ActionState {
        selectedBaseURL.isEmpty ? ActionState(canRun: false, status: "転送先端末を選択してください") : ActionState(canRun: true, status: "待機中")
    }

    static func pullSummary(_ result: SyncPullResult) -> String {
        "\(name(of: result.remoteDisplayName, fallback: result.remoteDeviceId)): 取得 \(result.downloaded)曲 / 既存 \(result.skipped)曲 / 失敗 \(result.failed)曲"
    }

    static func pushSummary(_ result: SyncPushResult) -> String {
        "\(name(of: result.remoteDisplayName, fallback: result.remoteDeviceId)): 転送 \(result.transferred)曲 / 既存 \(result.skipped)曲 / 失敗 \(result.failed)曲"
    }

    /// The log box after a transfer: the first imported path, then the errors, one per line.
    static func resultLog(importedPaths: [String], errors: [String]) -> String {
        let errorText = errors.isEmpty ? "" : "\n" + errors.joined(separator: "\n")
        return (importedPaths.first ?? "") + errorText
    }

    /// The toast for `ux-sync-auto-result`; empty when nothing worth saying happened (the check runs every minute).
    static func autoResultNotification(_ result: SyncAutoResult) -> String {
        if result.paused {
            return result.pauseReason == "free-space-below-limit"
                ? "UX Sync: 空き容量が少ないため同期を停止しました。"
                : "UX Sync: 自動同期を停止しました。"
        }
        guard result.checkedDevices > 0 else { return "" }
        guard result.pulledTracks > 0 || result.pushedPlayEvents > 0 || result.syncedArtwork > 0 else { return "" }
        let parts = [
            result.pulledTracks > 0 ? "取得 \(result.pulledTracks)曲" : "",
            result.skippedTracks > 0 ? "既存 \(result.skippedTracks)曲" : "",
            result.pushedPlayEvents > 0 ? "再生回数 \(result.pushedPlayEvents)件" : "",
            result.syncedArtwork > 0 ? "ジャケット \(result.syncedArtwork)件" : ""
        ].filter { !$0.isEmpty }
        return "UX Sync: 接続できたため同期しました（\(parts.joined(separator: " / "))）"
    }

    static func transferProgressSummary(_ progress: SyncTransferProgress) -> String {
        let label = stageLabel(progress)
        let file = [progress.fileName, progress.title, progress.trackId].first { !$0.isEmpty } ?? "音源"
        let counters = progress.total > 0 ? " (\(progress.current) / \(progress.total))" : ""
        let speed = progress.bytesPerSecond > 0 ? " - \(formatBytesPerSecond(progress.bytesPerSecond))" : ""
        let encoding = progress.encodingMode == "mp3_320" ? " - MP3 320kbps" : ""
        return "\(label): \(file)\(counters)\(speed)\(encoding)"
    }

    /// The log box while a transfer runs: the summary and, once the size is known, a percentage line.
    static func transferProgressLog(_ progress: SyncTransferProgress) -> String {
        let summary = transferProgressSummary(progress)
        guard progress.bytesTotal > 0 else { return summary }
        let percent = min(100, Int((Double(progress.bytesDone) / Double(progress.bytesTotal) * 100).rounded()))
        return "\(summary)\n\(percent)% (\(transferBytes(progress.bytesDone)) / \(transferBytes(progress.bytesTotal)))"
    }

    static func transferBytes(_ bytes: Int) -> String {
        guard bytes > 0 else { return "0 B" }
        let mib = Double(bytes) / 1024 / 1024
        if mib >= 1 { return "\(oneDecimal(mib)) MB" }
        return "\(oneDecimal(Double(bytes) / 1024)) KB"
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

    // MARK: - Helpers

    private static func name(of displayName: String, fallback: String) -> String { displayName.isEmpty ? fallback : displayName }

    private static func stageLabel(_ progress: SyncTransferProgress) -> String {
        switch progress.stage {
        case "transcoding": "変換中"
        case "downloading": "取得中"
        case "uploading": "転送中"
        case "done": "完了"
        case "skipped": "既存"
        case "failed": "失敗"
        default: progress.direction == "pull" ? "取得準備中" : "転送準備中"
        }
    }

    private static func formatBytesPerSecond(_ bytesPerSecond: Double) -> String {
        let mib = bytesPerSecond / 1024 / 1024
        return mib >= 1 ? "\(oneDecimal(mib)) MB/s" : "\(oneDecimal(bytesPerSecond / 1024)) KB/s"
    }

    private static func oneDecimal(_ value: Double) -> String { String(format: "%.1f", (value * 10).rounded() / 10) }

    private static func formatHost(_ host: String) -> String {
        host.contains(":") && !host.hasPrefix("[") ? "[\(host)]" : host
    }

    private static func hasControlCharacter(_ text: String) -> Bool {
        text.unicodeScalars.contains { $0.value <= 0x1F || $0.value == 0x7F }
    }

    private static func isBareIPv6Literal(_ text: String) -> Bool {
        text.contains(":") && !text.hasPrefix("[") && text.components(separatedBy: ":").count > 2 && !text.contains("]")
    }

    private static func normaliseManualPort(_ port: String) -> String? {
        if port.isEmpty { return defaultManualPort }
        guard port.allSatisfy({ $0 >= "0" && $0 <= "9" }), let value = Int(port), value > 0, value <= 65535 else { return nil }
        return String(value)
    }

    private static func parseBaseURL(_ baseURL: String?) -> (host: String, port: Int?)? {
        guard let baseURL, !baseURL.isEmpty, let url = URL(string: baseURL), let host = url.host else { return nil }
        return (host, url.port)
    }

    private static func mergeHosts(_ hosts: [String], _ extra: String?) -> [String] {
        guard let extra, !hosts.contains(extra) else { return hosts }
        return hosts + [extra]
    }
}

extension JSONValue {
    /// The text of a string value; nil for every other kind.
    var stringValue: String? {
        if case .string(let text) = self { return text }
        return nil
    }
}
