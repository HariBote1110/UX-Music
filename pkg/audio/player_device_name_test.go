package audio

import (
	"errors"
	"sort"
	"testing"

	"github.com/gordonklaus/portaudio"
)

// fakeOutputs replaces the PortAudio listing, the default lookup and the
// re-initialisation for one test. Indices follow the order of devices.
type fakeOutputs struct {
	devices []*portaudio.DeviceInfo
	def     string
	reinits int
}

func newFakeOutputs(t *testing.T, def string, names ...string) *fakeOutputs {
	t.Helper()
	f := &fakeOutputs{def: def}
	f.setDevices(names...)
	origList, origDefault, origReinit, origNames := listOutputDevices, defaultOutputDevice, reinitialisePortAudio, systemOutputNames
	t.Cleanup(func() {
		listOutputDevices, defaultOutputDevice, reinitialisePortAudio, systemOutputNames = origList, origDefault, origReinit, origNames
	})
	// CoreAudio mirrors the cached list here, so existing tests see one consistent device set.
	systemOutputNames = func() []string {
		names := make([]string, 0, len(f.devices))
		for _, d := range f.devices {
			names = append(names, d.Name)
		}
		sort.Strings(names)
		return names
	}
	listOutputDevices = func() ([]*portaudio.DeviceInfo, error) { return f.devices, nil }
	defaultOutputDevice = func() (*portaudio.DeviceInfo, error) {
		for _, d := range f.devices {
			if d.Name == f.def {
				return d, nil
			}
		}
		return nil, errors.New("no default output device")
	}
	reinitialisePortAudio = func() error { f.reinits++; return nil }
	return f
}

func (f *fakeOutputs) setDevices(names ...string) {
	f.devices = nil
	for _, n := range names {
		f.devices = append(f.devices, &portaudio.DeviceInfo{Name: n, MaxOutputChannels: 2})
	}
}

func TestSetDeviceByNameReresolvesAfterIndexShift(t *testing.T) {
	fo := newFakeOutputs(t, "A", "A", "B")
	p := &Player{}
	if err := p.SetDeviceByName("B"); err != nil {
		t.Fatal(err)
	}
	if p.GetCurrentDevice() != "B" || p.FollowsSystemDefault() {
		t.Fatalf("after SetDeviceByName: device=%q follows=%t", p.GetCurrentDevice(), p.FollowsSystemDefault())
	}

	// B moves from index 1 to index 0, so the old index would now select A.
	fo.setDevices("B", "A")
	if err := p.RecoverOutput(); err != nil {
		t.Fatal(err)
	}
	if p.GetCurrentDevice() != "B" {
		t.Fatalf("recovery selected %q, want B", p.GetCurrentDevice())
	}
	if fo.reinits != 1 {
		t.Fatalf("reinits = %d, want 1", fo.reinits)
	}
}

func TestSetDeviceByNameAbsentDeviceLeavesPlayerUnchanged(t *testing.T) {
	newFakeOutputs(t, "A", "A")
	p := &Player{}
	if err := p.SetDeviceByName("Gone"); !errors.Is(err, ErrDeviceNotFound) {
		t.Fatalf("error = %v, want ErrDeviceNotFound", err)
	}
	if p.GetCurrentDevice() != "" || !p.FollowsSystemDefault() {
		t.Fatal("absent device changed the player")
	}
}

func TestRecoverOutputFallsBackToDefaultAndKeepsPreference(t *testing.T) {
	fo := newFakeOutputs(t, "A", "A", "B")
	p := &Player{}
	if err := p.SetDeviceByName("B"); err != nil {
		t.Fatal(err)
	}

	fo.setDevices("A")
	if err := p.RecoverOutput(); err != nil {
		t.Fatal(err)
	}
	if p.GetCurrentDevice() != "A" || !p.FollowsSystemDefault() {
		t.Fatalf("fallback: device=%q follows=%t", p.GetCurrentDevice(), p.FollowsSystemDefault())
	}
	if p.preferredName != "B" {
		t.Fatalf("preference = %q, want B kept", p.preferredName)
	}

	// The preferred device returns: the watcher reconciles back onto it.
	fo.setDevices("A", "B")
	pinned, err := p.ReconcilePreferredDevice()
	if err != nil || !pinned {
		t.Fatalf("reconcile = %t, %v; want pinned", pinned, err)
	}
	if p.GetCurrentDevice() != "B" || p.FollowsSystemDefault() {
		t.Fatalf("after reconcile: device=%q follows=%t", p.GetCurrentDevice(), p.FollowsSystemDefault())
	}
}

func TestFollowPreferredDeviceAbsentFollowsDefault(t *testing.T) {
	fo := newFakeOutputs(t, "A", "A")
	p := &Player{}
	pinned, err := p.FollowPreferredDevice("Gone")
	if err != nil || pinned {
		t.Fatalf("FollowPreferredDevice = %t, %v; want not pinned", pinned, err)
	}
	if p.GetCurrentDevice() != "A" || !p.FollowsSystemDefault() || p.preferredName != "Gone" {
		t.Fatalf("device=%q follows=%t preference=%q", p.GetCurrentDevice(), p.FollowsSystemDefault(), p.preferredName)
	}

	fo.setDevices("A", "Gone")
	if pinned, err := p.ReconcilePreferredDevice(); err != nil || !pinned || p.GetCurrentDevice() != "Gone" {
		t.Fatalf("reconcile = %t, %v, device %q", pinned, err, p.GetCurrentDevice())
	}
}

func TestSetDeviceDefaultClearsDevicePreference(t *testing.T) {
	newFakeOutputs(t, "A", "A", "B")
	p := &Player{}
	if err := p.SetDeviceByName("B"); err != nil {
		t.Fatal(err)
	}
	if err := p.SetDevice("default"); err != nil {
		t.Fatal(err)
	}
	if p.preferredName != "" {
		t.Fatalf("preference = %q after following the default", p.preferredName)
	}
}
