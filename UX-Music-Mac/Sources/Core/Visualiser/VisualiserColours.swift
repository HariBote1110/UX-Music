import Foundation

/// The web's `--eq-color-1/2`: dominant artwork colours, falling back to the theme accents.
/// Static mode uses its separate grey SVG/layers and does not change this palette.
struct VisualiserColours: Equatable, Sendable {
    let start: QuantisedColour
    let end: QuantisedColour

    static func resolve(artwork: (QuantisedColour, QuantisedColour)?) -> Self {
        let pair = artwork ?? FullscreenPalette.defaultPair
        func clamp(_ colour: QuantisedColour) -> QuantisedColour {
            .init(red: min(255, max(0, colour.red)), green: min(255, max(0, colour.green)), blue: min(255, max(0, colour.blue)))
        }
        return Self(start: clamp(pair.0), end: clamp(pair.1))
    }
}
