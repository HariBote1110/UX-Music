package playback

import (
	"context"
	"math"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/storage"
)

func TestNormalisationGainDb(t *testing.T) {
	p := api.PlaybackProcessing{Normalisation: true, TargetLufs: -14}
	for _, tc := range []struct{ measured, want float64 }{{-20, 6}, {-50, 12}, {20, -24}} {
		got := NormalisationGainDb(&p, tc.measured, true)
		if got == nil || *got != tc.want {
			t.Fatalf("gain=%v want=%v", got, tc.want)
		}
	}
	for _, measured := range []float64{math.NaN(), math.Inf(1)} {
		if NormalisationGainDb(&p, measured, true) != nil {
			t.Fatal("non-finite gain")
		}
	}
	if NormalisationGainDb(nil, -20, true) != nil || NormalisationGainDb(&p, -20, false) != nil {
		t.Fatal("unavailable gain")
	}
	p.Normalisation = false
	if NormalisationGainDb(&p, -20, true) != nil {
		t.Fatal("disabled gain")
	}
}

type measuredLoudness float64

func (m measuredLoudness) IntegratedLoudness(context.Context, api.TrackId) (float64, bool, error) {
	return float64(m), true, nil
}
func TestSetProcessingGainDb(t *testing.T) {
	f := setup(t)
	s := f.playing()
	f.c.options.Loudness = measuredLoudness(-20)
	snapshot := must(f.c.OfflineSnapshot(f.ctx, s.SessionId))
	snapshot.Queue.Policy.Analysed = true
	f.put(storage.PlaybackQueues, s.SessionId, snapshot.Queue)
	processing := api.PlaybackProcessing{Normalisation: true, TargetLufs: -14, Equaliser: api.Equaliser{Bands: []api.EqualiserBand{}}}
	must(f.c.SetPlaybackProcessing(f.ctx, f.call(), api.SetPlaybackProcessingRequest{Path: api.SetPlaybackProcessingPath{Id: s.SessionId}, Body: api.PlaybackProcessingSet{ExpectedRevision: f.get(s.SessionId).Revision, Processing: processing}}))
	found := false
	for _, d := range f.memoryPending(s.SessionId) {
		kind, _ := d.Action.Discriminator()
		if kind != "setProcessing" {
			continue
		}
		a := must(d.Action.AsSetProcessingDirectiveAction())
		found = true
		if a.GainDb == nil || *a.GainDb != 6 {
			t.Fatalf("directive gain=%v", a.GainDb)
		}
	}
	if !found {
		t.Fatal("missing processing directive")
	}
}
