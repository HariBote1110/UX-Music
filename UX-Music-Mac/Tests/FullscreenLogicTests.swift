import CoreGraphics
import Foundation
import Testing
@testable import UX_Music

/// Colour extraction of `getColorsFromArtwork`, the background mix and the layout of `.fs-*`.
struct ArtworkPaletteTests {
    private func pixels(_ colours: [(UInt8, UInt8, UInt8)]) -> [UInt8] {
        colours.flatMap { [$0.0, $0.1, $0.2, 255] }
    }

    @Test func aSingleColourIsReturnedTwiceQuantisedToMultiplesOf32() throws {
        let image = pixels(Array(repeating: (255, 0, 16), count: 64))
        let pair = try #require(ArtworkPalette.dominantPair(rgba: image))
        #expect(pair.0 == QuantisedColour(red: 256, green: 0, blue: 32))
        #expect(pair.1 == pair.0)
    }

    @Test func theMostFrequentColourComesFirst() throws {
        // 4000 pixels sampled at every pixel boundary of the step: 2/3 red-ish, 1/3 blue-ish.
        var colours: [(UInt8, UInt8, UInt8)] = []
        for index in 0 ..< 4000 { colours.append(index % 3 == 0 ? (10, 20, 250) : (250, 10, 10)) }
        let pair = try #require(ArtworkPalette.dominantPair(rgba: pixels(colours)))
        #expect(pair.0 == QuantisedColour(red: 256, green: 0, blue: 0))
        #expect(pair.1 == QuantisedColour(red: 0, green: 32, blue: 256))
    }

    @Test func equalCountsKeepTheOrderTheColoursWereSeenIn() throws {
        // A small image is sampled at every fourth pixel: pixels 0, 4, 8, 12 -> A, B, A, B.
        var colours: [(UInt8, UInt8, UInt8)] = []
        for index in 0 ..< 16 { colours.append((index / 4) % 2 == 0 ? (0, 0, 0) : (128, 128, 128)) }
        let pair = try #require(ArtworkPalette.dominantPair(rgba: pixels(colours)))
        #expect(pair.0 == QuantisedColour(red: 0, green: 0, blue: 0))
        #expect(pair.1 == QuantisedColour(red: 128, green: 128, blue: 128))
    }

    @Test func onlyEveryFourthPixelOfASmallImageIsRead() throws {
        // Pixels 0 and 4 are the first colour; the others, which are never read, differ.
        var colours = Array(repeating: (UInt8(255), UInt8(255), UInt8(255)), count: 8)
        colours[0] = (0, 0, 0)
        colours[4] = (0, 0, 0)
        let pair = try #require(ArtworkPalette.dominantPair(rgba: pixels(colours)))
        #expect(pair.0 == QuantisedColour(red: 0, green: 0, blue: 0))
        #expect(pair.1 == pair.0)
    }

    @Test func emptyDataGivesNoColours() {
        #expect(ArtworkPalette.dominantPair(rgba: []) == nil)
    }
}

struct FullscreenPaletteTests {
    @Test func theBackgroundMixesThirtyPercentOfTheColourWithDarkNavy() {
        let pair = (QuantisedColour(red: 100, green: 200, blue: 50), QuantisedColour(red: 0, green: 0, blue: 0))
        let mix = FullscreenPalette.background(for: pair)
        // 0.3 * colour + 0.7 * #0e0e1a (14, 14, 26)
        #expect(mix.start.count == 3)
        #expect(abs(mix.start[0] - (30 + 9.8)) < 1e-9)
        #expect(abs(mix.start[1] - (60 + 9.8)) < 1e-9)
        #expect(abs(mix.start[2] - (15 + 18.2)) < 1e-9)
        #expect(abs(mix.end[0] - 9.8) < 1e-9)
        #expect(abs(mix.end[2] - 18.2) < 1e-9)
    }

    @Test func channelsAbove255AreClampedLikeCss() {
        let mix = FullscreenPalette.background(for: (QuantisedColour(red: 256, green: 0, blue: 0), QuantisedColour(red: 0, green: 0, blue: 0)))
        #expect(abs(mix.start[0] - (0.3 * 255 + 9.8)) < 1e-9)
    }

    @Test func withoutArtworkColoursThePinkAndBlueAreUsed() {
        let mix = FullscreenPalette.background(for: nil)
        #expect(abs(mix.start[0] - (0.3 * 255 + 9.8)) < 1e-9)
        #expect(abs(mix.end[2] - (0.3 * 246 + 18.2)) < 1e-9)
    }
}

