package server

import "ux-music-sidecar/internal/nativebridge"

// Spectrum is optional so players without an analyser can still execute audio.
type hostSpectrumSource interface {
	GetFrequencyData() []uint8
	OutputRMS() float64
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
