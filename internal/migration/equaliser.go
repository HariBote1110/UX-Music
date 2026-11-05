package migration

import (
	"math"

	apitypes "ux-music-sidecar/api/generated/go"
)

// equaliserFrequencies are the contract's graphic bands, in Hz.
var equaliserFrequencies = [10]float64{31, 62, 125, 250, 500, 1000, 2000, 4000, 8000, 16000}

// LegacyEqualiser is the pre-contract `equalizer` value of the legacy settings.
// Bands are the ten graphic gains; Bass, Mid and Treble are the simple-control knobs
// that js/ui/equalizer.ts folds into the bands once.
type LegacyEqualiser struct {
	Active bool
	Preamp float64
	Bands  []float64
	Bass   float64
	Mid    float64
	Treble float64
}

// ContractEqualiser converts a legacy equaliser into the contract shape.
// Missing or short bands start from zeros; non-finite values become 0.
// When any simple control is non-zero it is folded into the bands with the same weights as
// js/ui/equalizer/eq-maths.ts legacyBandsFromSimpleControls. The preamp is clamped to the contract range.
func ContractEqualiser(legacy LegacyEqualiser) apitypes.Equaliser {
	gains := make([]float64, len(equaliserFrequencies))
	for i := range gains {
		if i < len(legacy.Bands) {
			gains[i] = safeGain(legacy.Bands[i])
		}
	}
	bass, mid, treble := safeGain(legacy.Bass), safeGain(legacy.Mid), safeGain(legacy.Treble)
	if bass != 0 || mid != 0 || treble != 0 {
		gains = foldSimpleControls(gains, bass, mid, treble)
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

// foldSimpleControls adds the bass, mid and treble weights to the bands, as legacyBandsFromSimpleControls does.
func foldSimpleControls(bands []float64, bass, mid, treble float64) []float64 {
	result := append([]float64(nil), bands...)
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

func isFinite(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }

func safeGain(value float64) float64 {
	if isFinite(value) {
		return value
	}
	return 0
}
