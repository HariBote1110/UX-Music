import CoreGraphics

/// `dashOf` and arrow translations in `runShuffleAnimation` / `runLoopAnimation`.
enum ModeIconMotion {
    static func trim(position: CGFloat) -> ClosedRange<CGFloat> {
        let end = min(1, max(0, position))
        return min(end, max(0, position - 1))...end
    }

    static func headOffset(position: CGFloat, length: CGFloat, size: CGFloat, reversed: Bool = false) -> CGFloat {
        (position - 1) * length * size / 24 * (reversed ? -1 : 1)
    }

    /// Flattens each curve independently, retaining subpath boundaries.
    static func length(of path: CGPath, steps: Int = 128) -> CGFloat {
        var current = CGPoint.zero
        var start = CGPoint.zero
        var total: CGFloat = 0
        func line(to point: CGPoint) {
            total += hypot(point.x - current.x, point.y - current.y)
            current = point
        }
        path.applyWithBlock { pointer in
            let element = pointer.pointee
            switch element.type {
            case .moveToPoint:
                current = element.points[0]; start = current
            case .addLineToPoint: line(to: element.points[0])
            case .addQuadCurveToPoint, .addCurveToPoint:
                let origin = current
                let a = element.points[0], b = element.points[1]
                let cubic = element.type == .addCurveToPoint
                let c = cubic ? element.points[2] : b
                for step in 1...max(1, steps) {
                    let t = CGFloat(step) / CGFloat(max(1, steps)), u = 1 - t
                    let point: CGPoint
                    if cubic {
                        point = CGPoint(x: u*u*u*origin.x + 3*u*u*t*a.x + 3*u*t*t*b.x + t*t*t*c.x,
                                        y: u*u*u*origin.y + 3*u*u*t*a.y + 3*u*t*t*b.y + t*t*t*c.y)
                    } else {
                        point = CGPoint(x: u*u*origin.x + 2*u*t*a.x + t*t*b.x,
                                        y: u*u*origin.y + 2*u*t*a.y + t*t*b.y)
                    }
                    line(to: point)
                }
            case .closeSubpath: line(to: start)
            @unknown default: break
            }
        }
        return total
    }
}
