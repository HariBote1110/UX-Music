import Foundation
import Testing
@testable import UX_Music

/// Behaviour of `lrc-editor.ts`: parsing, timestamp tapping with auto-advance, interludes, undo, saving.
struct LrcEditorLoadTests {
    @Test func parsesTimestampsTextAndMetadata() {
        var model = LrcEditorModel()
        model.load(content: "[ti:Song]\n[AR:Someone]\n[00:12.50]Hello\n[01:02.345]World", source: .lrc)
        #expect(model.metadataLines == ["[ti:Song]", "[AR:Someone]"])
        #expect(model.lines == [LrcEditorLine(text: "Hello", timestamp: 12.5), LrcEditorLine(text: "World", timestamp: 62.345)])
    }

    @Test func everyTagOfAMultiTagLineBecomesALine() {
        var model = LrcEditorModel()
        model.load(content: "[00:01.00][00:05.00]Chorus", source: .lrc)
        #expect(model.lines == [LrcEditorLine(text: "Chorus", timestamp: 1), LrcEditorLine(text: "Chorus", timestamp: 5)])
    }

    @Test func untimedAndBlankLinesStayAsUntimedLines() {
        var model = LrcEditorModel()
        model.load(content: "plain\n\n  [00:01.00]  spaced  \n", source: .lrc)
        #expect(model.lines == [
            LrcEditorLine(text: "plain", timestamp: nil),
            LrcEditorLine(text: "", timestamp: nil),
            LrcEditorLine(text: "spaced", timestamp: 1),
            LrcEditorLine(text: "", timestamp: nil)
        ])
    }

    @Test func onlyTwoDigitMinutesAndSecondsAreTags() {
        var model = LrcEditorModel()
        model.load(content: "[0:12.50]x\n[00:12]y", source: .lrc)
        #expect(model.lines == [LrcEditorLine(text: "[0:12.50]x", timestamp: nil), LrcEditorLine(text: "[00:12]y", timestamp: nil)])
    }

    @Test func crlfAndLoneCrAreLineBreaks() {
        var model = LrcEditorModel()
        model.load(content: "[00:01.00]a\r\n[00:02.00]b\r[00:03.00]c", source: .lrc)
        #expect(model.lines.map(\.text) == ["a", "b", "c"])
    }

    @Test func plainTextKeepsEachLineAndBlanksBecomeEmpty() {
        var model = LrcEditorModel()
        model.load(content: "One\n   \n  Three", source: .txt)
        #expect(model.lines == [
            LrcEditorLine(text: "One", timestamp: nil),
            LrcEditorLine(text: "", timestamp: nil),
            LrcEditorLine(text: "  Three", timestamp: nil)
        ])
    }

    @Test func selectsTheFirstLineAndStartsWithOneHistoryEntry() {
        var model = LrcEditorModel()
        model.load(content: "a\nb", source: .txt)
        #expect(model.activeIndex == 0)
        #expect(!model.canUndo)
        #expect(!model.autoAdvanceArmed)
    }

    @Test func aFileWithOnlyMetadataLeavesNoLines() {
        var model = LrcEditorModel()
        model.load(content: "[ti:x]\n[ar:y]", source: .lrc)
        #expect(model.lines.isEmpty)
        #expect(model.metadataLines == ["[ti:x]", "[ar:y]"])
        #expect(model.activeIndex == -1)
    }

    @Test func pastedTextIsReadAsLrcWhenItHasTags() {
        var model = LrcEditorModel()
        #expect(model.loadFromText("  \n ") == .empty)
        #expect(model.lines.isEmpty)
        #expect(model.loadFromText("[00:01.00]a\nb") == .loaded)
        #expect(model.lines == [LrcEditorLine(text: "a", timestamp: 1), LrcEditorLine(text: "b", timestamp: nil)])
        #expect(model.loadFromText("x\ny") == .loaded)
        #expect(model.lines.map(\.timestamp) == [nil, nil])
    }

    @Test func recordsTheEmptyStateAsTheFirstHistoryEntry() {
        var model = LrcEditorModel()
        model.recordInitialHistory()
        _ = model.loadFromText("a\nb")
        #expect(model.canUndo)
        model.undo()
        #expect(model.lines.isEmpty)
    }

    @Test func loadingANewDocumentResetsTheUndoHistory() {
        var model = LrcEditorModel()
        model.load(content: "a\nb", source: .txt)
        _ = model.addTimestamp(at: 1, playerDuration: 100)
        #expect(model.canUndo)
        model.load(content: "c\nd", source: .txt)
        #expect(!model.canUndo)
        model.undo()
        #expect(model.lines.map(\.text) == ["c", "d"])
    }

    @Test func loadingAnEmptyDocumentClearsTheActiveLine() {
        var model = LrcEditorModel()
        model.load(content: "a\nb\nc\nd\ne\nf", source: .txt)
        model.setActive(5, manual: true)
        #expect(model.activeIndex == 5)
        model.load(content: "[ti:x]\n[ar:y]", source: .lrc)
        #expect(model.lines.isEmpty)
        #expect(model.activeIndex == -1)
    }
}

