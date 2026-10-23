package server

import (
	"math"
	"testing"
)

func TestEmbedPlaybackGainParity(t *testing.T) {
	// Expected values obtained by executing the renderer function with Node.
	for _, tt := range []struct {
		effective, target float64
		available         bool
		want              float64
	}{
		{-7.31, -18, true, 0.6309573444801932}, {-23, -18, true, 1.7782794100389228},
		{0, -18, false, 1}, {math.NaN(), -18, true, 1}, {-13, math.NaN(), true, 0.6309573444801932},
		{-120, -18, true, 64}, {math.Inf(1), -18, true, 1}, {-13, math.Inf(-1), true, 0.6309573444801932},
	} {
		got := resolveEmbedPlaybackGain(YouTubeEmbedLoudness{Available: tt.available, EffectiveLoudnessLufs: tt.effective}, tt.target)
		if math.Abs(got-tt.want) > 1e-12 {
			t.Errorf("gain = %v, want %v", got, tt.want)
		}
	}
}
