import Foundation

/// Pure maths of the graphic equaliser's curve editor, ported from the web UI
/// (`js/ui/equalizer/eq-maths.ts`) so the native and web screens show the same numbers.
enum EqualiserMaths {
    static let bandFrequencies: [Double] = [31, 62, 125, 250, 500, 1000, 2000, 4000, 8000, 16000]
    static let minFrequency = 20.0
    static let maxFrequency = 20_000.0
    static let minDB = -12.0
    static let maxDB = 12.0
    static let bandCount = 10

    /// The presets in the web UI's order (`Object.keys(EQ_PRESETS)`).
    static let presets: [Preset] = [
        Preset(name: "Flat", bands: [0, 0, 0, 0, 0, 0, 0, 0, 0, 0]),
        Preset(name: "Electronic", bands: [7, 5, 2, 0, -2, 0, 2, 3, 4, 5]),
        Preset(name: "Rock", bands: [5, 3, 1, -2, -1, 1, 3, 4, 5, 6]),
        Preset(name: "Pop", bands: [-2, 0, 2, 4, 5, 3, 0, -1, -2, -3]),
        Preset(name: "Jazz", bands: [4, 2, 1, -2, -2, 0, 1, 2, 3, 4]),
        Preset(name: "Classical", bands: [5, 4, 2, -2, -3, -2, 0, 1, 2, 3]),
        Preset(name: "Vocal", bands: [-2, -1, 0, 3, 4, 2, 1, 0, -1, -2])
    ]
    struct Preset: Equatable, Sendable { let name: String; let bands: [Double] }

    private static let logMin = log10(minFrequency)
    private static let logMax = log10(maxFrequency)

    /// A frequency (logarithmic axis) as an x coordinate on a canvas `width` wide.
    static func freqToX(_ frequency: Double, width: Double) -> Double {
        (log10(frequency) - logMin) / (logMax - logMin) * width
    }

    static func xToFreq(_ x: Double, width: Double) -> Double {
        let ratio = width == 0 ? 0 : x / width
        return pow(10, logMin + ratio * (logMax - logMin))
    }

    /// +12 dB is the top edge, -12 dB the bottom one.
    static func dbToY(_ db: Double, height: Double) -> Double {
        (1 - (db - minDB) / (maxDB - minDB)) * height
    }

    static func yToDb(_ y: Double, height: Double) -> Double {
        let ratio = height == 0 ? 0 : y / height
        return (1 - ratio) * (maxDB - minDB) + minDB
    }

    /// The band whose point is nearest to (x, y) within `hitRadius`, if any.
    static func nearestBandIndex(x: Double, y: Double, width: Double, height: Double, bands: [Double], hitRadius: Double = 10) -> Int? {
        var closest: Int?
        var closestDistance = Double.infinity
        for (index, frequency) in bandFrequencies.enumerated() {
            let px = freqToX(frequency, width: width)
            let py = dbToY(index < bands.count ? bands[index] : 0, height: height)
            let distance = hypot(px - x, py - y)
            if distance < hitRadius, distance < closestDistance {
                closestDistance = distance
                closest = index
            }
        }
        return closest
    }

    static func presetBands(named name: String) -> [Double]? {
        presets.first { $0.name == name }?.bands
    }

    /// The preset the bands equal (within 0.001 dB), or nil for a custom curve.
    static func matchedPreset(for bands: [Double]) -> String? {
        presets.first { preset in
            preset.bands.indices.allSatisfy { abs(preset.bands[$0] - (bands.indices.contains($0) ? bands[$0] : 0)) < 0.001 }
        }?.name
    }

    /// The dB a drag at `y` sets: clamped to the range and rounded to 0.1 like `Math.round(x * 10) / 10`
    /// (halves round up, as in JavaScript).
    static func draggedDB(forY y: Double, height: Double) -> Double {
        let clamped = max(minDB, min(maxDB, yToDb(y, height: height)))
        return (clamped * 10 + 0.5).rounded(.down) / 10
    }

    /// `31`, `500`, `1k`, `16k` (`formatFreqLabel`).
    static func frequencyLabel(_ frequency: Double) -> String {
        frequency < 1000 ? String(format: "%g", frequency) : String(format: "%gk", frequency / 1000)
    }

    /// One readout item: `31Hz+3.0dB` (the web renders the frequency in bold, then the signed value).
    static func readoutText(frequency: Double, db: Double) -> String {
        "\(frequencyLabel(frequency))Hz\(db > 0 ? "+" : "")\(String(format: "%.1f", db))dB"
    }

    /// Folds the old Bass / Mid / Treble knobs into the bands (`legacyBandsFromSimpleControls`).
    static func legacyBands(_ bands: [Double], bass: Double, mid: Double, treble: Double) -> [Double] {
        var result = bands
        guard result.count >= bandCount else { return result }
        result[0] += bass
        result[1] += bass
        result[2] += bass * 0.5
        result[3] += mid * 0.5
        result[4] += mid
        result[5] += mid
        result[6] += mid * 0.5
        result[7] += treble * 0.5
        result[8] += treble
        result[9] += treble
        return result
    }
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

    /// Reads the saved `equalizer` value; anything missing or malformed falls back to the default, and an
    /// old Bass / Mid / Treble-only save is folded into the bands once (`migrateLegacySimpleSettings`).
    init(saved: JSONValue?) {
        guard case .object(let object)? = saved else { return }
        func number(_ value: JSONValue?) -> Double? {
            if case .number(let number)? = value, number.isFinite { return number }
            return nil
        }
        if case .bool(let flag)? = object["active"] { active = flag }
        preamp = number(object["preamp"]) ?? 0
        bass = number(object["bass"]) ?? 0
        mid = number(object["mid"]) ?? 0
        treble = number(object["treble"]) ?? 0
        if case .array(let values)? = object["bands"] {
            bands = (0..<EqualiserMaths.bandCount).map { index in values.indices.contains(index) ? (number(values[index]) ?? 0) : 0 }
        }
        if bass != 0 || mid != 0 || treble != 0 {
            bands = EqualiserMaths.legacyBands(bands, bass: bass, mid: mid, treble: treble)
            bass = 0
            mid = 0
            treble = 0
        }
    }

    /// What `SaveSettings({"equalizer": …})` stores: the same six keys the web UI saves.
    var savedJSON: JSONValue {
        .object([
            "active": .bool(active), "preamp": .number(preamp), "bands": .array(bands.map { .number($0) }),
            "bass": .number(bass), "mid": .number(mid), "treble": .number(treble)
        ])
    }

    /// What `AudioSetEqualizer` gets (`applyCurrentSettings`): a flat zero setting when switched off.
    var backendPayload: EqualiserBackendPayload {
        guard active else {
            return EqualiserBackendPayload(active: false, preamp: 0, bands: [Double](repeating: 0, count: EqualiserMaths.bandCount))
        }
        let safeBands = (0..<EqualiserMaths.bandCount).map { index in
            bands.indices.contains(index) && bands[index].isFinite ? bands[index] : 0
        }
        return EqualiserBackendPayload(active: true, preamp: preamp.isFinite ? preamp : 0, bands: safeBands)
    }
}

/// The argument of Go's `AudioSetEqualizer`.
struct EqualiserBackendPayload: Codable, Equatable, Sendable {
    let active: Bool
    let preamp: Double
    let bands: [Double]
}
