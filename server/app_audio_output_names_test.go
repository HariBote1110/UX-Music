package server

import (
	"context"
	"errors"
	"testing"

	"ux-music-sidecar/pkg/audio"
)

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
