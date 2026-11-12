package audio

import (
	"errors"
	"sort"
	"testing"

	"github.com/gordonklaus/portaudio"
)

// lazyOutputs keeps PortAudio's cached list apart from the live CoreAudio list.
// A re-initialisation copies the live list into the cache, unless keepStale is
// set, which models a re-initialisation that does not surface the device.
type lazyOutputs struct {
	live, cached []string
	reinits      int
	keepStale    bool
}

func newLazyOutputs(t *testing.T, names ...string) *lazyOutputs {
	t.Helper()
	l := &lazyOutputs{live: names, cached: names}
	origList, origDefault, origReinit, origNames := listOutputDevices, defaultOutputDevice, reinitialisePortAudio, systemOutputNames
	t.Cleanup(func() {
		listOutputDevices, defaultOutputDevice, reinitialisePortAudio, systemOutputNames = origList, origDefault, origReinit, origNames
	})
	listOutputDevices = func() ([]*portaudio.DeviceInfo, error) {
		var out []*portaudio.DeviceInfo
		for _, n := range l.cached {
			out = append(out, &portaudio.DeviceInfo{Name: n, MaxOutputChannels: 2})
		}
		return out, nil
	}
	defaultOutputDevice = func() (*portaudio.DeviceInfo, error) {
		if len(l.cached) == 0 {
			return nil, errors.New("no default output device")
		}
		return &portaudio.DeviceInfo{Name: l.cached[0]}, nil
	}
	reinitialisePortAudio = func() error {
		l.reinits++
		if !l.keepStale {
			l.cached = append([]string(nil), l.live...)
		}
		return nil
	}
	systemOutputNames = func() []string {
		names := append([]string(nil), l.live...)
		sort.Strings(names)
		return names
	}
	return l
}

// plug adds a device to the live CoreAudio list only.
func (l *lazyOutputs) plug(name string) {
	l.live = append(l.live, name)
}

// E4: a name in PortAudio's cache resolves without re-initialising.
func TestSetDeviceByNameUsesCachedListWithoutReinit(t *testing.T) {
	l := newLazyOutputs(t, "Speakers", "Headphones")
	p := &Player{}
	if err := p.SetDeviceByName("Headphones"); err != nil {
		t.Fatal(err)
	}
	if l.reinits != 0 || p.GetCurrentDevice() != "Headphones" {
		t.Fatalf("reinits=%d device=%q", l.reinits, p.GetCurrentDevice())
	}
}

// E4: a name only CoreAudio lists triggers exactly one re-initialisation, then resolves.
func TestSetDeviceByNameReinitialisesOnceWhenOnlyCoreAudioListsIt(t *testing.T) {
	l := newLazyOutputs(t, "Speakers")
	l.plug("USB")
	p := &Player{}
	if err := p.SetDeviceByName("USB"); err != nil {
		t.Fatal(err)
	}
	if l.reinits != 1 || p.GetCurrentDevice() != "USB" || p.FollowsSystemDefault() {
		t.Fatalf("reinits=%d device=%q follows=%t", l.reinits, p.GetCurrentDevice(), p.FollowsSystemDefault())
	}
}

// E4: a name CoreAudio does not list is not found, and PortAudio and the stream are untouched.
func TestSetDeviceByNameAbsentFromCoreAudioLeavesPortAudioAlone(t *testing.T) {
	l := newLazyOutputs(t, "Speakers")
	p := &Player{}
	stream := &fakeAudioStream{}
	p.stream = stream
	p.playing.Store(true)

	if err := p.SetDeviceByName("Ghost"); !errors.Is(err, ErrDeviceNotFound) {
		t.Fatalf("error = %v, want ErrDeviceNotFound", err)
	}
	if l.reinits != 0 || p.stream != stream || stream.stops != 0 || stream.closes != 0 || !p.playing.Load() {
		t.Fatalf("player touched: reinits=%d stops=%d closes=%d playing=%t", l.reinits, stream.stops, stream.closes, p.playing.Load())
	}
}

// E4: when CoreAudio lists a name that PortAudio still cannot see after one
// re-initialisation, the result is ErrDeviceNotFound and the player keeps playing
// on the device it was using.
func TestSetDeviceByNameFailedReinitRestoresPlayback(t *testing.T) {
	l := newLazyOutputs(t, "Speakers")
	p := &Player{}
	if err := p.SetDeviceByName("Speakers"); err != nil {
		t.Fatal(err)
	}
	oldStream, newStream := &fakeAudioStream{}, &fakeAudioStream{}
	p.stream = oldStream
	p.decoder = fakeDecoder{onSeek: func(int64) error { return nil }}
	p.sampleRate, p.totalSamples = 44100, 44100*60
	p.publishPlaybackState(44100, p.totalSamples, 44100*12, false)
	p.playing.Store(true)
	p.openOutputStream = func() (audioStream, error) { return newStream, nil }

	l.plug("Ghost")
	l.keepStale = true
	if err := p.SetDeviceByName("Ghost"); !errors.Is(err, ErrDeviceNotFound) {
		t.Fatalf("error = %v, want ErrDeviceNotFound", err)
	}
	if l.reinits != 1 {
		t.Fatalf("reinits = %d, want 1", l.reinits)
	}
	if !p.playing.Load() || p.GetCurrentDevice() != "Speakers" || p.stream != newStream {
		t.Fatalf("playback not restored: playing=%t device=%q", p.playing.Load(), p.GetCurrentDevice())
	}
	if p.GetPosition() != 12 {
		t.Fatalf("position = %v, want 12", p.GetPosition())
	}
}

// Reconcile pins to a preferred device that only CoreAudio lists, re-initialising once.
func TestReconcilePreferredDeviceReinitialisesWhenOnlyCoreAudioListsIt(t *testing.T) {
	l := newLazyOutputs(t, "Speakers")
	l.plug("USB")
	p := &Player{preferredName: "USB"}
	pinned, err := p.ReconcilePreferredDevice()
	if err != nil || !pinned {
		t.Fatalf("pinned=%t err=%v", pinned, err)
	}
	if l.reinits != 1 || p.GetCurrentDevice() != "USB" || p.FollowsSystemDefault() {
		t.Fatalf("reinits=%d device=%q follows=%t", l.reinits, p.GetCurrentDevice(), p.FollowsSystemDefault())
	}
}

// Reconcile does not re-initialise for a preferred device CoreAudio does not list.
func TestReconcilePreferredDeviceAbsentFromCoreAudioDoesNotReinitialise(t *testing.T) {
	l := newLazyOutputs(t, "Speakers")
	p := &Player{preferredName: "USB"}
	pinned, err := p.ReconcilePreferredDevice()
	if err != nil || pinned || l.reinits != 0 {
		t.Fatalf("pinned=%t err=%v reinits=%d", pinned, err, l.reinits)
	}
}

// Without a CoreAudio reading, reconcile uses the cached list only and never re-initialises.
func TestReconcilePreferredDeviceWithoutReadingDoesNotReinitialise(t *testing.T) {
	l := newLazyOutputs(t, "Speakers")
	l.plug("USB")
	systemOutputNames = func() []string { return nil }
	p := &Player{preferredName: "USB"}
	pinned, err := p.ReconcilePreferredDevice()
	if err != nil || pinned || l.reinits != 0 {
		t.Fatalf("pinned=%t err=%v reinits=%d", pinned, err, l.reinits)
	}
}
