import Foundation
import Testing
@testable import UX_Music

struct VisualiserGeometryTests {
    private let minimum = VisualiserGeometry.minHeight
    private let maximum = VisualiserGeometry.maxHeight

    @Test func restingBarsAreDotsAndFullBarsReachTheMaximum() {
        #expect(VisualiserGeometry.height(for: 0) == minimum)
        #expect(VisualiserGeometry.height(for: 1) == maximum)
    }

    @Test func heightIsLinearInTheLevel() {
        #expect(abs(VisualiserGeometry.height(for: 0.5) - (minimum + maximum) / 2) < 1e-9)
    }

    @Test func levelsOutsideTheRangeAndNotANumberAreClamped() {
        #expect(VisualiserGeometry.height(for: -1) == minimum)
        #expect(VisualiserGeometry.height(for: 2) == maximum)
        #expect(VisualiserGeometry.height(for: .nan) == minimum)
    }

    @Test func heightIsMonotonic() {
        var previous = VisualiserGeometry.height(for: 0)
        for step in 1...100 {
            let value = VisualiserGeometry.height(for: Double(step) / 100)
            #expect(value >= previous)
            previous = value
        }
    }

    @Test func theSizeIsSixBarsWithGapsAndTheMaximumHeight() {
        // Floating-point sums can differ in the last bit depending on how the compiler folds them.
        #expect(abs(VisualiserGeometry.size.width - (6 * VisualiserGeometry.barWidth + 5 * VisualiserGeometry.gap)) < 1e-9)
        #expect(abs(VisualiserGeometry.size.height - maximum) < 1e-9)
    }

    @Test func theCoreBufferIsReadOnlyWhenItHoldsExactlySixLevels() {
        #expect(VisualiserGeometry.levels(fromCore: [0, 0.25, 0.5, 0.75, 1, 0]) == [0, 0.25, 0.5, 0.75, 1, 0])
        for count in [0, 5, 7, 512] {
            #expect(VisualiserGeometry.levels(fromCore: [Float](repeating: 0.5, count: count)) == nil)
        }
    }
}
