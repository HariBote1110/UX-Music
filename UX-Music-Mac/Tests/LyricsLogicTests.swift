import Foundation
import Testing
@testable import UX_Music

/// Parity tests for the lyrics rules ported from UX Music Mobile
/// (`Core/LRCParser.swift`, `Core/LyricsTranslationMerger.swift`, `Core/LyricsStageKit.swift`).
struct LRCParserTests {
    @Test func skipsMetadataTagsAndSortsByTime() {
        let raw = """
        [ti:Title]
        [ar:Artist]
        [00:15.50]Second
        [00:12.00]First line
        not a timed line
        """
        let lines = LRCParser.parseTimedLines(raw)
        #expect(lines.map(\.text) == ["First line", "Second"])
        #expect(abs(lines[0].startTime - 12.0) < 0.001)
        #expect(abs(lines[1].startTime - 15.5) < 0.001)
    }

    @Test func parsesMillisecondsAndHours() {
        let lines = LRCParser.parseTimedLines("[01:02.345]A\n[1:00:01]B\n[00:03.5]C")
        #expect(lines.map(\.text) == ["C", "A", "B"])
        #expect(abs(lines[0].startTime - 3.5) < 0.0001)
        #expect(abs(lines[1].startTime - 62.345) < 0.0001)
        #expect(abs(lines[2].startTime - 3601) < 0.0001)
    }

    @Test func keepsEmptyTimedLinesAsInterludes() {
        let lines = LRCParser.parseTimedLines("[00:01.00]\n[00:02.00]  text  ")
        #expect(lines.map(\.text) == ["", "text"])
    }
}

struct LyricsMotionPolicyTests {
    private let lines = [
        LRCParser.TimedLine(id: 1, startTime: 10, text: "A"),
        LRCParser.TimedLine(id: 2, startTime: 20, text: "B"),
        LRCParser.TimedLine(id: 3, startTime: 30, text: "C")
    ]

    @Test func activeIndexIsMinusOneBeforeTheFirstLine() {
        #expect(LyricsMotionPolicy.activeIndex(in: lines, at: 5) == -1)
        #expect(LyricsMotionPolicy.activeIndex(in: lines, at: 10) == 0)
        #expect(LyricsMotionPolicy.activeIndex(in: lines, at: 25) == 1)
        #expect(LyricsMotionPolicy.activeIndex(in: lines, at: 99) == 2)
        #expect(LyricsMotionPolicy.activeIndex(in: [LRCParser.TimedLine](), at: 5) == -1)
    }

    @Test func movesOfMoreThanTwoLinesAreJumps() {
        #expect(!LyricsMotionPolicy.isJump(from: 3, to: 4))
        #expect(!LyricsMotionPolicy.isJump(from: 3, to: 5))
        #expect(LyricsMotionPolicy.isJump(from: 3, to: 6))
        #expect(LyricsMotionPolicy.isJump(from: 6, to: 3))
        #expect(LyricsMotionPolicy.isJump(from: -1, to: 40))
    }

    @Test func staggerDelayGrowsWithDistance() {
        #expect(LyricsMotionPolicy.staggerDelay(forDistance: 0) == 0)
        #expect(abs(LyricsMotionPolicy.staggerDelay(forDistance: 3) - 0.12) < 0.0001)
        #expect(LyricsMotionPolicy.staggerDelay(forDistance: -2) == 0)
    }
}

struct LyricsActiveLineStateTests {
    @Test func openingMidSongSnaps() {
        var state = LyricsActiveLineState()
        let changed = state.advance(to: 40, immediate: true)
        #expect(changed)
        #expect(state.activeIndex == 40)
        #expect(!state.animatesMotion)
    }

    @Test func firstTickFromNothingToFarLineSnaps() {
        var state = LyricsActiveLineState()
        state.advance(to: 12)
        #expect(!state.animatesMotion)
    }

    @Test func adjacentStepsCascade() {
        var state = LyricsActiveLineState()
        state.advance(to: 0)
        #expect(state.animatesMotion)
        state.advance(to: 1)
        #expect(state.animatesMotion)
        state.advance(to: 3)
        #expect(state.animatesMotion)
    }

    @Test func jumpOfThreeOrMoreLinesSnaps() {
        var state = LyricsActiveLineState(activeIndex: 5, animatesMotion: true)
        state.advance(to: 8)
        #expect(!state.animatesMotion)
    }

    @Test func unchangedIndexLeavesStateUntouched() {
        var state = LyricsActiveLineState(activeIndex: 5, animatesMotion: true)
        let changed = state.advance(to: 5, immediate: true)
        #expect(!changed)
        #expect(state.animatesMotion)
    }
}

