import CoreGraphics
import Testing
@testable import UX_Music

struct RowWindowTests {
    @Test func onlyRowsIntersectingTheViewportKeepArtwork() {
        let count = 30
        let height: CGFloat = 200
        let spacing: CGFloat = 24
        let header: CGFloat = 50
        for viewport: CGFloat in [0, 80, 450] {
            for offset: CGFloat in [-100, 0, 30, 50, 250, 260, 274, 510, 6700, 7000] {
                let window = RowWindow(count: count, rowHeight: height, spacing: spacing, offset: offset,
                                       viewport: viewport, headerHeight: header, overscan: 2)
                let expected = (0..<count).filter { row in
                    let top = header + CGFloat(row) * (height + spacing)
                    return viewport > 0 && top < offset + viewport && top + height > offset
                }
                #expect(Array(window.visibleRange) == expected)
                #expect(window.visibleRange.allSatisfy(window.range.contains))
            }
        }
    }

    @Test func rendersOnlyTheViewportAndTenRowsOnEitherSide() {
        let height: CGFloat = 56
        let first = 300
        let visible = 12
        let window = RowWindow(count: 966, rowHeight: height, offset: CGFloat(first) * height,
                               viewport: CGFloat(visible) * height)
        #expect(window.range == (first - 10)..<(first + visible + 10))
        #expect(window.leadingHeight == CGFloat(window.range.lowerBound) * height)
        #expect(window.leadingHeight + window.renderedHeight + window.trailingHeight == CGFloat(966) * height)
    }

    @Test func partialRowsAreIncludedAndTheFooterDoesNotLoseTheLastRow() {
        let height: CGFloat = 56
        let count = 30
        let window = RowWindow(count: count, rowHeight: height, offset: height / 2,
                               viewport: height, overscan: 0)
        #expect(window.range == 0..<2)
        let end = RowWindow(count: count, rowHeight: height, offset: CGFloat(count) * height + 86,
                            viewport: height * 2)
        #expect(end.range.upperBound == count)
        #expect(end.range.contains(count - 1))
    }

    @Test func emptyInputAndTopBounceAreSafe() {
        #expect(RowWindow(count: 0, rowHeight: 56, offset: 100, viewport: 500).range.isEmpty)
        let bounced = RowWindow(count: 966, rowHeight: 56, offset: -100, viewport: 560)
        #expect(bounced.range.lowerBound == 0)
        #expect(bounced.leadingHeight == 0)
    }

    @Test func gridSpacingAndHeaderPreserveTheFullContentHeight() {
        let height: CGFloat = 200
        let spacing: CGFloat = 24
        let header: CGFloat = 50
        let count = 60
        let window = RowWindow(count: count, rowHeight: height, spacing: spacing,
                               offset: header + 20 * (height + spacing), viewport: height * 3,
                               headerHeight: header, overscan: 2)
        #expect(window.range.lowerBound == 20 - 2)
        #expect(window.leadingHeight + window.renderedHeight + window.trailingHeight
                == CGFloat(count) * height + CGFloat(count - 1) * spacing)
    }

    @Test func restoringAnItemFindsItsRowAfterColumnCountChanges() {
        let ids = (0..<30).map { "item-\($0)" }
        let target = ids[17]
        for columns in [1, 3, 5] {
            #expect(RowWindow.row(for: target, in: ids, columns: columns) == 17 / columns)
        }
        #expect(RowWindow.row(for: "missing", in: ids, columns: 3) == nil)
    }

    @Test func aRowLookupWithNoColumnsFindsNothing() {
        #expect(RowWindow.row(for: "a", in: ["a"], columns: 0) == nil)
        #expect(RowWindow.row(for: "a", in: ["a"], columns: -2) == nil)
    }

    @Test func tourOffsetsKeepABoundedGraphAndAnUnchangedScrollExtent() {
        let count = 966
        let height: CGFloat = 56
        let viewport: CGFloat = 900
        for offset in stride(from: CGFloat(0), through: CGFloat(count) * height, by: 1500) {
            let window = RowWindow(count: count, rowHeight: height, offset: offset, viewport: viewport)
            #expect(window.range.count <= Int(ceil(viewport / height)) + 2 * 10 + 1)
            #expect(window.leadingHeight + window.renderedHeight + window.trailingHeight == CGFloat(count) * height)
        }
    }

    @Test func queueTargetsAreCentredAndTheFirstRowStaysAtTheTop() {
        let height: CGFloat = 32 + 2 * 6
        let viewport: CGFloat = height * 10
        let row = 100
        #expect(RowWindow.centredOffset(row: row, rowHeight: height, viewport: viewport)
                == CGFloat(row) * height - (viewport - height) / 2)
        #expect(RowWindow.centredOffset(row: 0, rowHeight: height, viewport: viewport) == 0)
    }
}
