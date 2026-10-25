import CoreGraphics
import Testing
@testable import UX_Music

struct ModeIconMotionTests {
    @Test func trimFollowsTheWebDashWindow() {
        #expect(ModeIconMotion.trim(position: 1) == 0...1)
        #expect(abs(ModeIconMotion.trim(position: 1.3).lowerBound - 0.3) < 1e-9)
        #expect(ModeIconMotion.trim(position: -0.3) == 0...0)
        #expect(ModeIconMotion.trim(position: 0.5) == 0...0.5)
    }

    @Test func flatteningMeasuresLinesAndCurvesWithoutJoiningSubpaths() {
        let path = CGMutablePath()
        path.move(to: CGPoint(x: 0, y: 0))
        path.addLine(to: CGPoint(x: 3, y: 4))
        path.move(to: CGPoint(x: 100, y: 100))
        path.addLine(to: CGPoint(x: 103, y: 104))
        #expect(abs(ModeIconMotion.length(of: path) - 2 * hypot(CGFloat(3), CGFloat(4))) < 1e-9)
        let curve = CGMutablePath()
        curve.move(to: .zero)
        curve.addCurve(to: CGPoint(x: 10, y: 0), control1: CGPoint(x: 0, y: 10), control2: CGPoint(x: 10, y: 10))
        #expect(ModeIconMotion.length(of: curve) > hypot(CGFloat(10), CGFloat(0)))
        #expect(abs(ModeIconMotion.length(of: curve, steps: 128) - ModeIconMotion.length(of: curve, steps: 256)) < 0.01)
    }

    @Test func headsScaleWithTheStrokeAndLoopBottomReversesDirection() {
        let path = CGMutablePath()
        path.move(to: .zero)
        path.addLine(to: CGPoint(x: 8, y: 6))
        let length = ModeIconMotion.length(of: path)
        #expect(ModeIconMotion.headOffset(position: 1, length: length, size: 22) == 0)
        let top = ModeIconMotion.headOffset(position: 1.3, length: length, size: 24)
        #expect(top > 0)
        #expect(ModeIconMotion.headOffset(position: 1.3, length: length, size: 48) == top * 2)
        #expect(ModeIconMotion.headOffset(position: 1.3, length: length, size: 24, reversed: true) == -top)
        #expect(ModeIconMotion.headOffset(position: -0.3, length: length, size: 24) < 0)
    }
}
