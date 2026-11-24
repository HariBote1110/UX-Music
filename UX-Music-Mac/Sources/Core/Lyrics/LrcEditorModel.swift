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

    /// `TIMELINE_MIN_GAP_SEC`: the least gap kept between neighbouring timestamps.
    static let minimumGap = 0.02
    /// `TIMELINE_MIN_DURATION_SEC`.
    static let minimumTimelineDuration = 30.0

    private static let timeTag = try! NSRegularExpression(pattern: #"\[([0-9]{2}):([0-9]{2})\.([0-9]{2,3})\]"#)
    private static let metadataLine = try! NSRegularExpression(pattern: #"^\[(ar|ti|al|by|offset|re|ve):.*\]$"#, options: .caseInsensitive)

    /// `historyStack.length > 1`: the first entry is the state as loaded.
    var canUndo: Bool { history.count > 1 }

    /// `handleSaveLrc`'s check: a line with words but no timestamp is left out of the file.
    var hasIncompleteLines: Bool { lines.contains { !Self.trimmed($0.text).isEmpty && $0.timestamp == nil } }

    private static func trimmed(_ text: String) -> String { text.trimmingCharacters(in: .whitespacesAndNewlines) }

    private static func range(_ text: String) -> NSRange { NSRange(text.startIndex..., in: text) }

    // MARK: - History

    private var snapshot: Snapshot { Snapshot(lines: lines, metadataLines: metadataLines) }

    /// `saveHistory`: a state equal to the last entry is not recorded twice.
    private mutating func saveHistory() {
        let current = snapshot
        if history.last != current { history.append(current) }
    }

    // MARK: - Loading

    /// `normaliseTimestamp`: not before 0, rounded to milliseconds (`toFixed(3)`).
    /// The `en_US_POSIX` locale keeps the decimal point a `.` regardless of the user's locale:
    /// with the default locale, `String(format:)` in a comma-decimal locale (e.g. de_DE) renders
    /// `12,346`, `Double(...)` then fails and the timestamp is dropped.
    static func normalised(_ seconds: Double) -> Double? {
        guard seconds.isFinite else { return nil }
        return Double(String(format: "%.3f", locale: Locale(identifier: "en_US_POSIX"), max(0, seconds)))
    }

    /// `parseAndDisplayLyrics`. Loading a new document resets the undo history and the active
    /// line: the previous document's states must not be reachable by undo after a reload (a
    /// conflict reload would otherwise restore the old document and a save could write it under
    /// the new revision). `loadFromText` is the exception — it pastes into the empty editor the
    /// store recorded with `recordInitialHistory`, so it keeps the history and stays undoable
    /// back to that empty state.
    mutating func load(content: String, source: Source, resetHistory: Bool = true) {
        lastTimestampedIndex = -1
        autoAdvanceArmed = false
        activeIndex = -1
        if resetHistory { history = [] }
        metadataLines = []
        let text = content.replacingOccurrences(of: "\r\n", with: "\n").replacingOccurrences(of: "\r", with: "\n")
        var parsed: [LrcEditorLine] = []
        let rows = text.components(separatedBy: "\n")
        switch source {
        case .lrc:
            for raw in rows {
                let line = Self.trimmed(raw)
                let matches = Self.timeTag.matches(in: line, range: Self.range(line))
                if matches.isEmpty {
                    if line.isEmpty {
                        parsed.append(LrcEditorLine(text: "", timestamp: nil))
                    } else if Self.metadataLine.firstMatch(in: line, range: Self.range(line)) != nil {
                        metadataLines.append(line)
                    } else {
                        parsed.append(LrcEditorLine(text: line, timestamp: nil))
                    }
                    continue
                }
                let lyric = Self.trimmed(Self.timeTag.stringByReplacingMatches(in: line, range: Self.range(line), withTemplate: ""))
                var pushed = 0
                for match in matches {
                    func group(_ index: Int) -> String { String(line[Range(match.range(at: index), in: line)!]) }
                    let milliseconds = Double(group(3).padding(toLength: 3, withPad: "0", startingAt: 0)) ?? 0
                    let seconds = (Double(group(1)) ?? 0) * 60 + (Double(group(2)) ?? 0) + milliseconds / 1000
                    if let stamp = Self.normalised(seconds) {
                        parsed.append(LrcEditorLine(text: lyric, timestamp: stamp))
                        pushed += 1
                    }
                }
                if pushed == 0 { parsed.append(LrcEditorLine(text: lyric, timestamp: nil)) }
            }
        case .txt:
            parsed = rows.map { LrcEditorLine(text: Self.trimmed($0).isEmpty ? "" : $0, timestamp: nil) }
        }
        lines = parsed
        if lines.isEmpty {
            saveHistory()
            return
        }
        setActive(0)
        saveHistory()
    }

    /// `renderLrcEditor` with no lyrics found, or a load error: the first history entry is the empty state.
    mutating func recordInitialHistory() { saveHistory() }

    enum TextLoadResult: Equatable { case empty, loaded }

    /// `loadTextFromTextarea`: LRC when it carries `[mm:ss.xx]` tags, else plain text.
    mutating func loadFromText(_ text: String) -> TextLoadResult {
        guard !Self.trimmed(text).isEmpty else { return .empty }
        let looksLikeLrc = Self.timeTag.firstMatch(in: text, range: Self.range(text)) != nil
        load(content: text, source: looksLikeLrc ? .lrc : .txt, resetHistory: false)
        return .loaded
    }

    // MARK: - Selection

    /// `setActiveLine`: out-of-range indexes are ignored; choosing by hand ends auto-advance.
    mutating func setActive(_ index: Int, manual: Bool = false) {
        guard lines.indices.contains(index) else { return }
        activeIndex = index
        if manual {
            autoAdvanceArmed = false
            lastTimestampedIndex = -1
        }
    }

    mutating func moveActive(by step: Int) {
        guard !lines.isEmpty else { return }
        let current = activeIndex < 0 ? 0 : activeIndex
        setActive(max(0, min(lines.count - 1, current + step)), manual: true)
    }

    // MARK: - Editing

    /// `getTimelineDuration`.
    func timelineDuration(playerDuration: Double) -> Double {
        let latest = lines.reduce(0.0) { max($0, $1.timestamp ?? 0) }
        let candidate = max(Self.minimumTimelineDuration, playerDuration.isFinite ? playerDuration : 0, latest + 2)
        return candidate.isFinite && candidate > 0 ? candidate : Self.minimumTimelineDuration
    }

    /// `getAdjacentTimestampInfo`: the nearest line before (`direction < 0`) or after with a timestamp.
    func adjacentTimestamp(of index: Int, direction: Int) -> (index: Int, timestamp: Double)? {
        Self.adjacentTimestamp(in: lines, of: index, direction: direction)
    }

    static func adjacentTimestamp(in lines: [LrcEditorLine], of index: Int, direction: Int) -> (index: Int, timestamp: Double)? {
        guard direction != 0 else { return nil }
        let step = direction > 0 ? 1 : -1
        var candidate = index + step
        while lines.indices.contains(candidate) {
            if let timestamp = lines[candidate].timestamp { return (candidate, timestamp) }
            candidate += step
        }
        return nil
    }

    /// `clampTimestampForIndex`.
    func clampedTimestamp(forIndex index: Int, candidate: Double, duration: Double) -> Double {
        let safeDuration = duration.isFinite && duration > 0 ? duration : timelineDuration(playerDuration: 0)
        let lower = adjacentTimestamp(of: index, direction: -1).map { $0.timestamp + Self.minimumGap } ?? 0
        let upper = adjacentTimestamp(of: index, direction: 1).map { $0.timestamp - Self.minimumGap } ?? safeDuration
        if upper <= lower { return lower }
        guard candidate.isFinite else { return .nan }
        return min(upper, max(lower, candidate))
    }

    /// `addTimestamp` (the T key): stamps the active line, or, after a stamp, the line after it.
    mutating func addTimestamp(at currentTime: Double, playerDuration: Double) -> TimestampResult {
        guard activeIndex >= 0, activeIndex < lines.count else { return TimestampResult() }
        var target = activeIndex
        var result = TimestampResult()
        if autoAdvanceArmed, lastTimestampedIndex == activeIndex {
            if activeIndex + 1 < lines.count { target = activeIndex + 1 } else { result.noNextLine = true }
        }
        let clamped = clampedTimestamp(forIndex: target, candidate: currentTime, duration: timelineDuration(playerDuration: playerDuration))
        if let stamp = Self.normalised(clamped) { lines[target].timestamp = stamp }
        setActive(target)
        saveHistory()
        lastTimestampedIndex = target
        autoAdvanceArmed = true
        result.stampedIndex = target
        return result
    }

    /// `insertInterludeLine` (the I key): a `[間奏]` line after the active one, selected.
    mutating func insertInterlude() {
        let interlude = LrcEditorLine(text: Self.interludeLabel, timestamp: nil)
        if activeIndex == -1 || lines.isEmpty {
            lines.append(interlude)
            activeIndex = lines.count - 1
        } else {
            lines.insert(interlude, at: activeIndex + 1)
            activeIndex += 1
        }
        lastTimestampedIndex = -1
        autoAdvanceArmed = false
        setActive(activeIndex)
        saveHistory()
    }

    /// `undo` (⌘Z).
    mutating func undo() {
        guard history.count > 1 else { return }
        history.removeLast()
        if let previous = history.last {
            lines = previous.lines
            metadataLines = previous.metadataLines
        }
        lastTimestampedIndex = -1
        autoAdvanceArmed = false
        if lines.isEmpty {
            activeIndex = -1
        } else if activeIndex < 0 || activeIndex >= lines.count {
            activeIndex = 0
        }
        if activeIndex >= 0 { setActive(activeIndex) }
    }

    /// Moves timestamps from a timeline drag; the first change of a drag records one history entry.
    mutating func applyTimelineUpdates(_ updates: [TimestampUpdate], recordsHistory: Bool) {
        guard !updates.isEmpty else { return }
        for update in updates where lines.indices.contains(update.index) { lines[update.index].timestamp = update.timestamp }
        if recordsHistory { saveHistory() }
    }

    // MARK: - Saving

    /// `formatLrcTime` of the editor (milliseconds are floored to centiseconds).
    static func formatLrcTime(_ seconds: Double) -> String {
        guard seconds.isFinite, seconds >= 0 else { return "00:00.00" }
        func pad(_ value: Double) -> String { String(format: "%02d", Int(value)) }
        let minutes = (seconds / 60).rounded(.down)
        let wholeSeconds = seconds.truncatingRemainder(dividingBy: 60).rounded(.down)
        let centiseconds = (seconds.truncatingRemainder(dividingBy: 1) * 100).rounded(.down)
        return "\(pad(minutes)):\(pad(wholeSeconds)).\(pad(centiseconds))"
    }

    /// The body `handleSaveLrc` writes: metadata lines, then the timed lines in time order (interludes blank).
    func lrcContent() -> String {
        let timed = lines.enumerated().compactMap { offset, line in line.timestamp.map { (offset, $0, line.text) } }
        let sorted = timed.sorted { $0.1 != $1.1 ? $0.1 < $1.1 : $0.0 < $1.0 }
        let body = sorted.map { _, stamp, text in
            "[\(Self.formatLrcTime(stamp))]\(LyricsTranslationMerger.isInterludeText(text) ? "" : text)"
        }
        return (metadataLines + body).joined(separator: "\n")
    }
}