struct LrcEditorTimestampTests {
    private func model(_ text: String = "a\nb\nc") -> LrcEditorModel {
        var model = LrcEditorModel()
        model.load(content: text, source: .txt)
        return model
    }

    @Test func stampsTheActiveLineAtTheCurrentTime() {
        var model = model()
        let result = model.addTimestamp(at: 12.3456, playerDuration: 200)
        #expect(result == LrcEditorModel.TimestampResult(stampedIndex: 0, noNextLine: false))
        #expect(model.lines[0].timestamp == 12.346)
        #expect(model.activeIndex == 0)
        #expect(model.canUndo)
    }

    @Test func aSecondPressStampsTheNextLineAndKeepsGoing() {
        var model = model()
        _ = model.addTimestamp(at: 1, playerDuration: 200)
        #expect(model.activeIndex == 0)
        _ = model.addTimestamp(at: 2, playerDuration: 200)
        #expect(model.activeIndex == 1)
        _ = model.addTimestamp(at: 3, playerDuration: 200)
        #expect(model.lines.map(\.timestamp) == [1, 2, 3])
        #expect(model.activeIndex == 2)
        #expect(model.lastTimestampedIndex == 2)
    }

    @Test func pressingOnTheLastLineAgainStampsItAgainAndSaysThereIsNoNextLine() {
        var model = model("a\nb")
        _ = model.addTimestamp(at: 1, playerDuration: 200)
        _ = model.addTimestamp(at: 2, playerDuration: 200)
        let result = model.addTimestamp(at: 5, playerDuration: 200)
        #expect(result == LrcEditorModel.TimestampResult(stampedIndex: 1, noNextLine: true))
        #expect(model.lines[1].timestamp == 5)
    }

    @Test func choosingALineByHandDisarmsAutoAdvance() {
        var model = model()
        _ = model.addTimestamp(at: 1, playerDuration: 200)
        model.setActive(0, manual: true)
        _ = model.addTimestamp(at: 4, playerDuration: 200)
        #expect(model.lines.map(\.timestamp) == [4, nil, nil])
        #expect(model.activeIndex == 0)
    }

    @Test func movingTheSelectionClampsToTheLinesAndDisarms() {
        var model = model()
        model.moveActive(by: -1)
        #expect(model.activeIndex == 0)
        model.moveActive(by: 1)
        model.moveActive(by: 5)
        #expect(model.activeIndex == 2)
        #expect(!model.autoAdvanceArmed)
        var empty = LrcEditorModel()
        empty.moveActive(by: 1)
        #expect(empty.activeIndex == -1)
    }

    @Test func keepsTheLineBetweenItsTimedNeighbours() {
        var model = LrcEditorModel()
        model.load(content: "[00:10.00]a\nb\n[00:20.00]c", source: .lrc)
        model.setActive(1, manual: true)
        _ = model.addTimestamp(at: 5, playerDuration: 200)
        #expect(abs((model.lines[1].timestamp ?? 0) - 10.02) < 1e-9)
        model.setActive(1, manual: true)
        _ = model.addTimestamp(at: 99, playerDuration: 200)
        #expect(abs((model.lines[1].timestamp ?? 0) - 19.98) < 1e-9)
        model.setActive(1, manual: true)
        _ = model.addTimestamp(at: 15, playerDuration: 200)
        #expect(model.lines[1].timestamp == 15)
    }

