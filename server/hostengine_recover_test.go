package server

import (
	"errors"
	"testing"

	api "ux-music-sidecar/api/generated/go"
)

// recoveringHostPlayer fails the first failures Play calls and records how
// often the engine asks it to recover the output device.
type recoveringHostPlayer struct {
	testHostPlayer
	failures   int
	attempts   int
	recovers   int
	recoverErr error
}

func (p *recoveringHostPlayer) Play(path string, gain float64) error {
	p.attempts++
	if p.failures > 0 {
		p.failures--
		return errors.New("failed to open stream")
	}
	return p.testHostPlayer.Play(path, gain)
}

func (p *recoveringHostPlayer) RecoverOutput() error {
	p.recovers++
	return p.recoverErr
}

func hostPlayTestEngine(p HostPlayer) (*hostEngine, api.PlaybackDirective) {
	h := &hostEngine{player: p, prepared: map[string]hostPrepared{}}
	dependsOn := "1"
	h.prepared[hostPrepareKey("session", "epoch", dependsOn)] = hostPrepared{entry: "entry", track: "track", path: "track.mp3"}
	var action api.DirectiveAction
	_ = action.FromPlayDirectiveAction(api.PlayDirectiveAction{Kind: "play"})
	d := api.PlaybackDirective{SessionId: "session", AuthorityEpoch: "epoch", DirectiveSequence: "2", DependsOnSequence: &dependsOn, Action: action}
	return h, d
}

func TestHostPlayRetriesOnceAfterOutputFailure(t *testing.T) {
	p := &recoveringHostPlayer{failures: 1}
	h, d := hostPlayTestEngine(p)
	if err := h.execute(d); err != nil {
		t.Fatalf("play after output recovery: %v", err)
	}
	if p.recovers != 1 || p.attempts != 2 || len(p.paths) != 1 {
		t.Fatalf("recovers=%d attempts=%d started=%d", p.recovers, p.attempts, len(p.paths))
	}
}

func TestHostPlayRetriesOnlyOnceAndClearsCurrentOnFailure(t *testing.T) {
	p := &recoveringHostPlayer{failures: 5}
	h, d := hostPlayTestEngine(p)
	if err := h.execute(d); err == nil {
		t.Fatal("persistent output failure reported success")
	}
	if p.recovers != 1 || p.attempts != 2 {
		t.Fatalf("recovers=%d attempts=%d, want 1 and 2", p.recovers, p.attempts)
	}
	if h.current != (hostPrepared{}) {
		t.Fatalf("failed play left current set: %+v", h.current)
	}
}

func TestHostPlayReturnsErrorWhenRecoveryFails(t *testing.T) {
	p := &recoveringHostPlayer{failures: 1, recoverErr: errors.New("no device")}
	h, d := hostPlayTestEngine(p)
	if err := h.execute(d); err == nil {
		t.Fatal("failed recovery reported success")
	}
	if p.attempts != 1 || h.current != (hostPrepared{}) {
		t.Fatalf("attempts=%d current=%+v", p.attempts, h.current)
	}
}
