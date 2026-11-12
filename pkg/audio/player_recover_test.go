package audio

import (
	"errors"
	"reflect"
	"testing"

	"github.com/gordonklaus/portaudio"
)

func TestSetDeviceLockedErrorLeavesPlayerStopped(t *testing.T) {
	p, _ := newDefaultSwitchPlayer()
	want := errors.New("rescan failed")
	p.selectOutputDevice = func(string) (*portaudio.DeviceInfo, error) { return nil, want }
	p.stream = &fakeAudioStream{}
	p.playing.Store(true)
	if err := p.SetDevice("1"); !errors.Is(err, want) {
		t.Fatalf("SetDevice error = %v", err)
	}
	if p.playing.Load() {
		t.Fatal("player still marked playing after the device change failed")
	}
}

// RecoverOutput re-initialises PortAudio and re-resolves the selected device:
// "default" while following the system output, the explicit ID otherwise.
func TestRecoverOutputReresolvesSelectedDevice(t *testing.T) {
	original := reinitialisePortAudio
	t.Cleanup(func() { reinitialisePortAudio = original })
	reinits := 0
	reinitialisePortAudio = func() error { reinits++; return nil }

	p, _ := newDefaultSwitchPlayer()
	var selected []string
	p.selectOutputDevice = func(id string) (*portaudio.DeviceInfo, error) {
		selected = append(selected, id)
		return &portaudio.DeviceInfo{Name: "Headphones"}, nil
	}
	p.playing.Store(true)

	if err := p.RecoverOutput(); err != nil {
		t.Fatal(err)
	}
	// The default lookup re-initialises PortAudio itself, which the stub bypasses.
	if reinits != 0 || !reflect.DeepEqual(selected, []string{"default"}) {
		t.Fatalf("following: reinits=%d selected=%v", reinits, selected)
	}
	if p.playing.Load() {
		t.Fatal("recovery left the player marked playing")
	}

	if err := p.SetDevice("2"); err != nil {
		t.Fatal(err)
	}
	selected, reinits = nil, 0
	if err := p.RecoverOutput(); err != nil {
		t.Fatal(err)
	}
	if reinits != 1 || !reflect.DeepEqual(selected, []string{"2"}) {
		t.Fatalf("explicit: reinits=%d selected=%v", reinits, selected)
	}
}
