package server

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"ux-music-sidecar/pkg/audio"
)

// stubCurrentDevice fixes the device the player reports as in use.
func stubCurrentDevice(t *testing.T, name string) {
	t.Helper()
	original := audioCurrentDevicePlayer
	t.Cleanup(func() { audioCurrentDevicePlayer = original })
	audioCurrentDevicePlayer = func(*audio.Player) string { return name }
}

// E1: the list shows the CoreAudio set when it can be read, else PortAudio's list.
func TestDisplayedOutputNamesPrefersCoreAudioSet(t *testing.T) {
	devices := []audio.Device{{Name: "Speakers"}}
	if got := displayedOutputNames([]string{"USB", "Speakers"}, devices); !reflect.DeepEqual(got, []string{"USB", "Speakers"}) {
		t.Fatalf("CoreAudio set: got %q", got)
	}
	if got := displayedOutputNames(nil, []audio.Device{{Name: "USB"}, {Name: "Speakers"}}); !reflect.DeepEqual(got, []string{"Speakers", "USB"}) {
		t.Fatalf("PortAudio fallback: got %q", got)
	}
}

// E2: a changed CoreAudio set leaves PortAudio and the stream alone while the
// device in use is still listed; the new set is remembered.
func TestSettleSystemOutputNamesSkipsRefreshWhenCurrentDevicePresent(t *testing.T) {
	stubCurrentDevice(t, "Speakers")
	calls := stubOutputRefresh(t, func(*audio.Player) error { return nil })
	app := newOutputNamesApp()

	got := app.settleSystemOutputNames("Speakers", []string{"Speakers", "USB"})
	if *calls != 0 || got != "Speakers\x00USB" {
		t.Fatalf("present device: calls %d, remembered %q", *calls, got)
	}
}

// E3: when the device in use disappears, the player refreshes.
func TestSettleSystemOutputNamesRefreshesWhenCurrentDeviceRemoved(t *testing.T) {
	stubCurrentDevice(t, "USB")
	calls := stubOutputRefresh(t, func(*audio.Player) error { return nil })
	app := newOutputNamesApp()

	got := app.settleSystemOutputNames("Speakers\x00USB", []string{"Speakers"})
	if *calls != 1 || got != "Speakers" {
		t.Fatalf("removed device: calls %d, remembered %q", *calls, got)
	}
}

func stubOutputRefresh(t *testing.T, refresh func(*audio.Player) error) *int {
	t.Helper()
	original := audioRefreshOutputDevicesPlayer
	t.Cleanup(func() { audioRefreshOutputDevicesPlayer = original })
	calls := new(int)
	audioRefreshOutputDevicesPlayer = func(p *audio.Player) error {
		*calls++
		return refresh(p)
	}
	return calls
}

func newOutputNamesApp() *App {
	return &App{ctx: context.Background(), audioPlayer: &audio.Player{},
		playCountsEmitter: func(context.Context, string, interface{}) {}}
}

// A changed CoreAudio name set asks the player to refresh its PortAudio list.
func TestSettleSystemOutputNamesRefreshesOnChange(t *testing.T) {
	calls := stubOutputRefresh(t, func(*audio.Player) error { return nil })
	app := newOutputNamesApp()

	remembered := app.settleSystemOutputNames("", []string{"Speakers"})
	if *calls != 1 || remembered != "Speakers" {
		t.Fatalf("change: calls %d, remembered %q", *calls, remembered)
	}
}

// An unchanged name set, or no reading at all, does not refresh.
func TestSettleSystemOutputNamesIgnoresUnchangedOrMissingReading(t *testing.T) {
	calls := stubOutputRefresh(t, func(*audio.Player) error { return nil })
	app := newOutputNamesApp()

	if got := app.settleSystemOutputNames("A\x00B", []string{"A", "B"}); got != "A\x00B" || *calls != 0 {
		t.Fatalf("unchanged: remembered %q, calls %d", got, *calls)
	}
	if got := app.settleSystemOutputNames("A", nil); got != "A" || *calls != 0 {
		t.Fatalf("nil reading: remembered %q, calls %d", got, *calls)
	}
}

// A failed refresh keeps the old name set, so the next poll retries.
func TestSettleSystemOutputNamesRetriesFailedRefresh(t *testing.T) {
	failures := 1
	calls := stubOutputRefresh(t, func(*audio.Player) error {
		if failures > 0 {
			failures--
			return errors.New("reinitialise failed")
		}
		return nil
	})
	app := newOutputNamesApp()

	if got := app.settleSystemOutputNames("A", []string{"A", "USB"}); got != "A" {
		t.Fatalf("failed refresh consumed the change: remembered %q", got)
	}
	if got := app.settleSystemOutputNames("A", []string{"A", "USB"}); got != "A\x00USB" || *calls != 2 {
		t.Fatalf("retry: remembered %q, calls %d", got, *calls)
	}
}

// Host-owned playback refreshes without the legacy ownership lock.
func TestSettleSystemOutputNamesRefreshesWhenHostOwnsPlayback(t *testing.T) {
	calls := stubOutputRefresh(t, func(*audio.Player) error { return nil })
	app := newOutputNamesApp()
	appPlaybackOwnership.Lock()
	appPlaybackOwnership.owners[app] = true
	appPlaybackOwnership.Unlock()
	t.Cleanup(func() {
		appPlaybackOwnership.Lock()
		delete(appPlaybackOwnership.owners, app)
		appPlaybackOwnership.Unlock()
	})

	app.settleSystemOutputNames("", []string{"USB"})
	if *calls != 1 {
		t.Fatalf("host-owned refresh calls = %d, want 1", *calls)
	}
}
