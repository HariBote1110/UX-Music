import Foundation

// Ported from the timeline part of src/renderer/js/features/lrc-editor.ts: ruler, clip layout, the list of
// lines without a timestamp, and the drag rules (move / resize either end).

enum LrcTimeline {
    static let minimumClipWidth = 0.35
    static let zoomRange: ClosedRange<Double> = 1 ... 8
    static let zoomDefault = 1.0
    static let pixelsPerSecond = 12.0
    static let renderWidthMaximum = 60000.0

    static func clamp(_ value: Double, _ lower: Double, _ upper: Double) -> Double { min(upper, max(lower, value)) }

    /// `chooseRulerStep`.
    static func rulerStep(duration: Double, zoom: Double) -> Double { 0 }

    /// `formatTimelineTime`: `m:ss`.
    static func timeLabel(_ seconds: Double) -> String { "" }

    /// `1.0x`.
    static func zoomLabel(_ zoom: Double) -> String { "" }

    /// `applyTimelineRenderWidth`.
    static func renderWidth(duration: Double, zoom: Double, viewportWidth: Double) -> Double { 0 }

    struct Tick: Equatable {
        let seconds: Double
        let fraction: Double
    }

    /// `renderTimelineRuler`: a tick every step, and one at the right end when the duration is not a multiple.
    static func ticks(duration: Double, zoom: Double) -> [Tick] { [] }

    struct Clip: Equatable {
        let index: Int
        let start: Double
        let leftPercent: Double
        let widthPercent: Double
        /// Whether the right handle can be dragged (the last clip has no next timestamp).
        let hasNext: Bool
    }

    /// `renderTimelineClips`.
    static func clips(lines: [LrcEditorLine], duration: Double) -> [Clip] { [] }

    struct UnassignedItem: Equatable {
        let index: Int
        let label: String
    }

    /// `renderUnassignedLines`.
    static func unassigned(lines: [LrcEditorLine]) -> [UnassignedItem] { [] }

    /// `updateTimelinePlayhead`.
    static func playheadFraction(time: Double, duration: Double) -> Double { 0 }

    // MARK: - Dragging a clip

    enum DragMode: Equatable { case move, resizeStart, resizeEnd }

    struct Drag: Equatable {
        let mode: DragMode
        let index: Int
        let originalTimestamp: Double
        let nextIndex: Int
        let originalNextTimestamp: Double?
        let followingTimestamp: Double?
        let segmentDuration: Double?
        let duration: Double
    }

    /// `beginTimelineClipPointerInteraction`: nil for a line without a timestamp, or the end handle of the last clip.
    static func beginDrag(model: LrcEditorModel, index: Int, mode: DragMode, duration: Double) -> Drag? { nil }

    /// `collectTimelineDeltaUpdates`: the timestamps a drag of `deltaSeconds` changes.
    static func updates(for drag: Drag, deltaSeconds: Double, model: LrcEditorModel) -> [TimestampUpdate] { [] }
}
