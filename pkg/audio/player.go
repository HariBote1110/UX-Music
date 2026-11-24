package audio

import (
	"errors"
	"fmt"
	"io"
	"math"
	"math/cmplx"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-audio/audio"
	"github.com/go-audio/riff"
	"github.com/go-audio/wav"
	"github.com/gordonklaus/portaudio"
	"github.com/hajimehoshi/go-mp3"
	"github.com/mjibson/go-dsp/fft"
)

// Device represents an audio output device
type Device struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	IsDefault   bool   `json:"isDefault"`
	MaxChannels int    `json:"maxChannels"`
}

const (
	equalizerBandCount  = 10
	equalizerDefaultQ   = 1.41
	equalizerShelfSlope = 1.0
)

const longPauseStreamRefreshAfter = 30 * time.Minute

// outputFramesPerBuffer is the PortAudio callback buffer size (in frames) used
// for every output stream opened by newPortAudioOutputStream.
const outputFramesPerBuffer = 4096

// startPrefillPollInterval / startPrefillMaxWait bound how long
// startDecodedPlayback waits for decoderLoop to fill the ring buffer before
// starting the output stream. The cap exists so a slow disk, a cold decoder
// start-up, or a stalled decoder can never block playback from starting —
// worst case the first callback reads a short buffer, which is still better
// than hanging the whole app on first play.
const (
	startPrefillPollInterval = 2 * time.Millisecond
	startPrefillMaxWait      = 150 * time.Millisecond
)

// liveStartFadeSeconds is the duration of the output ramp applied at the start
// of a live-capture (process tap) playback. It guards against an onset click /
// DC step when the captured stream first opens. File playback is not faded.
const liveStartFadeSeconds = 0.12

var equalizerFrequencies = [equalizerBandCount]float64{31, 62, 125, 250, 500, 1000, 2000, 4000, 8000, 16000}

var resolvedCommandPaths sync.Map

// ffmpegPath and ffprobePath hold externally injected executable paths for
// ffmpeg/ffprobe, avoiding a direct dependency on internal/config. Callers
// should invoke SetFFmpegPaths before relying on ffmpeg/ffprobe resolution.
var (
	ffmpegPath  atomic.Value
	ffprobePath atomic.Value
)

// SetFFmpegPaths injects the resolved ffmpeg/ffprobe executable paths to be
// used by resolveCommandPath. This allows callers outside pkg/audio (e.g.
// server/) to configure the paths without pkg/audio depending on their
// configuration package.
func SetFFmpegPaths(ffmpeg, ffprobe string) {
	ffmpegPath.Store(ffmpeg)
	ffprobePath.Store(ffprobe)
}

func loadFFmpegPath() string {
	if v, ok := ffmpegPath.Load().(string); ok {
		return v
	}
	return ""
}

func loadFFprobePath() string {
	if v, ok := ffprobePath.Load().(string); ok {
		return v
	}
	return ""
}

type audioStream interface {
	Start() error
	Stop() error
	Close() error
}

type biquadCoefficients struct {
	b0 float64
	b1 float64
	b2 float64
	a1 float64
	a2 float64
}

type biquadState struct {
	x1 float64
	x2 float64
	y1 float64
	y2 float64
}

type equalizerConfig struct {
	active       bool
	preamp       float32
	coefficients [equalizerBandCount]biquadCoefficients
}

type equalizerSettings struct {
	active   bool
	preampDB float64
	bandDB   [equalizerBandCount]float64
}

// ErrDeviceNotFound reports that no output device has the requested name.
var ErrDeviceNotFound = errors.New("output device not found")

// deviceNamePrefix marks a device ID that names a device rather than an index
// or "default". Names, unlike indices, survive PortAudio re-initialisation.
const deviceNamePrefix = "name:"

// Device listing and default lookup are variables so device-free tests can
// replace them.
var (
	listOutputDevices   = portaudio.Devices
	defaultOutputDevice = portaudio.DefaultOutputDevice
	// systemOutputNames reads the live CoreAudio output names; nil means no reading.
	systemOutputNames = SystemOutputDeviceNames
)

// Player handles audio playback using PortAudio
type Player struct {
	mu            sync.RWMutex
	stream        audioStream
	devices       []*portaudio.DeviceInfo
	currentDevice *portaudio.DeviceInfo
	// explicitDevice is guarded by mu; its zero value follows the system default.
	explicitDevice bool
	// preferredName is the device name the player should use, guarded by mu. It
	// survives a fallback to the default so the device can be re-pinned later.
	preferredName string
	// selectOutputDevice replaces the PortAudio rescan and lookup in device-free tests.
	selectOutputDevice func(string) (*portaudio.DeviceInfo, error)
	decoder            Decoder
	file               *os.File
	openOutputStream   func() (audioStream, error)
	// currentPath is the path of the track last started by Play (guarded by mu).
	// It lets Resume rebuild the track from scratch after a long pause / system
	// sleep, where the cached stream or subprocess-backed decoder may be dead.
	currentPath string
	// restartTrack rebuilds the current track at the given position; nil falls
	// back to restartCurrentTrack. Exists as a test seam for Resume recovery.
	restartTrack func(position float64) error

	// Playback state (atomic for lock-free access in callback)
	playing            atomic.Bool
	paused             atomic.Bool
	pausedSince        atomic.Int64
	position           atomic.Int64 // samples played
	totalSamples       int64
	sampleRate         int
	totalSamplesAtomic atomic.Int64
	sampleRateAtomic   atomic.Int64
	generation         atomic.Uint64
	channels           int
	volume             atomic.Uint64 // stored as float64 bits
	baseGain           atomic.Uint64 // stored as float64 bits, default 1.0 (e.g. Wails loudness)
	// outputRMS holds the RMS of the most recent output callback buffer
	// (post volume/baseGain/EQ), stored as float64 bits. Diagnostic probe
	// used by the E2E volume check; written once per callback (RT-safe).
	outputRMS atomic.Uint64
	// liveSource is true while playing a live capture (process tap) source,
	// which has no meaningful position/duration and cannot seek.
	liveSource atomic.Bool
	// liveInputSignalSeen latches the first non-silent input before processing.
	liveInputSignalSeen atomic.Bool
	// localMuted silences the local speaker output in processAudio while
	// still consuming the ring buffer, so position/state keep progressing
	// and (for live-tap sources) the relay's independent capture is
	// unaffected. Used for remote-initiated playback (see
	// server/app_audio.go's MarkNextPlaybackRemoteInitiated).
	localMuted atomic.Bool
	// liveFadeRemaining / liveFadeTotal drive a short start-of-playback fade-in
	// for live-capture sources, counted in interleaved output samples. File
	// playback leaves both at 0 (no fade). Written by playLiveSource (under mu,
	// before the stream starts) and decremented in processAudio (audio thread).
	liveFadeRemaining atomic.Int64
	liveFadeTotal     atomic.Int64

	// liveMeter measures the loudness of the incoming live-capture stream
	// (pre-gain) so the estimated normalisation gain can be corrected against
	// what actually arrives. Fed by processAudio (audio thread), read by the
	// correction goroutine. nil while no correction is running.
	// See player_live_loudness.go.
	liveMeter atomic.Pointer[loudnessMeter]
	// liveCorrectionTarget / liveCorrectionCurrent hold the loudness
	// correction multiplier applied on top of baseGain, as float64 bits
	// (zero value means "no correction"; see gainFromBits). The current value
	// ramps towards the target inside processAudio so changes never step.
	liveCorrectionTarget  atomic.Uint64
	liveCorrectionCurrent atomic.Uint64
	// liveCorrectionStep is the per-sample one-pole ramp coefficient.
	liveCorrectionStep atomic.Uint64
	// liveCorrectionTargetLUFS is the loudness the corrected output aims for.
	liveCorrectionTargetLUFS atomic.Uint64
	liveCorrectionMu         sync.Mutex
	liveCorrectionStop       chan struct{}

	// Ring buffer for pre-decoded audio data
	ringBuf       []float32     // Pre-decoded float32 samples
	ringBufSize   int           // Total size of ring buffer
	ringReadPos   atomic.Int64  // Read position (callback reads from here)
	ringWritePos  atomic.Int64  // Write position (decoder writes here)
	ringAvailable atomic.Int64  // Number of samples available
	decoderStop   chan struct{} // Signal to stop decoder goroutine
	decoderDone   chan struct{} // Signal that decoder has stopped
	// Serialises decoder teardown so concurrent Play/Stop cannot double-close decoderStop.
	decoderLifecycleMu sync.Mutex

	// Audio buffer (pre-allocated to avoid allocation in callback)
	audioBuf     []byte
	audioBufSize int

	// FFT Analysis
	fftMu       sync.RWMutex
	fftSamples  []float64
	fftResult   []uint8 // 0-255 frequency data
	fftSize     int
	fftWindow   []float64      // Hanning window
	fftLocalBuf []float64      // Local buffer for collecting samples
	fftChan     chan []float64 // Channel for async FFT processing
	fftMonoPool sync.Pool      // Reusable mono sample slices (avoids alloc in processAudio)
	fftSmoothed []float64      // Linear-domain smoothed magnitudes (AnalyserNode-style temporal smoothing)

	// Waveform analysis (driven from fftProcessor; see waveform_feed.go).
	waveformEnabled         atomic.Bool
	waveformGeneration      atomic.Uint64 // bumped on Play/Seek/Stop to restart the analyser
	waveformSampleRate      atomic.Int64
	waveformCallback        atomic.Pointer[func([WaveformBandCount]float32)]
	waveform                waveformFeeder // fftProcessor goroutine only
	waveformOutputLatencyNs atomic.Int64   // playback stream output latency in ns, set once per stream open

	// Equaliser
	eqSettingsMu sync.RWMutex
	eqSettings   equalizerSettings
	eqConfig     atomic.Value // equalizerConfig
	eqStates     [][]biquadState

	// Callback for events
	onFinished func()
	onProgress func(position, duration float64)
}

