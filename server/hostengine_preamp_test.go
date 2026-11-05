package server

import (
	"context"
	"encoding/json"
	"testing"
	api "ux-music-sidecar/api/generated/go"
)

type equaliserHostPlayer struct {
	testHostPlayer
	equaliser AudioEqualizerSettings
}

func (p *equaliserHostPlayer) SetEqualizer(active bool, preamp float64, bands []float64) {
	p.equaliser = AudioEqualizerSettings{Active: active, Preamp: preamp, Bands: append([]float64{}, bands...)}
}
func TestP4K2HostPreamp(t *testing.T) {
	p := &equaliserHostPlayer{}
	h := &hostEngine{player: p, ctx: context.Background()}
	var a api.DirectiveAction
	if err := json.Unmarshal([]byte(`{"kind":"setProcessing","processing":{"equaliser":{"enabled":true,"preampDb":-6,"bands":[{"frequencyHz":1000,"gainDb":2,"q":1}]},"normalisation":false,"liveCorrection":false,"targetLufs":-18}}`), &a); err != nil {
		t.Fatal(err)
	}
	if err := h.execute(api.PlaybackDirective{Action: a}); err != nil {
		t.Fatal(err)
	}
	processing, _ := a.AsSetProcessingDirectiveAction()
	raw, _ := json.Marshal(processing.Processing.Equaliser)
	var eq map[string]any
	_ = json.Unmarshal(raw, &eq)
	if eq["preampDb"] == nil || p.equaliser.Preamp != eq["preampDb"] || !p.equaliser.Active || len(p.equaliser.Bands) != len(processing.Processing.Equaliser.Bands) {
		t.Fatalf("equaliser=%+v contract=%s", p.equaliser, raw)
	}
}
