import CoreGraphics
import Testing
@testable import UX_Music

struct SegmentThumbMotionTests {
    private let frames = [CGRect(x: 2, y: 2, width: 36, height: 26), CGRect(x: 40, y: 2, width: 48, height: 26), CGRect(x: 90, y: 2, width: 36, height: 26)]

    @Test func nearestUsesMeasuredCentresAndClampsAtEnds() {
        #expect(SegmentThumbMotion.nearest(to: -100, frames: frames) == 0)
        #expect(SegmentThumbMotion.nearest(to: frames[1].midX, frames: frames) == 1)
        #expect(SegmentThumbMotion.nearest(to: 999, frames: frames) == 2)
        #expect(SegmentThumbMotion.nearest(to: 0, frames: []) == nil)
    }

    @Test func dragInterpolatesWidthAndKeepsTheThumbInsideTheTrack() {
        #expect(SegmentThumbMotion.frame(at: -100, frames: frames) == frames[0])
        #expect(SegmentThumbMotion.frame(at: 999, frames: frames) == frames[2])
        let x = (frames[0].midX + frames[1].midX) / 2
        let thumb = SegmentThumbMotion.frame(at: x, frames: frames)
        #expect(thumb.midX == x)
        #expect(thumb.width == (frames[0].width + frames[1].width) / 2)
        #expect(SegmentThumbMotion.frame(at: frames[1].midX, frames: frames) == frames[1])
        #expect(SegmentThumbMotion.frame(at: 0, frames: []) == .zero)
    }
}
