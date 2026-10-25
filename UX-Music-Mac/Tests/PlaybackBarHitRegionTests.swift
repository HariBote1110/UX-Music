import CoreGraphics
import Testing
@testable import UX_Music

struct PlaybackBarHitRegionTests {
    @Test func absorbsEmptyInteriorButLeavesTheMarginAndRoundedCornersOpen() {
        let bounds = CGRect(x: 20, y: 20, width: 600, height: 56)
        #expect(PlaybackBarHitRegion.contains(CGPoint(x: 300, y: 40), in: bounds))
        #expect(PlaybackBarHitRegion.contains(CGPoint(x: 22, y: bounds.midY), in: bounds))
        #expect(!PlaybackBarHitRegion.contains(CGPoint(x: 10, y: 40), in: bounds))
        #expect(!PlaybackBarHitRegion.contains(CGPoint(x: 300, y: 10), in: bounds))
        #expect(!PlaybackBarHitRegion.contains(CGPoint(x: 20, y: 20), in: bounds))
    }
}