// Decoder interface for different audio formats
type Decoder interface {
	Read(p []byte) (int, error)
	SampleRate() int
	Channels() int
	Length() int64 // total samples
	Seek(sample int64) error
	Close() error
}

// NewPlayer creates a new audio player
func NewPlayer() (*Player, error) {
	if err := portaudio.Initialize(); err != nil {
		return nil, fmt.Errorf("failed to initialize PortAudio: %w", err)
	}

	p := &Player{}
	p.setVolume(1.0)
	p.baseGain.Store(math.Float64bits(1.0))

	// Initialize FFT
	p.initFFT(2048)
	p.eqConfig.Store(defaultEqualizerConfig())

	// Get available devices
	if err := p.refreshDevices(); err != nil {
		portaudio.Terminate()
		return nil, err
	}

	// Select default device
	defaultDevice, err := portaudio.DefaultOutputDevice()
	if err == nil {
		p.currentDevice = defaultDevice
	}

	// Warm up the output device now (adds at most ~warmUpDuration to this
	// one-time start-up call) so the CoreAudio IOProc creation cost is paid
	// here instead of during the user's first Play(). This runs
	// synchronously rather than in a detached goroutine: PortAudio's
	// underlying C library is not safe for concurrent global calls, and an
	// async warm-up could still be mid-flight when Close() (or SetDevice's
	// Terminate/Initialize) calls into PortAudio from another goroutine.
	p.warmUpOutputDevice()

	return p, nil
}

// warmUpOutputDevice opens, starts, briefly runs and stops a short silent
// output stream at a neutral format (48kHz/stereo), so PortAudio/CoreAudio
// creates and warms up the real-time IOProc thread during start-up instead
// of during the user's first Play(). On macOS the HAL powers up the DAC and
// negotiates format/latency on first IOProc creation — a one-time cost that
// is otherwise paid inline during the first user-visible playback (worst
// case for Bluetooth/USB devices), which is one of the two causes of a
// broken first play.
//
// This is entirely best-effort: every error path returns silently and never
// touches Player state used by real playback (p.stream, p.sampleRate, …). A
// machine with no output device, or a device that rejects 48kHz stereo, must
// still end up with a fully working Player — warm-up failing must never fail
// NewPlayer.
func (p *Player) warmUpOutputDevice() {
	defer func() {
		// This runs off the user-visible path; guard against any unexpected
		// panic deep in the cgo bindings so it can never bring the app down.
		_ = recover()
	}()

	const (
		warmUpSampleRate      = 48000
		warmUpChannels        = 2
		warmUpFramesPerBuffer = 1024
		warmUpDuration        = 30 * time.Millisecond
	)

	device := p.resolvedOutputDevice()
	if device == nil {
		return
	}

	channels := min(warmUpChannels, device.MaxOutputChannels)
	if channels <= 0 {
		return
	}

	params := portaudio.StreamParameters{
		Output: portaudio.StreamDeviceParameters{
			Device:   device,
			Channels: channels,
			Latency:  device.DefaultLowOutputLatency,
		},
		SampleRate:      warmUpSampleRate,
		FramesPerBuffer: warmUpFramesPerBuffer,
	}

	stream, err := portaudio.OpenStream(params, func(out []float32) {
		// Silence only — this stream must never be audible.
		for i := range out {
			out[i] = 0
		}
	})
	if err != nil {
		return
	}
	defer stream.Close()

	if err := stream.Start(); err != nil {
		return
	}
	time.Sleep(warmUpDuration)
	_ = stream.Stop()
}

// initFFT initializes FFT buffers
func (p *Player) initFFT(size int) {
	p.fftSize = size
	p.fftSamples = make([]float64, 0, size)
	p.fftResult = make([]uint8, size/2)
	p.fftSmoothed = make([]float64, size/2)
	p.fftWindow = make([]float64, size)
	p.fftLocalBuf = make([]float64, 0, size) // Local buffer for batch collection
	p.fftChan = make(chan []float64, 4)      // Buffered channel for async FFT
	p.fftMonoPool = sync.Pool{
		New: func() interface{} {
			// Max mono samples per callback: FramesPerBuffer (4096) at mono
			return make([]float64, 4096)
		},
	}

	// Start FFT processor goroutine
	go p.fftProcessor()

	// Hanning Window
	for i := 0; i < size; i++ {
		p.fftWindow[i] = 0.5 * (1 - math.Cos(2*math.Pi*float64(i)/float64(size-1)))
	}

	// Pre-allocate audio buffer (enough for typical frame size)
	p.audioBufSize = 4096 * 4 * 2 // 4096 frames * 4 bytes per sample (stereo int16)
	p.audioBuf = make([]byte, p.audioBufSize)
}

// fftProcessor processes FFT data asynchronously
func (p *Player) fftProcessor() {
	var samples []float64
	var fftWork []float64
	for input := range p.fftChan {
		p.feedWaveform(input)
		full := input[:cap(input)]
		samples = append(samples, input...)
		p.fftMonoPool.Put(full)

		// Process when we have enough samples
		for len(samples) >= p.fftSize {
			if cap(fftWork) < p.fftSize {
				fftWork = make([]float64, p.fftSize)
			}
			fftWork = fftWork[:p.fftSize]
			copy(fftWork, samples[:p.fftSize])
			samples = samples[p.fftSize:]

			p.calculateFFT(fftWork)
		}
	}
}

// Atomic helper functions
func (p *Player) setVolume(v float64) {
	p.volume.Store(math.Float64bits(v))
}

func (p *Player) getVolume() float64 {
	return math.Float64frombits(p.volume.Load())
}

// shutdownDecoderGoroutine closes decoderStop once and waits until decoderLoop exits.
// Must be used for every path that stops the decoder (Play, Stop, Close) so rapid
// skip / overlapping IPC cannot trigger close-of-closed-channel or use-after-teardown on the decoder.
func (p *Player) shutdownDecoderGoroutine() {
	p.decoderLifecycleMu.Lock()
	defer p.decoderLifecycleMu.Unlock()

	if p.decoderStop == nil {
		return
	}
	close(p.decoderStop)
	done := p.decoderDone
	p.decoderStop = nil
	p.decoderDone = nil
	if done != nil {
		<-done
	}
}

// Close terminates the player
func (p *Player) Close() error {
	p.shutdownDecoderGoroutine()

	p.mu.Lock()
	defer p.mu.Unlock()

	if p.stream != nil {
		p.stream.Stop()
		p.stream.Close()
	}
	if p.file != nil {
		p.file.Close()
	}

	return portaudio.Terminate()
}

// refreshDevices updates the list of available devices
func (p *Player) refreshDevices() error {
	devices, err := listOutputDevices()
	if err != nil {
		return fmt.Errorf("failed to get devices: %w", err)
	}

	// Filter to output devices only
	var outputDevices []*portaudio.DeviceInfo
	for _, d := range devices {
		if d.MaxOutputChannels > 0 {
			outputDevices = append(outputDevices, d)
		}
	}

	p.devices = outputDevices
	return nil
}

// ListDevices returns available output devices
func (p *Player) ListDevices() ([]Device, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if err := p.refreshDevices(); err != nil {
		return nil, err
	}

	defaultName := SystemDefaultOutputName()
	if defaultName == "" {
		if dd, err := portaudio.DefaultOutputDevice(); err == nil && dd != nil {
			defaultName = dd.Name
		}
	}

	var result []Device
	for i, d := range p.devices {
		result = append(result, Device{
			ID:          fmt.Sprintf("%d", i),
			Name:        d.Name,
			IsDefault:   defaultName != "" && d.Name == defaultName,
			MaxChannels: d.MaxOutputChannels,
		})
	}

	return result, nil
}

// SetDevice sets the output device by ID. If playing, the stream is reopened and position restored.
// Pass "default" to switch to the current system default output device.
//
// PortAudio caches device information at Pa_Initialize() time, so the system
// default may change without portaudio reflecting it. To pick up the live
// default we stop any active stream, then Terminate+Initialize PortAudio so
// that DefaultOutputDevice() and Devices() return fresh data.
func (p *Player) SetDevice(deviceID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	explicit := deviceID != "default"
	p.explicitDevice = explicit
	if err := p.setDeviceLocked(deviceID); err != nil {
		return err
	}
	if explicit {
		p.preferredName = p.currentDevice.Name
	} else {
		p.preferredName = ""
	}
	return nil
}

// SetDeviceByName pins the player to the output device with the given name. It
// returns ErrDeviceNotFound, leaving playback untouched, when no such device exists.
func (p *Player) SetDeviceByName(name string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.switchToNamedLocked(name, true); err != nil {
		return err
	}
	p.explicitDevice = true
	p.preferredName = name
	return nil
}

// resolveNamedLocked finds the output device with the given name. It searches
// PortAudio's cached list first. When the name is missing there, PortAudio is
// re-initialised once, but only if CoreAudio lists the name, or if no CoreAudio
// reading exists and reinitIfUnknown is set. A name CoreAudio does not list is
// not found, and PortAudio and the stream are left alone. Re-initialisation ends
// any open stream, so the stream is closed first; the caller reopens playback.
func (p *Player) resolveNamedLocked(name string, reinitIfUnknown bool) (*portaudio.DeviceInfo, error) {
	if err := p.refreshDevices(); err != nil {
		return nil, fmt.Errorf("failed to refresh devices: %w", err)
	}
	if d := p.findDeviceLocked(name); d != nil {
		return d, nil
	}
	notFound := fmt.Errorf("%w: %q", ErrDeviceNotFound, name)
	listed := systemOutputNames()
	if (listed == nil && !reinitIfUnknown) || (listed != nil && !slices.Contains(listed, name)) {
		return nil, notFound
	}
	p.closeStreamLocked()
	p.currentDevice = nil
	p.devices = nil
	if err := reinitialisePortAudio(); err != nil {
		return nil, err
	}
	if err := p.refreshDevices(); err != nil {
		return nil, fmt.Errorf("failed to refresh devices: %w", err)
	}
	if d := p.findDeviceLocked(name); d != nil {
		return d, nil
	}
	return nil, notFound
}

