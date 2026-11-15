package audio

import (
	"math"
	"testing"
	"time"
)

// newTestFFTPlayer creates a Player with the tap buffers initialised, without
// touching PortAudio hardware (matches the pattern used by other *_test.go
// files in this package that construct &Player{} directly).
func newTestFFTPlayer(t *testing.T) *Player {
	t.Helper()
	p := &Player{}
	p.initWaveformTap()
	return p
}

// generateSine builds a sine wave of the given amplitude and frequency,
// sampled at sampleRate, with the given number of samples.
func generateSine(amplitude, freq, sampleRate float64, n int) []float64 {
	out := make([]float64, n)
	for i := 0; i < n; i++ {
		out[i] = amplitude * math.Sin(2*math.Pi*freq*float64(i)/sampleRate)
	}
	return out
}

// feedInBatches pushes samples through the feeder in 512-sample batches, the
// size the fftProcessor goroutine typically receives.
func feedInBatches(f *waveformFeeder, samples []float64, enabled bool, rate int, gen uint64, emit func([WaveformBandCount]float32)) {
	const batch = 512
	for start := 0; start < len(samples); start += batch {
		end := min(start+batch, len(samples))
		f.feed(samples[start:end], enabled, rate, gen, emit)
	}
}

func TestWaveformFeeder_DisabledEmitsNothing(t *testing.T) {
	var f waveformFeeder
	sine := generateSine(0.5, 1000, 48000, 48000)
	emits := 0
	feedInBatches(&f, sine, false, 48000, 1, func([WaveformBandCount]float32) { emits++ })
	if emits != 0 {
		t.Fatalf("disabled feeder emitted %d times, want 0", emits)
	}
}

func TestWaveformFeeder_EnabledEmitsTenPerSecondWithBand3Dominant(t *testing.T) {
	var f waveformFeeder
	sine := generateSine(0.5, 1000, 48000, 48000)
	var levels [][WaveformBandCount]float32
	feedInBatches(&f, sine, true, 48000, 1, func(l [WaveformBandCount]float32) { levels = append(levels, l) })
	if len(levels) != 10 {
		t.Fatalf("got %d emits for 1 s, want 10", len(levels))
	}
	for i := 2; i < len(levels); i++ {
		l := levels[i]
		if l[3] <= 0.5 {
			t.Fatalf("emit %d: band 3 = %v, want > 0.5", i, l[3])
		}
		for j := range l {
			if j != 3 && l[j] >= l[3] {
				t.Fatalf("emit %d: band %d (%v) not below band 3 (%v)", i, j, l[j], l[3])
			}
		}
	}
}

func TestWaveformFeeder_GenerationChangeRestartsTickPhase(t *testing.T) {
	sine := generateSine(0.5, 1000, 48000, 6720) // 0.14 s
	countEmits := func(bump bool) int {
		var f waveformFeeder
		emits := 0
		cb := func([WaveformBandCount]float32) { emits++ }
		feedInBatches(&f, sine[:2400], true, 48000, 1, cb)
		gen := uint64(1)
		if bump {
			gen = 2
		}
		feedInBatches(&f, sine[2400:], true, 48000, gen, cb)
		return emits
	}
	if got := countEmits(true); got != 0 {
		t.Fatalf("after generation bump got %d emits, want 0", got)
	}
	if got := countEmits(false); got != 1 {
		t.Fatalf("without generation bump got %d emits, want 1", got)
	}
}

func TestWaveformFeeder_ReenableRestartsTickPhase(t *testing.T) {
	sine := generateSine(0.5, 1000, 48000, 6720)
	countEmits := func(disabledGap bool) int {
		var f waveformFeeder
		emits := 0
		cb := func([WaveformBandCount]float32) { emits++ }
		feedInBatches(&f, sine[:2400], true, 48000, 1, cb)
		if disabledGap {
			feedInBatches(&f, sine[2400:2400], false, 48000, 1, cb)
			feedInBatches(&f, generateSine(0.5, 1000, 48000, 2400), false, 48000, 1, cb)
		}
		feedInBatches(&f, sine[2400:], true, 48000, 1, cb)
		return emits
	}
	if got := countEmits(true); got != 0 {
		t.Fatalf("after disabled stretch got %d emits, want 0", got)
	}
	if got := countEmits(false); got != 1 {
		t.Fatalf("without disabled stretch got %d emits, want 1", got)
	}
}

func TestWaveformFeeder_SampleRateChangeRecreatesAnalyser(t *testing.T) {
	var f waveformFeeder
	emits := 0
	cb := func([WaveformBandCount]float32) { emits++ }
	feedInBatches(&f, generateSine(0.5, 1000, 48000, 2400), true, 48000, 1, cb)
	emits = 0
	feedInBatches(&f, generateSine(0.5, 1000, 44100, 8820), true, 44100, 1, cb) // 0.2 s
	if f.analyser == nil || f.analyser.SampleRate() != 44100 {
		t.Fatalf("analyser not recreated for 44100 Hz")
	}
	if emits != 2 {
		t.Fatalf("after rate change got %d emits for 0.2 s, want 2", emits)
	}
}

func TestWaveformFeeder_NonPositiveRateAndNilEmitAreSafe(t *testing.T) {
	var f waveformFeeder
	sine := generateSine(0.5, 1000, 48000, 4800)
	f.feed(sine, true, 0, 1, func([WaveformBandCount]float32) {
		t.Fatal("emit called with sampleRate 0")
	})
	f.feed(sine, true, -5, 1, func([WaveformBandCount]float32) {
		t.Fatal("emit called with negative sampleRate")
	})
	f.feed(sine, true, 48000, 1, nil)
}

func TestPlayer_WaveformCallbackFollowsEnabledFlag(t *testing.T) {
	// Enabled: the callback must be invoked from the fftProcessor path.
	p := newTestFFTPlayer(t)
	p.waveformSampleRate.Store(48000)
	got := make(chan [WaveformBandCount]float32, 64)
	p.SetOnWaveform(func(l [WaveformBandCount]float32) {
		select {
		case got <- l:
		default:
		}
	})
	p.SetWaveformEnabled(true)
	sendAll(p, generateSine(0.5, 1000, 48000, 48000))

	deadline := time.After(2 * time.Second)
	for n := 0; n < 10; n++ {
		select {
		case <-got:
		case <-deadline:
			t.Fatalf("received %d waveform emits, want 10 within 2 s", n)
		}
	}

	// Disabled: a second player that never enabled must not emit. The
	// processor exposes no completion signal, so this is a bounded negative
	// window rather than a synchronisation point.
	q := newTestFFTPlayer(t)
	q.waveformSampleRate.Store(48000)
	quiet := make(chan struct{}, 1)
	q.SetOnWaveform(func([WaveformBandCount]float32) {
		select {
		case quiet <- struct{}{}:
		default:
		}
	})
	sendAll(q, generateSine(0.5, 1000, 48000, 48000))
	select {
	case <-quiet:
		t.Fatal("callback invoked while waveform analysis is disabled")
	case <-time.After(300 * time.Millisecond):
	}
}

// sendAll delivers samples to the player's FFT channel in 512-sample batches.
func sendAll(p *Player, samples []float64) {
	const batch = 512
	for start := 0; start < len(samples); start += batch {
		end := min(start+batch, len(samples))
		chunk := make([]float64, end-start)
		copy(chunk, samples[start:end])
		p.fftChan <- chunk
	}
}
