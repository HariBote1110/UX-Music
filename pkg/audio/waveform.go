package audio

import (
	"fmt"
	"math"
)

// WaveformBandCount is the number of bars in the Dynamic Island style waveform.
const WaveformBandCount = 6

// waveformKaiserBeta is the Kaiser window shape used for the resampling kernel.
// It matches scipy.signal.resample_poly's default filter design.
const waveformKaiserBeta = 5.0

// WaveformConfig describes the analysis that turns audio into six bar levels.
type WaveformConfig struct {
	AnalysisRate  float64                    // analysis sample rate in Hz (22050)
	FFTSize       int                        // FFT length, a power of two (512)
	TickSeconds   float64                    // interval between snapshots in seconds (0.1)
	EdgeBins      [WaveformBandCount + 1]int // FFT bin edges of the bars (bins >= EdgeBins[6] are ignored)
	DBLow, DBHigh float64                    // dB window mapped onto the 0..1 range
	Gamma         float64                    // exponent applied to the normalised dB value
}

// DefaultWaveformConfig returns the best-fit parameters of the Dynamic Island
// model (visualizer_research/out/fit/spectral_results.json).
func DefaultWaveformConfig() WaveformConfig {
	return WaveformConfig{
		AnalysisRate: 22050,
		FFTSize:      512,
		TickSeconds:  0.1,
		EdgeBins:     [WaveformBandCount + 1]int{0, 3, 5, 14, 36, 113, 233},
		DBLow:        -45.559638766602134,
		DBHigh:       1.6903978869509175,
		Gamma:        2.9135057124127286,
	}
}

// WaveformAnalyser turns a mono sample stream into six bar levels in 0..1.
//
// Each snapshot takes the most recent FFTSize samples, resampled to the analysis
// rate with a Kaiser-windowed sinc, applies a periodic Hann window, and sums the
// normalised FFT magnitudes of each band. The type is not safe for concurrent
// use; drive it from a single goroutine.
type WaveformAnalyser struct {
	sampleRate  int
	cfg         WaveformConfig
	tickSamples int64

	// history is a ring buffer of the most recent input samples. The sample with
	// absolute index a (counted from the last Reset) lives at ring[a % len(ring)].
	ring  []float64
	total int64 // samples pushed since Reset

	// Resampling tables. Output sample j is the sum over taps k of
	// weights[j*taps+k] * history[(total-1) + tapOffset[j] + k].
	taps      int
	tapOffset []int64
	weights   []float64

	window    []float64 // periodic Hann window, length FFTSize
	windowSum float64

	// FFT work buffers and twiddles, allocated once in the constructor.
	re, im []float64
	twRe   []float64
	twIm   []float64
	bitrev []int
	mag    []float64 // normalised magnitudes for bins below EdgeBins[6]
}

// NewWaveformAnalyser creates an analyser for input at sampleRate. A non-positive
// sampleRate is treated as 44100. It panics if cfg.FFTSize is not a power of two.
func NewWaveformAnalyser(sampleRate int, cfg WaveformConfig) *WaveformAnalyser {
	if sampleRate <= 0 {
		sampleRate = 44100
	}
	n := cfg.FFTSize
	if n < 2 || n&(n-1) != 0 {
		panic(fmt.Sprintf("audio: WaveformConfig.FFTSize must be a power of two, got %d", n))
	}
	if cfg.EdgeBins[WaveformBandCount] > n/2 {
		panic(fmt.Sprintf("audio: WaveformConfig.EdgeBins exceed the %d-bin spectrum", n/2))
	}

	sr := float64(sampleRate)
	ratio := sr / cfg.AnalysisRate
	tick := int64(math.Round(sr * cfg.TickSeconds))
	if tick < 1 {
		tick = 1
	}

	a := &WaveformAnalyser{
		sampleRate:  sampleRate,
		cfg:         cfg,
		tickSamples: tick,
	}

	// Kernel half-width in input samples, following resample_poly's default of
	// 10 * max(up, down) taps at the polyphase rate.
	halfWidth := 10 * math.Max(1, ratio)
	hw := int(math.Ceil(halfWidth))
	a.taps = 2*hw + 2
	a.tapOffset = make([]int64, n)
	a.weights = make([]float64, n*a.taps)
	fc := math.Min(cfg.AnalysisRate, sr) / 2
	i0Beta := besselI0(waveformKaiserBeta)
	for j := 0; j < n; j++ {
		pos := -float64(n-1-j) * ratio // position relative to the newest sample
		f := math.Floor(pos)
		a.tapOffset[j] = int64(f) - int64(hw)
		row := a.weights[j*a.taps : (j+1)*a.taps]
		if ratio == 1 {
			// Same rate: the kernel is a unit impulse, so skip the filter.
			row[hw] = 1
			continue
		}
		for k := range row {
			m := f - float64(hw) + float64(k)
			row[k] = waveformKernel(pos-m, sr, fc, halfWidth, i0Beta)
		}
	}

	a.ring = make([]float64, int(math.Ceil(float64(n-1)*ratio))+a.taps+4)

	a.window = make([]float64, n)
	for i := range a.window {
		a.window[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(n))
		a.windowSum += a.window[i]
	}

	a.re = make([]float64, n)
	a.im = make([]float64, n)
	a.twRe = make([]float64, n/2)
	a.twIm = make([]float64, n/2)
	for k := range a.twRe {
		angle := 2 * math.Pi * float64(k) / float64(n)
		a.twRe[k] = math.Cos(angle)
		a.twIm[k] = -math.Sin(angle)
	}
	a.bitrev = make([]int, n)
	bits := 0
	for 1<<bits < n {
		bits++
	}
	for i := range a.bitrev {
		r := 0
		for b := 0; b < bits; b++ {
			if i&(1<<b) != 0 {
				r |= 1 << (bits - 1 - b)
			}
		}
		a.bitrev[i] = r
	}
	a.mag = make([]float64, cfg.EdgeBins[WaveformBandCount])
	return a
}

