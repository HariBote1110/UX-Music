import Foundation

/// Pure maths of the graphic equaliser's curve editor, ported from the web UI
/// (`js/ui/equalizer/eq-maths.ts`) so the native and web screens show the same numbers.
enum EqualiserMaths {
    static let bandFrequencies: [Double] = []
    static let minFrequency = 20.0
    static let maxFrequency = 20_000.0
    static let minDB = -12.0
    static let maxDB = 12.0
    static let bandCount = 10

    /// The presets in the web UI's order (`Object.keys(EQ_PRESETS)`).
    static let presets: [Preset] = []
    struct Preset: Equatable, Sendable { let name: String; let bands: [Double] }

    static func freqToX(_ frequency: Double, width: Double) -> Double { 0 }
    static func xToFreq(_ x: Double, width: Double) -> Double { 0 }
    static func dbToY(_ db: Double, height: Double) -> Double { 0 }
    static func yToDb(_ y: Double, height: Double) -> Double { 0 }
    static func nearestBandIndex(x: Double, y: Double, width: Double, height: Double, bands: [Double], hitRadius: Double = 10) -> Int? { nil }
    static func presetBands(named name: String) -> [Double]? { nil }
    static func matchedPreset(for bands: [Double]) -> String? { nil }
    /// The dB a drag at `y` sets: clamped to the range and rounded to 0.1 like `Math.round(x * 10) / 10`.
    static func draggedDB(forY y: Double, height: Double) -> Double { 0 }
    static func frequencyLabel(_ frequency: Double) -> String { "" }
    static func readoutText(frequency: Double, db: Double) -> String { "" }
    static func legacyBands(_ bands: [Double], bass: Double, mid: Double, treble: Double) -> [Double] { bands }
}

/// The equaliser state the web UI keeps in `state.equalizerSettings` and saves as `equalizer`.
struct EqualiserSettings: Equatable, Sendable {
    var active = false
    var preamp = 0.0
    var bands = [Double](repeating: 0, count: EqualiserMaths.bandCount)
    var bass = 0.0
    var mid = 0.0
    var treble = 0.0

    static let `default` = EqualiserSettings()

    init() {}
    init(saved: JSONValue?) {}
    var savedJSON: JSONValue { .null }
    var backendPayload: EqualiserBackendPayload { EqualiserBackendPayload(active: true, preamp: 1, bands: []) }
}

/// The argument of Go's `AudioSetEqualizer`.
struct EqualiserBackendPayload: Codable, Equatable, Sendable {
    let active: Bool
    let preamp: Double
    let bands: [Double]
}
