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

    @Test func aLeadingByteOrderMarkDoesNotDropTheFirstLine() {
        let lines = LRCParser.parseTimedLines("\u{FEFF}[00:01.00]Hello\n[00:02.00]World")
        #expect(lines.map(\.text) == ["Hello", "World"])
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

    /// N-10: multiple lines sharing one timestamp must consume their translations in order rather than
    /// discarding lines after the first.
    @Test func timedWithTimedTranslationPreservesDuplicateTimestampLinesInOrder() {
        let primary = LRCParser.parseTimedLines("[00:01.00]First\n[00:01.00]Second\n[00:05.00]Third")
        let translation = LRCParser.parseTimedLines("[00:01.00]一番目\n[00:01.00]二番目\n[00:05.00]三番目")
        let merged = LyricsTranslationMerger.mergeTimedWithJaLRC(primary: primary, translation: translation)
        #expect(merged.map(\.translation) == ["一番目", "二番目", "三番目"])
    }

    /// N-10: a blank timestamp match must fall back to the positional translation instead of suppressing it.
    @Test func timedWithTimedTranslationFallsBackToIndexWhenTimeMatchIsBlank() {
        let primary = [
            LRCParser.TimedLine(id: 1, startTime: 1.0, text: "First"),
            LRCParser.TimedLine(id: 2, startTime: 2.0, text: "Second")
        ]
        let translation = [
            LRCParser.TimedLine(id: 1, startTime: 2.0, text: " "),
            LRCParser.TimedLine(id: 2, startTime: 2.0, text: "二番目")
        ]
        let merged = LyricsTranslationMerger.mergeTimedWithJaLRC(primary: primary, translation: translation)
        #expect(merged.map(\.translation) == [nil, "二番目"])
    }

    /// N-10: extra translation rows beyond `primaryRows.count` must not append blank `" "` primary lines.
    @Test func plainWithPlainTranslationCapsRowsAtPrimaryCount() {
        let merged = LyricsTranslationMerger.mergePlainWithJaTxt(
            primaryText: "Line 1\nLine 2",
            translationText: "行 1\n行 2\n余分 3\n余分 4"
        )
        #expect(merged == [
            TranslatedPlainLine(text: "Line 1", translation: "行 1"),
            TranslatedPlainLine(text: "Line 2", translation: "行 2")
        ])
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
    private var _readFailure: (any Error)?
    private var _saveGate: (@Sendable () async -> Void)?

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
    var readFailure: (any Error)? {
        get { lock.withLock { _readFailure } }
        set { lock.withLock { _readFailure = newValue } }
    }
    /// Awaited inside `save`, after the save is recorded: the place to act while a save is in flight.
    var saveGate: (@Sendable () async -> Void)? {
        get { lock.withLock { _saveGate } }
        set { lock.withLock { _saveGate = newValue } }
    }

    func lyrics(trackID: String) async throws -> SongLyrics {
        lock.withLock { _reads.append(trackID) }
        if let failure = readFailure { throw failure }
        return stored[trackID] ?? SongLyrics(revision: "0", found: false)
    }

    func save(_ save: LyricsSave) async throws -> SongLyrics {
        lock.withLock { _saves.append(save) }
        if let failure = saveFailure { throw failure }
        if let gate = saveGate { await gate() }
        return SongLyrics(revision: "next", found: true)
    }
}

/// A one-way gate for tests: `wait` suspends until `open` is called.
final class AsyncGate: @unchecked Sendable {
    private let lock = NSLock()
    private var isOpen = false
    private var waiters: [CheckedContinuation<Void, Never>] = []

    func wait() async {
        await withCheckedContinuation { continuation in
            lock.withLock {
                if isOpen { continuation.resume() } else { waiters.append(continuation) }
            }
        }
    }