// SampleRate returns the input sample rate the analyser was created with.
func (a *WaveformAnalyser) SampleRate() int {
	return a.sampleRate
}

// Reset clears the history and restarts the tick counter.
func (a *WaveformAnalyser) Reset() {
	a.total = 0
}

// Push feeds mono samples. For every tick boundary crossed (counted in input
// samples since Reset) it calls emit once with the levels of the snapshot ending
// at that boundary. A nil emit still advances the state.
func (a *WaveformAnalyser) Push(samples []float64, emit func(levels [WaveformBandCount]float32)) {
	if emit == nil {
		a.PushWithOffsets(samples, nil)
		return
	}
	a.PushWithOffsets(samples, func(_ int, levels [WaveformBandCount]float32) { emit(levels) })
}

// PushWithOffsets behaves like Push but also reports, for every tick, the index within
// `samples` of the first sample AFTER the tick boundary (1..len(samples)), i.e. how many
// samples of this call had been consumed when the snapshot was taken.
func (a *WaveformAnalyser) PushWithOffsets(samples []float64, emit func(offset int, levels [WaveformBandCount]float32)) {
	consumed := 0
	for len(samples) > 0 {
		toBoundary := a.tickSamples - a.total%a.tickSamples
		n := min(len(samples), int(toBoundary))
		a.appendSamples(samples[:n])
		samples = samples[n:]
		consumed += n
		if a.total%a.tickSamples == 0 && emit != nil {
			emit(consumed, a.analyse())
		}
	}
}

// Snapshot analyses the window ending at the most recently pushed sample.
func (a *WaveformAnalyser) Snapshot() [WaveformBandCount]float32 {
	return a.analyse()
}

func (a *WaveformAnalyser) appendSamples(xs []float64) {
	n := int64(len(a.ring))
	for _, x := range xs {
		a.ring[a.total%n] = x
		a.total++
	}
}

// historyAt returns the input sample with absolute index abs, or zero when it
// lies before the start of the stream, after the newest sample, or outside the ring.
func (a *WaveformAnalyser) historyAt(abs int64) float64 {
	if abs < 0 || abs >= a.total || abs < a.total-int64(len(a.ring)) {
		return 0
	}
	return a.ring[abs%int64(len(a.ring))]
}

// analyse resamples the newest FFTSize samples, windows them, runs the FFT and
// returns the six bar levels. It allocates nothing.
func (a *WaveformAnalyser) analyse() [WaveformBandCount]float32 {
	n := a.cfg.FFTSize
	newest := a.total - 1
	for j := 0; j < n; j++ {
		start := newest + a.tapOffset[j]
		row := a.weights[j*a.taps : (j+1)*a.taps]
		acc := 0.0
		for k, w := range row {
			acc += w * a.historyAt(start+int64(k))
		}
		a.re[j] = acc * a.window[j]
		a.im[j] = 0
	}
	a.fft()

	scale := 2 / a.windowSum
	for k := range a.mag {
		a.mag[k] = math.Hypot(a.re[k], a.im[k]) * scale
	}

	var levels [WaveformBandCount]float32
	edges := a.cfg.EdgeBins
	for i := 0; i < WaveformBandCount; i++ {
		sum := 0.0
		for k := edges[i]; k < edges[i+1]; k++ {
			sum += a.mag[k]
		}
		dB := 20 * math.Log10(math.Max(sum, 1e-12))
		norm := (dB - a.cfg.DBLow) / (a.cfg.DBHigh - a.cfg.DBLow)
		norm = math.Min(math.Max(norm, 0), 1)
		levels[i] = float32(math.Pow(norm, a.cfg.Gamma))
	}
	return levels
}

// fft runs an in-place radix-2 transform of (re, im).
func (a *WaveformAnalyser) fft() {
	n := len(a.re)
	for i, r := range a.bitrev {
		if i < r {
			a.re[i], a.re[r] = a.re[r], a.re[i]
			a.im[i], a.im[r] = a.im[r], a.im[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		half := size / 2
		step := n / size
		for start := 0; start < n; start += size {
			for k := 0; k < half; k++ {
				wr, wi := a.twRe[k*step], a.twIm[k*step]
				i1, i2 := start+k, start+k+half
				tr := wr*a.re[i2] - wi*a.im[i2]
				ti := wr*a.im[i2] + wi*a.re[i2]
				a.re[i2] = a.re[i1] - tr
				a.im[i2] = a.im[i1] - ti
				a.re[i1] += tr
				a.im[i1] += ti
			}
		}
	}
}

// waveformKernel is the Kaiser-windowed sinc low-pass impulse response at
// offset t (in input samples), with cut-off fc (Hz), input rate sr and half-width h.
func waveformKernel(t, sr, fc, h, i0Beta float64) float64 {
	r := t / h
	if math.Abs(r) >= 1 {
		return 0
	}
	kaiser := besselI0(waveformKaiserBeta*math.Sqrt(1-r*r)) / i0Beta
	x := 2 * fc * t / sr
	sinc := 1.0
	if x != 0 {
		sinc = math.Sin(math.Pi*x) / (math.Pi * x)
	}
	return 2 * fc / sr * sinc * kaiser
}

// besselI0 is the zeroth-order modified Bessel function of the first kind.
func besselI0(x float64) float64 {
	sum, term := 1.0, 1.0
	q := x * x / 4
	for k := 1; k < 500; k++ {
		term *= q / float64(k*k)
		sum += term
		if term < sum*1e-17 {
			break
		}
	}
	return sum
}
