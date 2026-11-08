import Foundation

/// The decibel arithmetic of the page (`normalize-view.ts`).
enum NormalizeGain {
    static let defaultTarget = -18.0
    static let targetRange: ClosedRange<Double> = -24 ... -6
    static let targetStep = 0.5
    private static let losslessExtensions: Set<String> = ["wav", "flac"]

    static func clamped(_ target: Double) -> Double { min(targetRange.upperBound, max(targetRange.lowerBound, target)) }

    static func gain(target: Double, current: Double) -> Double { target - current }

    private static func ext(_ path: String) -> String { (path as NSString).pathExtension.lowercased() }
    static func isMP3(_ path: String) -> Bool { ext(path) == "mp3" }
    static func isLossless(_ path: String) -> Bool { losslessExtensions.contains(ext(path)) }

    /// Only WAV / FLAC can clip: lossy files are re-encoded, and the warning is about hard clipping of the samples.
    static func clips(path: String, gain: Double, truePeak: Double?) -> Bool {
        guard isLossless(path), let truePeak else { return false }
        return truePeak + gain > 0
    }

    /// The largest gain that keeps the peak at or below 0 dB.
    static func clippingSafeGain(_ gain: Double, truePeak: Double?) -> Double {
        guard let truePeak else { return gain }
        let peak = truePeak + gain
        return peak > 0 ? gain - peak : gain
    }

    static func lufsText(_ value: Double) -> String { String(format: "%.2f LUFS", value) }
    static func targetText(_ value: Double) -> String { String(format: "%.1f LUFS", value) }
    static func gainText(_ gain: Double) -> String {
        if abs(gain) < 0.005 { return "0.00 dB" }
        return String(format: gain > 0 ? "+%.2f dB" : "%.2f dB", gain)
    }
}

/// What 適用 is about to send: the rows, the target and the output mode, with the two confirmations' conditions.
struct NormalizeApplyAssessment: Equatable, Sendable {
    let rows: [NormalizeRow]
    let target: Double
    let mode: NormalizeOutputMode

    private var measured: [(row: NormalizeRow, loudness: Double)] { rows.compactMap { row in row.loudness.map { (row, $0) } } }

    var clippingCount: Int {
        measured.filter { NormalizeGain.clips(path: $0.row.path, gain: NormalizeGain.gain(target: target, current: $0.loudness), truePeak: $0.row.truePeak) }.count
    }
    /// MP3 is re-encoded; with 上書き that cannot be undone (except through the backup).
    var needsMP3Warning: Bool { mode == .overwrite && rows.contains { NormalizeGain.isMP3($0.path) } }

    func jobFiles(preventClipping: Bool) -> [NormalizeJobFile] {
        measured.map { entry in
            var gain = NormalizeGain.gain(target: target, current: entry.loudness)
            if preventClipping, NormalizeGain.isLossless(entry.row.path) { gain = NormalizeGain.clippingSafeGain(gain, truePeak: entry.row.truePeak) }
            return NormalizeJobFile(id: entry.row.id, path: entry.row.path, gain: gain)
        }
    }
}

/// The folder every file shares, on path-component boundaries; Go rebuilds each file's sub-folders under the output folder from it.
enum NormalizeBasePath {
    static func common(of paths: [String]) -> String {
        let folders = paths.map { path in Array(path.split(separator: "/", omittingEmptySubsequences: true).dropLast()) }
        guard var shared = folders.first else { return "" }
        for folder in folders.dropFirst() {
            var length = 0
            while length < shared.count, length < folder.count, shared[length] == folder[length] { length += 1 }
            shared = Array(shared.prefix(length))
        }
        return "/" + shared.joined(separator: "/")
    }
}

enum NormalizeJobKind: Equatable, Sendable {
    case analyse, apply
    /// `jobType` of `NormalizeStartJob`.
    var jobType: String { self == .analyse ? "analyze" : "normalize" }
    var verb: String { self == .analyse ? "解析中" : "適用中" }
}

/// n / total for the running job. The total is fixed when the job starts (the web counts it after the first row changed state,
/// which made the numbers off by one), and the bar stays full until the job-finished event.
struct NormalizeProgress: Equatable, Sendable {
    let kind: NormalizeJobKind
    let total: Int
    private(set) var completed = 0

    init(kind: NormalizeJobKind, total: Int) {
        self.kind = kind
        self.total = max(0, total)
    }

    mutating func record() { completed = min(total, completed + 1) }
    var fraction: Double { total == 0 ? 0 : Double(completed) / Double(total) }
    var label: String { "\(kind.verb) (\(completed) / \(total))" }
}

// MARK: - Wire

struct NormalizeJobFile: Encodable, Equatable, Sendable {
    let id: String
    let path: String
    let gain: Double
}

/// `options` of `NormalizeStartJob`: `{backup, output: {mode, path}, basePath}`.
struct NormalizeStartOptions: Encodable, Equatable, Sendable {
    let backup: Bool
    let mode: NormalizeOutputMode
    let outputPath: String
    let basePath: String

    /// A backup only exists for 上書き; the output folder only for 別のフォルダ.
    init(backup: Bool, mode: NormalizeOutputMode, outputPath: String, basePath: String) {
        self.backup = mode == .overwrite && backup
        self.mode = mode
        self.outputPath = mode == .folder ? outputPath : ""
        self.basePath = basePath
    }

    static let analysis = NormalizeStartOptions(backup: false, mode: .overwrite, outputPath: "", basePath: "")

