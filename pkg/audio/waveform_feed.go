package audio

// waveformFeeder owns the WaveformAnalyser lifecycle for a Player. It is driven
// only from the fftProcessor goroutine and must not be shared.
type waveformFeeder struct {
	analyser       *WaveformAnalyser
	lastGeneration uint64
	wasEnabled     bool
}

// feed pushes one batch of left-channel samples. enabled, sampleRate and
// generation are the values loaded from the Player's atomics for this batch;
// emit may be nil. The batch is not retained.
func (f *waveformFeeder) feed(samples []float64, enabled bool, sampleRate int, generation uint64, emit func([WaveformBandCount]float32)) {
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
	f.analyser.Push(samples, emit)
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
// callback clears it. The callback runs on the FFT goroutine and must not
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
// the batch is returned to the pool.
func (p *Player) feedWaveform(input []float64) {
	var emit func([WaveformBandCount]float32)
	if cb := p.waveformCallback.Load(); cb != nil {
		emit = *cb
	}
	p.waveform.feed(input, p.waveformEnabled.Load(), int(p.waveformSampleRate.Load()), p.waveformGeneration.Load(), emit)
}
