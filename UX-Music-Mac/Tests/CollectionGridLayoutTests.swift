import CoreGraphics
import Testing
@testable import UX_Music

struct CollectionGridLayoutTests {
    @Test func matchesAdaptiveColumnsAtEveryDensity() {
        let spacing: CGFloat = 24
        let padding: CGFloat = 10
        for density in GridDensity.allCases {
            for width: CGFloat in [100, 640, 1000, 1400] {
                let layout = CollectionGridLayout(width: width, minimum: density.minItemWidth,
                                                  padding: padding, spacing: spacing)
                let available = max(1, width - 2 * padding)
                let minimum = min(density.minItemWidth, available)
                let expectedColumns = max(1, Int((available + spacing) / (minimum + spacing)))
                #expect(layout.columns == expectedColumns)
                #expect(abs(CGFloat(layout.columns) * layout.cardWidth
                            + CGFloat(layout.columns - 1) * spacing - available) < 0.001)
            }
        }
    }

    @Test func theLastRowDoesNotInventCardsAndKeepsTheirColumnWidth() {
        let layout = CollectionGridLayout(width: 1000, minimum: 160, padding: 10, spacing: 24)
        let count = layout.columns * 3 - 1
        #expect(layout.items(in: 2, count: count) == (layout.columns * 2)..<count)
        #expect(layout.items(in: 3, count: count).isEmpty)
    }
}