    private enum CodingKeys: String, CodingKey { case backup, output, basePath }
    private enum OutputKeys: String, CodingKey { case mode, path }
    func encode(to encoder: Encoder) throws {
        var container = encoder.container(keyedBy: CodingKeys.self)
        try container.encode(backup, forKey: .backup)
        try container.encode(basePath, forKey: .basePath)
        var output = container.nestedContainer(keyedBy: OutputKeys.self, forKey: .output)
        try output.encode(mode.rawValue, forKey: .mode)
        try output.encode(outputPath, forKey: .path)
    }
}

/// `normalize-worker-result`.
struct NormalizeWorkerResult: Equatable, Sendable {
    enum Kind: Equatable, Sendable { case analysis, normalisation }
    let kind: Kind
    let id: String
    let path: String
    let outcome: NormalizeOutcome

    static func parse(_ data: Data) -> NormalizeWorkerResult? {
        guard let raw = try? JSONDecoder().decode(Raw.self, from: data), let outcome = raw.result else { return nil }
        let kind: Kind
        switch raw.type {
        case "analysis-result": kind = .analysis
        case "normalize-result": kind = .normalisation
        default: return nil
        }
        return NormalizeWorkerResult(kind: kind, id: raw.id ?? "", path: raw.path ?? "", outcome: outcome)
    }

    private struct Raw: Decodable {
        let type: String?
        let id: String?
        let path: String?
        let result: NormalizeOutcome?
        private enum CodingKeys: String, CodingKey { case type, id, path, result }
        init(from decoder: Decoder) throws {
            let container = try decoder.container(keyedBy: CodingKeys.self)
            type = try? container.decode(String.self, forKey: .type)
            path = try? container.decode(String.self, forKey: .path)
            result = try? container.decode(NormalizeOutcome.self, forKey: .result)
            if let text = try? container.decode(String.self, forKey: .id) { id = text }
            else if let number = try? container.decode(Double.self, forKey: .id) { id = String(format: "%.0f", number) }
            else { id = nil }
        }
    }
}

/// `normalize-job-finished`.
struct NormalizeJobFinished: Equatable, Sendable {
    let jobType: String
    let scheduled: Int
    let cancelled: Bool
    let rejected: Bool
    let error: String?

    static func parse(_ data: Data) -> NormalizeJobFinished? {
        guard let raw = try? JSONDecoder().decode(Raw.self, from: data) else { return nil }
        return NormalizeJobFinished(jobType: raw.jobType ?? "", scheduled: raw.scheduled ?? 0, cancelled: raw.cancelled ?? false,
                                    rejected: raw.rejected ?? false, error: raw.error)
    }
    private struct Raw: Decodable {
        let jobType: String?; let scheduled: Int?; let cancelled: Bool?; let rejected: Bool?; let error: String?
    }
}

/// `NormalizeGetFFmpegStatus`.
struct NormalizeFFmpegStatus: Equatable, Sendable {
    let available: Bool
    let path: String

    static func parse(_ value: JSONValue) -> NormalizeFFmpegStatus? {
        guard case .object(let fields) = value else { return nil }
        var available = false
        if case .bool(let flag)? = fields["available"] { available = flag }
        var path = ""
        if case .string(let text)? = fields["path"] { path = text }
        return NormalizeFFmpegStatus(available: available, path: path)
    }
}

enum NormalizeWording {
    /// The error Go puts on every file a cancelled job did not process.
    static let cancelledError = "キャンセルしました"
    static let unknownError = "原因不明のエラーです"
    static let ffmpegMissing = "ffmpeg が見つかりません。Homebrew で `brew install ffmpeg` を実行してから開き直してください。"
    static let ffmpegUnknown = "ffmpeg の有無を確認できませんでした。"
    static let clippingTitle = "音割れの警告"
    static let mp3Title = "MP3 の再エンコード"
    static let appliedNoteWithoutGain = "適用済み"

    static func clippingMessage(count: Int) -> String {
        "警告: \(count)個のWAV/FLACファイルで音割れ（クリッピング）が発生する可能性があります。\n\n" +
        "これらのファイルの音量をクリッピングしない最大限の音量に自動で調整しますか？\n\n" +
        "「OK」を押すと自動調整して続行します。\n「キャンセル」を押すと処理を中止します。"
    }
    static let mp3Message =
        "警告: リストにMP3ファイルが含まれています。\n\n" +
        "MP3の音量調整は再エンコードを伴うため、音質がわずかに劣化する可能性があります。\n" +
        "この操作は元に戻せません（バックアップ作成時を除く）。\n\n続行しますか？"

    static let nothingToAdd = "追加できる音声ファイル（mp3・flac・wav・m4a・ogg）がありません。"
    static let cancelledNotice = "処理を中止しました。"
    static func finishedNotice(kind: NormalizeJobKind, succeeded: Int, failed: Int) -> String {
        let noun = kind == .analyse ? "解析" : "適用"
        return failed == 0 ? "\(noun)が完了しました（\(succeeded)件）" : "\(noun)が完了しました（成功 \(succeeded)件、失敗 \(failed)件）"
    }
    static func startFailed(_ reason: String) -> String { "ノーマライズを開始できませんでした: \(reason)" }

    static func appliedNote(gain: Double) -> String { "適用済み (\(NormalizeGain.gainText(gain)))" }
    static func savedNote(path: String) -> String { "保存先: \(path)" }
}

/// What 適用 and 解析 send to Go: the sources, the target and the output choice. The same value is the body of the preview
/// and of the apply, so the list on screen and the job Go runs never disagree.
struct NormalizeRequest: Equatable, Sendable {
    let trackIDs: [String]
    let grantIDs: [String]
    let preventClipping: Bool
    let targetLUFS: Double
    let mode: NormalizeOutputMode
    let backup: Bool
    let outputGrantID: String?
}

extension NormalizeProgress {
    /// The job's own count of finished items, read from `listJobItems`.
    mutating func set(completed value: Int) { completed = min(total, max(0, value)) }
}
