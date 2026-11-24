import Foundation
import Testing
@testable import UX_Music

/// The timeline of `lrc-editor.ts`: ruler, clip layout and the drag rules.
struct LrcTimelineLayoutTests {
    @Test func choosesTheFirstRulerStepCoveringTheTarget() {
        #expect(LrcTimeline.rulerStep(duration: 200, zoom: 1) == 20)
        #expect(LrcTimeline.rulerStep(duration: 200, zoom: 8) == 10)
        #expect(LrcTimeline.rulerStep(duration: 30, zoom: 1) == 5)
        #expect(LrcTimeline.rulerStep(duration: 100_000, zoom: 1) == 300)
    }

    @Test func labelsAreMinutesAndTwoDigitSeconds() {
        #expect(LrcTimeline.timeLabel(65.9) == "1:05")
        #expect(LrcTimeline.timeLabel(0) == "0:00")
        #expect(LrcTimeline.timeLabel(-3) == "0:00")
        #expect(LrcTimeline.zoomLabel(1) == "1.0x")
        #expect(LrcTimeline.zoomLabel(2.5) == "2.5x")
    }

    @Test func renderWidthFollowsDurationAndZoomWithinTheLimits() {
        #expect(LrcTimeline.renderWidth(duration: 200, zoom: 1, viewportWidth: 640) == 2400)
        #expect(LrcTimeline.renderWidth(duration: 30, zoom: 1, viewportWidth: 640) == 640)
        #expect(LrcTimeline.renderWidth(duration: 100_000, zoom: 8, viewportWidth: 640) == 60000)
    }

    @Test func ticksEndAtTheRightEdgeWhenTheDurationIsNotAMultipleOfTheStep() {
        let ticks = LrcTimeline.ticks(duration: 95, zoom: 1)
        #expect(ticks.first == LrcTimeline.Tick(seconds: 0, fraction: 0))
        #expect(ticks.map(\.seconds) == [0, 10, 20, 30, 40, 50, 60, 70, 80, 90, 95])
        #expect(ticks.last?.fraction == 1)
        #expect(LrcTimeline.ticks(duration: 100, zoom: 1).map(\.seconds).last == 100)
    }

    @Test func clipsSpanFromTheirTimestampToTheNextOne() {
        let lines = [LrcEditorLine(text: "a", timestamp: 10), LrcEditorLine(text: "x", timestamp: nil),
                     LrcEditorLine(text: "b", timestamp: 40), LrcEditorLine(text: "c", timestamp: 90)]
        let clips = LrcTimeline.clips(lines: lines, duration: 100)
        #expect(clips.map(\.index) == [0, 2, 3])
        #expect(clips[0].leftPercent == 10)
        #expect(clips[0].widthPercent == 30)
        #expect(clips[0].hasNext)
        #expect(clips[1].leftPercent == 40)
        #expect(clips[1].widthPercent == 50)
        #expect(clips[2].leftPercent == 90)
        #expect(clips[2].widthPercent == 10)
        #expect(!clips[2].hasNext)
    }

    @Test func clipsKeepAMinimumWidthAndStayInsideTheTrack() {
        let lines = [LrcEditorLine(text: "a", timestamp: 1), LrcEditorLine(text: "b", timestamp: 1), LrcEditorLine(text: "c", timestamp: 100)]
        let clips = LrcTimeline.clips(lines: lines, duration: 100)
        #expect(clips[0].widthPercent == 0.8)
        #expect(clips[2].leftPercent == 99.2)
        #expect(clips[2].widthPercent == 0.8)
    }

    @Test func listsTheLinesWithoutATimestampWithTheirNumbers() {
        let lines = [LrcEditorLine(text: "a", timestamp: 1), LrcEditorLine(text: "  b  ", timestamp: nil), LrcEditorLine(text: "  ", timestamp: nil)]
        #expect(LrcTimeline.unassigned(lines: lines) == [
            LrcTimeline.UnassignedItem(index: 1, label: "2. b"),
            LrcTimeline.UnassignedItem(index: 2, label: "3. (空白)")
        ])
    }

    @Test func playheadStaysInsideTheTrack() {
        #expect(LrcTimeline.playheadFraction(time: 25, duration: 100) == 0.25)
        #expect(LrcTimeline.playheadFraction(time: 500, duration: 100) == 1)
        #expect(LrcTimeline.playheadFraction(time: .nan, duration: 100) == 0)
    }
}

struct LrcTimelineDragTests {
    private func model(_ lrc: String) -> LrcEditorModel {
        var model = LrcEditorModel()
        model.load(content: lrc, source: .lrc)
        return model
    }

    private let lrc = "[00:10.00]a\n[00:20.00]b\n[00:30.00]c\n[00:50.00]d"

    @Test func movingAClipShiftsItAndTheNextTimestampTogether() throws {
        let model = model(lrc)
        let drag = try #require(LrcTimeline.beginDrag(model: model, index: 1, mode: .move, duration: 100))
        let updates = LrcTimeline.updates(for: drag, deltaSeconds: 5, model: model)
        #expect(updates == [TimestampUpdate(index: 1, timestamp: 25), TimestampUpdate(index: 2, timestamp: 35)])
    }

