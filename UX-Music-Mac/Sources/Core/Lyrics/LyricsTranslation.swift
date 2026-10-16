import Foundation

// Ported from src/renderer/js/features/lyrics-translation.ts (the desktop renderer). Go and the renderer
// are the source of truth: the prompt text, the `.ja.lrc` / `.ja.txt` bodies and the paste parser must
// stay byte-for-byte what the web UI writes, because the files are shared between both apps.

/// One entry of the web's `parseLRC`: strict `[mm:ss.xx]` tags only, every tag on a line becomes an entry.
struct WebLrcLine: Equatable, Sendable {
    var time: Double
    var text: String
    var sourceLine: Int
}

enum LyricsTranslation {
    /// `/\[(\d{2})[:.](\d{2})[.](\d{2,3})\]/g` (ASCII digits only, like JavaScript's `\d`).
    private static let timeTag = try! NSRegularExpression(pattern: #"\[([0-9]{2})[:.]([0-9]{2})[.]([0-9]{2,3})\]"#)
    private static let numberedLine = try! NSRegularExpression(pattern: #"^\s*([0-9]+)[.)、．:：]\s*(.*)$"#)
    private static let invalidFileNameCharacters = try! NSRegularExpression(pattern: #"[<>:"/\\|?*]"#)

    private static func trimmed(_ text: String) -> String { text.trimmingCharacters(in: .whitespacesAndNewlines) }

    private static func fullRange(_ text: String) -> NSRange { NSRange(text.startIndex..., in: text) }

    /// `parseLRC`: sorted by time, then source line; equal or earlier times are nudged up by 0.1 ms so the
    /// sequence is strictly increasing (the binary search of the lyrics view picks only the last of equals).
    static func parseLRC(_ content: String) -> [WebLrcLine] {
        var lyrics: [WebLrcLine] = []
        for (sourceLine, line) in content.components(separatedBy: "\n").enumerated() {
            let matches = timeTag.matches(in: line, range: fullRange(line))
            guard !matches.isEmpty else { continue }
            let text = trimmed(timeTag.stringByReplacingMatches(in: line, range: fullRange(line), withTemplate: ""))
            for match in matches {
                func group(_ index: Int) -> String { String(line[Range(match.range(at: index), in: line)!]) }
                let minutes = Double(group(1)) ?? 0
                let seconds = Double(group(2)) ?? 0
                let fraction = group(3)
                let milliseconds = Double(fraction.padding(toLength: 3, withPad: "0", startingAt: 0)) ?? 0
                lyrics.append(WebLrcLine(time: minutes * 60 + seconds + milliseconds / 1000,
                                         text: text.isEmpty ? " " : text, sourceLine: sourceLine))
            }
        }
        // `Array.sort` is stable; ties on both keys keep the file order.
        lyrics = lyrics.enumerated().sorted { lhs, rhs in
            if lhs.element.time != rhs.element.time { return lhs.element.time < rhs.element.time }
            if lhs.element.sourceLine != rhs.element.sourceLine { return lhs.element.sourceLine < rhs.element.sourceLine }
            return lhs.offset < rhs.offset
        }.map(\.element)
        if lyrics.count > 1 {
            for index in 1 ..< lyrics.count where lyrics[index].time <= lyrics[index - 1].time {
                lyrics[index].time = lyrics[index - 1].time + 1e-4
            }
        }
        return lyrics
    }

    /// `[mm:ss.xx]`, the prefix of a `.ja.lrc` line (`formatLrcTimestamp`).
    static func formatTimestamp(_ seconds: Double) -> String {
        guard seconds.isFinite else { return "[00:00.00]" }
        let minutes = (seconds / 60).rounded(.down)
        let rest = seconds - minutes * 60
        let whole = rest.rounded(.down)
        let centiseconds = min(99, ((rest - whole) * 100).rounded())
        func pad(_ value: Double) -> String { String(format: "%02d", Int(value)) }
        return "[\(pad(minutes)):\(pad(whole)).\(pad(centiseconds))]"
    }

    /// Shown in the prompt in place of an empty English line (`LYRICS_INTERLUDE_PLACEHOLDER`).
    static let interludePlaceholder =
        "[INTERLUDE: no English line on this line — you must still output a separate numbered line; use 間奏, …, ～, or leave nothing after the number; do NOT move the next verse up into this number]"

    /// `buildLyricsTranslationPrompt`: the text the 和訳用プロンプトをコピー item puts on the pasteboard.
    static func buildPrompt(title: String, artist: String, lines: [String]) -> String {
        let shownTitle = trimmed(title).isEmpty ? "(untitled)" : trimmed(title)
        let shownArtist = trimmed(artist).isEmpty ? "(unknown artist)" : trimmed(artist)
        let count = lines.count
        let body = lines.enumerated().map { index, line -> String in
            let text = trimmed(line.replacingOccurrences(of: "\n", with: " "))
            return LyricsTranslationMerger.isInterludeText(text) ? "\(index + 1). \(interludePlaceholder)" : "\(index + 1). \(text)"
        }.joined(separator: "\n")
        return [
            "The following is song lyrics in English. Translate into natural Japanese so that numbered item N in your output corresponds to line N of the list below (same count, no skipping).",
            "There are exactly \(count) lines. You must return exactly \(count) numbered items (1. … through \(count). …). No extra commentary before the list.",
            "If a line is an interlude (marked with [INTERLUDE: …]), keep the same number in your list, but you may leave the text after the number empty. The app hides Japanese on blank English lines. Never renumber or merge a later line into the interlude’s number.",
            "Output format: a numbered list in Japanese only. No titles or explanations before 1.",
            "",
            "Title: \(shownTitle)",
            "Artist: \(shownArtist)",
            "",
            "English lines (one list item = one LRC/line slot; do not change numbering):",
            body
        ].joined(separator: "\n")
    }

    /// `buildJaLrcFileContent`: one line per English timed line; interludes keep only their timestamp.
    static func buildJaLrcFileContent(english: [WebLrcLine], jaLines: [String]) -> String {
        guard !english.isEmpty else { return "" }
        let parts = english.enumerated().map { index, line -> String in
            let stamp = formatTimestamp(line.time)
            if LyricsTranslationMerger.isInterludeText(line.text) { return stamp }
            let japanese = index < jaLines.count ? trimmed(jaLines[index]) : ""
            return "\(stamp) \(japanese.isEmpty ? " " : japanese)"
        }
        return parts.joined(separator: "\n") + "\n"
    }

    /// `buildJaTxtFileContent`: rows over blank English lines are saved empty; others lose trailing whitespace.
    static func buildJaTxtFileContent(jaLines: [String], englishLines: [String]?) -> String {
        let body = jaLines.enumerated().map { index, line -> String in
            if let englishLines, index < englishLines.count, LyricsTranslationMerger.isInterludeText(englishLines[index]) { return "" }
            return trailingTrimmed(line)
        }
        return body.joined(separator: "\n") + "\n"
    }

    private static func trailingTrimmed(_ text: String) -> String {
        var end = text.endIndex
        while end > text.startIndex, text[text.index(before: end)].isWhitespace { end = text.index(before: end) }
        return String(text[..<end])
    }

    enum PasteResult: Equatable {
        case lines([String])
        case failure(String)
    }

    /// `parseNumberedLinesFromPastedText`: a numbered list (`1.` `1)` `1、` …, fullwidth digits too) or, without
    /// any number, plain lines when their count matches.
    static func parseNumberedLines(_ pasted: String, expectedCount: Int) -> PasteResult {
        guard expectedCount >= 1 else { return .failure("歌詞行がありません") }
        let raw = pasted.replacingOccurrences(of: "\r\n", with: "\n")
        guard !trimmed(raw).isEmpty else { return .failure("貼り付け内容が空です") }
        var byIndex: [Int: String] = [:]
        for line in raw.components(separatedBy: "\n") {
            let normalised = String(String.UnicodeScalarView(line.unicodeScalars.map { scalar in
                (0xFF10 ... 0xFF19).contains(scalar.value) ? Unicode.Scalar(scalar.value - 0xFEE0)! : scalar
            }))
            guard let match = numberedLine.firstMatch(in: normalised, range: fullRange(normalised)),
                  let numberRange = Range(match.range(at: 1), in: normalised),
                  let number = Int(normalised[numberRange]), number >= 1,
                  let textRange = Range(match.range(at: 2), in: normalised) else { continue }
            byIndex[number] = trimmed(String(normalised[textRange]))
        }
        if !byIndex.isEmpty {
            return .lines((1 ... expectedCount).map { byIndex[$0] ?? "" })
        }
        let nonEmpty = raw.components(separatedBy: "\n").map(trimmed).filter { !$0.isEmpty }
        if nonEmpty.count == expectedCount { return .lines(nonEmpty) }
        return .failure("行数が一致しません（英語歌詞 \(expectedCount) 行に対し、空行除く \(nonEmpty.count) 行）。1. 2. … の番号付き形式で貼り付けてください。")
    }

    /// `deriveLyricsFileBase`: the file stem of the song with `_` read as a space, else the title.
    static func deriveFileBase(path: String?, title: String?) -> String {
        if let path, !trimmed(path).isEmpty {
            let name = String(trimmed(path).split(whereSeparator: { $0 == "/" || $0 == "\\" }).last ?? "")
            let base: String
            if let dot = name.lastIndex(of: "."), dot > name.startIndex { base = String(name[..<dot]) } else { base = name }
            if !trimmed(base).isEmpty { return trimmed(base.replacingOccurrences(of: "_", with: " ")) }
        }
        return trimmed((title.map(trimmed) ?? "").replacingOccurrences(of: "_", with: " "))
    }

    /// Go's `SanitizeFileName`: characters that are invalid in file names become `_`.
    static func sanitiseFileName(_ name: String) -> String {
        invalidFileNameCharacters.stringByReplacingMatches(in: name, range: fullRange(name), withTemplate: "_")
    }

    /// The base name of the lyrics files, as `FindLyrics` looks them up: Go's candidate with `_` read as a
    /// space and then sanitised (`GetSongLyrics` returns the candidate as it was tried), else derived from the song.
    static func fileBase(goBase: String?, path: String?, title: String?) -> String {
        if let goBase, !trimmed(goBase).isEmpty {
            return sanitiseFileName(trimmed(goBase).replacingOccurrences(of: "_", with: " "))
        }
        return deriveFileBase(path: path, title: title)
    }
}
