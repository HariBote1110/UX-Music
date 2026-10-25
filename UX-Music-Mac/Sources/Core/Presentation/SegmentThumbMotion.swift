import CoreGraphics

/// Measured segment centres drive the `.grid-density-control` thumb.
enum SegmentThumbMotion {
    static func nearest(to x: CGFloat, frames: [CGRect]) -> Int? {
        frames.indices.min { abs(frames[$0].midX - x) < abs(frames[$1].midX - x) }
    }

    static func frame(at x: CGFloat, frames: [CGRect]) -> CGRect {
        guard let first = frames.first, let last = frames.last else { return .zero }
        let centre = min(last.midX, max(first.midX, x))
        for (left, right) in zip(frames, frames.dropFirst()) where centre <= right.midX {
            let fraction = (centre - left.midX) / max(1, right.midX - left.midX)
            let width = left.width + (right.width - left.width) * fraction
            return CGRect(x: centre - width / 2, y: left.minY, width: width, height: left.height)
        }
        return last
    }
}