struct FullscreenMetricsTests {
    @Test func aLargeWindowCapsTheMediaAt660AndUsesTheWidePadding() {
        let metrics = FullscreenMetrics(windowSize: CGSize(width: 2560, height: 1600))
        #expect(metrics.leftWidth == 1280)
        #expect(metrics.leftPadding == 48)
        #expect(metrics.mediaSize == 660)
        #expect(metrics.mediaBottomMargin == 36)
        #expect(metrics.rightHorizontalPadding == 72)
        #expect(metrics.rightVerticalPadding == 56)
    }

    @Test func theMediaFollowsTheHeightAt56PercentWhenThatIsSmaller() {
        let metrics = FullscreenMetrics(windowSize: CGSize(width: 1920, height: 900))
        #expect(abs(metrics.mediaSize - 504) < 1e-9)
        #expect(metrics.leftPadding == 36)
        #expect(abs(metrics.mediaBottomMargin - 28.8) < 1e-9)
    }

    @Test func aLowWindowShrinksTheMediaTo46PercentOfTheHeight() {
        let metrics = FullscreenMetrics(windowSize: CGSize(width: 1400, height: 600))
        #expect(abs(metrics.mediaSize - 276) < 1e-9)
        #expect(metrics.leftPadding == 24)
    }

    @Test func aNarrowWindowTightensThePaddingAndTheMediaFitsTheColumn() {
        let metrics = FullscreenMetrics(windowSize: CGSize(width: 900, height: 1200))
        #expect(metrics.leftWidth == 450)
        #expect(abs(metrics.leftPadding - 32) < 1e-9)
        #expect(abs(metrics.mediaSize - (450 - 2 * 32)) < 1e-9)
        #expect(metrics.rightHorizontalPadding == 32)
        #expect(metrics.rightVerticalPadding == 40)
    }
}

struct FullscreenWindowPolicyTests {
    @Test func openingPutsAWindowedWindowIntoFullScreenAndClosingTakesItOut() {
        var policy = FullscreenWindowPolicy()
        let opened = policy.open(windowIsFullScreen: false)
        let closed = policy.close(windowIsFullScreen: true)
        #expect(opened)
        #expect(closed)
        #expect(!policy.enteredWindowFullScreen)
    }

    @Test func aWindowThatWasAlreadyFullScreenStaysThatWay() {
        var policy = FullscreenWindowPolicy()
        let opened = policy.open(windowIsFullScreen: true)
        let closed = policy.close(windowIsFullScreen: true)
        #expect(!opened)
        #expect(!closed)
    }

    @Test func closingDoesNotToggleWhenTheWindowAlreadyLeftFullScreen() {
        var policy = FullscreenWindowPolicy()
        _ = policy.open(windowIsFullScreen: false)
        let closed = policy.close(windowIsFullScreen: false)
        #expect(!closed)
    }

    @Test func leavingFullScreenByHandClosesTheViewOnlyIfTheViewEnteredIt() {
        var entered = FullscreenWindowPolicy()
        _ = entered.open(windowIsFullScreen: false)
        let closesView = entered.windowDidExitFullScreen()
        #expect(closesView)
        #expect(!entered.enteredWindowFullScreen)
        var already = FullscreenWindowPolicy()
        _ = already.open(windowIsFullScreen: true)
        let staysOpen = already.windowDidExitFullScreen()
        #expect(!staysOpen)
    }
}

struct HubLinkTests {
    @Test func buttonTitleIsTheWebs() {
        #expect(HubLink.title == "🔗 公式リンクを開く")
    }

    @Test func onlyWebAddressesAreOpened() {
        #expect(HubLink.url(from: "https://lnk.to/example")?.absoluteString == "https://lnk.to/example")
        #expect(HubLink.url(from: " http://linkco.re/x ")?.absoluteString == "http://linkco.re/x")
        #expect(HubLink.url(from: nil) == nil)
        #expect(HubLink.url(from: "") == nil)
        #expect(HubLink.url(from: "file:///etc/passwd") == nil)
        #expect(HubLink.url(from: "javascript:alert(1)") == nil)
        #expect(HubLink.url(from: "not a url") == nil)
    }

    @Test func theSongModelReadsHubUrl() throws {
        let json = #"{"id":"1","path":"p","title":"t","hubUrl":"https://lnk.to/a"}"#
        let song = try JSONDecoder().decode(Song.self, from: Data(json.utf8))
        #expect(song.hubUrl == "https://lnk.to/a")
        let without = try JSONDecoder().decode(Song.self, from: Data(#"{"id":"1"}"#.utf8))
        #expect(without.hubUrl == nil)
    }
}