struct LyricsLayoutTests {
    @Test func stacksLinesAroundTheAnchor() {
        let tops = LyricsLayout.tops(heights: [20, 30, 40], baseIndex: 1, paneHeight: 200)
        let expected: [CGFloat] = [34, 70, 116]
        #expect(tops == expected)
    }

    @Test func clampsBaseIndex() {
        let clamped: [CGFloat] = [35, 61]
        #expect(LyricsLayout.tops(heights: [10, 10], baseIndex: -1, paneHeight: 100) == clamped)
        #expect(LyricsLayout.tops(heights: [], baseIndex: 0, paneHeight: 100).isEmpty)
    }
}

struct LyricsTranslationMergerTests {
    @Test func timedWithTimedTranslationMatchesByTimestamp() {
        let primary = LRCParser.parseTimedLines("[00:01.00]Hello\n[00:02.00]\n[00:03.00]World")
        let translation = LRCParser.parseTimedLines("[00:03.00]世界\n[00:01.00]こんにちは")
        let merged = LyricsTranslationMerger.mergeTimedWithJaLRC(primary: primary, translation: translation)
        #expect(merged.map(\.translation) == ["こんにちは", nil, "世界"])
    }

    @Test func timedWithPlainTranslationPairsByPosition() {
        let primary = LRCParser.parseTimedLines("[00:01.00]Hello\n[00:02.00]World")
        let merged = LyricsTranslationMerger.mergeTimedWithJaTxt(primary: primary, translationText: "やあ\n  ")
        #expect(merged.map(\.translation) == ["やあ", nil])
    }

    @Test func interludeMarkersNeverReceiveTranslations() {
        #expect(LyricsTranslationMerger.isInterludeText("[間奏]"))
        #expect(LyricsTranslationMerger.isInterludeText("  "))
        #expect(!LyricsTranslationMerger.isInterludeText("la"))
        let merged = LyricsTranslationMerger.mergePlainWithJaTxt(primaryText: "a\n[間奏]", translationText: "あ\nい")
        #expect(merged == [TranslatedPlainLine(text: "a", translation: "あ"), TranslatedPlainLine(text: "[間奏]", translation: nil)])
    }
}

struct LyricsDocumentTests {
    private func lyrics(type: String?, content: String?, translation: String? = nil, format: String? = nil, found: Bool = true) -> SongLyrics {
        SongLyrics(found: found, type: type, content: content, translationContent: translation, translationFormat: format, lyricsFileBase: nil)
    }

    @Test func notFoundIsEmpty() {
        #expect(LyricsDocument(lyrics(type: nil, content: nil, found: false)) == .none)
        #expect(LyricsDocument(nil) == .none)
    }

    @Test func lrcBecomesSyncedWithTranslations() {
        let document = LyricsDocument(lyrics(type: "lrc", content: "[00:01.00]Hi", translation: "[00:01.00]やあ", format: "lrc"))
        guard case .synced(let lines) = document else { Issue.record("expected synced"); return }
        #expect(lines.map(\.text) == ["Hi"])
        #expect(lines.map(\.translation) == ["やあ"])
    }

    @Test func lrcWithoutTimestampsFallsBackToPlainText() {
        #expect(LyricsDocument(lyrics(type: "lrc", content: "just words")) == .plain([TranslatedPlainLine(text: "just words", translation: nil)]))
    }

    @Test func txtBecomesPlainLines() {
        let document = LyricsDocument(lyrics(type: "txt", content: "one\n\ntwo", translation: "いち\n\nに", format: "txt"))
        #expect(document == .plain([
            TranslatedPlainLine(text: "one", translation: "いち"),
            TranslatedPlainLine(text: " ", translation: nil),
            TranslatedPlainLine(text: "two", translation: "に")
        ]))
    }

    @Test func interludeLinesDisplayAsBlank() {
        #expect(LyricsDisplay.text(for: "[間奏]") == " ")
        #expect(LyricsDisplay.text(for: "words") == "words")
    }
}

struct LyricsVisibleWindowTests {
    @Test func keepsLinesWithinHalfAPaneOfTheVisibleArea() {
        let tops: [CGFloat] = [-300, -120, -20, 70, 200, 290, 460]
        let heights: [CGFloat] = [40, 40, 40, 40, 40, 40, 40]
        #expect(LyricsLayout.visibleIndices(tops: tops, heights: heights, paneHeight: 200) == [1, 2, 3, 4, 5])
    }

    @Test func emptyLyricsHaveNoVisibleLines() {
        #expect(LyricsLayout.visibleIndices(tops: [], heights: [], paneHeight: 200).isEmpty)
    }
}
