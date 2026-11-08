import Foundation

/// The constants and formatting of the page. Go decides gains, clips and output paths; nothing here computes them.
enum NormalizeGain {
    static let defaultTarget = -18.0
    static let targetRange: ClosedRange<Double> = -24 ... -6
    static let targetStep = 0.5

    static func clamped(_ target: Double) -> Double { min(targetRange.upperBound, max(targetRange.lowerBound, target)) }

    static func lufsText(_ value: Double) -> String { String(format: "%.2f LUFS", value) }
    static func targetText(_ value: Double) -> String { String(format: "%.1f LUFS", value) }
    static func gainText(_ decibels: Double) -> String {
        if abs(decibels) < 0.005 { return "0.00 dB" }
        return String(format: decibels > 0 ? "+%.2f dB" : "%.2f dB", decibels)
    }
}

/// n / total for the running apply job. The total is the number of rows when the job starts; `completed` is Go's count of
/// the items it has finished (`listJobItems`), and the bar stays full until the job ends.
struct NormalizeProgress: Equatable, Sendable {
    let total: Int
    private(set) var completed = 0

    init(total: Int) { self.total = max(0, total) }

    mutating func set(completed value: Int) { completed = min(total, max(0, value)) }
    var fraction: Double { total == 0 ? 0 : Double(completed) / Double(total) }
    var label: String { "適用中 (\(completed) / \(total))" }
}

/// What 適用 and the preview send to Go: the sources, the target and the output choice. The same value is the body of the
/// preview and of the apply, so the list on screen and the job Go runs never disagree.
struct NormalizeRequest: Equatable, Sendable {
    let trackIDs: [String]
    let grantIDs: [String]
    let preventClipping: Bool
    let targetLUFS: Double
    let mode: NormalizeOutputMode
    let backup: Bool
    let outputGrantID: String?
}