    func open() {
        let pending = lock.withLock { () -> [CheckedContinuation<Void, Never>] in
            isOpen = true
            let waiting = waiters
            waiters = []
            return waiting
        }
        for waiter in pending { waiter.resume() }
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

    /// F108/F109: while the next song's lyrics are still loading, `songID` already names it but `current`
    /// still holds the previous song's; a save in that window must not pair the two.
    @Test func aTranslationSaveWhileTheNextSongLoadsIsRefused() async throws {
        let backend = FakeLyricsBackend()
        backend.stored["t1"] = SongLyrics(revision: "7", found: true, type: "txt", format: "plain", content: "One")
        backend.stored["t2"] = SongLyrics(revision: "3", found: true, type: "txt", format: "plain", content: "Two")
        let store = LyricsStore(backend: backend)
        await store.load(queueItem("t1"))
        store.sync(to: queueItem("t2"))
        #expect(store.songID == "t2")
        #expect(store.phase == .loading)
        await #expect(throws: (any Error).self) { try await store.saveTranslation(text: "に", format: "plain") }
        #expect(backend.saves.isEmpty)
        await store.load(queueItem("t2"))
        try await store.saveTranslation(text: "に", format: "plain")
        #expect(backend.saves.map(\.trackID) == ["t2"])
        #expect(backend.saves.map(\.expectedRevision) == ["3"])
    }

    /// F108: a save moves the revision on; the next save quotes the one the first save returned, not the
    /// revision the lyrics were originally read at.
    @Test func aSecondTranslationSaveQuotesTheRevisionTheFirstOneReturned() async throws {
        let backend = FakeLyricsBackend()
        backend.stored["t1"] = SongLyrics(revision: "7", found: true, type: "txt", format: "plain", content: "One")
        let store = LyricsStore(backend: backend)
        await store.load(queueItem("t1"))
        try await store.saveTranslation(text: "いち", format: "plain")
        try await store.saveTranslation(text: "いち・改", format: "plain")
        #expect(backend.saves.map(\.expectedRevision) == ["7", "next"])
    }

    /// F110: a backend failure is a failed load, not a song without lyrics.
    @Test func aFailedReadIsNotShownAsNoLyrics() async {
        let backend = FakeLyricsBackend()
        backend.readFailure = ContractError.malformed("read failed")
        let store = LyricsStore(backend: backend)
        await store.load(queueItem("t1"))
        #expect(store.phase == .failed)
        #expect(store.current == nil)
        #expect(store.document == .none)
        #expect(store.context == .none)
    }

    /// N-03: a translation save that finishes after the playing song changed must not overwrite
    /// the new song's lyrics state.
    @Test func aTranslationSaveFinishingAfterSongChangeDoesNotOverwriteTheNewSong() async throws {
        let backend = FakeLyricsBackend()
        backend.stored["t1"] = SongLyrics(revision: "7", found: true, type: "txt", format: "plain", content: "One")
        backend.stored["t2"] = SongLyrics(revision: "3", found: true, type: "txt", format: "plain", content: "Two")
        let gate = AsyncGate()
        backend.saveGate = { await gate.wait() }
        let store = LyricsStore(backend: backend)
        await store.load(queueItem("t1"))

        let saving = Task { try await store.saveTranslation(text: "いち", format: "plain") }
        for _ in 0..<400 where backend.saves.isEmpty { try? await Task.sleep(for: .milliseconds(2)) }
        #expect(backend.saves.count == 1)

        await store.load(queueItem("t2"))
        #expect(store.songID == "t2")
        #expect(store.current?.revision == "3")
        let revisionAfterT2 = store.revision

        gate.open()
        try await saving.value

        #expect(store.songID == "t2")
        #expect(store.current?.revision == "3")
        #expect(store.current?.content == "Two")
        #expect(store.revision == revisionAfterT2)
    }

    /// N-03: a translation save for the current song advances `revision` so views refresh.
    @Test func aTranslationSaveBumpsRevisionForTheSameSong() async throws {
        let backend = FakeLyricsBackend()
        backend.stored["t1"] = SongLyrics(revision: "7", found: true, type: "txt", format: "plain", content: "One")
        let store = LyricsStore(backend: backend)
        await store.load(queueItem("t1"))
        let before = store.revision
        try await store.saveTranslation(text: "いち", format: "plain")
        #expect(store.revision == before + 1)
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

    /// F106: a reload that finds nothing must not leave the previous document's lines in the editor.
    @Test func aReloadThatFindsNothingClearsThePreviousLines() async throws {
        let backend = FakeLyricsBackend()
        backend.stored["t1"] = SongLyrics(try contractDocument(syncedDocument))
        let editor = LrcEditorStore(song: queueItem("t1"), app: nil, backend: backend)
        await editor.load()
        #expect(!editor.model.lines.isEmpty)
        backend.stored["t1"] = SongLyrics(revision: "8", found: false)
        await editor.load()
        #expect(editor.placeholder == .notFound)
        #expect(editor.model.lines.isEmpty)
        #expect(editor.showsTextInput)
    }

    /// F106: a reload that fails clears the previous lines too, and a later successful load shows its
    /// lines with the paste area gone.
    @Test func aFailedReloadClearsTheLinesAndTheNextLoadRestoresThem() async throws {
        let backend = FakeLyricsBackend()
        backend.stored["t1"] = SongLyrics(try contractDocument(syncedDocument))
        let editor = LrcEditorStore(song: queueItem("t1"), app: nil, backend: backend)
        await editor.load()
        backend.readFailure = ContractError.malformed("read failed")
        await editor.load()
        #expect(editor.placeholder == .loadError)
        #expect(editor.model.lines.isEmpty)
        backend.readFailure = nil
        await editor.load()
        #expect(editor.placeholder == .none)
        #expect(!editor.model.lines.isEmpty)
        #expect(!editor.showsTextInput)
    }

    /// F107: while a save is in flight the editing entry points refuse, so an edit made in that window
    /// is not silently lost when the successful save closes the editor.
    @Test func editsDuringASaveAreRefused() async throws {
        let backend = FakeLyricsBackend()
        backend.stored["t1"] = SongLyrics(try contractDocument(syncedDocument))
        let gate = AsyncGate()
        backend.saveGate = { await gate.wait() }
        let editor = LrcEditorStore(song: queueItem("t1"), app: nil, backend: backend)
        await editor.load()
        let linesBefore = editor.model.lines.count
        let saving = Task { await editor.performSave() }
        for _ in 0..<400 where backend.saves.isEmpty { try? await Task.sleep(for: .milliseconds(2)) }
        #expect(backend.saves.count == 1)
        #expect(editor.isSaving)
        editor.insertInterlude()
        #expect(editor.model.lines.count == linesBefore)
        gate.open()
        await saving.value
        #expect(!editor.isSaving)
        #expect(editor.model.lines.count == linesBefore)
    }
}
