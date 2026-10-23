package server

import "math"

// resolveEmbedPlaybackGain mirrors the renderer's estimate after YouTube's attenuation.
func resolveEmbedPlaybackGain(loudness YouTubeEmbedLoudness, target float64) float64 {
	if !loudness.Available || math.IsNaN(loudness.EffectiveLoudnessLufs) || math.IsInf(loudness.EffectiveLoudnessLufs, 0) {
		return 1
	}
	if math.IsNaN(target) || math.IsInf(target, 0) {
		target = defaultTargetLoudness
	}
	return math.Min(64, math.Pow(10, (target-math.Min(loudness.EffectiveLoudnessLufs, -14))/20))
}
