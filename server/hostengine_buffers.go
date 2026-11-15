package server

import (
	"ux-music-sidecar/internal/nativebridge"
	"ux-music-sidecar/pkg/audio"
)

// Spectrum is optional so players without an analyser can still execute audio.
type hostSpectrumSource interface {
	GetFrequencyData() []uint8
	OutputRMS() float64
}

// hostWaveformSource is optional. A player that implements it publishes six
// band levels (0..1) through the spectrum channel instead of raw FFT bins.
type hostWaveformSource interface {
	SetOnWaveform(func([audio.WaveformBandCount]float32))
	SetWaveformEnabled(bool)
}

// hostWaveformFor reports whether p exposes the waveform analyser. An
// appHostPlayer always carries the forwarders, so its wrapped player decides.
func hostWaveformFor(p HostPlayer) (hostWaveformSource, bool) {
	inner := p
	if wrapped, ok := p.(*appHostPlayer); ok {
		inner = wrapped.HostPlayer
	}
	if _, ok := inner.(hostWaveformSource); !ok {
		return nil, false
	}
	src, ok := p.(hostWaveformSource)
	return src, ok
}

// attachWaveform registers the analyser callback and enables analysis when the
// player supports it. Called once by newHostEngine before the executor starts.
func (h *hostEngine) attachWaveform() {
	src, ok := hostWaveformFor(h.player)
	if !ok {
		return
	}
	h.waveSource = true
	src.SetOnWaveform(h.onWaveform)
	src.SetWaveformEnabled(true)
}

// releaseWaveform clears the callback and disables analysis. Called by the
// executor as it stops, after the final publish.
func (h *hostEngine) releaseWaveform() {
	if !h.waveSource {
		return
	}
	if src, ok := hostWaveformFor(h.player); ok {
		src.SetOnWaveform(nil)
		src.SetWaveformEnabled(false)
	}
}

// onWaveform runs on the analyser's timer goroutine. It touches only the
// waveform fields and the thread-safe FFT buffer.
func (h *hostEngine) onWaveform(levels [audio.WaveformBandCount]float32) {
	h.waveMu.Lock()
	h.waveLevels = levels
	h.waveMu.Unlock()
	h.nativeFFT.Publish(h.waveGeneration.Load(), levels[:], h.outputRMS())
}

// publishWaveform is the executor's publish path when waveSource is set. The
// analyser never emits zeros, so a paused or stopped snapshot clears them here.
func (h *hostEngine) publishWaveform(snapshot audio.PlaybackSnapshot) {
	h.waveGeneration.Store(snapshot.Generation)
	h.waveMu.Lock()
	if !snapshot.Playing || snapshot.Paused {
		h.waveLevels = [audio.WaveformBandCount]float32{}
	}
	levels := h.waveLevels
	h.waveMu.Unlock()
	h.nativeFFT.Publish(snapshot.Generation, levels[:], h.outputRMS())
}

// outputRMS reads the player's output level. The player's atomic read is safe from any goroutine.
func (h *hostEngine) outputRMS() float64 {
	if source, ok := h.player.(hostSpectrumSource); ok {
		return source.OutputRMS()
	}
	return 0
}

// NativePlaybackBuffers returns buffers owned by this host executor. A runtime
// without a host has no publisher. Buffers remain readable after shutdown.
func (r *APIRuntime) NativePlaybackBuffers() (*nativebridge.Clock, *nativebridge.FFT) {
	if r.host == nil {
		return nil, nil
	}
	return r.host.nativeClock, r.host.nativeFFT
}

// publishNative is called by the single executor writer, never the audio callback.
func (h *hostEngine) publishNative() {
	if h.nativeClock == nil && h.nativeFFT == nil {
		return
	}
	snapshot := h.player.Snapshot()
	rate := 0.0
	if snapshot.Playing && !snapshot.Paused {
		rate = 1
	}
	if h.nativeClock != nil {
		h.nativeClock.Publish(nativebridge.ClockValue{Generation: snapshot.Generation, Position: snapshot.Position, Duration: snapshot.Duration, Rate: rate, Observed: h.clock().UnixNano()})
	}
	if h.nativeFFT == nil {
		return
	}
	if h.waveSource {
		h.publishWaveform(snapshot)
		return
	}
	var rms float64
	h.spectrum = h.spectrum[:0]
	if source, ok := h.player.(hostSpectrumSource); ok {
		for _, bin := range source.GetFrequencyData() {
			h.spectrum = append(h.spectrum, float32(bin)/255)
		}
		rms = source.OutputRMS()
	}
	h.nativeFFT.Publish(snapshot.Generation, h.spectrum, rms)
}

func (p *appHostPlayer) SetOnWaveform(cb func([audio.WaveformBandCount]float32)) {
	if source, ok := p.HostPlayer.(hostWaveformSource); ok {
		source.SetOnWaveform(cb)
	}
}
func (p *appHostPlayer) SetWaveformEnabled(enabled bool) {
	if source, ok := p.HostPlayer.(hostWaveformSource); ok {
		source.SetWaveformEnabled(enabled)
	}
}

func (p *appHostPlayer) GetFrequencyData() []uint8 {
	if source, ok := p.HostPlayer.(hostSpectrumSource); ok {
		return source.GetFrequencyData()
	}
	return nil
}
func (p *appHostPlayer) OutputRMS() float64 {
	if source, ok := p.HostPlayer.(hostSpectrumSource); ok {
		return source.OutputRMS()
	}
	return 0
}
