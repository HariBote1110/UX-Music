//go:build uxm_ctest

package main

/*
#include <uxcore_v2.h>
*/
import "C"

import (
	"context"
	"sync"

	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/config"
	"ux-music-sidecar/internal/instancelock"
	"ux-music-sidecar/internal/nativebridge"
	"ux-music-sidecar/pkg/audio"
	"ux-music-sidecar/server"
)

// This archive-only fixture never creates an audio device or a GUI.
type ctestPlayer struct {
	sync.Mutex
	snapshot audio.PlaybackSnapshot
}

var ctestAudio ctestPlayer
var ctestRelease func()
var ctestWithoutHost bool
var ctestBins = []uint8{0, 39, 127, 255}

func (p *ctestPlayer) Play(string, float64) error {
	p.Lock()
	defer p.Unlock()
	p.snapshot = audio.PlaybackSnapshot{Playing: true, Position: 19.25, Duration: 183.5, Generation: p.snapshot.Generation + 1}
	return nil
}
func (p *ctestPlayer) Stop() error {
	p.Lock()
	defer p.Unlock()
	p.snapshot.Playing = false
	return nil
}
func (p *ctestPlayer) Pause() error { return p.Stop() }
func (p *ctestPlayer) Resume() error {
	p.Lock()
	defer p.Unlock()
	p.snapshot.Playing = true
	return nil
}
func (p *ctestPlayer) Seek(v float64) error {
	p.Lock()
	defer p.Unlock()
	p.snapshot.Position = v
	return nil
}
func (*ctestPlayer) SetVolume(float64)            {}
func (*ctestPlayer) SetNormalisationGain(float64) {}
func (*ctestPlayer) SetOnFinished(func())         {}
func (p *ctestPlayer) Snapshot() audio.PlaybackSnapshot {
	p.Lock()
	defer p.Unlock()
	return p.snapshot
}
func (*ctestPlayer) GetFrequencyData() []uint8 { return append([]uint8(nil), ctestBins...) }
func (*ctestPlayer) OutputRMS() float64        { return 0.42 }

func init() {
	startNativeGUI = func(platform application.PlatformService) (*server.APIRuntime, int32) {
		initialise()
		if code := acquireInstanceLock("gui"); code != 0 {
			return nil, code
		}
		options := server.APIRuntimeOptions{DataDir: config.GetUserDataPath(), Ports: application.Deps{Platform: platform}}
		if !ctestWithoutHost {
			_ = ctestAudio.Play("fixture.flac", 1)
			options.HostPlayer = &ctestAudio
		}
		r, err := server.NewAPIRuntime(context.Background(), options)
		if err != nil {
			releaseInstanceLock()
			return nil, nativebridge.Failed
		}
		return r, nativebridge.OK
	}
}

//export ctest_hold_lock
func ctest_hold_lock() C.int {
	initialise()
	var err error
	ctestRelease, err = instancelock.Acquire(config.GetUserDataPath(), instancelock.Holder{App: "ctest", Mode: "gui"})
	if err != nil {
		return 1
	}
	return 0
}

//export ctest_release_lock
func ctest_release_lock() {
	if ctestRelease != nil {
		ctestRelease()
		ctestRelease = nil
	}
}

//export ctest_expected_clock
func ctest_expected_clock(out *C.uxm_clock_t) {
	s := ctestAudio.Snapshot()
	out.generation = C.uint64_t(s.Generation)
	out.positionSeconds = C.double(s.Position)
	out.durationSeconds = C.double(s.Duration)
	if s.Playing {
		out.rate = 1
	} else {
		out.rate = 0
	}
}

//export ctest_expected_bin
func ctest_expected_bin(i C.int) C.float { return C.float(float32(ctestBins[int(i)]) / 255) }

//export ctest_expected_bins
func ctest_expected_bins() C.int { return C.int(len(ctestBins)) }

//export ctest_expected_rms
func ctest_expected_rms() C.double { return C.double(ctestAudio.OutputRMS()) }

//export ctest_mode_off
func ctest_mode_off() { ctestWithoutHost = true }
