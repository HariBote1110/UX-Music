import SwiftUI

enum ModeIconKind: Sendable {
    case shuffle, loop

    func rail(bottom: Bool) -> Path {
        var path = Path()
        if self == .shuffle {
            let start: CGFloat = bottom ? 6 : 18
            let end: CGFloat = bottom ? 18 : 6
            path.move(to: CGPoint(x: 2, y: start))
            path.addLine(to: CGPoint(x: 7, y: start))
            path.addCurve(to: CGPoint(x: 17, y: end), control1: CGPoint(x: 10, y: start), control2: CGPoint(x: 14, y: end))
            path.addLine(to: CGPoint(x: 22, y: end))
        } else {
            path.move(to: CGPoint(x: 3, y: 12))
            path.addArc(center: CGPoint(x: 8, y: 12), radius: 5, startAngle: .degrees(180), endAngle: .degrees(270), clockwise: false)
            path.addLine(to: CGPoint(x: 21, y: 7))
            if bottom { path = path.applying(CGAffineTransform(a: -1, b: 0, c: 0, d: -1, tx: 24, ty: 24)) }
        }
        return path
    }

    func head(bottom: Bool) -> Path {
        let x: CGFloat = self == .shuffle ? 22 : 21
        let y: CGFloat = self == .shuffle && bottom ? 18 : (self == .shuffle ? 6 : 7)
        var path = Path()
        path.move(to: CGPoint(x: x - 3, y: y - 3))
        path.addLine(to: CGPoint(x: x, y: y))
        path.addLine(to: CGPoint(x: x - 3, y: y + 3))
        if self == .loop && bottom { path = path.applying(CGAffineTransform(a: -1, b: 0, c: 0, d: -1, tx: 24, ty: 24)) }
        return path
    }

    private static let shuffleLength = ModeIconMotion.length(of: ModeIconKind.shuffle.rail(bottom: false).cgPath)
    private static let loopLength = ModeIconMotion.length(of: ModeIconKind.loop.rail(bottom: false).cgPath)
    var length: CGFloat { self == .shuffle ? Self.shuffleLength : Self.loopLength }
}

/// Each rail and head interpolates `p` together (`dashOf`, 24-unit SVG viewBox).
private struct ModeIconPart: Shape {
    let kind: ModeIconKind
    let bottom: Bool
    let isHead: Bool
    var position: CGFloat

    var animatableData: CGFloat {
        get { position }
        set { position = newValue }
    }

    func path(in rect: CGRect) -> Path {
        let scale = min(rect.width, rect.height) / 24
        var path: Path
        if isHead {
            let offset = ModeIconMotion.headOffset(position: position, length: kind.length, size: 24, reversed: kind == .loop && bottom)
            path = kind.head(bottom: bottom).applying(CGAffineTransform(translationX: offset, y: 0))
        } else {
            let trim = ModeIconMotion.trim(position: position)
            path = trim.lowerBound == trim.upperBound ? Path() : kind.rail(bottom: bottom).trimmedPath(from: trim.lowerBound, to: trim.upperBound)
        }
        return path.applying(CGAffineTransform(scaleX: scale, y: scale).concatenating(CGAffineTransform(translationX: rect.minX, y: rect.minY)))
    }
}

/// Footer-only `runShuffleAnimation` / `runLoopAnimation`; repeated clicks still toggle the mode.
struct AnimatedModeIcon: View {
    let kind: ModeIconKind
    var size: CGFloat = 22
    let trigger: Int
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var top: CGFloat = 1
    @State private var bottom: CGFloat = 1
    @State private var animationTask: Task<Void, Never>?

    var body: some View {
        ZStack {
            part(bottom: false, isHead: false)
            part(bottom: false, isHead: true)
            part(bottom: true, isHead: false)
            part(bottom: true, isHead: true)
        }
        .frame(width: size, height: size)
        .clipped()
        .onChange(of: trigger) { run() }
        .onChange(of: reduceMotion) { if reduceMotion { reset() } }
        .onDisappear { reset() }
        .accessibilityHidden(true)
    }

    private func part(bottom isBottom: Bool, isHead: Bool) -> some View {
        ModeIconPart(kind: kind, bottom: isBottom, isHead: isHead, position: isBottom ? bottom : top)
            .stroke(style: StrokeStyle(lineWidth: 2 * size / 24, lineCap: .round, lineJoin: .round))
    }

    private func jump(_ update: () -> Void) {
        var transaction = Transaction(animation: nil)
        transaction.disablesAnimations = true
        withTransaction(transaction, update)
    }

    private func reset() {
        animationTask?.cancel()
        animationTask = nil
        jump { top = 1; bottom = 1 }
    }

    private func run() {
        guard !reduceMotion, animationTask == nil else { return }
        animationTask = Task { @MainActor in
            do {
                let stagger = kind == .shuffle ? 0.12 : 0
                withAnimation(.easeIn(duration: 0.2)) { top = 1.3 }
                withAnimation(.easeIn(duration: 0.2).delay(stagger)) { bottom = 1.3 }
                // The web waits for both exits before starting the staggered entrance.
                try await Task.sleep(for: .seconds(0.2 + stagger))
                jump { top = -0.3 }
                if stagger == 0 { jump { bottom = -0.3 } }
                // Commit the unanimated warp before interpolating the entrance.
                try await Task.sleep(for: .milliseconds(16))
                withAnimation(.timingCurve(0.16, 1, 0.3, 1, duration: 0.4)) { top = 1 }
                if stagger > 0 {
                    try await Task.sleep(for: .seconds(stagger - 0.016))
                    jump { bottom = -0.3 }
                    try await Task.sleep(for: .milliseconds(16))
                }
                withAnimation(.timingCurve(0.16, 1, 0.3, 1, duration: 0.4)) { bottom = 1 }
                try await Task.sleep(for: .seconds(0.4))
                animationTask = nil
            } catch { return }
        }
    }
}
