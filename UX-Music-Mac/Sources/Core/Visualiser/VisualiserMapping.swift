import Foundation

/// Maps the FFT bytes Go publishes (`uxm_read_fft`, scaled to 0–255 on a dB scale) to the heights of the six
/// playing-indicator bars, as `computeBarHeights` in the web UI's `visualizer-mapping.ts` does: log-spaced
/// band averages, a noise gate, an equal-loudness tilt, per-band automatic gain and attack / release
/// smoothing. Pure, so the numbers are tested against the web UI's.
enum VisualiserMapping {
    static let barCount = 6
    static let minHeight = 4.0
    static let maxHeight = 20.0

    /// The band edges in Hz: six contiguous logarithmic bands.
    private static let bandEdgesHz: [Double] = [40, 150, 450, 1400, 4000, 9000, 16000]
    private static let noiseFloor = 0.22
    private static let curveExponent = 1.1
    /// Equal-loudness compensation: a little less bass, more treble.
    private static let bandGains: [Double] = [0.9, 1.0, 1.05, 1.15, 1.25, 1.35]
    private static let heightScale = 16.0
    private static let attackCoefficient = 0.55
    private static let releaseCoefficient = 0.18
    private static let referenceFrameMs = 16.7
    private static let maxCoefficientMultiplier = 2.0
    /// The envelope never falls below this, so silence does not amplify noise.
    private static let envelopeFloor = 0.25
    private static let envelopeDecayHalfLifeMs = 4000.0
    private static let envelopeRiseHalfLifeMs = 250.0
    private static let contrastExponent = 1.6
    private static let headroom = 1.2

    /// Previous heights and the per-band envelope; mutated by `heights`.
    struct State: Equatable, Sendable {
        var lastHeights = [Double](repeating: VisualiserMapping.minHeight, count: VisualiserMapping.barCount)
        var envelope = [Double](repeating: VisualiserMapping.envelopeFloor, count: VisualiserMapping.barCount)
    }

    /// `sampleRate` / `fftSize` set the width of one bin; the web UI assumes 44.1 kHz for Go's data and
    /// `fftSize = data.count * 2`.
    static func heights(data: [UInt8], sampleRate: Double = 44_100, fftSize: Double? = nil, state: inout State, dtMs: Double) -> [Double] {
        guard !data.isEmpty else { return state.lastHeights }
        let binWidth = sampleRate / (fftSize ?? Double(data.count * 2))
        let frameMultiplier = min(maxCoefficientMultiplier, dtMs > 0 ? dtMs / referenceFrameMs : 1)
        let attack = attackCoefficient * frameMultiplier
        let release = releaseCoefficient * frameMultiplier
        var result = [Double](repeating: minHeight, count: barCount)

        for bar in 0..<barCount {
            var startBin = Int((bandEdgesHz[bar] / binWidth).rounded(.down))
            var endBin = Int((bandEdgesHz[bar + 1] / binWidth).rounded(.up)) - 1
            startBin = max(0, min(startBin, data.count - 1))
            endBin = max(startBin, min(endBin, data.count - 1))

            var sum = 0.0
            for bin in startBin...endBin { sum += Double(data[bin]) }
            let average = sum / Double(endBin - startBin + 1)

            let level = average / 255
            let gated = max(0, (level - noiseFloor) / (1 - noiseFloor))
            let compensated = min(1, pow(gated, curveExponent) * bandGains[bar])

            var out = 0.0
            // A gated band leaves the envelope alone and stays at zero.
            if compensated > 0 {
                if compensated > state.envelope[bar] {
                    state.envelope[bar] += (compensated - state.envelope[bar]) * (1 - pow(0.5, dtMs / envelopeRiseHalfLifeMs))
                } else {
                    state.envelope[bar] = max(envelopeFloor, state.envelope[bar] * pow(0.5, dtMs / envelopeDecayHalfLifeMs))
                }
                let normalised = min(1, compensated / (state.envelope[bar] * headroom))
                out = pow(normalised, contrastExponent)
            }

            let target = out * heightScale + minHeight
            let previous = state.lastHeights[bar]
            var next = previous + (target - previous) * (target > previous ? attack : release)
            next = min(maxHeight, max(minHeight, next))
            state.lastHeights[bar] = next
            result[bar] = next
        }
        return result
    }
}
