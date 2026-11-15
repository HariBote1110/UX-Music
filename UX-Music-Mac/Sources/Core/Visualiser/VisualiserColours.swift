import Foundation

/// The web's `--eq-color-1/2`: dominant artwork colours, falling back to the theme accents.
/// Static mode uses its separate grey SVG/layers and does not change this palette.
struct VisualiserColours: Equatable, Sendable {
    let start: QuantisedColour
    let end: QuantisedColour

    /// The playing song-list row: white at 10 % over #1C1C1E, i.e. sRGB (51, 51, 53).
    static let referenceBackground = QuantisedColour(red: 51, green: 51, blue: 53)
    /// WCAG 2 contrast ratio every bar colour must reach against `referenceBackground`.
    static let minimumContrast = 3.0

    static func resolve(artwork: (QuantisedColour, QuantisedColour)?) -> Self {
        let pair = artwork ?? FullscreenPalette.defaultPair
        func clamp(_ colour: QuantisedColour) -> QuantisedColour {
            .init(red: min(255, max(0, colour.red)), green: min(255, max(0, colour.green)), blue: min(255, max(0, colour.blue)))
        }
        return Self(start: legible(clamp(pair.0)), end: legible(clamp(pair.1)))
    }

    /// Returns `colour` unchanged when it already meets `minimumContrast`; otherwise raises its
    /// HSL lightness (keeping hue and saturation) to the smallest value that does. Never darkens.
    static func legible(_ colour: QuantisedColour) -> QuantisedColour {
        if contrastRatio(colour, referenceBackground) >= minimumContrast { return colour }
        let (hue, saturation, lightness) = hsl(colour)
        func lifted(_ value: Double) -> QuantisedColour { rgb(hue: hue, saturation: saturation, lightness: value) }
        var low = lightness
        var high = 1.0
        for _ in 0..<20 {
            let mid = (low + high) / 2
            if contrastRatio(lifted(mid), referenceBackground) >= minimumContrast { high = mid } else { low = mid }
        }
        var result = lifted(high)
        var step = high
        // Rounding to Int channels can lose a sliver of contrast; step up until the rounded result passes.
        while contrastRatio(result, referenceBackground) < minimumContrast, step < 1 {
            step = min(1, step + 0.001)
            result = lifted(step)
        }
        return result
    }

    /// WCAG 2 contrast ratio between two sRGB colours, in 1…21.
    static func contrastRatio(_ a: QuantisedColour, _ b: QuantisedColour) -> Double {
        let la = relativeLuminance(a)
        let lb = relativeLuminance(b)
        return (max(la, lb) + 0.05) / (min(la, lb) + 0.05)
    }

    private static func relativeLuminance(_ colour: QuantisedColour) -> Double {
        func linear(_ channel: Int) -> Double {
            let value = Double(channel) / 255
            return value <= 0.04045 ? value / 12.92 : pow((value + 0.055) / 1.055, 2.4)
        }
        return 0.2126 * linear(colour.red) + 0.7152 * linear(colour.green) + 0.0722 * linear(colour.blue)
    }

    private static func hsl(_ colour: QuantisedColour) -> (Double, Double, Double) {
        let r = Double(colour.red) / 255
        let g = Double(colour.green) / 255
        let b = Double(colour.blue) / 255
        let high = max(r, g, b)
        let low = min(r, g, b)
        let lightness = (high + low) / 2
        let delta = high - low
        guard delta > 0 else { return (0, 0, lightness) }
        let saturation = lightness > 0.5 ? delta / (2 - high - low) : delta / (high + low)
        var hue: Double
        if high == r {
            hue = (g - b) / delta + (g < b ? 6 : 0)
        } else if high == g {
            hue = (b - r) / delta + 2
        } else {
            hue = (r - g) / delta + 4
        }
        hue /= 6
        return (hue, saturation, lightness)
    }

    private static func rgb(hue: Double, saturation: Double, lightness: Double) -> QuantisedColour {
        func channel(_ value: Double) -> Int {
            Int((min(1, max(0, value)) * 255).rounded())
        }
        guard saturation > 0 else {
            let grey = channel(lightness)
            return .init(red: grey, green: grey, blue: grey)
        }
        let q = lightness < 0.5 ? lightness * (1 + saturation) : lightness + saturation - lightness * saturation
        let p = 2 * lightness - q
        func hueToChannel(_ input: Double) -> Double {
            var t = input
            if t < 0 { t += 1 }
            if t > 1 { t -= 1 }
            if t < 1.0 / 6 { return p + (q - p) * 6 * t }
            if t < 0.5 { return q }
            if t < 2.0 / 3 { return p + (q - p) * (2.0 / 3 - t) * 6 }
            return p
        }
        return .init(
            red: channel(hueToChannel(hue + 1.0 / 3)),
            green: channel(hueToChannel(hue)),
            blue: channel(hueToChannel(hue - 1.0 / 3))
        )
    }
}
