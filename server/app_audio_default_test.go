package server

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"ux-music-sidecar/pkg/audio"
)

func TestHandleDefaultOutputChangeFollowsBeforeEmitting(t *testing.T) {
	for _, outcome := range []string{"switched", "unchanged", "error", "no player"} {
		t.Run(outcome, func(t *testing.T) {
			original := audioFollowSystemDefaultPlayer
			t.Cleanup(func() { audioFollowSystemDefaultPlayer = original })
			var order []string
			player := &audio.Player{}
			audioFollowSystemDefaultPlayer = func(p *audio.Player, name string) (bool, error) {
				if p != player || name != "Headphones" {
					t.Fatal("wrong follow arguments")
				}
				order = append(order, "follow")
				if outcome == "error" {
					return false, errors.New("rescan failed")
				}
				return outcome == "switched", nil
			}
			app := &App{ctx: context.Background(), audioPlayer: player,
				playCountsEmitter: func(_ context.Context, name string, data interface{}) {
					if name != "audio-default-device-changed" || data != nil {
						t.Fatal("unexpected event")
					}
					order = append(order, "emit")
				},
			}
			want := []string{"follow", "emit"}
			if outcome == "no player" {
				app.audioPlayer = nil
				want = []string{"emit"}
			}
			app.handleDefaultOutputChange("Headphones")
			if !reflect.DeepEqual(order, want) {
				t.Fatalf("call order = %v, want %v", order, want)
			}
		})
	}
}

func TestHandleDefaultOutputChangeNotifiesHostOutputsAfterFollow(t *testing.T) {
	original := audioFollowSystemDefaultPlayer
	t.Cleanup(func() { audioFollowSystemDefaultPlayer = original })
	var order []string
	audioFollowSystemDefaultPlayer = func(*audio.Player, string) (bool, error) {
		order = append(order, "follow")
		return true, nil
	}
	app := &App{ctx: context.Background(), audioPlayer: &audio.Player{},
		playCountsEmitter: func(_ context.Context, name string, _ interface{}) {
			order = append(order, "emit")
		},
	}
	app.hostOutputsFingerprint = "Built-in\x00Headphones"
	app.setHostOutputsObserver(func(fingerprint, defaultName string) {
		if fingerprint != "Built-in\x00Headphones" || defaultName != "Headphones" {
			t.Fatalf("observer received fingerprint %q, default %q", fingerprint, defaultName)
		}
		order = append(order, "observe")
	})
	app.handleDefaultOutputChange("Headphones")
	if want := []string{"follow", "emit", "observe"}; !reflect.DeepEqual(order, want) {
		t.Fatalf("call order = %v, want %v", order, want)
	}
}

func TestHandleDefaultOutputChangeWithoutObserverDoesNothingExtra(t *testing.T) {
	original := audioFollowSystemDefaultPlayer
	t.Cleanup(func() { audioFollowSystemDefaultPlayer = original })
	audioFollowSystemDefaultPlayer = func(*audio.Player, string) (bool, error) { return false, nil }
	app := &App{ctx: context.Background(), audioPlayer: &audio.Player{},
		playCountsEmitter: func(context.Context, string, interface{}) {},
	}
	app.handleDefaultOutputChange("Headphones")
}
