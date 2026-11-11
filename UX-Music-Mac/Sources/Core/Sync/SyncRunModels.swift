import Foundation

/// One progress update of a `runSync` job, as the sync screen shows it. The numbers are whatever Go reports.
struct SyncProgressSnapshot: Equatable, Sendable {
    let stage: String
    let itemsDone: Int
    let itemsTotal: Int?
    let bytesDone: Int64?
    let bytesTotal: Int64?
}

/// A `jobs.progress` event carrying a `syncTransferProgress`, for the job it names.
struct SyncProgressEvent: Equatable, Sendable {
    let jobID: String
    let progress: SyncProgressSnapshot

    /// Nil for other events and other progress kinds (the envelope's payload is `JobProgressEvent`).
    static func parse(_ data: Data) -> SyncProgressEvent? {
        guard let envelope = try? JSONDecoder().decode(Envelope.self, from: data), let event = envelope.payload,
              event.kind == "jobs.progress", let progress = event.progress, progress.kind == "syncTransferProgress",
              !progress.jobId.isEmpty else { return nil }
        return SyncProgressEvent(jobID: progress.jobId, progress: SyncProgressSnapshot(
            stage: progress.stage, itemsDone: progress.itemsDone, itemsTotal: progress.itemsTotal,
            bytesDone: progress.bytesDone.flatMap(Int64.init), bytesTotal: progress.bytesTotal.flatMap(Int64.init)))
    }

    private struct Envelope: Decodable { let payload: Event? }
    private struct Event: Decodable {
        let kind: String
        let progress: Progress?
    }
    private struct Progress: Decodable {
        let kind: String
        let jobId: String
        let stage: String
        let itemsDone: Int
        let itemsTotal: Int?
        let bytesDone: String?
        let bytesTotal: String?
    }
}

/// The progress line of the 同期 tab.
enum SyncProgressText {
    static func stageLabel(_ stage: String) -> String {
        switch stage {
        case "preparing": "準備中"
        case "transferring": "転送中"
        case "verifying": "検証中"
        case "committing": "反映中"
        default: "処理中"
        }
    }

    /// `転送中 2 / 5 曲 — 50% (1.5 MB / 3.0 MB)`: the totals and the percentage only when Go reports them.
    static func line(_ progress: SyncProgressSnapshot) -> String {
        let counter = progress.itemsTotal.map { "\(progress.itemsDone) / \($0) 曲" } ?? "\(progress.itemsDone) 曲"
        var text = "\(stageLabel(progress.stage)) \(counter)"
        if let total = progress.bytesTotal, total > 0 {
            let done = progress.bytesDone ?? 0
            let percent = min(100, Int((Double(done) / Double(total) * 100).rounded()))
            text += " — \(percent)% (\(bytes(done)) / \(bytes(total)))"
        }
        return text
    }

    static func bytes(_ value: Int64) -> String {
        guard value > 0 else { return "0 B" }
        let mib = Double(value) / 1024 / 1024
        if mib >= 1 { return "\(oneDecimal(mib)) MB" }
        return "\(oneDecimal(Double(value) / 1024)) KB"
    }

    private static func oneDecimal(_ value: Double) -> String { String(format: "%.1f", (value * 10).rounded() / 10) }
}

/// The three buttons of the 同期 tab, as the `direction` of a `runSync` request.
enum SyncTransferDirection: String, CaseIterable, Identifiable, Sendable {
    case pull, push, both
    var id: String { rawValue }
    var label: String {
        switch self {
        case .pull: "取得"
        case .push: "送信"
        case .both: "両方"
        }
    }
}

/// What one transfer of a `runSync` job reported (`SyncTransferItemResult`).
struct SyncItemTally: Equatable, Sendable {
    let imported: Int
    let deferred: Int
    let rejected: Int
    let pauseReason: String?
}

/// The 同期 tab's summary once the run ends: the counts summed over every item, and why the run paused, if it did.
struct SyncRunSummary: Equatable, Sendable {
    let imported: Int
    let deferred: Int
    let rejected: Int
    let pauseReasons: [String]

    init(items: [SyncItemTally]) {
        imported = items.reduce(0) { $0 + $1.imported }
        deferred = items.reduce(0) { $0 + $1.deferred }
        rejected = items.reduce(0) { $0 + $1.rejected }
        var reasons: [String] = []
        for reason in items.compactMap(\.pauseReason) where !reason.isEmpty && !reasons.contains(reason) {
            reasons.append(reason)
        }
        pauseReasons = reasons
    }

    /// Whether the library gained tracks, so the library should be reloaded.
    var importedAny: Bool { imported > 0 }

    var text: String {
        // Go's `imported` counts applied entities (tracks, albums, playlists, tombstones), so it is not a track count.
        var text = "取り込み \(imported)件 / 保留 \(deferred)件 / 拒否 \(rejected)件"
        if !pauseReasons.isEmpty {
            text += "（\(pauseReasons.map(Self.pauseMessage).joined(separator: "、"))）"
        }
        return text
    }

    static func pauseMessage(_ reason: String) -> String {
        switch reason {
        case "peerUnreachable": "相手端末に接続できず中断しました"
        case "insufficientStorage": "空き容量が不足したため中断しました"
        case "cancelled": "キャンセルされました"
        default: reason
        }
    }
}