// closeStreamLocked stops and closes the open output stream, if any.
func (p *Player) closeStreamLocked() {
	if p.stream != nil {
		_ = p.stream.Stop()
		_ = p.stream.Close()
		p.stream = nil
	}
}

// switchToNamedLocked pins playback to the named device. When re-initialisation
// closed the open stream but the name still cannot be found, playback is reopened
// on the device that was in use.
func (p *Player) switchToNamedLocked(name string, reinitIfUnknown bool) error {
	prev := ""
	if p.currentDevice != nil {
		prev = p.currentDevice.Name
	}
	hadStream, wasPlaying := p.stream != nil, p.playing.Load()
	if _, err := p.resolveNamedLocked(name, reinitIfUnknown); err != nil {
		if hadStream && wasPlaying && p.stream == nil && prev != "" {
			_ = p.setDeviceLocked(deviceNamePrefix + prev)
		}
		return err
	}
	return p.setDeviceLocked(deviceNamePrefix + name)
}

// FollowPreferredDevice remembers name as the preferred device and pins to it
// when present. When absent, or when name is empty, the player follows the
// system default and keeps the preference. It reports whether the player is pinned.
func (p *Player) FollowPreferredDevice(name string) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.preferredName = name
	if name != "" {
		if err := p.refreshDevices(); err != nil {
			return false, err
		}
		if p.findDeviceLocked(name) != nil {
			if err := p.setDeviceLocked(deviceNamePrefix + name); err != nil {
				return false, err
			}
			p.explicitDevice = true
			return true, nil
		}
	}
	p.explicitDevice = false
	return false, p.setDeviceLocked("default")
}

// ReconcilePreferredDevice pins the player to its preferred device once that
// device is listed again. It does nothing while the player is already pinned,
// or when no device is preferred. It reports whether the player was pinned.
func (p *Player) ReconcilePreferredDevice() (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.explicitDevice || p.preferredName == "" {
		return false, nil
	}
	if err := p.switchToNamedLocked(p.preferredName, false); err != nil {
		if errors.Is(err, ErrDeviceNotFound) {
			return false, nil
		}
		return false, err
	}
	p.explicitDevice = true
	return true, nil
}

// findDeviceLocked returns the first listed output device with the given name.
func (p *Player) findDeviceLocked(name string) *portaudio.DeviceInfo {
	for _, d := range p.devices {
		if d.Name == name {
			return d
		}
	}
	return nil
}

// RecoverOutput re-resolves the selected output after a stream failed to open,
// so a stale or removed device is replaced. It leaves the player not playing;
// the caller starts playback again.
func (p *Player) RecoverOutput() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.playing.Store(false)
	p.paused.Store(false)
	if p.preferredName == "" {
		return p.setDeviceLocked("default")
	}
	// The default lookup re-initialises PortAudio itself; a named lookup does not.
	p.closeStreamLocked()
	p.currentDevice = nil
	p.devices = nil
	if err := reinitialisePortAudio(); err != nil {
		return err
	}
	if err := p.refreshDevices(); err != nil {
		return err
	}
	if p.findDeviceLocked(p.preferredName) != nil {
		p.explicitDevice = true
		return p.setDeviceLocked(deviceNamePrefix + p.preferredName)
	}
	// The preferred device is gone: follow the default but keep the preference.
	p.explicitDevice = false
	return p.setDeviceLocked("default")
}

// reinitialisePortAudio makes PortAudio re-read the live device state. Devices
// and DeviceInfo pointers from before the call are invalid afterwards. It is a
// variable so device-free tests can replace it.
var reinitialisePortAudio = func() error {
	_ = portaudio.Terminate()
	if err := portaudio.Initialize(); err != nil {
		if recovErr := portaudio.Initialize(); recovErr != nil {
			return fmt.Errorf("PortAudio reinitialisation failed (%w); recovery also failed: %v", err, recovErr)
		}
	}
	return nil
}

// FollowsSystemDefault reports whether output follows the live system default.
func (p *Player) FollowsSystemDefault() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return !p.explicitDevice
}

// FollowSystemDefault moves following players to the live default when it changes.
func (p *Player) FollowSystemDefault(newDefaultName string) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.explicitDevice || (p.currentDevice != nil && p.currentDevice.Name == newDefaultName) {
		return false, nil
	}
	if err := p.setDeviceLocked("default"); err != nil {
		return false, err
	}
	return true, nil
}

// RefreshOutputDevices re-reads PortAudio's device list so devices connected or
// removed since the last read become visible. The selection is then re-resolved:
// a pinned device that is still listed stays pinned, otherwise the player follows
// the default and keeps the preference for later. While playing, the stream moves
// to the re-resolved device at the same position.
func (p *Player) RefreshOutputDevices() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.preferredName != "" {
		// Old DeviceInfo pointers become invalid once PortAudio is reinitialised.
		p.closeStreamLocked()
		p.currentDevice = nil
		p.devices = nil
		if err := reinitialisePortAudio(); err != nil {
			return err
		}
		if err := p.refreshDevices(); err != nil {
			return err
		}
		if p.findDeviceLocked(p.preferredName) != nil {
			p.explicitDevice = true
			return p.setDeviceLocked(deviceNamePrefix + p.preferredName)
		}
	}
	// The default lookup re-initialises PortAudio itself.
	p.explicitDevice = false
	return p.setDeviceLocked("default")
}

// setDeviceLocked is shared by explicit selection and default following. Holding
// mu throughout keeps a pending watcher switch from overriding an explicit choice.
func (p *Player) setDeviceLocked(deviceID string) error {
	p.closeStreamLocked()
	resumePos := p.GetPosition()
	selectDevice := p.selectOutputDevice
	if selectDevice == nil {
		selectDevice = p.lookupOutputDeviceLocked
	}
	device, err := selectDevice(deviceID)
	if err != nil {
		// The old stream is already closed, so nothing is playing.
		p.playing.Store(false)
		return err
	}
	p.currentDevice = device
	fmt.Printf("[Audio] Device set to: %s\n", device.Name)

	if !p.playing.Load() {
		return nil
	}
	// Restore the decoder before starting callbacks on the replacement stream.
	if err := p.seekLocked(resumePos); err != nil {
		p.playing.Store(false)
		return fmt.Errorf("failed to seek after device change: %w", err)
	}
	if p.paused.Load() {
		// Keep a stopped stream ready for Resume without starting playback.
		p.stream, err = p.newOutputStream()
	} else {
		err = p.reopenStream()
	}
	if err != nil {
		p.playing.Store(false)
		return fmt.Errorf("failed to reopen stream on new device: %w", err)
	}
	fmt.Printf("[Audio] Device switched at %.2fs\n", resumePos)
	return nil
}

// lookupOutputDeviceLocked refreshes PortAudio and resolves the requested device.
func (p *Player) lookupOutputDeviceLocked(deviceID string) (*portaudio.DeviceInfo, error) {
	if name, named := strings.CutPrefix(deviceID, deviceNamePrefix); named {
		return p.resolveNamedLocked(name, true)
	}
	if deviceID == "default" {
		// PortAudio caches the default until it is reinitialised. Previous
		// DeviceInfo pointers become invalid as soon as Terminate is called.
		p.currentDevice = nil
		p.devices = nil
		if err := reinitialisePortAudio(); err != nil {
			return nil, err
		}
	}
	if err := p.refreshDevices(); err != nil {
		return nil, fmt.Errorf("failed to refresh devices: %w", err)
	}
	var idx int
	if deviceID == "default" {
		defaultDev, err := defaultOutputDevice()
		if err != nil || defaultDev == nil {
			return nil, fmt.Errorf("no default output device available")
		}
		for _, device := range p.devices {
			if device.Name == defaultDev.Name {
				return device, nil
			}
		}
		return nil, fmt.Errorf("default device not found in device list")
	} else if _, err := fmt.Sscanf(deviceID, "%d", &idx); err != nil {
		return nil, fmt.Errorf("invalid device ID: %s", deviceID)
	}
	if idx < 0 || idx >= len(p.devices) {
		return nil, fmt.Errorf("device ID out of range: %d", idx)
	}
	return p.devices[idx], nil
}

// GetCurrentDevice returns the current device name
func (p *Player) GetCurrentDevice() string {
	p.mu.RLock()
	defer p.mu.RUnlock()

	if p.currentDevice != nil {
		return p.currentDevice.Name
	}
	return ""
}

