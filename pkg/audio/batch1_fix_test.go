package audio

import (
	"errors"
	"testing"
	"time"

	"github.com/gordonklaus/portaudio"
)

// F472: when opening the output stream fails, startDecodedPlayback must not
// leave decoder channels behind that nothing will ever close — the next
// shutdown would wait on decoderDone forever.
func TestStartDecodedPlaybackStreamFailureDoesNotHangShutdown(t *testing.T) {
	p := &Player{}
	p.decoder = fakeDecoder{}
	p.openOutputStream = func() (audioStream, error) { return nil, errors.New("no device") }
	if err := p.startDecodedPlayback("track.flac", false); err == nil {
		t.Fatal("expected the stream error to surface")
	}
	done := make(chan struct{})
	go func() {
		p.shutdownDecoderGoroutine()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdownDecoderGoroutine hung after a failed stream open")
	}
}

// F477/F478: RecoverOutput and RefreshOutputDevices must close the open
// stream before reinitialising PortAudio; terminating PortAudio under an
// open stream is undefined. resolveNamedLocked already closes first.
func TestReinitPathsCloseStreamBeforeReinitialise(t *testing.T) {
	originalReinit := reinitialisePortAudio
	originalList := listOutputDevices
	t.Cleanup(func() {
		reinitialisePortAudio = originalReinit
		listOutputDevices = originalList
	})
	listOutputDevices = func() ([]*portaudio.DeviceInfo, error) {
		return []*portaudio.DeviceInfo{{Name: "Headphones", MaxOutputChannels: 2, DefaultSampleRate: 48000}}, nil
	}
	for _, tc := range []struct {
		name string
		run  func(*Player) error
	}{
		{"RecoverOutput", func(p *Player) error { return p.RecoverOutput() }},
		{"RefreshOutputDevices", func(p *Player) error { return p.RefreshOutputDevices() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stream := &fakeAudioStream{}
			closedBeforeReinit := false
			reinitialisePortAudio = func() error {
				closedBeforeReinit = stream.closes > 0
				return nil
			}
			p := &Player{}
			p.preferredName = "Headphones"
			p.stream = stream
			p.selectOutputDevice = func(string) (*portaudio.DeviceInfo, error) {
				return &portaudio.DeviceInfo{Name: "Headphones"}, nil
			}
			if err := tc.run(p); err != nil {
				t.Fatal(err)
			}
			if !closedBeforeReinit {
				t.Fatal("PortAudio was reinitialised while the stream was still open")
			}
		})
	}
}

// F479/F473: a negative ringAvailable (a seek reset the counters while a
// callback was mid-flight) must never reach the silence-fill loop as a
// negative start index — that panics the real-time callback.
func TestProcessAudioNegativeRingAvailableDoesNotPanic(t *testing.T) {
	p := &Player{}
	p.playing.Store(true)
	p.channels = 2
	p.ringBufSize = 1024
	p.ringBuf = make([]float32, 1024)
	p.ringAvailable.Store(-100)
	out := make([]float32, 256)
	p.processAudio(out)
	for i, v := range out {
		if v != 0 {
			t.Fatalf("out[%d]=%v, want silence", i, v)
		}
	}
}
