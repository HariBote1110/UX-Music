package audio

import (
	"time"

	"github.com/gordonklaus/portaudio"
)

// waveformAfterFunc runs f after d. Tests replace it to record the schedule.
var waveformAfterFunc = func(d time.Duration, f func()) { time.AfterFunc(d, f) }

// waveformNow is the clock that anchors scheduled waveform callbacks. Tests pin it.
var waveformNow = time.Now

// waveformFeeder owns the WaveformAnalyser lifecycle for a Player. It is driven
// only from the fftProcessor goroutine and must not be shared.
type waveformFeeder struct {
	analyser       *WaveformAnalyser
	lastGeneration uint64
	wasEnabled     bool
}

// feed pushes one batch of left-channel samples. enabled, sampleRate and
// generation are the values loaded from the Player's atomics for this batch;
// emit may be nil. emit receives the offset of each tick within the batch (see
// WaveformAnalyser.PushWithOffsets). The batch is not retained.
func (f *waveformFeeder) feed(samples []float64, enabled bool, sampleRate int, generation uint64, emit func(offset int, levels [WaveformBandCount]float32)) {
	if !enabled {
		f.wasEnabled = false
		return
	}
	if sampleRate <= 0 {
		f.wasEnabled = false
		return
	}
	if f.analyser == nil || f.analyser.SampleRate() != sampleRate {
		f.analyser = NewWaveformAnalyser(sampleRate, DefaultWaveformConfig())
	}
	if !f.wasEnabled || generation != f.lastGeneration {
		f.analyser.Reset()
	}
	f.lastGeneration = generation
	f.wasEnabled = true
	f.analyser.PushWithOffsets(samples, emit)
}

// maxWaveformOutputLatency bounds the latency used to shift waveform callbacks.
const maxWaveformOutputLatency = 500 * time.Millisecond

// clampWaveformLatency limits a reported output latency to [0, maxWaveformOutputLatency].
func clampWaveformLatency(d time.Duration) time.Duration {
	if d < 0 {
		return 0
	}
	if d > maxWaveformOutputLatency {
		return maxWaveformOutputLatency
	}
	return d
}

// storeWaveformOutputLatency records the output latency of a freshly opened
// playback stream for waveform scheduling. Called once per stream open, never
// from the audio or FFT paths.
func (p *Player) storeWaveformOutputLatency(stream *portaudio.Stream) {
	var latency time.Duration
	if info := stream.Info(); info != nil {
		latency = info.OutputLatency
	}
	p.waveformOutputLatencyNs.Store(int64(clampWaveformLatency(latency)))
}

// SetWaveformEnabled switches waveform analysis on or off. Safe from any goroutine.
func (p *Player) SetWaveformEnabled(enabled bool) {
	p.waveformEnabled.Store(enabled)
}

// WaveformEnabled reports whether waveform analysis is switched on.
func (p *Player) WaveformEnabled() bool {
	return p.waveformEnabled.Load()
}

// SetOnWaveform registers the callback that receives six bar levels (0..1)
// about ten times per second of played audio while analysis is enabled. A nil
// callback clears it. The callback runs on a timer goroutine and must not
// block. Go does NOT emit zero levels on pause or stop; the frontend resets its
// bars itself.
func (p *Player) SetOnWaveform(cb func(levels [WaveformBandCount]float32)) {
	if cb == nil {
		p.waveformCallback.Store(nil)
		return
	}
	p.waveformCallback.Store(&cb)
}

// feedWaveform is called from fftProcessor with each left-channel batch before
// the batch is returned to the pool. Each tick is delivered at the moment its
// sample is expected to be heard: the batch's receipt time plus the tick's offset
// within the batch plus the stream's output latency.
func (p *Player) feedWaveform(input []float64) {
	enabled := p.waveformEnabled.Load()
	rate := int(p.waveformSampleRate.Load())
	gen := p.waveformGeneration.Load()

	// The clock and latency are read only when a callback can be delivered, so a
	// disabled player never touches the scheduling hooks.
	var emit func(offset int, levels [WaveformBandCount]float32)
	if enabled && p.waveformCallback.Load() != nil {
		batchStart := waveformNow()
		latency := time.Duration(p.waveformOutputLatencyNs.Load())
		emit = func(offset int, levels [WaveformBandCount]float32) {
			p.scheduleWaveform(batchStart, rate, latency, gen, offset, levels)
		}
	}
	p.waveform.feed(input, enabled, rate, gen, emit)
}

// scheduleWaveform delivers levels at batchStart + offset/rate + latency. The
// callback always runs on a timer goroutine (see SetOnWaveform), even when the
// tick is already due: this function runs on the fftProcessor goroutine, and a
// slow callback must not stall it. A delivery is dropped if the waveform
// generation has changed or analysis has been disabled before it fires.
func (p *Player) scheduleWaveform(batchStart time.Time, rate int, latency time.Duration, gen uint64, offset int, levels [WaveformBandCount]float32) {
	due := batchStart.Add(time.Duration(float64(offset)/float64(rate)*float64(time.Second)) + latency)
	deliver := func() {
		if !p.waveformEnabled.Load() || p.waveformGeneration.Load() != gen {
			return
		}
		if cb := p.waveformCallback.Load(); cb != nil {
			(*cb)(levels)
		}
	}
	delay := due.Sub(waveformNow())
	if delay < 0 {
		delay = 0
	}
	waveformAfterFunc(delay, deliver)
}