// Play starts playback of an audio file. gainLinear scales samples after volume (1.0 = unity).
// isRemoteSource は再生ソースが http/https の URL かどうかを判定する。
// リモートソースはローカルファイルを開かず ffmpeg デコーダーへ直接渡す。
func isRemoteSource(source string) bool {
	lower := strings.ToLower(source)
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

func (p *Player) Play(filePath string, gainLinear float64) error {
	p.shutdownDecoderGoroutine()
	p.waveformGeneration.Add(1)

	gainLinear = sanitizePlaybackGainLinear(gainLinear)
	p.baseGain.Store(math.Float64bits(gainLinear))

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stream != nil {
		p.stream.Stop()
		p.stream.Close()
		p.stream = nil
	}
	if p.file != nil {
		p.file.Close()
		p.file = nil
	}
	if p.decoder != nil {
		p.decoder.Close()
		p.decoder = nil
	}
	p.liveSource.Store(false)

	if isRemoteSource(filePath) {
		// リモート URL（YouTube ストリーミング等）は拡張子判定もローカル
		// ファイルも使えないため、URL を直接読める ffmpeg デコーダーへ委ねる。
		dec, err := newFFmpegDecoder(filePath)
		if err != nil {
			return fmt.Errorf("failed to open remote stream: %w", err)
		}
		p.decoder = dec
		return p.startDecodedPlayback(filePath, false)
	}

	// Open file
	file, err := os.Open(filePath)
	if err != nil {
		return fmt.Errorf("failed to open file: %w", err)
	}
	p.file = file

	// Create decoder based on extension
	ext := strings.ToLower(filepath.Ext(filePath))
	switch ext {
	case ".mp3":
		dec, err := newMP3Decoder(file)
		if err != nil {
			file.Close()
			return err
		}
		p.decoder = dec
	case ".wav":
		dec, err := newWAVDecoder(file)
		if err != nil {
			file.Close()
			return err
		}
		p.decoder = dec
	case ".flac":
		// Pass file to FLAC decoder (it needs io.ReadSeeker for seeking)
		dec, err := newFLACDecoder(file)
		if err != nil {
			// ネイティブFLACデコーダーがオープンに失敗した場合のみFFmpegにフォールバック
			// （ミッドストリームのフォールバックは行わない: デコーダーはpanicせず
			// エラーを返すため、破損ストリームを途中で切り替えるより明確なエラーの方が良い）
			fmt.Printf("[Audio] FLAC native decoder failed: %v — falling back to FFmpeg\n", err)
			file.Close()
			p.file = nil
			ffDec, ffErr := newFFmpegDecoder(filePath)
			if ffErr != nil {
				return fmt.Errorf("both FLAC and FFmpeg decoders failed: FLAC=%w, FFmpeg=%v", err, ffErr)
			}
			p.decoder = ffDec
		} else {
			p.decoder = dec
			p.file = nil // FLAC decoder manages the file now
		}
	case ".m4a", ".mp4", ".aac", ".ogg":
		file.Close()
		p.file = nil
		dec, err := newFFmpegDecoder(filePath)
		if err != nil {
			return err
		}
		p.decoder = dec
	default:
		file.Close()
		return fmt.Errorf("unsupported format: %s", ext)
	}

	return p.startDecodedPlayback(filePath, false)
}

// startDecodedPlayback は決定済みの p.decoder から出力ストリームを組み立てて
// 再生を開始する。呼び出し元が p.mu を保持していることを前提とする。
func (p *Player) startDecodedPlayback(filePath string, live bool) error {
	p.sampleRate = p.decoder.SampleRate()
	p.waveformSampleRate.Store(int64(p.sampleRate))
	p.channels = p.decoder.Channels()
	p.totalSamples = p.decoder.Length()
	p.position.Store(0)
	// File playback is not faded; playLiveSource re-arms these after this call
	// for live-capture sources. Reset here so a prior live fade never lingers
	// into a subsequent file playback.
	p.liveFadeRemaining.Store(0)
	p.liveFadeTotal.Store(0)

	// Initialize ring buffer (1 second of audio)
	p.ringBufSize = p.sampleRate * p.channels * 2 // 2 seconds buffer
	p.ringBuf = make([]float32, p.ringBufSize)
	p.ringReadPos.Store(0)
	p.ringWritePos.Store(0)
	p.ringAvailable.Store(0)
	p.decoderStop = make(chan struct{})
	p.decoderDone = make(chan struct{})
	p.eqStates = make([][]biquadState, max(1, p.channels))
	for channelIndex := 0; channelIndex < len(p.eqStates); channelIndex++ {
		p.eqStates[channelIndex] = make([]biquadState, equalizerBandCount)
	}
	p.rebuildEqualizerConfig(p.sampleRate)

	stream, err := p.newOutputStream()
	if err != nil {
		// decoderLoop was never launched, so nothing will ever close
		// decoderDone; clear the channels or shutdownDecoderGoroutine
		// would wait on decoderDone forever.
		close(p.decoderStop)
		p.decoderStop = nil
		p.decoderDone = nil
		return err
	}
	p.stream = stream
	p.currentPath = filePath
	p.playing.Store(true)
	p.paused.Store(false)

	// Start background decoder goroutine. The stop channel is passed as an
	// argument so it is captured before shutdownDecoderGoroutine can nil the
	// field — reading p.decoderStop inside the goroutine would race with a
	// rapid Stop and leave the loop unaware of the shutdown request.
	go p.decoderLoop(p.decoderStop, p.decoderDone)

	// 初回再生はデコーダ／ディスク I/O／cgo 呼び出しがすべてコールドな
	// ため、decoderLoop がリングバッファへ十分書き込む前に stream.Start()
	// してしまうと、最初のコールバックが半端なバッファを読み音が途切れる。
	// stream.Start() の前に事前充填を待つ（上限あり — 詳細は
	// startPrefillMaxWait のコメントを参照）。
	p.waitForPrefill(p.decoderStop, p.decoderDone)

	if err := stream.Start(); err != nil {
		return fmt.Errorf("failed to start stream: %w", err)
	}
	p.publishPlaybackState(int64(p.sampleRate), p.totalSamples, p.position.Load(), live)

	outDev := p.resolvedOutputDevice()
	outName := "unknown"
	if outDev != nil {
		outName = outDev.Name
	}
	fmt.Printf("[Audio] Playing: %s on %s (SR: %d, CH: %d)\n", filePath, outName, p.sampleRate, p.channels)
	return nil
}

// resolvedOutputDevice returns the device used for output (current or system default).
func (p *Player) resolvedOutputDevice() *portaudio.DeviceInfo {
	device := p.currentDevice
	if device == nil {
		device, _ = portaudio.DefaultOutputDevice()
	}
	return device
}

// newOutputStream opens a PortAudio output stream; caller must hold p.mu, assign p.stream, then Start and wire decoder.
func (p *Player) newOutputStream() (audioStream, error) {
	if p.openOutputStream != nil {
		return p.openOutputStream()
	}
	return p.newPortAudioOutputStream()
}

func (p *Player) newPortAudioOutputStream() (*portaudio.Stream, error) {
	if p.sampleRate == 0 {
		return nil, errors.New("newOutputStream: sample rate not set")
	}
	device := p.resolvedOutputDevice()
	if device == nil {
		return nil, errors.New("no output device available")
	}
	params := portaudio.StreamParameters{
		Output: portaudio.StreamDeviceParameters{
			Device:   device,
			Channels: min(p.channels, device.MaxOutputChannels),
			Latency:  device.DefaultLowOutputLatency,
		},
		SampleRate:      float64(p.sampleRate),
		FramesPerBuffer: outputFramesPerBuffer,
	}
	stream, err := portaudio.OpenStream(params, func(out []float32) {
		p.processAudio(out)
	})
	if err != nil {
		return nil, fmt.Errorf("failed to open stream: %w", err)
	}
	p.storeWaveformOutputLatency(stream)
	return stream, nil
}

// reopenStream opens and starts a new output stream; decoder and Play state are unchanged. Caller must hold p.mu.
func (p *Player) reopenStream() error {
	if p.decoder == nil {
		return errors.New("reopenStream: no active decoder")
	}
	if p.stream != nil {
		_ = p.stream.Stop()
		_ = p.stream.Close()
		p.stream = nil
	}
	stream, err := p.newOutputStream()
	if err != nil {
		return err
	}
	p.stream = stream
	if err := stream.Start(); err != nil {
		_ = stream.Close()
		p.stream = nil
		return fmt.Errorf("failed to start stream: %w", err)
	}
	return nil
}

// prefillSatisfied reports whether the ring buffer holds enough decoded
// audio for the output stream to start safely. It is a pure function so the
// start-of-playback decision can be unit-tested without PortAudio.
//
// A decoder that has already finished (decoderFinished) always counts as
// ready, even with an empty or partially filled buffer — a track shorter
// than one FramesPerBuffer worth of samples must never make the caller wait
// for a threshold it can never reach.
func prefillSatisfied(available, framesPerBuffer, channels int, decoderFinished bool) bool {
	if decoderFinished {
		return true
	}
	if framesPerBuffer <= 0 || channels <= 0 {
		return true
	}
	return available >= framesPerBuffer*channels
}

// waitForPrefill blocks until the ring buffer has been prefilled enough for
// stream.Start() to begin on a full buffer, or until one of the following
// happens first: the decoder finishes (doneCh closes — e.g. a very short
// track), the decoder/track is superseded by a concurrent Stop/Play (stopCh
// closes), or startPrefillMaxWait elapses. The cap guarantees a slow disk or
// a stalled decoder can never block playback from starting.
func (p *Player) waitForPrefill(stopCh, doneCh chan struct{}) {
	deadline := time.Now().Add(startPrefillMaxWait)
	for {
		select {
		case <-stopCh:
			return
		default:
		}

		decoderFinished := false
		select {
		case <-doneCh:
			decoderFinished = true
		default:
		}

		if prefillSatisfied(int(p.ringAvailable.Load()), outputFramesPerBuffer, p.channels, decoderFinished) {
			return
		}
		if time.Now().After(deadline) {
			return
		}
		time.Sleep(startPrefillPollInterval)
	}
}

// decoderLoop runs in background and fills the ring buffer. stopCh is the
// decoderStop channel captured at spawn time (see startDecodedPlayback).
func (p *Player) decoderLoop(stopCh, doneCh chan struct{}) {
	defer close(doneCh)

	// Temporary buffer for reading from decoder
	readBuf := make([]byte, 8192)
	// Lazily allocated buffer for float32-capable decoders (live tap sources).
	var readFloatBuf []float32

	for {
		select {
		case <-stopCh:
			return
		default:
		}

		// Check if buffer has space
		available := p.ringAvailable.Load()
		if available >= int64(p.ringBufSize-8192) {
			// Buffer is full enough, wait a bit
			time.Sleep(5 * time.Millisecond)
			continue
		}

		// Read from decoder
		p.mu.RLock()
		decoder := p.decoder
		channels := p.channels

		if decoder == nil {
			p.mu.RUnlock()
			return
		}

		var n int
		var err error
		if floatDecoder, ok := decoder.(float32Decoder); ok {
			// Float32-capable decoders (live tap sources) feed the float32
			// ring directly — no int16 quantisation round-trip.
			if readFloatBuf == nil {
				readFloatBuf = make([]float32, 4096)
			}
			var samples int
			samples, err = floatDecoder.ReadFloat32(readFloatBuf)
			if samples > 0 {
				writePos := p.ringWritePos.Load()
				_, live := decoder.(*liveTapDecoder)
				signalSeen := p.liveInputSignalSeen.Load()
				for i := 0; i < samples; i++ {
					sample := readFloatBuf[i]
					if live && !signalSeen && (sample > 1e-6 || sample < -1e-6) {
						p.liveInputSignalSeen.Store(true)
						signalSeen = true
					}
					idx := (writePos + int64(i)) % int64(p.ringBufSize)
					p.ringBuf[idx] = sample
				}
				p.ringWritePos.Store((writePos + int64(samples)) % int64(p.ringBufSize))
				p.ringAvailable.Add(int64(samples))
			}
			n = samples
		} else {
			n, err = decoder.Read(readBuf)
			if n > 0 {
				// Convert int16 to float32 and write to ring buffer
				samples := n / 2
				writePos := p.ringWritePos.Load()

				for i := 0; i < samples; i++ {
					sample := int16(readBuf[i*2]) | int16(readBuf[i*2+1])<<8
					floatSample := float32(sample) / 32768.0

					idx := (writePos + int64(i)) % int64(p.ringBufSize)
					p.ringBuf[idx] = floatSample
				}

				p.ringWritePos.Store((writePos + int64(samples)) % int64(p.ringBufSize))
				p.ringAvailable.Add(int64(samples))
			}
		}
		p.mu.RUnlock()

		if err == io.EOF || n == 0 {
			// Wait for buffer to drain, then signal end.
			// Also check stopCh so Stop() is not blocked here for up to 2 seconds.
			for p.ringAvailable.Load() > 0 && p.playing.Load() {
				select {
				case <-stopCh:
					return
				default:
					time.Sleep(10 * time.Millisecond)
				}
			}

			p.playing.Store(false)

			p.mu.RLock()
			callback := p.onFinished
			p.mu.RUnlock()

			if callback != nil {
				go callback()
			}
			return
		}

		if err != nil {
			fmt.Printf("[Audio] Decoder error: %v\n", err)
			return
		}

		// Small sleep to prevent busy loop
		if available > int64(p.ringBufSize/2) {
			time.Sleep(1 * time.Millisecond)
		}

		_ = channels // Used for position tracking if needed
	}
}

// calculateFFT computes FFT and updates frequency data
func (p *Player) calculateFFT(input []float64) {
	if len(input) != p.fftSize {
		return
	}

	// Apply window
	for i := 0; i < p.fftSize; i++ {
		input[i] *= p.fftWindow[i]
	}

	// Calculate FFT
	fftRes := fft.FFTReal(input)

	p.fftMu.Lock()
	defer p.fftMu.Unlock()

	// Convert to magnitude and scale to 0-255
	// We only need first half (Nyquist)
	//
	// fft.FFTReal returns UNNORMALISED magnitudes (they scale with fftSize),
	// so we divide by fftSize to mimic WebAudio's AnalyserNode, which
	// normalises internally before the dB conversion. Without this, typical
	// music produces magnitudes in the hundreds, 20*log10(mag) is positive,
	// and every bin clamps to maxDecibels -> the visualiser bars peg at 255
	// and appear frozen.
	//
	// We then apply AnalyserNode-style temporal smoothing in the LINEAR
	// magnitude domain (smoothingTimeConstant-equivalent, k=0.8) before
	// converting to dB, so bars decay smoothly instead of jumping frame to
	// frame.
	const smoothingFactor = 0.8
	for i := 0; i < len(p.fftResult) && i < len(fftRes); i++ {
		mag := cmplx.Abs(fftRes[i]) / float64(p.fftSize)

		smoothed := smoothingFactor*p.fftSmoothed[i] + (1-smoothingFactor)*mag
		p.fftSmoothed[i] = smoothed
		mag = smoothed

		var db float64
		if mag > 0 {
			db = 20 * math.Log10(mag)
		} else {
			db = -100
		}

		// Map -100dB..-30dB to 0..255
		// This is generic, might need tuning
		minDecibels := -100.0
		maxDecibels := -30.0

		if db < minDecibels {
			db = minDecibels
		}
		if db > maxDecibels {
			db = maxDecibels
		}

		scaled := uint8((db - minDecibels) * 255 / (maxDecibels - minDecibels))
		p.fftResult[i] = scaled
	}
}

// GetFrequencyData returns the current frequency data for visualization
func (p *Player) GetFrequencyData() []uint8 {
	p.fftMu.RLock()
	defer p.fftMu.RUnlock()

	// Copy data to avoid race conditions
	result := make([]uint8, len(p.fftResult))
	copy(result, p.fftResult)
	return result
}

// CopyFrequencyData copies the available bins into dst without allocating.
func (p *Player) CopyFrequencyData(dst []uint8) int {
	p.fftMu.RLock()
	defer p.fftMu.RUnlock()
	return copy(dst, p.fftResult)
}

// processAudio is called by PortAudio to fill the output buffer
// CRITICAL: This runs in a real-time audio thread - NO LOCKS, NO ALLOCATIONS
func (p *Player) processAudio(out []float32) {
	// Read atomic state without locks
	playing := p.playing.Load()
	paused := p.paused.Load()
	volume := p.getVolume()
	baseGainLinear := math.Float64frombits(p.baseGain.Load())
	muted := p.localMuted.Load()

	if !playing || paused {
		// Fill with silence
		for i := range out {
			out[i] = 0
		}
		return
	}

	// Read from ring buffer (completely lock-free)
	available := p.ringAvailable.Load()
	if available < 0 {
		// A seek reset the counters while an earlier callback was still
		// running; never let a negative count reach the fill loops below.
		available = 0
	}
	readPos := p.ringReadPos.Load()
	ringBuf := p.ringBuf
	ringBufSize := int64(p.ringBufSize)
	channels := p.channels
	eqCfg := defaultEqualizerConfig()
	if loadedConfig, ok := p.eqConfig.Load().(equalizerConfig); ok {
		eqCfg = loadedConfig
	}
	eqStates := p.eqStates
	useEqualizer := eqCfg.active && channels > 0 && len(eqStates) >= channels

	samplesToRead := len(out)
	if int64(samplesToRead) > available {
		samplesToRead = int(available)
	}

	// Start-of-playback fade-in (live-capture sources only; 0 for file
	// playback). Ramps the final output from silence to unity so the onset of
	// the captured stream cannot click.
	fadeRemaining := p.liveFadeRemaining.Load()
	fadeTotal := p.liveFadeTotal.Load()
	fading := fadeTotal > 0 && fadeRemaining > 0

	// Live-capture loudness correction: measure the incoming stream and ramp
	// the correction multiplier towards its target. Both are inert (nil meter,
	// unity gains) for file playback. See player_live_loudness.go.
	meter := p.liveMeter.Load()
	correction := gainFromBits(p.liveCorrectionCurrent.Load())
	correctionTarget := gainFromBits(p.liveCorrectionTarget.Load())
	correctionStep := math.Float64frombits(p.liveCorrectionStep.Load())
	correcting := correctionStep > 0 && correction != correctionTarget

	// Read samples from ring buffer
	sumSquares := 0.0
	for i := 0; i < samplesToRead; i++ {
		idx := (readPos + int64(i)) % ringBufSize
		outputSample := float64(ringBuf[idx])

		// The meter must see the stream as captured: before EQ, before any
		// gain. The correction is then computed against this measurement.
		if meter != nil && channels > 0 {
			meter.processSample(i%channels, outputSample)
		}
		if correcting {
			correction += (correctionTarget - correction) * correctionStep
		}

		if useEqualizer {
			outputSample *= float64(eqCfg.preamp)
			channelIndex := i % channels
			channelState := eqStates[channelIndex]

			for bandIndex := 0; bandIndex < equalizerBandCount; bandIndex++ {
				outputSample = processBiquadSample(outputSample, eqCfg.coefficients[bandIndex], &channelState[bandIndex])
			}
		}

		// The normalisation gain is applied and clipped BEFORE the user
		// volume. Clipping after the volume multiply would pin the output
		// to the clip ceiling whenever baseGain > 1 (embed loudness
		// normalisation), making the upper range of the volume slider
		// inaudible. Post-clip, volume always scales the signal linearly.
		outputSample *= baseGainLinear * correction
		if outputSample > 1 {
			outputSample = 1
		} else if outputSample < -1 {
			outputSample = -1
		}
		outputSample *= volume

		if fading {
			// factor ramps 0 → 1 as fadeRemaining counts down to 0.
			outputSample *= 1.0 - float64(fadeRemaining)/float64(fadeTotal)
			fadeRemaining--
			if fadeRemaining <= 0 {
				fading = false
			}
		}

		if muted {
			outputSample = 0
		}

		out[i] = float32(outputSample)
		sumSquares += outputSample * outputSample
	}
	if fadeTotal > 0 {
		if fadeRemaining < 0 {
			fadeRemaining = 0
		}
		p.liveFadeRemaining.Store(fadeRemaining)
	}
	if correcting {
		p.setLiveCorrectionCurrentGain(correction)
	}
	if samplesToRead > 0 {
		p.outputRMS.Store(math.Float64bits(math.Sqrt(sumSquares / float64(samplesToRead))))
	}

	// Fill remaining with silence
	for i := samplesToRead; i < len(out); i++ {
		out[i] = 0
	}

	// Update read position and available count
	if samplesToRead > 0 {
		p.ringReadPos.Store((readPos + int64(samplesToRead)) % ringBufSize)
		// Clamp at zero: a seek may have reset the counters while this
		// callback was reading, and the count must never go negative.
		for {
			current := p.ringAvailable.Load()
			next := current - int64(samplesToRead)
			if next < 0 {
				next = 0
			}
			if p.ringAvailable.CompareAndSwap(current, next) {
				break
			}
		}

		// Update position (samples played)
		if channels > 0 {
			p.position.Add(int64(samplesToRead / channels))
		}

		// Send samples for FFT (reuse pooled slice — no allocation in real-time callback)
		if p.fftChan != nil && samplesToRead >= 512 && channels > 0 {
			nMono := samplesToRead / channels
			if nMono > 0 {
				bufAny := p.fftMonoPool.Get()
				buf, ok := bufAny.([]float64)
				if ok && cap(buf) >= nMono {
					fftSamples := buf[:nMono]
					for i := 0; i < samplesToRead && i/channels < nMono; i += channels {
						idx := (readPos + int64(i)) % ringBufSize
						fftSamples[i/channels] = float64(ringBuf[idx])
					}
					select {
					case p.fftChan <- fftSamples:
					default:
						p.fftMonoPool.Put(buf)
					}
				} else if ok {
					p.fftMonoPool.Put(buf)
				}
			}
		}
	}
}

// Pause pauses playback
func (p *Player) Pause() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stream == nil {
		return nil
	}

	p.paused.Store(true)
	p.pausedSince.Store(time.Now().UnixNano())
	return nil
}

