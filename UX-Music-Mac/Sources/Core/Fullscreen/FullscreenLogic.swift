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
    static func dominantPair(rgba: [UInt8]) -> (QuantisedColour, QuantisedColour)? {
        // `Math.max(4, Math.floor(data.length / (1000 * 4))) * 4`: about a thousand samples, always on a pixel boundary.
        let step = max(4, rgba.count / 4000) * 4
        var counts: [QuantisedColour: Int] = [:]
        var seenOrder: [QuantisedColour] = []
        func quantise(_ value: UInt8) -> Int { Int((Double(value) / 32).rounded()) * 32 }
        var index = 0
        while index + 2 < rgba.count {
            let colour = QuantisedColour(red: quantise(rgba[index]), green: quantise(rgba[index + 1]), blue: quantise(rgba[index + 2]))
            if counts[colour] == nil { seenOrder.append(colour) }
            counts[colour, default: 0] += 1
            index += step
        }
        // Stable by first appearance, like `Object.keys(...).sort((a, b) => count[b] - count[a])`.
        let ranked = seenOrder.enumerated().sorted { lhs, rhs in
            let (left, right) = (counts[lhs.element] ?? 0, counts[rhs.element] ?? 0)
            return left != right ? left > right : lhs.offset < rhs.offset
        }.map(\.element)
        guard let first = ranked.first else { return nil }
        return (first, ranked.count > 1 ? ranked[1] : first)
    }
}

enum FullscreenPalette {
    /// `--highlight-pink` / `--highlight-blue`: used when the artwork gives no colours.
    static let defaultPair = (QuantisedColour(red: 0xFF, green: 0x5D, blue: 0x77), QuantisedColour(red: 0x3B, green: 0x82, blue: 0xF6))

    /// The two ends of the 135deg background: `color-mix(in srgb, colour 30%, #0e0e1a)`, channels 0 ... 255.
    static func background(for pair: (QuantisedColour, QuantisedColour)?) -> (start: [Double], end: [Double]) {
        let colours = pair ?? defaultPair
        // `#0e0e1a`
        let base: [Double] = [14, 14, 26]
        func mix(_ colour: QuantisedColour) -> [Double] {
            [colour.red, colour.green, colour.blue].enumerated().map { index, channel in
                0.3 * Double(min(255, max(0, channel))) + 0.7 * base[index]
            }
        }
        return (mix(colours.0), mix(colours.1))
    }
}

/// The sizes of the layout (`.fs-left`, `.fs-right`, the media box and the lyric type) for a window size.
struct FullscreenMetrics: Equatable {
    var leftWidth: CGFloat = 0
    var leftPadding: CGFloat = 0
    var mediaSize: CGFloat = 0
    var mediaBottomMargin: CGFloat = 0
    var rightHorizontalPadding: CGFloat = 0
    var rightVerticalPadding: CGFloat = 0

    init(windowSize: CGSize) {
        let width = windowSize.width, height = windowSize.height
        let narrow = width <= 1000, low = height <= 620
        func clamp(_ value: CGFloat, _ lower: CGFloat, _ upper: CGFloat) -> CGFloat { min(upper, max(lower, value)) }
        // `.fs-left` and `.fs-right` are `flex: 5` each: half of the width.
        leftWidth = width / 2
        leftPadding = narrow ? clamp(height * 0.03, 16, 32) : clamp(height * 0.04, 20, 48)
        // `--fs-media-size: min(100%, 56vh, 660px)` (46vh in a low window).
        mediaSize = max(0, min(leftWidth - 2 * leftPadding, height * (low ? 0.46 : 0.56), 660))
        mediaBottomMargin = clamp(height * 0.032, 20, 36)
        rightHorizontalPadding = narrow ? 32 : 72
        rightVerticalPadding = narrow ? 40 : 56
    }
}

/// Entering and leaving the real window full screen with the view (`toggleFullScreen`).
struct FullscreenWindowPolicy: Equatable {
    private(set) var enteredWindowFullScreen = false

    /// Opening the view: whether the window must be put into full screen.
    mutating func open(windowIsFullScreen: Bool) -> Bool {
        enteredWindowFullScreen = !windowIsFullScreen
        return enteredWindowFullScreen
    }

    /// Closing the view: whether the window must leave full screen (only if the view put it there and it is still there).
    mutating func close(windowIsFullScreen: Bool) -> Bool {
        defer { enteredWindowFullScreen = false }
        return enteredWindowFullScreen && windowIsFullScreen
    }

    /// The window left full screen on its own (green button, ⌃⌘F): the view closes with it.
    mutating func windowDidExitFullScreen() -> Bool {
        defer { enteredWindowFullScreen = false }
        return enteredWindowFullScreen
    }
}
