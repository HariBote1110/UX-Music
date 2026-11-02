package playback

import (
	"math"
	api "ux-music-sidecar/api/generated/go"
)

// NormalisationGainDb returns the bounded gain for an analysed measurement.
// Callers only supply measurements when the queue's analysed policy permits it.
func NormalisationGainDb(processing *api.PlaybackProcessing, measured float64, ok bool) *float64 {
	if processing == nil || !processing.Normalisation || !ok || math.IsNaN(measured) || math.IsInf(measured, 0) {
		return nil
	}
	gain := math.Max(-24, math.Min(12, processing.TargetLufs-measured))
	return &gain
}
