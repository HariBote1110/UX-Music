import CoreGraphics
import Testing
@testable import UX_Music

/// The right pane's artwork side follows the Wails `.right-sidebar` box: the content width
/// (1px border-left and 24px padding on each side, border-box) with no height cap.
struct RightPaneArtworkSizeTests {
    @Test func theArtworkFillsThePaneContentWidth() {
        // 320 - 1 (border-left) - 2 * 24 (padding) = 271
        #expect(RightPaneView.artworkSide(for: CGSize(width: 320, height: 400)) == 271)
    }

    @Test func theDefaultWailsWidthGivesA251PixelSquare() {
        // The Wails default `.right-sidebar` width is 300px: 300 - 1 - 48 = 251.
        #expect(RightPaneView.artworkSide(for: CGSize(width: 300, height: 900)) == 251)
    }

    @Test func aShortWindowDoesNotShrinkTheArtwork() {
        // Wails keeps the artwork square at full content width; only the tab content below shrinks.
        #expect(RightPaneView.artworkSide(for: CGSize(width: 300, height: 200)) == 251)
    }
}
