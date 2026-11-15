import Foundation

/// When the playing indicator moves and how, from the visualiser mode, playback and visibility.
enum VisualiserPolicy {
    enum Mode: Equatable, Sendable {
        case active, `static`
        /// The `visualiserMode` preference; anything but "static" is active, as in the web UI.
        init(setting: String) { self = setting == "static" ? .static : .active }
    }

    enum Activity: Equatable, Sendable {
        /// Bars rest at the minimum height and nothing is polled.
        case idle
        /// Go's frequency data is polled and mapped to the bars.
        case live
        /// The looping decorative animation of `static-visualizer.svg`; Go is not polled.
        case staticAnimation
    }

    /// `eco` (on by default) stops everything while the indicator is not on screen, like the web UI's
    /// IntersectionObserver; with it off the indicator keeps running while playback continues.
    static func activity(mode: Mode, isPlaying: Bool, isVisible: Bool, eco: Bool) -> Activity {
        guard isPlaying, isVisible || !eco else { return .idle }
        return mode == .static ? .staticAnimation : .live
    }

    /// The interval (about 60 Hz) at which the live indicator reads the core's levels (`uxm_read_fft`) and redraws its bars.
    static let pollIntervalMs = 16
}

/// The bars of `static-visualizer.svg`: six 1.5 x 16 bars at a 2.7 pitch scaling between 0.25 and 1 in a
/// 1.2 s ease-in-out loop, each shifted by a further 0.2 s.
enum StaticBars {
    static let period = 1.2
    static let minScale = 0.25
    static let barWidth = 1.5
    static let pitch = 2.7
    static let height = 16.0

    /// CSS `ease-in-out`, `cubic-bezier(0.42, 0, 0.58, 1)`.
    static func easeInOut(_ progress: Double) -> Double {
        if progress <= 0 { return 0 }
        if progress >= 1 { return 1 }
        // Solve x(t) = progress for the cubic-bezier's parameter by bisection, then read y(t).
        func bezier(_ t: Double, _ a: Double, _ b: Double) -> Double {
            let u = 1 - t
            return 3 * u * u * t * a + 3 * u * t * t * b + t * t * t
        }
        var low = 0.0, high = 1.0
        for _ in 0..<40 {
            let middle = (low + high) / 2
            if bezier(middle, 0.42, 0.58) < progress { low = middle } else { high = middle }
        }
        return bezier((low + high) / 2, 0, 1)
    }

    /// `scaleY` of a bar `seconds` into the animation (`animation-delay: -0.2s * (bar + 1)`).
    static func scale(bar: Int, at seconds: Double) -> Double {
        let shifted = seconds + 0.2 * Double(bar + 1)
        let phase = (shifted - (shifted / period).rounded(.down) * period) / period
        // 0% and 100% are the small scale, 50% the full one; each half eases in and out.
        let half = phase < 0.5 ? phase * 2 : (1 - phase) * 2
        return minScale + (1 - minScale) * easeInOut(half)
    }
}
