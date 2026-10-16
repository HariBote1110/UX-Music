import CoreGraphics
import Foundation
import SwiftUI

/// Minimal SVG path-data reader for the web UI's Material icons (`assets/icons/*.svg`), so the native
/// transport draws the same glyphs. Supports M L H V C S Z in absolute and relative forms.
enum SVGPathParser {
    static func path(from data: String) -> Path {
        var scanner = Scanner(data)
        var path = Path()
        var current = CGPoint.zero
        var start = CGPoint.zero
        var lastControl: CGPoint?
        var command: Character = "M"

        while let next = scanner.nextCommand() {
            command = next
            let relative = command.isLowercase
            let origin = { relative ? current : .zero }
            repeat {
                let base = origin()
                switch command.uppercased() {
                case "M":
                    guard let x = scanner.number(), let y = scanner.number() else { break }
                    current = CGPoint(x: base.x + x, y: base.y + y)
                    start = current
                    path.move(to: current)
                    command = relative ? "l" : "L"
                    lastControl = nil
                case "L":
                    guard let x = scanner.number(), let y = scanner.number() else { break }
                    current = CGPoint(x: base.x + x, y: base.y + y)
                    path.addLine(to: current)
                    lastControl = nil
                case "H":
                    guard let x = scanner.number() else { break }
                    current = CGPoint(x: base.x + x, y: current.y)
                    path.addLine(to: current)
                    lastControl = nil
                case "V":
                    guard let y = scanner.number() else { break }
                    current = CGPoint(x: current.x, y: base.y + y)
                    path.addLine(to: current)
                    lastControl = nil
                case "C":
                    guard let x1 = scanner.number(), let y1 = scanner.number(), let x2 = scanner.number(),
                          let y2 = scanner.number(), let x = scanner.number(), let y = scanner.number() else { break }
                    let c1 = CGPoint(x: base.x + x1, y: base.y + y1)
                    let c2 = CGPoint(x: base.x + x2, y: base.y + y2)
                    current = CGPoint(x: base.x + x, y: base.y + y)
                    path.addCurve(to: current, control1: c1, control2: c2)
                    lastControl = c2
                case "S":
                    guard let x2 = scanner.number(), let y2 = scanner.number(), let x = scanner.number(), let y = scanner.number() else { break }
                    let c1 = lastControl.map { CGPoint(x: 2 * current.x - $0.x, y: 2 * current.y - $0.y) } ?? current
                    let c2 = CGPoint(x: base.x + x2, y: base.y + y2)
                    current = CGPoint(x: base.x + x, y: base.y + y)
                    path.addCurve(to: current, control1: c1, control2: c2)
                    lastControl = c2
                case "Z":
                    path.closeSubpath()
                    current = start
                    lastControl = nil
                default:
                    scanner.skipUnknown()
                }
            } while command.uppercased() != "Z" && scanner.hasNumber
        }
        return path
    }

    /// Scales `path` from `viewBox` into `rect` (uniformly, centred).
    static func fit(_ path: Path, viewBox: CGSize, into rect: CGRect) -> Path {
        let scale = min(rect.width / viewBox.width, rect.height / viewBox.height)
        let dx = rect.minX + (rect.width - viewBox.width * scale) / 2
        let dy = rect.minY + (rect.height - viewBox.height * scale) / 2
        return path.applying(CGAffineTransform(scaleX: scale, y: scale).concatenating(CGAffineTransform(translationX: dx, y: dy)))
    }

    private struct Scanner {
        private let chars: [Character]
        private var index = 0
        init(_ string: String) { chars = Array(string) }

        private mutating func skipSeparators() {
            while index < chars.count, chars[index] == " " || chars[index] == "," || chars[index] == "\n" || chars[index] == "\t" { index += 1 }
        }

        var hasNumber: Bool {
            var probe = self
            probe.skipSeparators()
            guard probe.index < probe.chars.count else { return false }
            let c = probe.chars[probe.index]
            return c.isNumber || c == "-" || c == "." || c == "+"
        }

        mutating func nextCommand() -> Character? {
            skipSeparators()
            guard index < chars.count else { return nil }
            let c = chars[index]
            guard c.isLetter else { return nil }
            index += 1
            return c
        }

        mutating func skipUnknown() { index += 1 }

        mutating func number() -> CGFloat? {
            skipSeparators()
            guard index < chars.count else { return nil }
            var text = ""
            var seenDot = false
            if chars[index] == "-" || chars[index] == "+" { text.append(chars[index]); index += 1 }
            while index < chars.count {
                let c = chars[index]
                if c.isNumber { text.append(c) }
                else if c == ".", !seenDot { seenDot = true; text.append(c) }
                else { break }
                index += 1
            }
            return Double(text).map { CGFloat($0) }
        }
    }
}
