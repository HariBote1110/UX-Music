package audio

import "testing"

// A pinned device that is still listed stays pinned after PortAudio is refreshed.
func TestRefreshOutputDevicesKeepsPinnedPresentDevice(t *testing.T) {
	fo := newFakeOutputs(t, "Speakers", "Speakers", "Headphones")
	p := &Player{}
	if err := p.SetDeviceByName("Headphones"); err != nil {
		t.Fatal(err)
	}
	fo.setDevices("Speakers", "Headphones", "USB")
	fo.reinits = 0

	if err := p.RefreshOutputDevices(); err != nil {
		t.Fatal(err)
	}
	if fo.reinits != 1 {
		t.Fatalf("reinits = %d, want 1", fo.reinits)
	}
	if p.FollowsSystemDefault() || p.GetCurrentDevice() != "Headphones" {
		t.Fatalf("pinned device lost: current %q, following %t", p.GetCurrentDevice(), p.FollowsSystemDefault())
	}
}

// A pinned device that has disappeared falls back to the default, but the
// preference is kept so the device can be re-pinned when it returns.
func TestRefreshOutputDevicesFallsBackToDefaultWhenPinnedAbsent(t *testing.T) {
	fo := newFakeOutputs(t, "Speakers", "Speakers", "Headphones")
	p := &Player{}
	if err := p.SetDeviceByName("Headphones"); err != nil {
		t.Fatal(err)
	}
	fo.setDevices("Speakers", "USB")
	fo.def = "USB"

	if err := p.RefreshOutputDevices(); err != nil {
		t.Fatal(err)
	}
	if !p.FollowsSystemDefault() || p.GetCurrentDevice() != "USB" {
		t.Fatalf("expected default fallback: current %q, following %t", p.GetCurrentDevice(), p.FollowsSystemDefault())
	}
	fo.setDevices("Speakers", "USB", "Headphones")
	if pinned, err := p.ReconcilePreferredDevice(); err != nil || !pinned {
		t.Fatalf("preference not kept: pinned %t, err %v", pinned, err)
	}
}

// While playing, a refresh moves to the re-resolved device and restores the position.
func TestRefreshOutputDevicesKeepsPlaybackPosition(t *testing.T) {
	fo := newFakeOutputs(t, "Speakers", "Speakers", "Headphones")
	p := &Player{}
	if err := p.SetDeviceByName("Headphones"); err != nil {
		t.Fatal(err)
	}
	oldStream, newStream := &fakeAudioStream{}, &fakeAudioStream{}
	p.stream = oldStream
	p.decoder = fakeDecoder{onSeek: func(int64) error { return nil }}
	p.sampleRate, p.totalSamples = 44100, 44100*60
	p.publishPlaybackState(44100, p.totalSamples, 44100*12, false)
	p.playing.Store(true)
	p.openOutputStream = func() (audioStream, error) { return newStream, nil }
	fo.setDevices("Speakers", "Headphones", "USB")

	if err := p.RefreshOutputDevices(); err != nil {
		t.Fatal(err)
	}
	if oldStream.stops != 1 || oldStream.closes != 1 {
		t.Fatal("old stream not closed")
	}
	if !p.playing.Load() || p.GetCurrentDevice() != "Headphones" {
		t.Fatalf("playback not resumed on Headphones: playing %t, device %q", p.playing.Load(), p.GetCurrentDevice())
	}
	if p.GetPosition() != 12 {
		t.Fatalf("position = %v, want 12", p.GetPosition())
	}
}

// While stopped, a refresh reloads the device list and starts nothing.
func TestRefreshOutputDevicesWhenStoppedOnlyRefreshes(t *testing.T) {
	fo := newFakeOutputs(t, "Speakers", "Speakers")
	p := &Player{}
	fo.setDevices("Speakers", "Headphones")
	fo.def = "Headphones"
	fo.reinits = 0

	if err := p.RefreshOutputDevices(); err != nil {
		t.Fatal(err)
	}
	if fo.reinits != 1 || p.playing.Load() || p.GetCurrentDevice() != "Headphones" {
		t.Fatalf("reinits=%d playing=%t device=%q", fo.reinits, p.playing.Load(), p.GetCurrentDevice())
	}
}