// Resume resumes playback.
//
// For a short pause the cached output stream is simply restarted. After a long
// pause (e.g. the machine slept for hours), or when restarting the cached stream
// fails, the stream and — critically — a subprocess-backed decoder (FFmpeg for
// m4a/aac/ogg) may be dead, so reviving the old stream alone yields silent,
// wedged playback. In that case the track is rebuilt from scratch at the saved
// position, matching a fresh Play().
func (p *Player) Resume() error {
	p.mu.Lock()
	stream := p.stream
	if stream == nil {
		p.mu.Unlock()
		return nil
	}

	if !p.shouldRefreshStreamAfterPause() {
		err := stream.Start()
		if err == nil || errors.Is(err, portaudio.StreamIsNotStopped) {
			p.paused.Store(false)
			p.pausedSince.Store(0)
			p.mu.Unlock()
			return nil
		}
		// Reviving the cached stream failed — fall through to a full rebuild.
	}
	p.mu.Unlock()

	position := p.GetPosition()
	restart := p.restartTrack
	if restart == nil {
		restart = p.restartCurrentTrack
	}
	if err := restart(position); err != nil {
		return fmt.Errorf("failed to resume after long pause: %w", err)
	}
	return nil
}

// restartCurrentTrack rebuilds the current track from scratch (file, decoder and
// output stream) and resumes at the given position. Used by Resume to recover
// from a long pause / system sleep where reusing cached playback state would
// otherwise leave playback silent and wedged.
func (p *Player) restartCurrentTrack(position float64) error {
	p.mu.RLock()
	path := p.currentPath
	p.mu.RUnlock()

	if path == "" {
		return errors.New("no current track to restart")
	}
	if path == liveTapSourceLabel {
		return errors.New("live tap source cannot be restarted from a path")
	}

	gain := math.Float64frombits(p.baseGain.Load())
	if err := p.Play(path, gain); err != nil {
		return err
	}
	if position > 0 {
		if err := p.Seek(position); err != nil {
			return err
		}
	}
	p.paused.Store(false)
	p.pausedSince.Store(0)
	return nil
}