    @Test func clampsToTheTimelineDurationAfterTheLastTimedLine() {
        var model = model("a")
        // max(30 s, track duration, last timestamp + 2) with a 10 s track is 30 s.
        _ = model.addTimestamp(at: 500, playerDuration: 10)
        #expect(model.lines[0].timestamp == 30)
    }

    @Test func timelineDurationIsTheLargestOfThirtyTheTrackAndLastStampPlusTwo() {
        var model = model("a\nb")
        #expect(model.timelineDuration(playerDuration: 12) == 30)
        #expect(model.timelineDuration(playerDuration: 200) == 200)
        #expect(model.timelineDuration(playerDuration: .nan) == 30)
        model.setActive(1, manual: true)
        _ = model.addTimestamp(at: 29, playerDuration: 200)
        #expect(model.timelineDuration(playerDuration: 0) == 31)
    }

    @Test func adjacentTimestampsSkipUntimedLines() {
        var model = LrcEditorModel()
        model.load(content: "[00:05.00]a\nb\nc\n[00:09.00]d", source: .lrc)
        #expect(model.adjacentTimestamp(of: 1, direction: -1)?.index == 0)
        #expect(model.adjacentTimestamp(of: 1, direction: 1)?.timestamp == 9)
        #expect(model.adjacentTimestamp(of: 0, direction: -1) == nil)
        #expect(model.adjacentTimestamp(of: 3, direction: 1) == nil)
        #expect(model.adjacentTimestamp(of: 1, direction: 0) == nil)
    }

    @Test func doesNothingWithoutAnActiveLineOrWithAnInvalidTime() {
        var empty = LrcEditorModel()
        #expect(empty.addTimestamp(at: 1, playerDuration: 10).stampedIndex == nil)
        var model = model()
        _ = model.addTimestamp(at: .nan, playerDuration: 200)
        #expect(model.lines[0].timestamp == nil)
        #expect(!model.canUndo)
    }
}

struct LrcEditorInterludeTests {
    @Test func insertsAnInterludeAfterTheActiveLineAndSelectsIt() {
        var model = LrcEditorModel()
        model.load(content: "a\nb", source: .txt)
        model.insertInterlude()
        #expect(model.lines.map(\.text) == ["a", "[間奏]", "b"])
        #expect(model.lines[1].timestamp == nil)
        #expect(model.activeIndex == 1)
        #expect(model.canUndo)
    }

    @Test func appendsWhenNothingIsSelectedOrThereAreNoLines() {
        var model = LrcEditorModel()
        model.insertInterlude()
        #expect(model.lines.map(\.text) == ["[間奏]"])
        #expect(model.activeIndex == 0)
    }

    @Test func disarmsAutoAdvance() {
        var model = LrcEditorModel()
        model.load(content: "a\nb\nc", source: .txt)
        _ = model.addTimestamp(at: 1, playerDuration: 100)
        #expect(model.autoAdvanceArmed)
        model.insertInterlude()
        #expect(!model.autoAdvanceArmed)
        #expect(model.lastTimestampedIndex == -1)
    }

    @Test func theInterludeCanBeStampedLikeAnyLine() {
        var model = LrcEditorModel()
        model.load(content: "a", source: .txt)
        model.insertInterlude()
        _ = model.addTimestamp(at: 8, playerDuration: 100)
        #expect(model.lines[1] == LrcEditorLine(text: "[間奏]", timestamp: 8))
    }
}

