import AppKit
import SwiftUI
import Testing
@testable import UX_Music

@MainActor
struct ThemeContrastTests {
    private func channels(_ colour: Color) -> [Double] {
        let rgb = NSColor(colour).usingColorSpace(.sRGB)!
        return [Double(rgb.redComponent), Double(rgb.greenComponent), Double(rgb.blueComponent)]
    }

    private func composite(_ foreground: Color, over background: Color) -> Color {
        let rgba = NSColor(foreground).usingColorSpace(.sRGB)!
        let back = channels(background)
        let alpha = Double(rgba.alphaComponent)
        let mixed = zip(channels(foreground), back).map { $0 * alpha + $1 * (1 - alpha) }
        return Color(.sRGB, red: mixed[0], green: mixed[1], blue: mixed[2])
    }

    private func ratio(_ foreground: Color, _ background: Color) -> Double {
        func luminance(_ colour: Color) -> Double {
            let linear = channels(colour).map { $0 <= 0.04045 ? $0 / 12.92 : pow(($0 + 0.055) / 1.055, 2.4) }
            return zip(linear, [0.2126, 0.7152, 0.0722]).map { $0.0 * $0.1 }.reduce(0, +)
        }
        let a = luminance(foreground), b = luminance(background)
        return (max(a, b) + 0.05) / (min(a, b) + 0.05)
    }

    @Test func textTokensMeetContrastOnCardsSheetsSidebarsAndRowOverlays() {
        let surfaces = [Theme.bgDarkest, Theme.bgDark, Theme.bgMedium, Theme.bgLight, Theme.bgHover, Theme.sidebarBackground]
        let overlays = [Theme.currentRowBackground, Theme.selectedRowBackground, Theme.selectedRowHoverBackground]
        let glass = composite(Theme.glassTextBacking, over: .white)
        let composed = surfaces + [glass] + surfaces.flatMap { surface in overlays.map { composite($0, over: surface) } }
        for surface in composed {
            #expect(ratio(Theme.textPrimary, surface) >= 4.5)
            #expect(ratio(Theme.textSecondary, surface) >= 4.5)
            #expect(ratio(Theme.textMuted, surface) >= 3)
        }
    }

    @Test func fullscreenTextRemainsReadableWithTheBrightestArtworkBackgroundAndHoveredQueueRow() {
        let white = QuantisedColour(red: 255, green: 255, blue: 255)
        let mixed = FullscreenPalette.background(for: (white, white)).start
        let surface = Color(.sRGB, red: mixed[0] / 255, green: mixed[1] / 255, blue: mixed[2] / 255)
        for background in [surface, composite(.white.opacity(0.07), over: surface)] {
            #expect(ratio(Theme.textSecondary, background) >= 4.5)
            #expect(ratio(Theme.textMuted, background) >= 3)
        }
    }
}
