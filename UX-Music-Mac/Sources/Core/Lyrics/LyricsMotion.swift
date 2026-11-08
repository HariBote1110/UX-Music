import CoreGraphics
import Foundation

// Ported from UX-Music-Mobile/UX-Music-Mobile/Core/LyricsStageKit.swift (`SidecarLyricsMotionPolicy`,
// `SidecarLyricsActiveLineState`, `SidecarLyricsLayout`, `SidecarLyricsDisplay`), which in turn ports
// the desktop renderer's `lyrics-motion.ts` / `lyrics-manager.ts`. See
// progress/mobile-lyrics-snap.md and progress/desktop-lyrics-snap-and-tap-seek.md.

/// Interludes (blank lines or a literal marker such as `[間奏]`) render as reserved line height only.
enum LyricsDisplay {
    static func text(for raw: String) -> String {
        LyricsTranslationMerger.isInterludeText(raw) ? " " : raw
    }
}

enum LyricsMotionPolicy {
    /// `--line-motion-duration: 800ms` (views.css).
    static let duration: TimeInterval = 0.8
    /// Each line's transition is staggered by its distance from the active line.
    static let staggerStep: TimeInterval = 0.04
    /// A move of up to this many lines is ordinary playback and keeps the cascade.
    static let jumpThresholdLines = 2

    static func staggerDelay(forDistance distance: Int) -> TimeInterval {
        TimeInterval(max(0, distance)) * staggerStep
    }

    /// A move of more than `jumpThresholdLines` (a seek, a click on a distant line, or opening the
    /// pane mid-song from "nothing active" `-1`) must snap instead of cascading.
    static func isJump(from previousIndex: Int, to nextIndex: Int) -> Bool {
        abs(nextIndex - previousIndex) > jumpThresholdLines
    }

    /// The last line whose `startTime <= time`, or `-1` before the first line (nothing highlighted
    /// during an instrumental intro).
    static func activeIndex<Line: LyricsTimedLine>(in lines: [Line], at time: Double) -> Int {
        guard let first = lines.first, time >= first.startTime else { return -1 }
        var best = 0
        for (index, line) in lines.enumerated() where line.startTime <= time {
            best = index
        }
        return best
    }
}

/// The active line plus whether moving to it should animate. Both change in one state write so the
/// per-line animation (keyed on `activeIndex`) sees the decision for exactly the move that caused it.
struct LyricsActiveLineState: Equatable {
    var activeIndex: Int = -1
    var animatesMotion: Bool = false

    /// Moves to `newIndex`. Returns whether anything changed; an unchanged index leaves the state
    /// (including `animatesMotion`) untouched. `immediate` (initial display) always snaps.
    @discardableResult
    mutating func advance(to newIndex: Int, immediate: Bool = false) -> Bool {
        guard newIndex != activeIndex else { return false }
        animatesMotion = !immediate && !LyricsMotionPolicy.isJump(from: activeIndex, to: newIndex)
        activeIndex = newIndex
        return true
    }
}

/// Cumulative top-position layout: the base line (active, or 0 while nothing is active) sits at
/// `paneHeight * anchorRatio`; every other line is stacked above/below by measured height + gap.
enum LyricsLayout {
    /// `LYRICS_LRC_INTER_BLOCK_GAP_PX` (lyrics-manager.ts).
    static let interBlockGap: CGFloat = 16
    /// `LYRICS_MOTION_ANCHOR_RATIO` (lyrics-manager.ts).
    static let anchorRatio: CGFloat = 0.35

    static func tops(heights: [CGFloat], baseIndex: Int, paneHeight: CGFloat, interBlockGap: CGFloat = interBlockGap) -> [CGFloat] {
        guard !heights.isEmpty else { return [] }
        let base = min(max(0, baseIndex), heights.count - 1)
        var tops = [CGFloat](repeating: 0, count: heights.count)
        tops[base] = paneHeight * anchorRatio
        if base + 1 < heights.count {
            for index in (base + 1)..<heights.count {
                tops[index] = tops[index - 1] + heights[index - 1] + interBlockGap
            }
        }
        if base > 0 {
            for index in stride(from: base - 1, through: 0, by: -1) {
                tops[index] = tops[index + 1] - heights[index] - interBlockGap
            }
        }
        return tops
    }

    /// Lines within half a pane above or below the visible area. Off-screen lines cannot be seen
    /// through the edge fade, and animating all of them (with a per-distance stagger of up to several
    /// seconds) kept the window re-rendering almost continuously during playback.
    static func visibleIndices(tops: [CGFloat], heights: [CGFloat], paneHeight: CGFloat) -> [Int] {
        let margin = paneHeight * 0.5
        return tops.indices.filter { tops[$0] + heights[$0] >= -margin && tops[$0] <= paneHeight + margin }
    }
}

/// What the lyrics tab shows for one lyrics document (`SongLyrics`).
enum LyricsDocument: Equatable {
    case none
    case synced([TranslatedTimedLine])
    case plain([TranslatedPlainLine])

    init(_ lyrics: SongLyrics?) {
        guard let lyrics, lyrics.found, let content = lyrics.content,
              !content.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            self = .none
            return
        }
        let translation = lyrics.translationContent?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        if lyrics.type == "lrc" {
            let timed = LRCParser.parseTimedLines(content)
            if !timed.isEmpty {
                self = .synced(Self.merge(timed, translation: translation, format: lyrics.translationFormat))
                return
            }
        }
        self = .plain(LyricsTranslationMerger.mergePlainWithJaTxt(
            primaryText: content.trimmingCharacters(in: .newlines),
            translationText: translation
        ))
    }

    /// `.ja.lrc` pairs by timestamp, anything else positionally (Mobile's `SidecarLyricsTranslationMerge`).
    private static func merge(_ primary: [LRCParser.TimedLine], translation: String, format: String?) -> [TranslatedTimedLine] {
        guard !translation.isEmpty else {
            return primary.map { TranslatedTimedLine(id: $0.id, startTime: $0.startTime, text: $0.text, translation: nil) }
        }
        if format == "lrc" {
            return LyricsTranslationMerger.mergeTimedWithJaLRC(primary: primary, translation: LRCParser.parseTimedLines(translation))
        }
        return LyricsTranslationMerger.mergeTimedWithJaTxt(primary: primary, translationText: translation)
    }
}
