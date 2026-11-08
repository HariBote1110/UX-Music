import Foundation
import Testing
import UXMAPITypes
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
        SongLyrics(revision: "1", found: found, type: type, format: type == "lrc" ? "lrc" : "plain",
                   content: content, translationContent: translation, translationFormat: format)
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

/// A fake of the lyrics contract: reads by track id, and records every save with the revision it quoted.
final class FakeLyricsBackend: LyricsBackend, @unchecked Sendable {
    private let lock = NSLock()
    private var _stored: [String: SongLyrics] = [:]
    private var _reads: [String] = []
    private var _saves: [LyricsSave] = []
    private var _saveFailure: (any Error)?

    var stored: [String: SongLyrics] {
        get { lock.withLock { _stored } }
        set { lock.withLock { _stored = newValue } }
    }
    var reads: [String] { lock.withLock { _reads } }
    var saves: [LyricsSave] { lock.withLock { _saves } }
    var saveFailure: (any Error)? {
        get { lock.withLock { _saveFailure } }
        set { lock.withLock { _saveFailure = newValue } }
    }

    func lyrics(trackID: String) async throws -> SongLyrics {
        lock.withLock { _reads.append(trackID) }
        return stored[trackID] ?? SongLyrics(revision: "0", found: false)
    }

    func save(_ save: LyricsSave) async throws -> SongLyrics {
        lock.withLock { _saves.append(save) }
        if let failure = saveFailure { throw failure }
        return SongLyrics(revision: "next", found: true)
    }
}

/// The contract's own document, decoded from its JSON, as the generated client hands it over.
private func contractDocument(_ json: String) throws -> Components.Schemas.LyricsDocument {
    try JSONDecoder().decode(Components.Schemas.LyricsDocument.self, from: Data(json.utf8))
}

private func queueItem(_ id: String) -> QueueItem {
    QueueItem(id: id, type: "file", path: "/music/\(id).flac", title: "T\(id)", artist: "A", album: "B", artworkId: "")
}

private let syncedDocument = #"{"trackId":"t1","revision":"7","available":true,"format":"lrc","text":"[00:01.00]Hi","translation":"[00:01.00]やあ","translationFormat":"lrc","cues":[]}"#

@MainActor
struct LyricsContractDisplayTests {
    @Test func documentKeepsRevisionFormatTextTranslationAndTranslationFormat() throws {
        let lyrics = SongLyrics(try contractDocument(syncedDocument))
        #expect(lyrics == SongLyrics(revision: "7", found: true, type: "lrc", format: "lrc", content: "[00:01.00]Hi",
                                     translationContent: "[00:01.00]やあ", translationFormat: "lrc"))
    }

    @Test func srtAndVttShowAsPlainTextInTheirOwnFormat() throws {
        let srt = try contractDocument(#"{"trackId":"t2","revision":"2","available":true,"format":"srt","text":"1\n00:00:01,000 --> 00:00:02,000\nHi","cues":[]}"#)
        let lyrics = SongLyrics(srt)
        #expect(lyrics.type == "txt")
        #expect(lyrics.format == "srt")
        #expect(lyrics.translationContent == nil)
    }

    @Test func aTrackWithoutLyricsIsNotFound() throws {
        let lyrics = SongLyrics(try contractDocument(#"{"trackId":"t3","revision":"0","available":false,"cues":[]}"#))
        #expect(lyrics.found == false)
        #expect(lyrics.type == nil)
        #expect(LyricsDocument(lyrics) == .none)
    }

    @Test func storeReadsTheTrackByIdFromTheContractAndShowsSyncedLines() async throws {
        let backend = FakeLyricsBackend()
        backend.stored["t1"] = SongLyrics(try contractDocument(syncedDocument))
        let store = LyricsStore(backend: backend)
        await store.load(queueItem("t1"))
        #expect(backend.reads == ["t1"])
        guard case .synced(let lines) = store.document else { Issue.record("expected synced lyrics"); return }
        #expect(lines.map(\.text) == ["Hi"])
        #expect(lines.map(\.translation) == ["やあ"])
    }

    @Test func storeShowsNotFoundForATrackWithoutLyrics() async {
        let store = LyricsStore(backend: FakeLyricsBackend())
        await store.load(queueItem("t9"))
        #expect(store.document == .none)
        #expect(store.context == .none)
    }

    @Test func translationSaveSendsTheTranslationAndNoTextPatch() async throws {
        let backend = FakeLyricsBackend()
        backend.stored["t1"] = SongLyrics(revision: "7", found: true, type: "txt", format: "plain", content: "One")
        let store = LyricsStore(backend: backend)
        await store.load(queueItem("t1"))
        try await store.saveTranslation(text: "いち", format: "plain")
        #expect(backend.saves == [LyricsSave(trackID: "t1", expectedRevision: "7", format: "plain",
                                             text: nil, translation: "いち", translationFormat: "plain")])
    }
}

@MainActor
struct LrcEditorContractTests {
    @Test func editorSaveSendsLrcTextAndTheRevisionItOpenedWith() async throws {
        let backend = FakeLyricsBackend()
        backend.stored["t1"] = SongLyrics(try contractDocument(syncedDocument))
        let editor = LrcEditorStore(song: queueItem("t1"), app: nil, backend: backend)
        await editor.load()
        await editor.performSave()
        let save = try #require(backend.saves.first)
        #expect(save.trackID == "t1")
        #expect(save.expectedRevision == "7")
        #expect(save.format == "lrc")
        #expect(save.text == editor.model.lrcContent())
        #expect(save.translation == nil)
        #expect(save.translationFormat == nil)
    }

    @Test func revisionConflictShowsTheReloadOfferAndNeverRetries() async {
        let backend = FakeLyricsBackend()
        backend.stored["t1"] = SongLyrics(try! contractDocument(syncedDocument))
        backend.saveFailure = ContractError.failure(ContractFailure(code: "revision_conflict", message: "changed elsewhere",
                                                                    retryable: false, currentRevision: "9"))
        let editor = LrcEditorStore(song: queueItem("t1"), app: nil, backend: backend)
        await editor.load()
        await editor.performSave()
        #expect(backend.saves.count == 1)
        #expect(editor.reloadOffered)
        #expect(!editor.isSaving)
    }

    @Test func aTrackWithoutLyricsOpensTheEmptyEditor() async {
        let editor = LrcEditorStore(song: queueItem("t9"), app: nil, backend: FakeLyricsBackend())
        await editor.load()
        #expect(editor.placeholder == .notFound)
        #expect(editor.showsTextInput)
    }
}