    @Test func movingStopsBeforeTheFollowingTimestampAndAfterThePreviousOne() throws {
        let model = model(lrc)
        let drag = try #require(LrcTimeline.beginDrag(model: model, index: 1, mode: .move, duration: 100))
        #expect(LrcTimeline.updates(for: drag, deltaSeconds: 99, model: model)
            == [TimestampUpdate(index: 1, timestamp: 39.98), TimestampUpdate(index: 2, timestamp: 49.98)])
        #expect(LrcTimeline.updates(for: drag, deltaSeconds: -99, model: model)
            == [TimestampUpdate(index: 1, timestamp: 10.02), TimestampUpdate(index: 2, timestamp: 20.02)])
    }

    @Test func movingTheLastClipOnlyMovesItWithinThePreviousTimestampAndTheDuration() throws {
        let model = model(lrc)
        let drag = try #require(LrcTimeline.beginDrag(model: model, index: 3, mode: .move, duration: 100))
        #expect(LrcTimeline.updates(for: drag, deltaSeconds: 10, model: model) == [TimestampUpdate(index: 3, timestamp: 60)])
        #expect(LrcTimeline.updates(for: drag, deltaSeconds: 999, model: model) == [TimestampUpdate(index: 3, timestamp: 100)])
        #expect(LrcTimeline.updates(for: drag, deltaSeconds: -999, model: model) == [TimestampUpdate(index: 3, timestamp: 30.02)])
    }

    @Test func resizingTheStartKeepsTheMinimumClipWidthBeforeTheNextTimestamp() throws {
        let model = model(lrc)
        let drag = try #require(LrcTimeline.beginDrag(model: model, index: 1, mode: .resizeStart, duration: 100))
        #expect(LrcTimeline.updates(for: drag, deltaSeconds: -3, model: model) == [TimestampUpdate(index: 1, timestamp: 17)])
        #expect(LrcTimeline.updates(for: drag, deltaSeconds: 99, model: model) == [TimestampUpdate(index: 1, timestamp: 29.65)])
        #expect(LrcTimeline.updates(for: drag, deltaSeconds: -99, model: model) == [TimestampUpdate(index: 1, timestamp: 10.02)])
    }

    @Test func resizingTheEndMovesTheNextTimestamp() throws {
        let model = model(lrc)
        let drag = try #require(LrcTimeline.beginDrag(model: model, index: 1, mode: .resizeEnd, duration: 100))
        #expect(LrcTimeline.updates(for: drag, deltaSeconds: 4, model: model) == [TimestampUpdate(index: 2, timestamp: 34)])
        #expect(LrcTimeline.updates(for: drag, deltaSeconds: 99, model: model) == [TimestampUpdate(index: 2, timestamp: 49.98)])
        #expect(LrcTimeline.updates(for: drag, deltaSeconds: -99, model: model) == [TimestampUpdate(index: 2, timestamp: 20.35)])
    }

    @Test func theLastClipCannotBeResizedFromItsEnd() {
        #expect(LrcTimeline.beginDrag(model: model(lrc), index: 3, mode: .resizeEnd, duration: 100) == nil)
    }

    @Test func aLineWithoutATimestampHasNoClipToDrag() {
        #expect(LrcTimeline.beginDrag(model: model("[00:01.00]a\nb"), index: 1, mode: .move, duration: 100) == nil)
    }

    @Test func noChangeGivesNoUpdate() throws {
        let model = model(lrc)
        let drag = try #require(LrcTimeline.beginDrag(model: model, index: 1, mode: .move, duration: 100))
        #expect(LrcTimeline.updates(for: drag, deltaSeconds: 0, model: model).isEmpty)
    }

    @Test func dragsAreNormalisedToMilliseconds() throws {
        let model = model(lrc)
        let drag = try #require(LrcTimeline.beginDrag(model: model, index: 1, mode: .move, duration: 100))
        #expect(LrcTimeline.updates(for: drag, deltaSeconds: 1.23456, model: model)
            == [TimestampUpdate(index: 1, timestamp: 21.235), TimestampUpdate(index: 2, timestamp: 31.235)])
    }

    @Test func resizingTheEndNeverWritesPastTheDuration() throws {
        // Dense end of track: the minimum clip width (9.90 + 0.35) already exceeds the duration,
        // so the end must stop at the duration instead of being written past it.
        let model = model("[00:09.90]a\n[00:10.00]b")
        let drag = try #require(LrcTimeline.beginDrag(model: model, index: 0, mode: .resizeEnd, duration: 10))
        #expect(LrcTimeline.updates(for: drag, deltaSeconds: 5, model: model).isEmpty)
    }

    @Test func resizingTheStartNeverPassesTheNextTimestampMinusTheMinimumWidth() throws {
        // lower (previous 99.60 + gap) already exceeds upper (next 99.95 − 0.35 = 99.60):
        // the start must stop at upper instead of moving to lower.
        let model = model("[01:39.60]a\n[01:39.65]b\n[01:39.95]c")
        let drag = try #require(LrcTimeline.beginDrag(model: model, index: 1, mode: .resizeStart, duration: 100))
        #expect(LrcTimeline.updates(for: drag, deltaSeconds: 99, model: model)
            == [TimestampUpdate(index: 1, timestamp: 99.6)])
    }
}
