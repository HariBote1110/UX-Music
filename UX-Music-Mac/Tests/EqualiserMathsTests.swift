import Foundation
import Testing
@testable import UX_Music

/// Mirrors `eq-maths.test.ts` (the numbers must match the web UI) plus the persistence rules of `equalizer.ts`.
struct EqualiserMathsTests {
    private let width = 400.0
    private let height = 200.0

    @Test func frequencyAxisIsLogarithmicFromTwentyToTwentyThousand() {
        #expect(abs(EqualiserMaths.freqToX(20, width: width)) < 1e-5)
        #expect(abs(EqualiserMaths.freqToX(20_000, width: width) - width) < 1e-5)
        for frequency in EqualiserMaths.bandFrequencies {
            let x = EqualiserMaths.freqToX(frequency, width: width)
            #expect(abs(EqualiserMaths.xToFreq(x, width: width) - frequency) < 1e-3)
        }
        #expect(EqualiserMaths.bandFrequencies == [31, 62, 125, 250, 500, 1000, 2000, 4000, 8000, 16000])
    }

    @Test func decibelAxisRunsFromPlusTwelveAtTheTopToMinusTwelveAtTheBottom() {
        #expect(abs(EqualiserMaths.dbToY(12, height: height)) < 1e-5)
        #expect(abs(EqualiserMaths.dbToY(-12, height: height) - height) < 1e-5)
        #expect(abs(EqualiserMaths.dbToY(0, height: height) - height / 2) < 1e-5)
        for db in [-12.0, -6, 0, 3, 12] {
            #expect(abs(EqualiserMaths.yToDb(EqualiserMaths.dbToY(db, height: height), height: height) - db) < 1e-5)
        }
        #expect(abs(EqualiserMaths.xToFreq(10, width: 0) - 20) < 1e-9) // a zero-width canvas maps to the minimum
        #expect(EqualiserMaths.yToDb(10, height: 0) == 12)
    }

    @Test func nearestBandFindsThePointWithinTheHitRadius() {
        let bands = [Double](repeating: 0, count: 10)
        let x = EqualiserMaths.freqToX(EqualiserMaths.bandFrequencies[3], width: width)
        let y = EqualiserMaths.dbToY(0, height: height)
        #expect(EqualiserMaths.nearestBandIndex(x: x, y: y, width: width, height: height, bands: bands) == 3)
        #expect(EqualiserMaths.nearestBandIndex(x: x + 9, y: y, width: width, height: height, bands: bands) == 3)
        #expect(EqualiserMaths.nearestBandIndex(x: -1000, y: -1000, width: width, height: height, bands: bands) == nil)
        #expect(EqualiserMaths.nearestBandIndex(x: x + 11, y: y + 11, width: width, height: height, bands: bands) == nil)
    }

    @Test func presetsAreTheWebOnesInTheWebOrder() {
        #expect(EqualiserMaths.presets.map(\.name) == ["Flat", "Electronic", "Rock", "Pop", "Jazz", "Classical", "Vocal"])
        #expect(EqualiserMaths.presetBands(named: "Flat") == [0, 0, 0, 0, 0, 0, 0, 0, 0, 0])
        #expect(EqualiserMaths.presetBands(named: "Rock") == [5, 3, 1, -2, -1, 1, 3, 4, 5, 6])
        #expect(EqualiserMaths.presetBands(named: "Vocal") == [-2, -1, 0, 3, 4, 2, 1, 0, -1, -2])
        #expect(EqualiserMaths.presetBands(named: "NotARealPreset") == nil)
        #expect(EqualiserMaths.presets.allSatisfy { $0.bands.count == 10 })
    }

    @Test func aBandSetMatchingAPresetSelectsItAndOtherwiseItIsCustom() {
        #expect(EqualiserMaths.matchedPreset(for: [Double](repeating: 0, count: 10)) == "Flat")
        #expect(EqualiserMaths.matchedPreset(for: [5, 3, 1, -2, -1, 1, 3, 4, 5, 6]) == "Rock")
        #expect(EqualiserMaths.matchedPreset(for: [5.0004, 3, 1, -2, -1, 1, 3, 4, 5, 6]) == "Rock") // tolerance 0.001
        #expect(EqualiserMaths.matchedPreset(for: [5.1, 3, 1, -2, -1, 1, 3, 4, 5, 6]) == nil)
    }