struct LrcEditorUndoTests {
    @Test func undoesTapsAndInterludesOneStepAtATime() {
        var model = LrcEditorModel()
        model.load(content: "a\nb", source: .txt)
        _ = model.addTimestamp(at: 1, playerDuration: 100)
        model.insertInterlude()
        _ = model.addTimestamp(at: 2, playerDuration: 100)
        model.undo()
        #expect(model.lines.map(\.timestamp) == [1, nil, nil])
        model.undo()
        #expect(model.lines.map(\.text) == ["a", "b"])
        model.undo()
        #expect(model.lines.map(\.timestamp) == [nil, nil])
        #expect(!model.canUndo)
        model.undo()
        #expect(model.lines.count == 2)
    }

    @Test func undoDisarmsAutoAdvanceAndKeepsTheActiveLineInRange() {
        var model = LrcEditorModel()
        model.load(content: "a\nb", source: .txt)
        model.setActive(1, manual: true)
        model.insertInterlude()
        #expect(model.activeIndex == 2)
        model.undo()
        #expect(model.lines.count == 2)
        #expect(model.activeIndex == 0)
        #expect(!model.autoAdvanceArmed)
        #expect(model.lastTimestampedIndex == -1)
    }

    @Test func aChangeThatLeavesTheSnapshotAloneAddsNoHistory() {
        var model = LrcEditorModel()
        model.load(content: "a", source: .txt)
        _ = model.addTimestamp(at: .nan, playerDuration: 100)
        model.applyTimelineUpdates([], recordsHistory: true)
        #expect(!model.canUndo)
    }

    @Test func timelineUpdatesMoveTimestampsAndRecordOneEntry() {
        var model = LrcEditorModel()
        model.load(content: "[00:01.00]a\n[00:02.00]b", source: .lrc)
        model.applyTimelineUpdates([TimestampUpdate(index: 0, timestamp: 1.5)], recordsHistory: true)
        model.applyTimelineUpdates([TimestampUpdate(index: 0, timestamp: 1.7)], recordsHistory: false)
        #expect(model.lines[0].timestamp == 1.7)
        model.undo()
        // The web records the first move of a drag (after applying it); later moves of the same drag add
        // nothing, so one undo returns to the state from before the drag.
        #expect(model.lines[0].timestamp == 1)
    }
}

struct LrcEditorSerialiseTests {
    @Test func formatsCentisecondsByFlooring() {
        #expect(LrcEditorModel.formatLrcTime(65.5) == "01:05.50")
        #expect(LrcEditorModel.formatLrcTime(12.29) == "00:12.28")
        #expect(LrcEditorModel.formatLrcTime(59.999) == "00:59.99")
        #expect(LrcEditorModel.formatLrcTime(3599.99) == "59:59.98")
        #expect(LrcEditorModel.formatLrcTime(-1) == "00:00.00")
        #expect(LrcEditorModel.formatLrcTime(.nan) == "00:00.00")
    }

    @Test func writesMetadataThenTimedLinesInTimeOrderAndSkipsUntimedOnes() {
        var model = LrcEditorModel()
        model.load(content: "[ti:T]\n[00:20.00]second\nno time\n[00:10.00]first", source: .lrc)
        #expect(model.lrcContent() == "[ti:T]\n[00:10.00]first\n[00:20.00]second")
    }

    @Test func interludesAreWrittenAsBlankLines() {
        var model = LrcEditorModel()
        model.load(content: "a", source: .txt)
        _ = model.addTimestamp(at: 1, playerDuration: 100)
        model.insertInterlude()
        _ = model.addTimestamp(at: 2, playerDuration: 100)
        model.setActive(0, manual: true)
        #expect(model.lrcContent() == "[00:01.00]a\n[00:02.00]")
    }

    @Test func sameTimestampsKeepTheirLineOrder() {
        var model = LrcEditorModel()
        model.load(content: "[00:05.00]b\n[00:05.00]a", source: .lrc)
        #expect(model.lrcContent() == "[00:05.00]b\n[00:05.00]a")
    }

    @Test func detectsLinesThatStillNeedATimestamp() {
        var model = LrcEditorModel()
        model.load(content: "[00:01.00]a\n\n   ", source: .lrc)
        #expect(!model.hasIncompleteLines)
        model.load(content: "[00:01.00]a\nb", source: .lrc)
        #expect(model.hasIncompleteLines)
    }
}
