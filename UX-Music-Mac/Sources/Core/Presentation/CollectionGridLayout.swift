import CoreGraphics

/// `repeat(auto-fill, minmax(var(--grid-item-min), 1fr))` in `views.css`.
struct CollectionGridLayout {
    let columns: Int
    let cardWidth: CGFloat

    init(width: CGFloat, minimum: CGFloat, padding: CGFloat, spacing: CGFloat) {
        let available = max(1, width - 2 * padding)
        // A zero (or negative) track size — minimum and spacing both zero, say — has no column count;
        // dividing by it would trap on Int(infinity). One column takes the whole width instead.
        let track = min(minimum, available) + spacing
        columns = track > 0 ? max(1, Int((available + spacing) / track)) : 1
        cardWidth = (available - CGFloat(columns - 1) * spacing) / CGFloat(columns)
    }

    func items(in row: Int, count: Int) -> Range<Int> {
        let start = min(count, row * columns)
        return start..<min(count, start + columns)
    }
}