    @Test func draggingClampsToTheRangeAndRoundsToATenthLikeMathRound() {
        #expect(EqualiserMaths.draggedDB(forY: -50, height: height) == 12)
        #expect(EqualiserMaths.draggedDB(forY: 500, height: height) == -12)
        #expect(EqualiserMaths.draggedDB(forY: 100, height: height) == 0)
        // 1px of a 200px canvas is 0.12 dB: 12 - 0.12 = 11.88 -> 11.9
        #expect(EqualiserMaths.draggedDB(forY: 1, height: height) == 11.9)
        // y = 120 -> -2.4 exactly; y = 121 -> -2.52 -> -2.5
        #expect(EqualiserMaths.draggedDB(forY: 121, height: height) == -2.5)
    }

    @Test func labelsAndReadoutMatchTheWeb() {
        #expect(EqualiserMaths.frequencyLabel(31) == "31")
        #expect(EqualiserMaths.frequencyLabel(500) == "500")
        #expect(EqualiserMaths.frequencyLabel(1000) == "1k")
        #expect(EqualiserMaths.frequencyLabel(16000) == "16k")
        #expect(EqualiserMaths.readoutText(frequency: 31, db: 3) == "31Hz+3.0dB")
        #expect(EqualiserMaths.readoutText(frequency: 1000, db: -2.5) == "1kHz-2.5dB")
        #expect(EqualiserMaths.readoutText(frequency: 8000, db: 0) == "8kHz0.0dB")
    }

    @Test func legacyBassMidTrebleFoldsIntoTheBandsWithTheHistoricWeights() {
        let zero = [Double](repeating: 0, count: 10)
        #expect(EqualiserMaths.legacyBands(zero, bass: 4, mid: 2, treble: 1) == [4, 4, 2, 1, 2, 2, 1, 0.5, 1, 1])
        #expect(EqualiserMaths.legacyBands([1, 2, 3, 4, 5, 6, 7, 8, 9, 10], bass: 0, mid: 0, treble: 0) == [1, 2, 3, 4, 5, 6, 7, 8, 9, 10])
    }
}

struct EqualiserSettingsTests {
    @Test func theDefaultIsOffAndFlat() {
        let settings = EqualiserSettings.default
        #expect(settings.active == false)
        #expect(settings.preamp == 0)
        #expect(settings.bands == [Double](repeating: 0, count: 10))
    }

    @Test func savedJSONHasTheSixKeysTheWebSaves() {
        var settings = EqualiserSettings()
        settings.active = true
        settings.preamp = 1.5
        settings.bands = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10]
        let expected: JSONValue = .object([
            "active": .bool(true), "preamp": .number(1.5),
            "bands": .array((1...10).map { .number(Double($0)) }),
            "bass": .number(0), "mid": .number(0), "treble": .number(0)
        ])
        #expect(settings.savedJSON == expected)
    }

    @Test func loadingASavedValueRoundTrips() {
        var settings = EqualiserSettings()
        settings.active = true
        settings.bands = [5, 3, 1, -2, -1, 1, 3, 4, 5, 6]
        #expect(EqualiserSettings(saved: settings.savedJSON) == settings)
    }

    @Test func missingOrBrokenSavedValuesFallBackToTheDefault() {
        #expect(EqualiserSettings(saved: nil) == .default)
        #expect(EqualiserSettings(saved: .null) == .default)
        #expect(EqualiserSettings(saved: .string("x")) == .default)
        let partial: JSONValue = .object(["active": .bool(true), "bands": .array([.number(2), .string("x")])])
        let loaded = EqualiserSettings(saved: partial)
        #expect(loaded.active == true)
        #expect(loaded.bands == [2, 0, 0, 0, 0, 0, 0, 0, 0, 0]) // padded to ten, non-numbers become 0
    }

    @Test func legacySimpleControlsAreFoldedIntoTheBandsOnce() {
        let legacy: JSONValue = .object([
            "active": .bool(true), "preamp": .number(0),
            "bands": .array([Double](repeating: 0, count: 10).map { .number($0) }),
            "bass": .number(4), "mid": .number(2), "treble": .number(1)
        ])
        let loaded = EqualiserSettings(saved: legacy)
        #expect(loaded.bands == [4, 4, 2, 1, 2, 2, 1, 0.5, 1, 1])
        #expect(loaded.bass == 0 && loaded.mid == 0 && loaded.treble == 0)
    }

    @Test func theBackendGetsTheBandsWhenActiveAndAFlatZeroSettingWhenNot() {
        var settings = EqualiserSettings()
        settings.preamp = 2
        settings.bands = [5, 3, 1, -2, -1, 1, 3, 4, 5, 6]
        settings.active = true
        #expect(settings.backendPayload == EqualiserBackendPayload(active: true, preamp: 2, bands: [5, 3, 1, -2, -1, 1, 3, 4, 5, 6]))
        settings.active = false
        #expect(settings.backendPayload == EqualiserBackendPayload(active: false, preamp: 0, bands: [Double](repeating: 0, count: 10)))
    }
}
