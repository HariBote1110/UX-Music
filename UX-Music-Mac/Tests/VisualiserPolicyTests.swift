import Foundation
import Testing
@testable import UX_Music

struct VisualiserPolicyTests {
    @Test func theSettingIsActiveUnlessItSaysStatic() {
        #expect(VisualiserPolicy.Mode(setting: "static") == .static)
        #expect(VisualiserPolicy.Mode(setting: "active") == .active)
        #expect(VisualiserPolicy.Mode(setting: "") == .active)
        #expect(VisualiserPolicy.Mode(setting: "whatever") == .active)
    }

    @Test func nothingMovesWhileNotPlaying() {
        for mode in [VisualiserPolicy.Mode.active, .static] {
            for eco in [true, false] {
                #expect(VisualiserPolicy.activity(mode: mode, isPlaying: false, isVisible: true, eco: eco) == .idle)
            }
        }
    }

    @Test func ecoModeStopsAnIndicatorThatIsNotOnScreen() {
        #expect(VisualiserPolicy.activity(mode: .active, isPlaying: true, isVisible: false, eco: true) == .idle)
        #expect(VisualiserPolicy.activity(mode: .static, isPlaying: true, isVisible: false, eco: true) == .idle)
    }

    @Test func withoutEcoModeAnOffscreenIndicatorKeepsRunning() {
        #expect(VisualiserPolicy.activity(mode: .active, isPlaying: true, isVisible: false, eco: false) == .live)
        #expect(VisualiserPolicy.activity(mode: .static, isPlaying: true, isVisible: false, eco: false) == .staticAnimation)
    }

    @Test func aVisiblePlayingIndicatorPollsGoOnlyInActiveMode() {
        #expect(VisualiserPolicy.activity(mode: .active, isPlaying: true, isVisible: true, eco: true) == .live)
        #expect(VisualiserPolicy.activity(mode: .static, isPlaying: true, isVisible: true, eco: true) == .staticAnimation)
    }

    @Test func theCoreBufferIsReadAboutSixtyTimesASecond() {
        #expect(VisualiserPolicy.pollIntervalMs == 16)
    }
}

struct StaticBarsTests {
    @Test func easeInOutMatchesTheCSSCurve() {
        #expect(StaticBars.easeInOut(0) == 0)
        #expect(StaticBars.easeInOut(1) == 1)
        #expect(abs(StaticBars.easeInOut(0.5) - 0.5) < 1e-6)
        #expect(abs(StaticBars.easeInOut(0.25) - 0.12916) < 1e-4) // solved from cubic-bezier(0.42, 0, 0.58, 1)
        #expect(abs(StaticBars.easeInOut(0.75) - 0.87084) < 1e-4)
    }

    @Test func eachBarScalesBetweenAQuarterAndFullHeightOverOneSecondAndTwoTenths() {
        // The first bar is 0.2 s into the loop at t = 0, so it peaks 0.4 s later (half the 1.2 s period is 0.6 s).
        #expect(abs(StaticBars.scale(bar: 0, at: 0.4) - 1) < 1e-6)
        #expect(abs(StaticBars.scale(bar: 0, at: 1.0) - 0.25) < 1e-6) // 1.2 s phase -> start of the loop
        #expect(abs(StaticBars.scale(bar: 0, at: 1.0 + 1.2) - 0.25) < 1e-6) // periodic
    }

    @Test func theBarsAreStaggeredByTwoTenthsOfASecond() {
        // Bar n is 0.2 s * (n + 1) ahead of the loop start, so at t = 0 the sixth bar is at phase 1.2 = 0.
        #expect(abs(StaticBars.scale(bar: 5, at: 0) - 0.25) < 1e-6)
        #expect(StaticBars.scale(bar: 2, at: 0) > StaticBars.scale(bar: 0, at: 0)) // 0.6 s ahead is the peak
        for bar in 0..<6 {
            for step in 0..<48 {
                let value = StaticBars.scale(bar: bar, at: Double(step) * 0.05)
                #expect(value >= 0.25 - 1e-9 && value <= 1 + 1e-9)
            }
        }
    }

    @Test func theGeometryIsThatOfTheSVG() {
        #expect(StaticBars.barWidth == 1.5 && StaticBars.pitch == 2.7 && StaticBars.height == 16)
    }
}