func (p *Player) shouldRefreshStreamAfterPause() bool {
	pausedSince := p.pausedSince.Load()
	if pausedSince <= 0 {
		return false
	}
	return time.Since(time.Unix(0, pausedSince)) >= longPauseStreamRefreshAfter
}

// Stop stops playback
func (p *Player) Stop() error {
	p.shutdownDecoderGoroutine()
	p.waveformGeneration.Add(1)

	p.mu.Lock()
	if p.stream != nil {
		p.stream.Stop()
		p.stream.Close()
		p.stream = nil
	}
	p.stopLiveSourceLocked()
	p.playing.Store(false)
	p.paused.Store(false)
	p.pausedSince.Store(0)
	p.publishPosition(0)
	p.ringAvailable.Store(0)
	p.ringReadPos.Store(0)
	p.ringWritePos.Store(0)
	p.mu.Unlock()

	// 補正は曲（ライブ捕捉）に紐づく状態なので、次の再生へ持ち越さない。
	p.StopLiveLoudnessCorrection()
	return nil
}

// Seek seeks to a position in seconds
func (p *Player) Seek(seconds float64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.seekLocked(seconds)
}

func (p *Player) seekLocked(seconds float64) error {
	if p.liveSource.Load() {
		// Live capture sources have no timeline to seek within.
		return nil
	}

	if p.decoder == nil {
		return nil
	}

	targetSample := int64(seconds * float64(p.sampleRate))
	if targetSample < 0 {
		targetSample = 0
	}
	if targetSample > p.totalSamples {
		targetSample = p.totalSamples
	}

	if err := p.decoder.Seek(targetSample); err != nil {
		return err
	}

	// Clear ring buffer on seek
	p.ringAvailable.Store(0)
	p.ringReadPos.Store(0)
	p.ringWritePos.Store(0)

	p.waveformGeneration.Add(1)
	p.publishPosition(targetSample)
	return nil
}

// OutputRMS returns the RMS of the most recent output callback buffer
// (post volume/baseGain/EQ). Diagnostic probe for the E2E volume check.
func (p *Player) OutputRMS() float64 {
	return math.Float64frombits(p.outputRMS.Load())
}

// SetLocalMuted silences (true) or restores (false) local speaker output.
// Playback keeps running underneath — position advances, EQ/FFT still see
// samples, and (for the WebView-tap path) the LAN relay's independent
// capture is untouched — only the value written to the output callback
// buffer is gated.
func (p *Player) SetLocalMuted(muted bool) {
	p.localMuted.Store(muted)
}

// IsLocalMuted reports whether local speaker output is currently silenced.
func (p *Player) IsLocalMuted() bool {
	return p.localMuted.Load()
}

// SetVolume sets the volume (0.0 to 1.0)
func (p *Player) SetVolume(volume float64) {
	if volume < 0 {
		volume = 0
	}
	if volume > 1 {
		volume = 1
	}
	p.setVolume(volume)
}

// SetNormalisationGain applies loudness normalisation as a linear gain (1.0 = unity).
func (p *Player) SetNormalisationGain(v float64) {
	if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		v = 1.0
	}
	const maxNormGain = 64.0
	if v > maxNormGain {
		v = maxNormGain
	}
	p.baseGain.Store(math.Float64bits(v))
}

// GetNormalisationGain returns the current linear normalisation multiplier.
func (p *Player) GetNormalisationGain() float64 {
	return math.Float64frombits(p.baseGain.Load())
}

// SetEqualizer updates equaliser settings used by real-time audio callback.
func (p *Player) SetEqualizer(active bool, preampDB float64, bands []float64) {
	nextSettings := equalizerSettings{
		active:   active,
		preampDB: clampFloat64(sanitiseFinite(preampDB), -24, 24),
	}
	for i := 0; i < equalizerBandCount; i++ {
		if i >= len(bands) {
			continue
		}
		nextSettings.bandDB[i] = clampFloat64(sanitiseFinite(bands[i]), -24, 24)
	}

	p.eqSettingsMu.Lock()
	p.eqSettings = nextSettings
	p.eqSettingsMu.Unlock()

	p.mu.RLock()
	sampleRate := p.sampleRate
	p.mu.RUnlock()

	p.rebuildEqualizerConfig(sampleRate)
}

// PlaybackSnapshot is a lock-free view of the current playback state.
type PlaybackSnapshot struct {
	Position, Duration    float64
	Playing, Paused, Live bool
	Generation            uint64
}

// publishPlaybackState mirrors the locked values and stores the new atomic
// values before advancing the generation. The caller holds p.mu during playback.
// Go atomics are sequentially consistent, so observing the new generation
// also observes these earlier stores.
func (p *Player) publishPlaybackState(sampleRate, totalSamples, position int64, live bool) {
	p.sampleRate = int(sampleRate)
	p.waveformSampleRate.Store(sampleRate)
	p.totalSamples = totalSamples
	p.sampleRateAtomic.Store(sampleRate)
	p.totalSamplesAtomic.Store(totalSamples)
	p.position.Store(position)
	p.liveSource.Store(live)
	p.generation.Add(1)
}

func (p *Player) publishPosition(position int64) {
	p.position.Store(position)
	p.generation.Add(1)
}

