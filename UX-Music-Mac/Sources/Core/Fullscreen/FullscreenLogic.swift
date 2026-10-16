import CoreGraphics
import Foundation

// The rules of the fullscreen now-playing view (src/renderer/js/features/fullscreen-view.ts and the `.fs-*`
// rules of components.css, plus `getColorsFromArtwork` of ui/utils.ts), kept free of views so they can be tested.

/// An 8-bit RGB colour after quantisation (a channel can reach 256, as in the web's `rgb(256, …)`).
struct QuantisedColour: Equatable, Hashable, Sendable {
    let red: Int
    let green: Int
    let blue: Int
}

enum ArtworkPalette {
    /// `getColorsFromArtwork`: the two most frequent colours (channels rounded to multiples of 32) among
    /// about a thousand sampled pixels of `rgba` (4 bytes per pixel). One colour is returned twice.
    static func dominantPair(rgba: [UInt8]) -> (QuantisedColour, QuantisedColour)? { nil }
}

enum FullscreenPalette {
    /// `--highlight-pink` / `--highlight-blue`: used when the artwork gives no colours.
    static let defaultPair = (QuantisedColour(red: 0xFF, green: 0x5D, blue: 0x77), QuantisedColour(red: 0x3B, green: 0x82, blue: 0xF6))

    /// The two ends of the 135deg background: `color-mix(in srgb, colour 30%, #0e0e1a)`, channels 0 ... 255.
    static func background(for pair: (QuantisedColour, QuantisedColour)?) -> (start: [Double], end: [Double]) { ([], []) }
}

/// The sizes of the layout (`.fs-left`, `.fs-right`, the media box and the lyric type) for a window size.
struct FullscreenMetrics: Equatable {
    var leftWidth: CGFloat = 0
    var leftPadding: CGFloat = 0
    var mediaSize: CGFloat = 0
    var mediaBottomMargin: CGFloat = 0
    var rightHorizontalPadding: CGFloat = 0
    var rightVerticalPadding: CGFloat = 0

    init(windowSize: CGSize) {}
}

/// Entering and leaving the real window full screen with the view (`toggleFullScreen`).
struct FullscreenWindowPolicy: Equatable {
    private(set) var enteredWindowFullScreen = false

    /// Opening the view: whether the window must be put into full screen.
    mutating func open(windowIsFullScreen: Bool) -> Bool { false }

    /// Closing the view: whether the window must leave full screen (only if the view put it there and it is still there).
    mutating func close(windowIsFullScreen: Bool) -> Bool { false }

    /// The window left full screen on its own (green button, ⌃⌘F): the view closes with it.
    mutating func windowDidExitFullScreen() -> Bool { false }
}
