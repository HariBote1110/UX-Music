import CoreGraphics
import Foundation

/// The playing indicator's box, after the iPhone Dynamic Island waveform: six thin bars with a small gap,
/// growing symmetrically up and down from the centre line.
enum VisualiserGeometry {
    static let barWidth = 2.33
    static let gap = 1.33
    static let minHeight = 2.33
    static let maxHeight = 22.0

    static var pitch: Double { barWidth + gap }

    static var size: CGSize {
        CGSize(width: 6 * barWidth + 5 * gap, height: maxHeight)
    }

    /// Level 0...1 (clamped, NaN reads as 0) to a bar height.
    static func height(for level: Double) -> Double {
        let clamped = level.isNaN ? 0 : min(1, max(0, level))
        return minHeight + (maxHeight - minHeight) * clamped
    }

    /// The six levels carried by the core's buffer, or nil unless it holds exactly six values.
    static func levels(fromCore values: [Float]) -> [Double]? {
        guard values.count == 6 else { return nil }
        return values.map(Double.init)
    }
}
