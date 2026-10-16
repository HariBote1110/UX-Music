import Foundation

/// Maps the FFT bytes Go publishes (`AudioGetFrequencyData`, 0–255 on a dB scale) to the heights of the six
/// playing-indicator bars, as `computeBarHeights` in the web UI's `visualizer-mapping.ts` does: log-spaced
/// band averages, a noise gate, an equal-loudness tilt, per-band automatic gain and attack / release
/// smoothing. Pure, so the numbers are tested against the web UI's.
enum VisualiserMapping {
    static let barCount = 6
    static let minHeight = 4.0
    static let maxHeight = 20.0

    /// Previous heights and the per-band envelope; mutated by `heights`.
    struct State: Equatable, Sendable {
        var lastHeights: [Double]
        var envelope: [Double]
        init() {
            lastHeights = [Double](repeating: 0, count: VisualiserMapping.barCount)
            envelope = [Double](repeating: 0, count: VisualiserMapping.barCount)
        }
    }

    /// `sampleRate` / `fftSize` set the width of one bin; the web UI assumes 44.1 kHz for Go's data and
    /// `fftSize = data.count * 2`.
    static func heights(data: [UInt8], sampleRate: Double = 44_100, fftSize: Double? = nil, state: inout State, dtMs: Double) -> [Double] {
        [Double](repeating: 0, count: barCount)
    }
}
