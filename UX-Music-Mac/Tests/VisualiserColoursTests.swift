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

    private func resolvedStart(_ colour: QuantisedColour) -> QuantisedColour {
        VisualiserColours.resolve(artwork: (colour, colour)).start
    }

    private func contrast(_ colour: QuantisedColour) -> Double {
        VisualiserColours.contrastRatio(colour, VisualiserColours.referenceBackground)
    }

    @Test func blackArtworkResolvesToAchromaticGreyWithEnoughContrastOnTheRow() {
        let grey = resolvedStart(.init(red: 0, green: 0, blue: 0))
        #expect(grey.red == grey.green && grey.green == grey.blue)
        #expect(contrast(grey) >= VisualiserColours.minimumContrast)
    }

    @Test func darkNavyGainsContrastWhileKeepingItsHue() {
        let input = QuantisedColour(red: 0, green: 0, blue: 64)
        let navy = resolvedStart(input)
        #expect(contrast(navy) >= VisualiserColours.minimumContrast)
        #expect(navy.blue > navy.red && navy.blue > navy.green)
        #expect(navy.red == navy.green)
        #expect(navy.red >= input.red && navy.green >= input.green && navy.blue >= input.blue)
    }

    @Test func colourJustBelowTheThresholdIsLightenedWhileLegibleColoursStayUnchanged() {
        var justBelow = 0
        for level in 0...255 where contrast(.init(red: level, green: level, blue: level)) < VisualiserColours.minimumContrast {
            justBelow = level
        }
        let dim = QuantisedColour(red: justBelow, green: justBelow, blue: justBelow)
        #expect(contrast(dim) < VisualiserColours.minimumContrast)
        let lifted = resolvedStart(dim)
        #expect(lifted != dim)
        #expect(contrast(lifted) >= VisualiserColours.minimumContrast)
        for legible in [QuantisedColour(red: 64, green: 128, blue: 192), QuantisedColour(red: 255, green: 93, blue: 119), QuantisedColour(red: 59, green: 130, blue: 246)] {
            #expect(resolvedStart(legible) == legible)
        }
    }

    @Test func blackLiftIsMinimal() {
        let level = resolvedStart(.init(red: 0, green: 0, blue: 0)).red
        #expect(level >= 2)
        let belowLevel = QuantisedColour(red: level - 2, green: level - 2, blue: level - 2)
        #expect(contrast(belowLevel) < VisualiserColours.minimumContrast)
    }

    @Test func everySampledColourMeetsTheContrastFloorAndStaysInRange() {
        let steps = Array(stride(from: 0, through: 255, by: 32)) + [255]
        for red in steps {
            for green in steps {
                for blue in steps {
                    let resolved = resolvedStart(.init(red: red, green: green, blue: blue))
                    #expect(contrast(resolved) >= VisualiserColours.minimumContrast)
                    #expect((0...255).contains(resolved.red) && (0...255).contains(resolved.green) && (0...255).contains(resolved.blue))
                }
            }
        }
    }
}
