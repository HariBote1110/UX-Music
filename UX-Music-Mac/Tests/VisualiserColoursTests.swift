import AppKit
import Testing
@testable import UX_Music

struct VisualiserColoursTests {
    @Test func artworkColoursReplaceTheDefaultGradientWithoutTheFullscreenDarkening() {
        let pixels: [UInt8] = Array(repeating: [64, 128, 192, 255], count: 16).flatMap { $0 }
        let colours = VisualiserColours.resolve(artwork: ArtworkPalette.dominantPair(rgba: pixels))
        #expect(colours.start == QuantisedColour(red: 64, green: 128, blue: 192))
        #expect(colours.end == colours.start)
    }

    @Test func missingArtworkRestoresPinkAndBlueAndChannelsAreClampedLikeCSS() {
        let fallback = VisualiserColours.resolve(artwork: nil)
        #expect(fallback.start == QuantisedColour(red: 255, green: 93, blue: 119))
        #expect(fallback.end == QuantisedColour(red: 59, green: 130, blue: 246))
        let colours = VisualiserColours.resolve(artwork: (.init(red: 256, green: 0, blue: 32), .init(red: 0, green: 256, blue: 0)))
        #expect(colours.start.red == 255)
        #expect(colours.end.green == 255)
    }

    @Test @MainActor func changingColoursReconfiguresExistingLayersEvenWhenActivityIsUnchanged() throws {
        let view = VisualiserBarsView()
        let colours = VisualiserColours.resolve(artwork: (.init(red: 64, green: 128, blue: 192), .init(red: 32, green: 64, blue: 96)))
        view.configure(isPlaying: false, mode: .active, eco: true, colours: colours)
        let gradient = try #require(view.layer?.sublayers?.first as? CAGradientLayer)
        let expected = NSColor(srgbRed: 64 / 255, green: 128 / 255, blue: 192 / 255, alpha: 1).cgColor
        let applied = try #require(gradient.colors as? [CGColor])
        #expect(applied.first == expected)
        view.configure(isPlaying: false, mode: .static, eco: true, colours: .resolve(artwork: nil))
        let fallback = NSColor(srgbRed: 1, green: 93 / 255, blue: 119 / 255, alpha: 1).cgColor
        let restored = try #require(gradient.colors as? [CGColor])
        #expect(restored.first == fallback)
        // The web's static SVG stays grey, independently of the active gradient.
        let staticBar = try #require(view.layer?.sublayers?[1])
        #expect(staticBar.backgroundColor == NSColor(srgbRed: 136 / 255, green: 136 / 255, blue: 136 / 255, alpha: 1).cgColor)
    }
}
