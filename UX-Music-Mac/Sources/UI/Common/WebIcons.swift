import SwiftUI

/// The web UI's transport and volume glyphs (`assets/icons/*.svg`, 24x24 Material paths) as shapes.
enum WebIcon {
    case skipBack, skipNext, volumeBig, volumeSmall, mute, device

    /// `d` attribute of the icon's visible path.
    var pathData: String {
        switch self {
        case .skipBack: "M6 6h2v12H6zm3.5 6l8.5 6V6z"
        case .skipNext: "M6 18l8.5-6L6 6v12zM16 6v12h2V6h-2z"
        case .volumeBig: "M3 9v6h4l5 5V4L7 9H3zm13.5 3c0-1.77-1.02-3.29-2.5-4.03v8.05c1.48-.73 2.5-2.25 2.5-4.02zM14 3.23v2.06c2.89.86 5 3.54 5 6.71s-2.11 5.85-5 6.71v2.06c4.01-.91 7-4.49 7-8.77s-2.99-7.86-7-8.77z"
        case .volumeSmall: "M3 9v6h4l5 5V4L7 9H3zm13.5 3c0-1.77-1.02-3.29-2.5-4.03v8.05c1.48-.73 2.5-2.25 2.5-4.02z"
        case .mute: "M3 9v6h4l5 5V4L7 9H3zM2 4 4 2l18 18-2 2L2 4z"
        case .device: "M3 9v6h4l5 5V4L7 9H3zm10 2h4v-3l4 4-4 4v-3h-4v-2z"
        }
    }
}

struct WebIconShape: Shape {
    let icon: WebIcon

    func path(in rect: CGRect) -> Path {
        SVGPathParser.fit(SVGPathParser.path(from: icon.pathData), viewBox: CGSize(width: 24, height: 24), into: rect)
    }
}

/// Filled Material icon at a square size.
struct WebIconView: View {
    let icon: WebIcon
    var size: CGFloat = 24

    var body: some View {
        WebIconShape(icon: icon).fill(style: FillStyle()).frame(width: size, height: size)
    }
}

/// 24x24 stroke icons drawn at `size` with a 2-unit round stroke, as the inline SVGs of the web UI.
struct StrokeIconView<S: Shape>: View {
    let shape: S
    var size: CGFloat = 22

    var body: some View {
        shape.stroke(style: StrokeStyle(lineWidth: 2 * size / 24, lineCap: .round, lineJoin: .round)).frame(width: size, height: size)
    }
}

private func unit(_ rect: CGRect) -> (CGFloat, CGFloat) -> CGPoint {
    let scale = min(rect.width, rect.height) / 24
    return { x, y in CGPoint(x: rect.minX + x * scale, y: rect.minY + y * scale) }
}

/// `#shuffle-btn` (index.html): two crossing curves with arrow heads.
struct ShuffleShape: Shape {
    func path(in rect: CGRect) -> Path {
        let p = unit(rect)
        var path = Path()
        path.move(to: p(2, 18)); path.addLine(to: p(7, 18))
        path.addCurve(to: p(17, 6), control1: p(10, 18), control2: p(14, 6)); path.addLine(to: p(22, 6))
        path.move(to: p(19, 3)); path.addLine(to: p(22, 6)); path.addLine(to: p(19, 9))
        path.move(to: p(2, 6)); path.addLine(to: p(7, 6))
        path.addCurve(to: p(17, 18), control1: p(10, 6), control2: p(14, 18)); path.addLine(to: p(22, 18))
        path.move(to: p(19, 15)); path.addLine(to: p(22, 18)); path.addLine(to: p(19, 21))
        return path
    }
}

/// `#loop-btn` (index.html): two quarter-arc rails with arrow heads.
struct LoopShape: Shape {
    func path(in rect: CGRect) -> Path {
        let p = unit(rect)
        let k: CGFloat = 5 * 0.5523
        var path = Path()
        path.move(to: p(3, 12))
        path.addCurve(to: p(8, 7), control1: p(3, 12 - k), control2: p(8 - k, 7)); path.addLine(to: p(21, 7))
        path.move(to: p(18, 4)); path.addLine(to: p(21, 7)); path.addLine(to: p(18, 10))
        path.move(to: p(21, 12))
        path.addCurve(to: p(16, 17), control1: p(21, 12 + k), control2: p(16 + k, 17)); path.addLine(to: p(3, 17))
        path.move(to: p(6, 14)); path.addLine(to: p(3, 17)); path.addLine(to: p(6, 20))
        return path
    }
}

/// `NEUTRAL_ICON_SVG` of `collection-shuffle-control.ts`: three bars, the "≡" button.
struct NeutralBarsShape: Shape {
    func path(in rect: CGRect) -> Path {
        let p = unit(rect)
        var path = Path()
        for y: CGFloat in [6, 12, 18] { path.move(to: p(3, y)); path.addLine(to: p(21, y)) }
        return path
    }
}

/// `ORDERED_ICON_SVG` of `collection-shuffle-control.ts`: three bars with chevrons, "順番通り".
struct OrderedBarsShape: Shape {
    func path(in rect: CGRect) -> Path {
        let p = unit(rect)
        var path = Path()
        for y: CGFloat in [6, 12, 18] { path.move(to: p(3, y)); path.addLine(to: p(17, y)) }
        for y: CGFloat in [4, 10, 16] {
            path.move(to: p(19, y)); path.addLine(to: p(22, y + 2)); path.addLine(to: p(19, y + 4))
        }
        return path
    }
}

/// The play / pause morph of `#play-pause-btn`: a triangle split in two halves that become the
/// two pause bars (`components.css`); `progress` 0 is play, 1 is pause.
struct PlayPauseShape: Shape {
    var progress: CGFloat

    var animatableData: CGFloat {
        get { progress }
        set { progress = newValue }
    }

    private static let play: [[CGPoint]] = [
        [CGPoint(x: 8, y: 5), CGPoint(x: 18, y: 12), CGPoint(x: 8, y: 12), CGPoint(x: 8, y: 5)],
        [CGPoint(x: 8, y: 19), CGPoint(x: 18, y: 12), CGPoint(x: 8, y: 12), CGPoint(x: 8, y: 19)]
    ]
    private static let pause: [[CGPoint]] = [
        [CGPoint(x: 6, y: 5), CGPoint(x: 10, y: 5), CGPoint(x: 10, y: 19), CGPoint(x: 6, y: 19)],
        [CGPoint(x: 14, y: 5), CGPoint(x: 18, y: 5), CGPoint(x: 18, y: 19), CGPoint(x: 14, y: 19)]
    ]

    func path(in rect: CGRect) -> Path {
        let p = unit(rect)
        var path = Path()
        for part in 0..<2 {
            let points = (0..<4).map { index -> CGPoint in
                let a = Self.play[part][index], b = Self.pause[part][index]
                return p(a.x + (b.x - a.x) * progress, a.y + (b.y - a.y) * progress)
            }
            path.move(to: points[0])
            points.dropFirst().forEach { path.addLine(to: $0) }
            path.closeSubpath()
        }
        return path
    }
}

extension VolumeLevel.Glyph {
    var icon: WebIcon {
        switch self {
        case .mute: .mute
        case .small: .volumeSmall
        case .big: .volumeBig
        }
    }
}
