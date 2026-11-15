package server

import (
	"sync"
	"testing"
	"time"

	"ux-music-sidecar/internal/nativebridge"
	"ux-music-sidecar/pkg/audio"
)

// waveformHostPlayer is a host player with both a legacy spectrum and the
// waveform analyser hooks. Callback state is guarded separately from testHostPlayer.mu.
type waveformHostPlayer struct {
	*spectrumHostPlayer
	wmu     sync.Mutex
	onWave  func([audio.WaveformBandCount]float32)
	enabled bool
}

func (p *waveformHostPlayer) SetOnWaveform(cb func([audio.WaveformBandCount]float32)) {
	p.wmu.Lock()
	defer p.wmu.Unlock()
	p.onWave = cb
}

func (p *waveformHostPlayer) SetWaveformEnabled(on bool) {
	p.wmu.Lock()
	defer p.wmu.Unlock()
	p.enabled = on
}

func (p *waveformHostPlayer) waveState() (func([audio.WaveformBandCount]float32), bool) {
	p.wmu.Lock()
	defer p.wmu.Unlock()
	return p.onWave, p.enabled
}

func newWaveformHostPlayer() *waveformHostPlayer {
	return &waveformHostPlayer{spectrumHostPlayer: &spectrumHostPlayer{testHostPlayer: &testHostPlayer{}, bins: []uint8{0, 47, 128, 255}, rms: 0.37}}
}

func setHostSnapshot(p *testHostPlayer, s audio.PlaybackSnapshot) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.snapshot = s
}

// registeredCallback returns the waveform callback the engine registered, failing the test if none.
func registeredCallback(t *testing.T, p *waveformHostPlayer) func([audio.WaveformBandCount]float32) {
	t.Helper()
	cb, _ := p.waveState()
	if cb == nil {
		t.Fatal("no waveform callback registered")
	}
	return cb
}

var waveformSixLevels = [audio.WaveformBandCount]float32{0.11, 0.22, 0.33, 0.44, 0.55, 0.66}

func TestHostEngineRegistersWaveformCallbackAndEnablesIt(t *testing.T) {
	p := newWaveformHostPlayer()
	ticks := make(chan time.Time)
	now := time.Now()
	runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t), HostPlayer: p, hostTicks: ticks, Clock: func() time.Time { return now }})
	cb, on := p.waveState()
	if cb == nil {
		t.Fatal("engine did not register a waveform callback")
	}
	if !on {
		t.Fatal("engine did not enable waveform analysis")
	}
}

func TestHostEngineWaveformCallbackReplacesLegacyBins(t *testing.T) {
	p := newWaveformHostPlayer()
	ticks := make(chan time.Time)
	now := time.Now()
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t), HostPlayer: p, hostTicks: ticks, Clock: func() time.Time { return now }})
	_, fft := r.NativePlaybackBuffers()
	cb := registeredCallback(t, p)
	cb(waveformSixLevels)
	values := make([]float32, audio.WaveformBandCount)
	_, n, _, code := fft.Read(values)
	if n != audio.WaveformBandCount || !fftValuesEqual(values, waveformSixLevels[:]) {
		t.Fatalf("after callback n=%d values=%v, want %v", n, values, waveformSixLevels)
	}
	if code != nativebridge.OK {
		t.Fatalf("read code=%d, want OK", code)
	}
}

func TestHostEngineTickWhilePlayingKeepsWaveformLevels(t *testing.T) {
	p := newWaveformHostPlayer()
	ticks := make(chan time.Time)
	now := time.Now()
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t), HostPlayer: p, hostTicks: ticks, Clock: func() time.Time { return now }})
	_, fft := r.NativePlaybackBuffers()
	cb := registeredCallback(t, p)
	cb(waveformSixLevels)
	setHostSnapshot(p.testHostPlayer, audio.PlaybackSnapshot{Playing: true, Duration: 180, Generation: 7})
	ticks <- now
	waitHost(t, func() bool { g, _, _, _ := fft.Read(nil); return g == 7 })
	values := make([]float32, audio.WaveformBandCount)
	_, n, _, _ := fft.Read(values)
	if n != audio.WaveformBandCount || !fftValuesEqual(values, waveformSixLevels[:]) {
		t.Fatalf("while playing n=%d values=%v, want %v", n, values, waveformSixLevels)
	}
}

func TestHostEngineTickWhilePausedOrStoppedPublishesSilence(t *testing.T) {
	cases := []struct {
		name string
		snap audio.PlaybackSnapshot
		gen  uint64
	}{
		{"paused", audio.PlaybackSnapshot{Playing: true, Paused: true, Duration: 180, Generation: 8}, 8},
		{"stopped", audio.PlaybackSnapshot{Generation: 9}, 9},
	}
	p := newWaveformHostPlayer()
	ticks := make(chan time.Time)
	now := time.Now()
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t), HostPlayer: p, hostTicks: ticks, Clock: func() time.Time { return now }})
	_, fft := r.NativePlaybackBuffers()
	cb := registeredCallback(t, p)
	cb(waveformSixLevels)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			setHostSnapshot(p.testHostPlayer, c.snap)
			ticks <- now
			waitHost(t, func() bool { g, _, _, _ := fft.Read(nil); return g == c.gen })
			values := make([]float32, audio.WaveformBandCount)
			_, n, _, _ := fft.Read(values)
			if n != audio.WaveformBandCount || !fftValuesEqual(values, make([]float32, audio.WaveformBandCount)) {
				t.Fatalf("%s: n=%d values=%v, want six zeros", c.name, n, values)
			}
		})
	}
}

func TestHostEngineWithoutWaveformSourceKeepsLegacyBins(t *testing.T) {
	p := &spectrumHostPlayer{testHostPlayer: &testHostPlayer{}, bins: []uint8{0, 47, 128, 255}, rms: 0.37}
	ticks := make(chan time.Time)
	now := time.Now()
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t), HostPlayer: p, hostTicks: ticks, Clock: func() time.Time { return now }})
	_, fft := r.NativePlaybackBuffers()
	setHostSnapshot(p.testHostPlayer, audio.PlaybackSnapshot{Playing: true, Duration: 180, Generation: 4})
	ticks <- now
	waitHost(t, func() bool { g, _, _, _ := fft.Read(nil); return g == 4 })
	want := make([]float32, len(p.bins))
	for i, bin := range p.bins {
		want[i] = float32(bin) / 255
	}
	values := make([]float32, len(p.bins))
	_, n, rms, _ := fft.Read(values)
	if n != len(want) || rms != p.OutputRMS() || !fftValuesEqual(values, want) {
		t.Fatalf("legacy n=%d rms=%v values=%v, want %v", n, rms, values, want)
	}
}

func TestHostEngineShutdownClearsWaveformCallback(t *testing.T) {
	p := newWaveformHostPlayer()
	ticks := make(chan time.Time)
	now := time.Now()
	r := runtimeFor(t, APIRuntimeOptions{DataDir: runtimeData(t), HostPlayer: p, hostTicks: ticks, Clock: func() time.Time { return now }})
	if cb, on := p.waveState(); cb == nil || !on {
		t.Fatalf("before shutdown cb nil=%v enabled=%v, want registered and enabled", cb == nil, on)
	}
	r.host.close()
	if cb, on := p.waveState(); cb != nil || on {
		t.Fatalf("after shutdown cb nil=%v enabled=%v, want cleared and disabled", cb == nil, on)
	}
}

// fftValuesEqual compares two value slices exactly.
func fftValuesEqual(got, want []float32) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}