// Snapshot reads only atomic playback state.
func (p *Player) Snapshot() PlaybackSnapshot {
	generation := p.generation.Load()
	rate := p.sampleRateAtomic.Load()
	live := p.liveSource.Load()
	paused := p.paused.Load()
	snapshot := PlaybackSnapshot{
		Playing:    p.playing.Load() && !paused,
		Paused:     paused,
		Live:       live,
		Generation: generation,
	}
	if rate != 0 {
		if !live {
			snapshot.Position = float64(p.position.Load()) / float64(rate)
		}
		snapshot.Duration = float64(p.totalSamplesAtomic.Load()) / float64(rate)
	}
	return snapshot
}

// GetPosition returns the current position in seconds
func (p *Player) GetPosition() float64 {
	if p.liveSource.Load() {
		// A live capture has no meaningful position.
		return 0
	}

	sampleRate := p.sampleRateAtomic.Load()

	if sampleRate == 0 {
		return 0
	}
	return float64(p.position.Load()) / float64(sampleRate)
}

// GetDuration returns the total duration in seconds
func (p *Player) GetDuration() float64 {
	sampleRate := p.sampleRateAtomic.Load()
	if sampleRate == 0 {
		return 0
	}
	return float64(p.totalSamplesAtomic.Load()) / float64(sampleRate)
}

// IsPlaying returns true if currently playing
func (p *Player) IsPlaying() bool {
	return p.playing.Load() && !p.paused.Load()
}

// IsPaused returns true if paused
func (p *Player) IsPaused() bool {
	return p.paused.Load()
}

// SetOnFinished sets the callback for when playback finishes
func (p *Player) SetOnFinished(callback func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.onFinished = callback
}

// StartProgressReporting starts a goroutine that reports progress
func (p *Player) StartProgressReporting(interval time.Duration, callback func(position, duration float64)) {
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for range ticker.C {
			if !p.playing.Load() {
				return
			}

			callback(p.GetPosition(), p.GetDuration())
		}
	}()
}

// Helper function
func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func defaultEqualizerConfig() equalizerConfig {
	cfg := equalizerConfig{
		active: false,
		preamp: 1,
	}
	for i := 0; i < equalizerBandCount; i++ {
		cfg.coefficients[i] = identityBiquad()
	}
	return cfg
}

func (p *Player) rebuildEqualizerConfig(sampleRate int) {
	if sampleRate <= 0 {
		sampleRate = 44100
	}

	p.eqSettingsMu.RLock()
	settings := p.eqSettings
	p.eqSettingsMu.RUnlock()

	cfg := defaultEqualizerConfig()
	if !settings.active {
		p.eqConfig.Store(cfg)
		return
	}

	cfg.active = true
	cfg.preamp = float32(math.Pow(10, settings.preampDB/20))
	for bandIndex := 0; bandIndex < equalizerBandCount; bandIndex++ {
		frequency := limitFrequency(equalizerFrequencies[bandIndex], sampleRate)
		gainDB := settings.bandDB[bandIndex]
		switch {
		case bandIndex == 0:
			cfg.coefficients[bandIndex] = makeLowShelfCoefficients(sampleRate, frequency, equalizerShelfSlope, gainDB)
		case bandIndex == equalizerBandCount-1:
			cfg.coefficients[bandIndex] = makeHighShelfCoefficients(sampleRate, frequency, equalizerShelfSlope, gainDB)
		default:
			cfg.coefficients[bandIndex] = makePeakingCoefficients(sampleRate, frequency, equalizerDefaultQ, gainDB)
		}
	}

	p.eqConfig.Store(cfg)
}

func limitFrequency(frequency float64, sampleRate int) float64 {
	minimum := 10.0
	nyquist := float64(sampleRate) / 2
	maximum := nyquist * 0.95
	if maximum < minimum {
		maximum = minimum
	}
	return clampFloat64(frequency, minimum, maximum)
}

func makePeakingCoefficients(sampleRate int, frequency, q, gainDB float64) biquadCoefficients {
	if math.Abs(gainDB) < 0.0001 {
		return identityBiquad()
	}
	if q <= 0 {
		q = equalizerDefaultQ
	}

	omega := 2 * math.Pi * frequency / float64(sampleRate)
	sinOmega := math.Sin(omega)
	cosOmega := math.Cos(omega)
	alpha := sinOmega / (2 * q)
	a := math.Pow(10, gainDB/40)

	b0 := 1 + alpha*a
	b1 := -2 * cosOmega
	b2 := 1 - alpha*a
	a0 := 1 + alpha/a
	a1 := -2 * cosOmega
	a2 := 1 - alpha/a

	return normaliseBiquad(b0, b1, b2, a0, a1, a2)
}

func makeLowShelfCoefficients(sampleRate int, frequency, slope, gainDB float64) biquadCoefficients {
	if math.Abs(gainDB) < 0.0001 {
		return identityBiquad()
	}
	if slope <= 0 {
		slope = equalizerShelfSlope
	}

	omega := 2 * math.Pi * frequency / float64(sampleRate)
	sinOmega := math.Sin(omega)
	cosOmega := math.Cos(omega)
	a := math.Pow(10, gainDB/40)
	alpha := sinOmega / 2 * math.Sqrt((a+1/a)*(1/slope-1)+2)
	beta := 2 * math.Sqrt(a) * alpha

	b0 := a * ((a + 1) - (a-1)*cosOmega + beta)
	b1 := 2 * a * ((a - 1) - (a+1)*cosOmega)
	b2 := a * ((a + 1) - (a-1)*cosOmega - beta)
	a0 := (a + 1) + (a-1)*cosOmega + beta
	a1 := -2 * ((a - 1) + (a+1)*cosOmega)
	a2 := (a + 1) + (a-1)*cosOmega - beta

	return normaliseBiquad(b0, b1, b2, a0, a1, a2)
}

func makeHighShelfCoefficients(sampleRate int, frequency, slope, gainDB float64) biquadCoefficients {
	if math.Abs(gainDB) < 0.0001 {
		return identityBiquad()
	}
	if slope <= 0 {
		slope = equalizerShelfSlope
	}

	omega := 2 * math.Pi * frequency / float64(sampleRate)
	sinOmega := math.Sin(omega)
	cosOmega := math.Cos(omega)
	a := math.Pow(10, gainDB/40)
	alpha := sinOmega / 2 * math.Sqrt((a+1/a)*(1/slope-1)+2)
	beta := 2 * math.Sqrt(a) * alpha

	b0 := a * ((a + 1) + (a-1)*cosOmega + beta)
	b1 := -2 * a * ((a - 1) + (a+1)*cosOmega)
	b2 := a * ((a + 1) + (a-1)*cosOmega - beta)
	a0 := (a + 1) - (a-1)*cosOmega + beta
	a1 := 2 * ((a - 1) - (a+1)*cosOmega)
	a2 := (a + 1) - (a-1)*cosOmega - beta

	return normaliseBiquad(b0, b1, b2, a0, a1, a2)
}

func normaliseBiquad(b0, b1, b2, a0, a1, a2 float64) biquadCoefficients {
	if math.Abs(a0) < 1e-12 {
		return identityBiquad()
	}
	return biquadCoefficients{
		b0: b0 / a0,
		b1: b1 / a0,
		b2: b2 / a0,
		a1: a1 / a0,
		a2: a2 / a0,
	}
}

func identityBiquad() biquadCoefficients {
	return biquadCoefficients{b0: 1}
}

func processBiquadSample(input float64, coeff biquadCoefficients, state *biquadState) float64 {
	output := coeff.b0*input + coeff.b1*state.x1 + coeff.b2*state.x2 - coeff.a1*state.y1 - coeff.a2*state.y2
	state.x2 = state.x1
	state.x1 = input
	state.y2 = state.y1
	state.y1 = output
	return output
}

func sanitiseFinite(value float64) float64 {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0
	}
	return value
}

func clampFloat64(value, minimum, maximum float64) float64 {
	if value < minimum {
		return minimum
	}
	if value > maximum {
		return maximum
	}
	return value
}

// ============ MP3 Decoder ============

type mp3Decoder struct {
	decoder    *mp3.Decoder
	sampleRate int
	channels   int
	length     int64
}

func newMP3Decoder(r io.ReadSeeker) (*mp3Decoder, error) {
	dec, err := mp3.NewDecoder(r)
	if err != nil {
		return nil, fmt.Errorf("failed to create MP3 decoder: %w", err)
	}

	return &mp3Decoder{
		decoder:    dec,
		sampleRate: dec.SampleRate(),
		channels:   2,                // MP3 is always stereo from go-mp3
		length:     dec.Length() / 4, // 4 bytes per sample (2 channels * 2 bytes)
	}, nil
}

func (d *mp3Decoder) Read(p []byte) (int, error) {
	return d.decoder.Read(p)
}

func (d *mp3Decoder) SampleRate() int {
	return d.sampleRate
}

func (d *mp3Decoder) Channels() int {
	return d.channels
}

func (d *mp3Decoder) Length() int64 {
	return d.length
}

func (d *mp3Decoder) Seek(sample int64) error {
	offset := sample * int64(d.channels) * 2 // 2 bytes per sample
	_, err := d.decoder.Seek(offset, io.SeekStart)
	return err
}

func (d *mp3Decoder) Close() error {
	return nil
}

// ============ WAV Decoder ============

type wavDecoder struct {
	reader        io.ReadSeeker
	decoder       *wav.Decoder
	sampleRate    int
	channels      int
	bitsPerSample int
	length        int64
	pcmDataStart  int64
	pcmDataBytes  int64
	bytesPerFrame int64
	buffer        *audio.IntBuffer
}

