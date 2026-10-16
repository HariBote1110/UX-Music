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
    static func rulerStep(duration: Double, zoom: Double) -> Double {
        let tickCount = clamp((10 * zoom).rounded(), 10, 28)
        let target = duration / tickCount
        return [1, 2, 5, 10, 15, 20, 30, 60, 90, 120, 180, 300].first { $0 >= target } ?? 300
    }

    /// `formatTimelineTime`: `m:ss`.
    static func timeLabel(_ seconds: Double) -> String {
        let whole = Int(max(0, seconds).rounded(.down))
        return "\(whole / 60):" + String(format: "%02d", whole % 60)
    }

    /// `1.0x`.
    static func zoomLabel(_ zoom: Double) -> String { String(format: "%.1fx", zoom) }

    /// `applyTimelineRenderWidth`.
    static func renderWidth(duration: Double, zoom: Double, viewportWidth: Double) -> Double {
        clamp((duration * pixelsPerSecond * zoom).rounded(.up), viewportWidth, renderWidthMaximum)
    }

    struct Tick: Equatable {
        let seconds: Double
        let fraction: Double
    }

    /// `renderTimelineRuler`: a tick every step, and one at the right end when the duration is not a multiple.
    static func ticks(duration: Double, zoom: Double) -> [Tick] {
        guard duration > 0 else { return [] }
        let step = rulerStep(duration: duration, zoom: zoom)
        var ticks: [Tick] = []
        var seconds = 0.0
        while seconds <= duration {
            ticks.append(Tick(seconds: seconds, fraction: seconds / duration))
            seconds += step
        }
        if duration.truncatingRemainder(dividingBy: step) != 0 { ticks.append(Tick(seconds: duration, fraction: 1)) }
        return ticks
    }

    struct Clip: Equatable {
        let index: Int
        let start: Double
        let leftPercent: Double
        let widthPercent: Double
        /// Whether the right handle can be dragged (the last clip has no next timestamp).
        let hasNext: Bool
    }

    /// `renderTimelineClips`.
    static func clips(lines: [LrcEditorLine], duration: Double) -> [Clip] {
        guard duration > 0 else { return [] }
        let model = ModelView(lines: lines)
        return lines.indices.compactMap { index in
            guard let timestamp = lines[index].timestamp else { return nil }
            let start = clamp(timestamp, 0, duration)
            let next = model.adjacent(of: index, direction: 1)
            var end = next?.timestamp ?? duration
            if end <= start { end = min(duration, start + minimumClipWidth) }
            let left = clamp(start / duration * 100, 0, 99.2)
            let width = clamp(max((end - start) / duration * 100, 0.8), 0.8, max(100 - left, 0.8))
            return Clip(index: index, start: start, leftPercent: left, widthPercent: width, hasNext: next != nil)
        }
    }

    /// The neighbour search over bare lines (the model's own works on its stored lines).
    private struct ModelView {
        let lines: [LrcEditorLine]

        func adjacent(of index: Int, direction: Int) -> (index: Int, timestamp: Double)? {
            var candidate = index + direction
            while lines.indices.contains(candidate) {
                if let timestamp = lines[candidate].timestamp { return (candidate, timestamp) }
                candidate += direction
            }
            return nil
        }
    }

    struct UnassignedItem: Equatable {
        let index: Int
        let label: String
    }

    /// `renderUnassignedLines`.
    static func unassigned(lines: [LrcEditorLine]) -> [UnassignedItem] {
        lines.indices.compactMap { index in
            guard lines[index].timestamp == nil else { return nil }
            let text = lines[index].text.trimmingCharacters(in: .whitespacesAndNewlines)
            return UnassignedItem(index: index, label: "\(index + 1). \(text.isEmpty ? "(空白)" : text)")
        }
    }

    /// `updateTimelinePlayhead`.
    static func playheadFraction(time: Double, duration: Double) -> Double {
        guard duration > 0 else { return 0 }
        return (time.isFinite ? clamp(time, 0, duration) : 0) / duration
    }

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
    static func beginDrag(model: LrcEditorModel, index: Int, mode: DragMode, duration: Double) -> Drag? {
        guard model.lines.indices.contains(index), let timestamp = model.lines[index].timestamp else { return nil }
        let next = model.adjacentTimestamp(of: index, direction: 1)
        if mode == .resizeEnd, next == nil { return nil }
        let following = next.flatMap { model.adjacentTimestamp(of: $0.index, direction: 1) }
        return Drag(mode: mode, index: index, originalTimestamp: timestamp, nextIndex: next?.index ?? -1,
                    originalNextTimestamp: next?.timestamp, followingTimestamp: following?.timestamp,
                    segmentDuration: next.map { $0.timestamp - timestamp }, duration: duration)
    }

    /// `collectTimelineDeltaUpdates`: the timestamps a drag of `deltaSeconds` changes.
    static func updates(for drag: Drag, deltaSeconds: Double, model: LrcEditorModel) -> [TimestampUpdate] {
        let gap = LrcEditorModel.minimumGap
        let previous = model.adjacentTimestamp(of: drag.index, direction: -1)?.timestamp
        func changed(_ index: Int, to value: Double?) -> TimestampUpdate? {
            guard let value = value.flatMap(LrcEditorModel.normalised), model.lines.indices.contains(index),
                  model.lines[index].timestamp != value else { return nil }
            return TimestampUpdate(index: index, timestamp: value)
        }
        switch drag.mode {
        case .move:
            if drag.nextIndex >= 0, let segment = drag.segmentDuration, segment.isFinite, segment > 0 {
                let lower = previous.map { $0 + gap } ?? 0
                let upper = drag.followingTimestamp.map { $0 - gap - segment } ?? drag.duration - segment
                let start = upper <= lower ? lower : clamp(drag.originalTimestamp + deltaSeconds, lower, upper)
                return [changed(drag.index, to: start), changed(drag.nextIndex, to: start + segment)].compactMap { $0 }
            }
            let clamped = model.clampedTimestamp(forIndex: drag.index, candidate: drag.originalTimestamp + deltaSeconds, duration: drag.duration)
            return [changed(drag.index, to: clamped)].compactMap { $0 }
        case .resizeStart:
            let lower = previous.map { $0 + gap } ?? 0
            let upper = (drag.originalNextTimestamp ?? drag.duration) - minimumClipWidth
            let start = upper <= lower ? lower : clamp(drag.originalTimestamp + deltaSeconds, lower, upper)
            return [changed(drag.index, to: start)].compactMap { $0 }
        case .resizeEnd:
            guard drag.nextIndex >= 0, let originalNext = drag.originalNextTimestamp else { return [] }
            let currentStart = model.lines[drag.index].timestamp ?? drag.originalTimestamp
            let lower = currentStart + minimumClipWidth
            let upper = drag.followingTimestamp.map { $0 - gap } ?? drag.duration
            let end = upper <= lower ? lower : clamp(originalNext + deltaSeconds, lower, upper)
            return [changed(drag.nextIndex, to: end)].compactMap { $0 }
        }
    }
}
