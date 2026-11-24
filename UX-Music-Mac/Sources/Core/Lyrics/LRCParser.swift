import Foundation

// Ported from UX-Music-Mobile/UX-Music-Mobile/Core/LRCParser.swift. Keep the two in step:
// the native Mac app must parse and time lyric lines exactly as Mobile does.

/// Any lyric line that carries a synced start time.
protocol LyricsTimedLine {
    var startTime: Double { get }
}

/// Minimal LRC parsing for synced display (timestamp → line text).
enum LRCParser {
    struct TimedLine: Identifiable, Equatable, Sendable, LyricsTimedLine {
        let id: Int
        let startTime: Double
        let text: String
    }

    /// Returns timed lines sorted by `startTime`. Skips non-timestamp tags such as `[ti:…]`.
    static func parseTimedLines(_ raw: String) -> [TimedLine] {
        var out: [TimedLine] = []
        var nextId = 0
        // A leading BOM is not whitespace, so trimming would leave it in front of the first tag
        // and the first line would be dropped; strip it before splitting.
        let content = raw.hasPrefix("\u{FEFF}") ? String(raw.dropFirst()) : raw
        for rawLine in content.split(whereSeparator: \.isNewline) {
            let trimmed = String(rawLine).trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmed.isEmpty else { continue }
            guard let (seconds, remainder) = extractLeadingTimestamp(trimmed) else { continue }
            nextId += 1
            out.append(TimedLine(id: nextId, startTime: seconds, text: remainder.trimmingCharacters(in: .whitespaces)))
        }
        return out.sorted { $0.startTime < $1.startTime }
    }

    /// `(seconds, textAfterClosingBracket)` when the line begins with a numeric timestamp tag.
    private static func extractLeadingTimestamp(_ line: String) -> (Double, String)? {
        guard line.hasPrefix("["), let close = line.firstIndex(of: "]") else { return nil }
        let tag = String(line[line.index(after: line.startIndex) ..< close])
        guard let seconds = parseTimestampTag(tag) else { return nil }
        return (seconds, String(line[line.index(after: close)...]))
    }

    private static func parseTimestampTag(_ inner: String) -> Double? {
        let parts = inner.split(separator: ":", omittingEmptySubsequences: false).map(String.init)
        guard parts.count == 2 || parts.count == 3 else { return nil }
        guard parts.allSatisfy({ !$0.isEmpty }) else { return nil }
        guard parts.allSatisfy({ $0.allSatisfy { $0.isNumber || $0 == "." } }) else { return nil }
        if parts.count == 3 {
            guard let hours = Double(parts[0]), let minutes = Double(parts[1]),
                  let seconds = parseSecondsFragment(parts[2]) else { return nil }
            return hours * 3600 + minutes * 60 + seconds
        }
        guard let minutes = Double(parts[0]), let seconds = parseSecondsFragment(parts[1]) else { return nil }
        return minutes * 60 + seconds
    }

    /// Integer seconds plus an optional `.xx` / `.xxx` fractional part.
    private static func parseSecondsFragment(_ text: String) -> Double? {
        guard let dot = text.firstIndex(of: ".") else { return Double(text) }
        let fraction = String(text[text.index(after: dot)...])
        guard let whole = Double(text[..<dot]), !fraction.isEmpty, fraction.allSatisfy(\.isNumber),
              let value = Double(fraction) else { return nil }
        return whole + value / pow(10, Double(fraction.count))
    }
}
