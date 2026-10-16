import Foundation

// Ported from src/renderer/js/features/lrc-editor.ts: the editor's line / timestamp model, timestamp
// tapping, interlude insertion, undo and LRC serialisation. The view is a thin layer over this value.

struct LrcEditorLine: Equatable, Sendable {
    var text: String
    var timestamp: Double?
}

struct TimestampUpdate: Equatable, Sendable {
    let index: Int
    let timestamp: Double
}

struct LrcEditorModel: Equatable, Sendable {
    /// `INTERLUDE_LABEL`.
    static let interludeLabel = "[間奏]"

    enum Source { case lrc, txt }

    struct Snapshot: Equatable, Sendable {
        var lines: [LrcEditorLine]
        var metadataLines: [String]
    }

    /// What one press of T did.
    struct TimestampResult: Equatable {
        /// The line that was stamped, or nil when nothing could be (no active line).
        var stampedIndex: Int?
        /// Auto-advance wanted a next line but the active one is the last (「次にタイムスタンプを付ける行がありません。」).
        var noNextLine = false
    }

    private(set) var lines: [LrcEditorLine] = []
    private(set) var metadataLines: [String] = []
    private(set) var activeIndex = -1
    private(set) var lastTimestampedIndex = -1
    private(set) var autoAdvanceArmed = false
    private var history: [Snapshot] = []

    var canUndo: Bool { false }
    var hasIncompleteLines: Bool { false }

    // MARK: - Loading

    /// `parseAndDisplayLyrics`.
    mutating func load(content: String, source: Source) {}

    /// `renderLrcEditor` with no lyrics found, or a load error: the first history entry is the empty state.
    mutating func recordInitialHistory() {}

    enum TextLoadResult: Equatable { case empty, loaded }

    /// `loadTextFromTextarea`: LRC when it carries `[mm:ss.xx]` tags, else plain text.
    mutating func loadFromText(_ text: String) -> TextLoadResult { .empty }

    // MARK: - Selection

    mutating func setActive(_ index: Int, manual: Bool = false) {}
    mutating func moveActive(by step: Int) {}

    // MARK: - Editing

    /// `getTimelineDuration`.
    func timelineDuration(playerDuration: Double) -> Double { 0 }

    /// `getAdjacentTimestampInfo`: the nearest line before (`direction < 0`) or after with a timestamp.
    func adjacentTimestamp(of index: Int, direction: Int) -> (index: Int, timestamp: Double)? { nil }

    /// `clampTimestampForIndex`.
    func clampedTimestamp(forIndex index: Int, candidate: Double, duration: Double) -> Double { 0 }

    /// `addTimestamp` (the T key).
    mutating func addTimestamp(at currentTime: Double, playerDuration: Double) -> TimestampResult { TimestampResult() }

    /// `insertInterludeLine` (the I key).
    mutating func insertInterlude() {}

    /// `undo` (⌘Z).
    mutating func undo() {}

    /// Moves timestamps from a timeline drag; the first change of a drag records one history entry.
    mutating func applyTimelineUpdates(_ updates: [TimestampUpdate], recordsHistory: Bool) {}

    // MARK: - Saving

    /// `formatLrcTime` of the editor (milliseconds are floored to centiseconds).
    static func formatLrcTime(_ seconds: Double) -> String { "" }

    /// The body `handleSaveLrc` writes: metadata lines, then the timed lines in time order.
    func lrcContent() -> String { "" }

    /// `<song file stem>.lrc`.
    static func lrcFileName(path: String?, title: String?) -> String { "" }
}
