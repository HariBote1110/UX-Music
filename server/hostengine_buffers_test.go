package server

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/nativebridge"
	"ux-music-sidecar/internal/storage"
)

type spectrumHostPlayer struct {
	*testHostPlayer
	bins []uint8
	rms  float64
}

func (p *spectrumHostPlayer) GetFrequencyData() []uint8 { return append([]uint8(nil), p.bins...) }
func (p *spectrumHostPlayer) OutputRMS() float64        { return p.rms }

func TestHostEnginePublishesNativeBuffers(t *testing.T) {
	p := &spectrumHostPlayer{testHostPlayer: &testHostPlayer{}, bins: []uint8{0, 47, 128, 255}, rms: 0.37}
	ticks := make(chan time.Time)
	now := time.Now()
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t), HostPlayer: p, hostTicks: ticks, Clock: func() time.Time { return now }})
	clock, fft := r.NativePlaybackBuffers()
	if clock == nil || fft == nil {
		t.Fatal("attached host has no native buffers")
	}
	initial := clock.Read()
	if initial.Sequence == 0 || initial.Sequence%2 != 0 {
		t.Fatalf("attachment sequence=%d", initial.Sequence)
	}
	seedHostTracks(t, r)
	id := hostSession(t, r, r.hostDeviceID)
	hostCommand(t, r, id, "play", "native-play", nil)
	waitHost(t, func() bool { return clock.Read().Rate == 1 })
	waitHost(t, func() bool { s := playbackSession(t, r, id); return s.AckedDirectiveWatermark == s.DirectiveWatermark })
	p.mu.Lock()
	p.snapshot.Position = 26.75
	p.snapshot.Generation++
	expected := p.snapshot
	p.mu.Unlock()
	before := clock.Read().Sequence
	ticks <- now
	waitHost(t, func() bool { return clock.Read().Sequence > before })
	got := clock.Read()
	if got.Position != expected.Position || got.Duration != expected.Duration || got.Generation != expected.Generation || got.Observed != now.UnixNano() {
		t.Fatalf("clock=%+v snapshot=%+v observed=%d", got, expected, now.UnixNano())
	}
	waitHost(t, func() bool {
		generation, _, _, _ := fft.Read(nil)
		return generation == expected.Generation
	})
	values := make([]float32, len(p.bins))
	generation, n, rms, code := fft.Read(values)
	want := make([]float32, len(p.bins))
	for i, bin := range p.bins {
		want[i] = float32(bin) / 255
	}
	if generation != expected.Generation || n != len(want) || rms != p.OutputRMS() || code != nativebridge.OK || !reflect.DeepEqual(values, want) {
		t.Fatalf("FFT generation=%d n=%d rms=%v code=%d values=%v want=%v", generation, n, rms, code, values, want)
	}
	waitHost(t, func() bool {
		snap, err := r.repo.Snapshot(context.Background())
		if err != nil {
			return false
		}
		defer snap.Close()
		raw, _ := snap.Get(storage.PlaybackRuntime, id)
		var state api.PlaybackRuntimeRecord
		_ = json.Unmarshal(raw, &state)
		return state.PositionObservedAt != nil && state.PositionSeconds == expected.Position
	})
	hostCommand(t, r, id, "pause", "native-pause", nil)
	waitHost(t, func() bool { return p.Snapshot().Paused && clock.Read().Rate == 0 })
	before = clock.Read().Sequence
	ticks <- now
	waitHost(t, func() bool { return clock.Read().Sequence > before })
	r.Close()
	if clock.Read().Rate != 0 {
		t.Fatal("closed host clock is still running")
	}
}

func TestNativeBuffersWithoutHost(t *testing.T) {
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t)})
	clock, fft := r.NativePlaybackBuffers()
	if clock != nil || fft != nil {
		t.Fatal("runtime without host published buffers")
	}
}
