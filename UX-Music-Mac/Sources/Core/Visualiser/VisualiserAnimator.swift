import Foundation

/// Linear, fixed-duration motion of the six indicator bars towards the latest levels.
///
/// Each move starts from the level displayed at the moment of the new target and takes a fixed time
/// (`riseDuration` when rising, `fallDuration` when falling), whatever the distance. There is no overshoot.
struct VisualiserAnimator: Equatable, Sendable {
    static let barCount = 6
    static let riseDuration: TimeInterval = 0.070
    static let fallDuration: TimeInterval = 0.200

    struct Bar: Equatable, Sendable {
        var from: Double
        var target: Double
        var start: TimeInterval
        var duration: TimeInterval
    }

    /// Six bars resting at 0.
    private(set) var bars: [Bar] = Array(repeating: Bar(from: 0, target: 0, start: 0, duration: 0), count: barCount)

    init() {}

    /// Displayed level (0...1) of one bar at `now`.
    func level(of index: Int, at now: TimeInterval) -> Double {
        let bar = bars[index]
        if bar.duration <= 0 || now >= bar.start + bar.duration { return bar.target }
        if now <= bar.start { return bar.from }
        let progress = (now - bar.start) / bar.duration
        return bar.from + (bar.target - bar.from) * progress
    }

    /// Displayed levels of all bars at `now`.
    func levels(at now: TimeInterval) -> [Double] {
        (0..<Self.barCount).map { level(of: $0, at: now) }
    }

    /// Starts a new linear move for every bar from its currently displayed level to the new target.
    /// A missing entry, NaN, or a value outside 0...1 is read as a level clamped into 0...1 (missing and NaN as 0).
    mutating func setTargets(_ levels: [Double], at now: TimeInterval) {
        for index in 0..<Self.barCount {
            let current = level(of: index, at: now)
            let incoming = index < levels.count ? levels[index] : 0
            let target: Double
            if incoming.isNaN {
                target = 0
            } else {
                target = min(1, max(0, incoming))
            }
            let duration: TimeInterval
            if target > current {
                duration = Self.riseDuration
            } else if target < current {
                duration = Self.fallDuration
            } else {
                duration = 0
            }
            bars[index] = Bar(from: current, target: target, start: now, duration: duration)
        }
    }

    /// True when every bar has reached its target.
    func isSettled(at now: TimeInterval) -> Bool {
        bars.indices.allSatisfy { now >= bars[$0].start + bars[$0].duration }
    }

    /// Puts every bar at 0 with no animation.
    mutating func reset() {
        self = VisualiserAnimator()
    }
}
