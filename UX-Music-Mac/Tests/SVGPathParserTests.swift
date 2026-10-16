import CoreGraphics
import SwiftUI
import Testing
@testable import UX_Music

struct SVGPathParserTests {
    @Test func absoluteAndRelativeLinesClose() {
        // The material "skip previous" bar plus triangle: `M6 6h2v12H6zm3.5 6l8.5 6V6z`.
        let path = SVGPathParser.path(from: "M6 6h2v12H6zm3.5 6l8.5 6V6z")
        let box = path.boundingRect
        #expect(box.minX == 6 && box.maxX == 18)
        #expect(box.minY == 6 && box.maxY == 18)
    }

    @Test func relativeMoveAfterCloseStartsFromTheSubpathOrigin() {
        let path = SVGPathParser.path(from: "M0 0h2v2zm5 5h1v1z")
        let box = path.boundingRect
        #expect(box.maxX == 6 && box.maxY == 6)
    }

    @Test func curvesAndSmoothCurvesKeepTheirEndpoints() {
        let path = SVGPathParser.path(from: "M0 0c2 0 4 2 4 4s2 4 4 4")
        #expect(path.currentPoint == CGPoint(x: 8, y: 8))
    }

    @Test func compactNumbersWithoutSeparators() {
        // `-.5` and `1.5.5` style packing is common in minified icon paths.
        let path = SVGPathParser.path(from: "M1 1l.5.5-1 2")
        #expect(path.currentPoint == CGPoint(x: 0.5, y: 3.5))
    }

    @Test func scalesToTheTargetRect() {
        let path = SVGPathParser.path(from: "M0 0h24v24H0z")
        let scaled = SVGPathParser.fit(path, viewBox: CGSize(width: 24, height: 24), into: CGRect(x: 0, y: 0, width: 48, height: 48))
        #expect(scaled.boundingRect == CGRect(x: 0, y: 0, width: 48, height: 48))
    }
}
