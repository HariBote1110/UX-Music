package migration

import (
	"math"

	apitypes "ux-music-sidecar/api/generated/go"
)

// equaliserFrequencies are the contract's graphic bands, in Hz.
var equaliserFrequencies = [10]float64{31, 62, 125, 250, 500, 1000, 2000, 4000, 8000, 16000}

// LegacyEqualiser is the pre-contract `equalizer` value of the legacy settings.
// Bands hold either the ten graphic gains or the three simple-control gains
// (bass, mid, treble).
type LegacyEqualiser struct {
	Active bool
	Preamp float64
	Bands  []float64
}

// ContractEqualiser converts a legacy equaliser into the contract shape.
// The preamp is clamped to the contract range and non-finite values become 0.
// Three bands fold as in js/ui/equalizer/eq-maths.ts legacyBandsFromSimpleControls.
func ContractEqualiser(legacy LegacyEqualiser) apitypes.Equaliser {
	gains := make([]float64, len(equaliserFrequencies))
	if len(legacy.Bands) == 3 {
		bass, mid, treble := safeGain(legacy.Bands[0]), safeGain(legacy.Bands[1]), safeGain(legacy.Bands[2])
		gains = []float64{bass, bass, bass * .5, mid * .5, mid, mid, mid * .5, treble * .5, treble, treble}
	} else {
		for i := range gains {
			if i < len(legacy.Bands) {
				gains[i] = safeGain(legacy.Bands[i])
			}
		}
	}
	bands := make([]apitypes.EqualiserBand, len(equaliserFrequencies))
	for i := range bands {
		bands[i] = apitypes.EqualiserBand{FrequencyHz: equaliserFrequencies[i], GainDb: gains[i], Q: 1}
	}
	preamp := legacy.Preamp
	if !isFinite(preamp) {
		preamp = 0
	}
	preamp = math.Max(-24, math.Min(24, preamp))
	return apitypes.Equaliser{Enabled: legacy.Active, PreampDb: preamp, Bands: bands}
}

func isFinite(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }

func safeGain(value float64) float64 {
	if isFinite(value) {
		return value
	}
	return 0
}
