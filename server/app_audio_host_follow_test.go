package server

import (
	"context"
	"errors"
	"testing"

	"ux-music-sidecar/pkg/audio"
)

// A host-owned executor must still follow the system default. The legacy
// ownership lock is not taken, because the Player guards itself with mu.
func TestHandleDefaultOutputChangeFollowsWhenHostOwnsPlayback(t *testing.T) {
	original := audioFollowSystemDefaultPlayer
	t.Cleanup(func() { audioFollowSystemDefaultPlayer = original })
	player := &audio.Player{}
	var followed []string
	audioFollowSystemDefaultPlayer = func(p *audio.Player, name string) (bool, error) {
		if p != player {
			t.Fatal("wrong player")
		}
		followed = append(followed, name)
		return true, nil
	}
	app := &App{ctx: context.Background(), audioPlayer: player,
		playCountsEmitter: func(context.Context, string, interface{}) {}}
	appPlaybackOwnership.Lock()
	appPlaybackOwnership.owners[app] = true
	appPlaybackOwnership.Unlock()
	t.Cleanup(func() {
		appPlaybackOwnership.Lock()
		delete(appPlaybackOwnership.owners, app)
		appPlaybackOwnership.Unlock()
	})

	app.handleDefaultOutputChange("Headphones")

	if len(followed) != 1 || followed[0] != "Headphones" {
		t.Fatalf("follow calls = %v, want [Headphones]", followed)
	}
}

// A failed follow is not consumed: the watcher keeps the old default name so
// the next poll sees the change again and retries.
func TestSettleDefaultOutputRetriesFailedFollow(t *testing.T) {
	original := audioFollowSystemDefaultPlayer
	t.Cleanup(func() { audioFollowSystemDefaultPlayer = original })
	calls := 0
	audioFollowSystemDefaultPlayer = func(*audio.Player, string) (bool, error) {
		calls++
		if calls == 1 {
			return false, errors.New("device not ready")
		}
		return true, nil
	}
	app := &App{ctx: context.Background(), audioPlayer: &audio.Player{},
		playCountsEmitter: func(context.Context, string, interface{}) {}}

	if got := app.settleDefaultOutput("Speakers", "Headphones"); got != "Speakers" {
		t.Fatalf("failed follow consumed the change: remembered %q", got)
	}
	if got := app.settleDefaultOutput("Speakers", "Headphones"); got != "Headphones" {
		t.Fatalf("retry did not consume the change: remembered %q", got)
	}
	if got := app.settleDefaultOutput("Headphones", "Headphones"); got != "Headphones" || calls != 2 {
		t.Fatalf("unchanged default followed again: remembered %q, calls %d", got, calls)
	}
}
