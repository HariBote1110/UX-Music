import CoreGraphics

/// Bounded rows for `#music-list` and `grid-renderer.ts`, retaining the full scroll extent.
struct RowWindow {
    let range: Range<Int>
    let visibleRange: Range<Int>
    let leadingHeight: CGFloat
    let renderedHeight: CGFloat
    let trailingHeight: CGFloat

    init(count: Int, rowHeight: CGFloat, spacing: CGFloat = 0, offset: CGFloat, viewport: CGFloat,
         headerHeight: CGFloat = 0, overscan: Int = 10) {
        let pitch = rowHeight + spacing
        let visibleFirst = min(count, max(0, Int(floor(max(0, offset - headerHeight + spacing) / pitch))))
        let visibleEnd = min(count, max(visibleFirst, Int(ceil(max(0, offset + viewport - headerHeight) / pitch))))
        visibleRange = visibleFirst..<(viewport > 0 && offset + viewport > headerHeight ? visibleEnd : visibleFirst)
        let first = min(max(0, count - 1), max(0, Int(floor(max(0, offset - headerHeight) / pitch))))
        let end = min(count, max(first + 1, Int(ceil(max(0, offset + viewport - headerHeight) / pitch))))
        let lower = max(0, first - overscan)
        let upper = min(count, end + overscan)
        range = lower..<upper
        leadingHeight = CGFloat(lower) * pitch
        renderedHeight = CGFloat(range.count) * rowHeight + CGFloat(max(0, range.count - 1)) * spacing
        trailingHeight = CGFloat(count - upper) * pitch
    }

    static func row(for id: String, in itemIDs: [String], columns: Int) -> Int? {
        guard columns > 0 else { return nil }
        return itemIDs.firstIndex(of: id).map { $0 / columns }
    }

    static func centredOffset(row: Int, rowHeight: CGFloat, spacing: CGFloat = 0,
                              viewport: CGFloat, headerHeight: CGFloat = 0) -> CGFloat {
        max(0, headerHeight + CGFloat(row) * (rowHeight + spacing) - (viewport - rowHeight) / 2)
    }
}