func newWAVDecoder(r io.ReadSeeker) (*wavDecoder, error) {
	dec := wav.NewDecoder(r)
	if !dec.IsValidFile() {
		return nil, errors.New("invalid WAV file")
	}

	format := dec.Format()
	bytesPerSample := (int(dec.BitDepth) + 7) / 8
	if bytesPerSample == 0 {
		bytesPerSample = 2 // Default to 16-bit
	}

	if err := dec.FwdToPCM(); err != nil {
		return nil, fmt.Errorf("failed to parse WAV PCM chunk: %w", err)
	}

	pcmStart, err := dec.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve WAV PCM start: %w", err)
	}

	pcmLen := dec.PCMLen()
	bytesPerFrame := int64(bytesPerSample * format.NumChannels)
	length := int64(0)
	if bytesPerFrame > 0 {
		length = int64(pcmLen) / bytesPerFrame
	}

	return &wavDecoder{
		reader:        r,
		decoder:       dec,
		sampleRate:    int(format.SampleRate),
		channels:      int(format.NumChannels),
		bitsPerSample: int(dec.BitDepth),
		length:        length,
		pcmDataStart:  pcmStart,
		pcmDataBytes:  int64(pcmLen),
		bytesPerFrame: bytesPerFrame,
		buffer:        &audio.IntBuffer{Data: make([]int, 4096)},
	}, nil
}

func (d *wavDecoder) Read(p []byte) (int, error) {
	n, err := d.decoder.PCMBuffer(d.buffer)
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, io.EOF
	}

	// Convert int samples to bytes
	bytesWritten := 0
	for i := 0; i < n && bytesWritten+1 < len(p); i++ {
		sample := wavSampleToInt16(d.buffer.Data[i], d.bitsPerSample)
		p[bytesWritten] = byte(sample)
		p[bytesWritten+1] = byte(sample >> 8)
		bytesWritten += 2
	}

	return bytesWritten, nil
}

func wavSampleToInt16(sample int, bitDepth int) int16 {
	if bitDepth <= 0 {
		return int16(clamp(sample, -32768, 32767))
	}

	switch {
	case bitDepth == 8:
		// WAV 8-bit PCM is unsigned (0..255). Center and scale to int16 range.
		scaled := (sample - 128) << 8
		return int16(clamp(scaled, -32768, 32767))
	case bitDepth < 16:
		shift := 16 - bitDepth
		scaled := sample << shift
		return int16(clamp(scaled, -32768, 32767))
	case bitDepth > 16:
		shift := bitDepth - 16
		scaled := sample >> shift
		return int16(clamp(scaled, -32768, 32767))
	default:
		return int16(clamp(sample, -32768, 32767))
	}
}

func clamp(v, minV, maxV int) int {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

func (d *wavDecoder) SampleRate() int {
	return d.sampleRate
}

func (d *wavDecoder) Channels() int {
	return d.channels
}

func (d *wavDecoder) Length() int64 {
	return d.length
}

func (d *wavDecoder) Seek(sample int64) error {
	if d.bytesPerFrame <= 0 {
		return errors.New("invalid WAV bytes per frame")
	}

	if sample < 0 {
		sample = 0
	}
	if sample > d.length {
		sample = d.length
	}

	// Convert target sample index into absolute position from PCM chunk start.
	offset := sample * d.bytesPerFrame
	if offset < 0 {
		offset = 0
	}
	if offset > d.pcmDataBytes {
		offset = d.pcmDataBytes
	}

	targetPos := d.pcmDataStart + offset
	if _, err := d.reader.Seek(targetPos, io.SeekStart); err != nil {
		return fmt.Errorf("failed to seek WAV: %w", err)
	}

	remaining := d.pcmDataBytes - offset
	if remaining < 0 {
		remaining = 0
	}

	d.decoder.PCMChunk = &riff.Chunk{
		ID:   riff.DataFormatID,
		Size: int(remaining),
		R:    io.LimitReader(d.reader, remaining),
	}

	return nil
}

func (d *wavDecoder) Close() error {
	return nil
}

// ============ FFmpeg Decoder (M4A/MP4/AAC/OGG) ============

type ffmpegDecoder struct {
	filePath   string
	sampleRate int
	channels   int
	length     int64
	cmd        *exec.Cmd
	stdout     io.ReadCloser
}

func newFFmpegDecoder(filePath string) (*ffmpegDecoder, error) {
	const outputSampleRate = 44100
	const outputChannels = 2

	d := &ffmpegDecoder{
		filePath:   filePath,
		sampleRate: outputSampleRate,
		channels:   outputChannels,
	}

	if durationSec, ok := probeDurationSeconds(filePath); ok && durationSec > 0 {
		d.length = int64(durationSec * float64(outputSampleRate))
	}

	if err := d.startAt(0); err != nil {
		return nil, err
	}

	return d, nil
}

func isExecutablePath(path string) bool {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return false
	}
	info, err := os.Stat(trimmed)
	if err != nil || info.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode().Perm()&0o111 != 0
}

func commandBinaryName(name string) string {
	if runtime.GOOS == "windows" && !strings.HasSuffix(strings.ToLower(name), ".exe") {
		return name + ".exe"
	}
	return name
}

func buildCommandFallbackCandidates(name string) []string {
	binaryName := commandBinaryName(name)
	candidates := make([]string, 0, 8)

	executablePath, err := os.Executable()
	if err == nil {
		executableDir := filepath.Dir(executablePath)
		candidates = append(candidates,
			filepath.Clean(filepath.Join(executableDir, "..", "Resources", "bin", binaryName)),
			filepath.Clean(filepath.Join(executableDir, "..", "Resources", binaryName)),
		)
	}

	candidates = append(candidates,
		filepath.Join("/opt/homebrew/bin", binaryName),
		filepath.Join("/usr/local/bin", binaryName),
		filepath.Join("/opt/local/bin", binaryName),
		filepath.Join("/usr/bin", binaryName),
		filepath.Join("/bin", binaryName),
	)

	return candidates
}

func resolveCommandPath(name string) (string, error) {
	if cachedPath, ok := resolvedCommandPaths.Load(name); ok {
		if path, ok := cachedPath.(string); ok && isExecutablePath(path) {
			return path, nil
		}
		resolvedCommandPaths.Delete(name)
	}

	if name == "ffmpeg" && isExecutablePath(loadFFmpegPath()) {
		resolvedCommandPaths.Store(name, loadFFmpegPath())
		return loadFFmpegPath(), nil
	}
	if name == "ffprobe" && isExecutablePath(loadFFprobePath()) {
		resolvedCommandPaths.Store(name, loadFFprobePath())
		return loadFFprobePath(), nil
	}

	path, err := exec.LookPath(name)
	if err == nil && isExecutablePath(path) {
		resolvedCommandPaths.Store(name, path)
		return path, nil
	}

	for _, candidate := range buildCommandFallbackCandidates(name) {
		if !isExecutablePath(candidate) {
			continue
		}
		resolvedCommandPaths.Store(name, candidate)
		fmt.Printf("[Audio] command fallback resolved: %s -> %s\n", name, candidate)
		return candidate, nil
	}

	return "", fmt.Errorf("%s が見つかりません (PATH=%q)", name, os.Getenv("PATH"))
}

func probeDurationSeconds(filePath string) (float64, bool) {
	ffprobePath, err := resolveCommandPath("ffprobe")
	if err != nil {
		return 0, false
	}

	cmd := exec.Command(
		ffprobePath,
		"-v", "error",
		"-show_entries", "format=duration",
		"-of", "default=noprint_wrappers=1:nokey=1",
		filePath,
	)
	out, err := cmd.Output()
	if err != nil {
		return 0, false
	}

	s := strings.TrimSpace(string(out))
	if s == "" || s == "N/A" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v <= 0 {
		return 0, false
	}
	return v, true
}

func (d *ffmpegDecoder) startAt(seconds float64) error {
	ffmpegPath, err := resolveCommandPath("ffmpeg")
	if err != nil {
		return err
	}

	args := []string{"-hide_banner", "-loglevel", "error"}
	if seconds > 0 {
		args = append(args, "-ss", fmt.Sprintf("%.3f", seconds))
	}
	args = append(args,
		"-i", d.filePath,
		"-vn",
		"-f", "s16le",
		"-acodec", "pcm_s16le",
		"-ac", strconv.Itoa(d.channels),
		"-ar", strconv.Itoa(d.sampleRate),
		"-",
	)

	cmd := exec.Command(ffmpegPath, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("failed to open ffmpeg stdout: %w", err)
	}
	cmd.Stderr = io.Discard

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to start ffmpeg: %w", err)
	}

	d.cmd = cmd
	d.stdout = stdout
	return nil
}

func (d *ffmpegDecoder) stopProcess() {
	if d.stdout != nil {
		_ = d.stdout.Close()
		d.stdout = nil
	}
	if d.cmd != nil {
		if d.cmd.Process != nil {
			_ = d.cmd.Process.Kill()
		}
		_ = d.cmd.Wait()
		d.cmd = nil
	}
}

func (d *ffmpegDecoder) Read(p []byte) (int, error) {
	if d.stdout == nil {
		return 0, io.EOF
	}

	n, err := d.stdout.Read(p)
	if err == io.EOF {
		d.stopProcess()
	}
	return n, err
}

func (d *ffmpegDecoder) SampleRate() int {
	return d.sampleRate
}

func (d *ffmpegDecoder) Channels() int {
	return d.channels
}

func (d *ffmpegDecoder) Length() int64 {
	return d.length
}

func (d *ffmpegDecoder) Seek(sample int64) error {
	if sample < 0 {
		sample = 0
	}
	seconds := float64(sample) / float64(d.sampleRate)
	d.stopProcess()
	return d.startAt(seconds)
}

func (d *ffmpegDecoder) Close() error {
	d.stopProcess()
	return nil
}
