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
	var wrapped func(int, [WaveformBandCount]float32)
	if emit != nil {
		wrapped = func(_ int, l [WaveformBandCount]float32) { emit(l) }
	}
	for start := 0; start < len(samples); start += batch {
		end := min(start+batch, len(samples))
		f.feed(samples[start:end], enabled, rate, gen, wrapped)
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
	f.feed(sine, true, 0, 1, func(int, [WaveformBandCount]float32) {
		t.Fatal("emit called with sampleRate 0")
	})
	f.feed(sine, true, -5, 1, func(int, [WaveformBandCount]float32) {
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

// scheduledCall is one callback handed to waveformAfterFunc by the test recorder.
type scheduledCall struct {
	delay time.Duration
	run   func()
}

// recordWaveformSchedules replaces waveformAfterFunc with a recorder that never
// fires on its own. The original is restored when the test ends.
func recordWaveformSchedules(t *testing.T) *[]scheduledCall {
	t.Helper()
	calls := &[]scheduledCall{}
	prev := waveformAfterFunc
	waveformAfterFunc = func(d time.Duration, f func()) {
		*calls = append(*calls, scheduledCall{delay: d, run: f})
	}
	t.Cleanup(func() { waveformAfterFunc = prev })
	return calls
}

// fixWaveformClock pins waveformNow to one instant so that scheduled delays are
// exactly the offsets within the batch. The original clock is restored at cleanup.
func fixWaveformClock(t *testing.T) {
	t.Helper()
	base := time.Unix(1_700_000_000, 0)
	prev := waveformNow
	waveformNow = func() time.Time { return base }
	t.Cleanup(func() { waveformNow = prev })
}

// feedPlayerInBatches feeds samples through Player.feedWaveform in batches of batch samples.
func feedPlayerInBatches(p *Player, samples []float64, batch int) {
	for start := 0; start < len(samples); start += batch {
		end := min(start+batch, len(samples))
		p.feedWaveform(samples[start:end])
	}
}

// expectedTickDelays lists, in emission order, the delay of every tick that a
// feed of n samples at rate in batches of batch samples should schedule: the
// offset of the tick boundary within its batch, converted to seconds.
func expectedTickDelays(n, rate, batch int) []time.Duration {
	tick := rate / 10
	var out []time.Duration
	for start := 0; start < n; start += batch {
		end := min(start+batch, n)
		for b := (start/tick + 1) * tick; b <= end; b += tick {
			offset := b - start
			out = append(out, time.Duration(float64(offset)/float64(rate)*float64(time.Second)))
		}
	}
	return out
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

func TestPlayerWaveformSchedulesEachTickAtItsOffset(t *testing.T) {
	fixWaveformClock(t)
	calls := recordWaveformSchedules(t)
	const rate, batch = 44100, 4096
	p := newTestFFTPlayer(t)
	p.waveformSampleRate.Store(rate)
	p.SetWaveformEnabled(true)
	p.SetOnWaveform(func([WaveformBandCount]float32) {})
	feedPlayerInBatches(p, generateSine(0.5, 1000, rate, rate), batch)

	want := expectedTickDelays(rate, rate, batch)
	if len(want) != 10 || len(*calls) != 10 {
		t.Fatalf("scheduled %d callbacks, want 10 (expected %d)", len(*calls), len(want))
	}
	maxDelay := time.Second * batch / rate
	for i, c := range *calls {
		if d := absDuration(c.delay - want[i]); d > time.Microsecond {
			t.Fatalf("tick %d: delay %v, want %v (diff %v)", i+1, c.delay, want[i], d)
		}
		if c.delay < 0 || c.delay > maxDelay+time.Microsecond {
			t.Fatalf("tick %d: delay %v outside [0, %v]", i+1, c.delay, maxDelay)
		}
	}
}

func TestPlayerWaveformOutputLatencyAddsToEveryDelay(t *testing.T) {
	fixWaveformClock(t)
	calls := recordWaveformSchedules(t)
	const rate, batch = 44100, 4096
	x := generateSine(0.5, 1000, rate, rate)

	run := func(latency time.Duration) []time.Duration {
		*calls = nil
		p := newTestFFTPlayer(t)
		p.waveformSampleRate.Store(rate)
		p.waveformOutputLatencyNs.Store(int64(latency))
		p.SetWaveformEnabled(true)
		p.SetOnWaveform(func([WaveformBandCount]float32) {})
		feedPlayerInBatches(p, x, batch)
		var out []time.Duration
		for _, c := range *calls {
			out = append(out, c.delay)
		}
		return out
	}
	base := run(0)
	shifted := run(30 * time.Millisecond)
	if len(base) != 10 || len(shifted) != len(base) {
		t.Fatalf("got %d and %d callbacks, want 10 each", len(base), len(shifted))
	}
	for i := range base {
		if shifted[i]-base[i] != 30*time.Millisecond {
			t.Fatalf("tick %d: latency shifted delay by %v, want 30ms", i+1, shifted[i]-base[i])
		}
	}
}

func TestPlayerWaveformDropsStaleScheduledCallbacks(t *testing.T) {
	fixWaveformClock(t)
	const rate = 44100
	// Each subtest starts with one scheduled tick: 8192 samples cover the first boundary at 4410.
	newScheduled := func(t *testing.T) (*Player, *[]scheduledCall, *int) {
		calls := recordWaveformSchedules(t)
		p := newTestFFTPlayer(t)
		p.waveformSampleRate.Store(rate)
		p.SetWaveformEnabled(true)
		hits := 0
		p.SetOnWaveform(func([WaveformBandCount]float32) { hits++ })
		p.feedWaveform(generateSine(0.5, 1000, rate, 8192))
		if len(*calls) != 1 {
			t.Fatalf("scheduled %d callbacks, want 1", len(*calls))
		}
		return p, calls, &hits
	}

	t.Run("generation bumped", func(t *testing.T) {
		p, calls, hits := newScheduled(t)
		p.waveformGeneration.Add(1)
		(*calls)[0].run()
		if *hits != 0 {
			t.Fatalf("stale callback delivered %d times after generation change", *hits)
		}
	})

	t.Run("disabled", func(t *testing.T) {
		p, calls, hits := newScheduled(t)
		p.SetWaveformEnabled(false)
		(*calls)[0].run()
		if *hits != 0 {
			t.Fatalf("callback delivered %d times after waveform disabled", *hits)
		}
	})
}

func TestPlayerWaveformScheduledCallbackDeliversComputedLevels(t *testing.T) {
	fixWaveformClock(t)
	calls := recordWaveformSchedules(t)
	const rate, batch = 44100, 4096
	x := generateSine(0.5, 1000, rate, rate)

	p := newTestFFTPlayer(t)
	p.waveformSampleRate.Store(rate)
	p.SetWaveformEnabled(true)
	var got [][WaveformBandCount]float32
	p.SetOnWaveform(func(l [WaveformBandCount]float32) { got = append(got, l) })
	feedPlayerInBatches(p, x, batch)

	// Reference levels from a bare analyser fed the same batches.
	ref := NewWaveformAnalyser(rate, DefaultWaveformConfig())
	var want [][WaveformBandCount]float32
	for start := 0; start < len(x); start += batch {
		end := min(start+batch, len(x))
		ref.PushWithOffsets(x[start:end], func(_ int, l [WaveformBandCount]float32) { want = append(want, l) })
	}

	if len(*calls) != len(want) || len(want) != 10 {
		t.Fatalf("scheduled %d callbacks, reference has %d, want 10", len(*calls), len(want))
	}
	for _, c := range *calls {
		c.run()
	}
	if len(got) != len(want) {
		t.Fatalf("delivered %d callbacks, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("tick %d: delivered %v, computed %v", i+1, got[i], want[i])
		}
	}
}

func TestClampWaveformLatency(t *testing.T) {
	cases := []struct{ in, want time.Duration }{
		{-5 * time.Millisecond, 0},
		{0, 0},
		{30 * time.Millisecond, 30 * time.Millisecond},
		{500 * time.Millisecond, 500 * time.Millisecond},
		{900 * time.Millisecond, 500 * time.Millisecond},
	}
	for _, c := range cases {
		if got := clampWaveformLatency(c.in); got != c.want {
			t.Fatalf("clampWaveformLatency(%v) = %v, want %v", c.in, got, c.want)
		}
	}
}
