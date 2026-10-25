package audio

import (
	"errors"
	"testing"

	"github.com/gordonklaus/portaudio"
)

func newDefaultSwitchPlayer() (*Player, *int) {
	calls := new(int)
	p := &Player{currentDevice: &portaudio.DeviceInfo{Name: "Speakers"}}
	p.selectOutputDevice = func(id string) (*portaudio.DeviceInfo, error) {
		*calls++
		name := "Headphones"
		if id != "default" {
			name = "Explicit"
		}
		return &portaudio.DeviceInfo{Name: name}, nil
	}
	return p, calls
}

func TestPlayerDefaultFollowMode(t *testing.T) {
	p, calls := newDefaultSwitchPlayer()
	if !p.FollowsSystemDefault() {
		t.Fatal("new player must follow the default")
	}
	if err := p.SetDevice("1"); err != nil {
		t.Fatal(err)
	}
	if p.FollowsSystemDefault() {
		t.Fatal("explicit selection must disable following")
	}
	if switched, err := p.FollowSystemDefault("Headphones"); err != nil || switched {
		t.Fatalf("explicit device switched: %v, %v", switched, err)
	}
	if *calls != 1 || p.GetCurrentDevice() != "Explicit" {
		t.Fatal("explicit device was replaced")
	}
	if err := p.SetDevice("default"); err != nil {
		t.Fatal(err)
	}
	if !p.FollowsSystemDefault() {
		t.Fatal("default selection must enable following")
	}
	if switched, err := p.FollowSystemDefault("Headphones"); err != nil || switched {
		t.Fatalf("same default switched: %v, %v", switched, err)
	}
	if *calls != 2 {
		t.Fatalf("unexpected device selections: %d", *calls)
	}
}

func TestFollowSystemDefaultPreservesPlayback(t *testing.T) {
	for _, state := range []string{"playing", "paused", "stopped"} {
		t.Run(state, func(t *testing.T) {
			p, calls := newDefaultSwitchPlayer()
			oldStream, newStream := &fakeAudioStream{}, &fakeAudioStream{}
			var sought int64
			decoder := fakeDecoder{onSeek: func(sample int64) error { sought = sample; return nil }}
			p.stream, p.decoder = oldStream, decoder
			p.sampleRate, p.totalSamples = 44100, 44100*60
			p.publishPlaybackState(44100, p.totalSamples, 44100*12, false)
			p.playing.Store(state != "stopped")
			p.paused.Store(state == "paused")
			p.openOutputStream = func() (audioStream, error) { return newStream, nil }
			switched, err := p.FollowSystemDefault("Headphones")
			if err != nil || !switched {
				t.Fatalf("switch: %v, %v", switched, err)
			}
			if *calls != 1 || p.GetCurrentDevice() != "Headphones" || !p.FollowsSystemDefault() {
				t.Fatal("default selection lost")
			}
			if oldStream.stops != 1 || oldStream.closes != 1 {
				t.Fatal("old stream not closed")
			}
			if p.GetPosition() != 12 {
				t.Fatalf("position = %v", p.GetPosition())
			}
			if state == "playing" {
				if newStream.starts != 1 || sought != 44100*12 || !p.IsPlaying() {
					t.Fatal("playback was not restored")
				}
			} else if newStream.starts != 0 {
				t.Fatal("inactive player started playback")
			}
			if state == "paused" {
				if !p.IsPaused() {
					t.Fatal("pause lost")
				}
				if err := p.Resume(); err != nil {
					t.Fatal(err)
				}
				if newStream.starts != 1 || p.IsPaused() {
					t.Fatal("paused stream cannot resume")
				}
			}
		})
	}
}

func TestFollowSystemDefaultSelectionError(t *testing.T) {
	p, _ := newDefaultSwitchPlayer()
	want := errors.New("rescan failed")
	p.selectOutputDevice = func(string) (*portaudio.DeviceInfo, error) { return nil, want }
	if switched, err := p.FollowSystemDefault("Headphones"); switched || !errors.Is(err, want) {
		t.Fatalf("switch: %v, %v", switched, err)
	}
	if !p.FollowsSystemDefault() {
		t.Fatal("error disabled following")
	}
}

func TestFollowSystemDefaultExplicitSelectionWins(t *testing.T) {
	p, _ := newDefaultSwitchPlayer()
	entered, release := make(chan struct{}), make(chan struct{})
	p.selectOutputDevice = func(id string) (*portaudio.DeviceInfo, error) {
		if id == "default" {
			close(entered)
			<-release
		}
		return &portaudio.DeviceInfo{Name: id}, nil
	}
	followDone := make(chan error, 1)
	go func() { _, err := p.FollowSystemDefault("Headphones"); followDone <- err }()
	<-entered
	explicitDone := make(chan error, 1)
	go func() { explicitDone <- p.SetDevice("1") }()
	close(release)
	if err := <-followDone; err != nil {
		t.Fatal(err)
	}
	if err := <-explicitDone; err != nil {
		t.Fatal(err)
	}
	if p.FollowsSystemDefault() || p.GetCurrentDevice() != "1" {
		t.Fatal("explicit selection lost")
	}
	if switched, err := p.FollowSystemDefault("Headphones"); switched || err != nil {
		t.Fatalf("explicit choice overridden: %v, %v", switched, err)
	}
}
