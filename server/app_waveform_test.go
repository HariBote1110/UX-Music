package server

import (
	"testing"

	"ux-music-sidecar/pkg/audio"
)

func TestHandleWaveformLevels_EmitsOneEventWithSixLevels(t *testing.T) {
	app, emitted := newQueueTestApp(t)
	in := [audio.WaveformBandCount]float32{0.1, 0.2, 0.3, 0.4, 0.5, 0.6}

	app.handleWaveformLevels(in)

	if len(*emitted) != 1 {
		t.Fatalf("emitted %d events, want 1", len(*emitted))
	}
	if name := (*emitted)[0].name; name != "audio:waveform" {
		t.Fatalf("event name = %q, want %q", name, "audio:waveform")
	}
	payload, ok := (*emitted)[0].data.([]float32)
	if !ok {
		t.Fatalf("payload type = %T, want []float32", (*emitted)[0].data)
	}
	if len(payload) != audio.WaveformBandCount {
		t.Fatalf("payload length = %d, want %d", len(payload), audio.WaveformBandCount)
	}
	for i := range in {
		if payload[i] != in[i] {
			t.Fatalf("payload[%d] = %v, want %v", i, payload[i], in[i])
		}
	}
}

func TestAudioSetWaveformEnabled_NilPlayerDoesNotPanic(t *testing.T) {
	a := &App{}
	a.AudioSetWaveformEnabled(true)
	a.AudioSetWaveformEnabled(false)
}

func TestAudioSetWaveformEnabled_TogglesPlayer(t *testing.T) {
	p := &audio.Player{}
	a := &App{audioPlayer: p}

	a.AudioSetWaveformEnabled(true)
	if !p.WaveformEnabled() {
		t.Fatal("WaveformEnabled() = false after AudioSetWaveformEnabled(true)")
	}
	a.AudioSetWaveformEnabled(false)
	if p.WaveformEnabled() {
		t.Fatal("WaveformEnabled() = true after AudioSetWaveformEnabled(false)")
	}
}
