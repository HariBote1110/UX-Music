import CoreGraphics

/// `repeat(auto-fill, minmax(var(--grid-item-min), 1fr))` in `views.css`.
struct CollectionGridLayout {
    let columns: Int
    let cardWidth: CGFloat

    init(width: CGFloat, minimum: CGFloat, padding: CGFloat, spacing: CGFloat) {
        let available = max(1, width - 2 * padding)
        columns = max(1, Int((available + spacing) / (min(minimum, available) + spacing)))
        cardWidth = (available - CGFloat(columns - 1) * spacing) / CGFloat(columns)
    }

    func items(in row: Int, count: Int) -> Range<Int> {
        let start = min(count, row * columns)
        return start..<min(count, start + columns)
    }
}
