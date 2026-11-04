package playback

import (
	"testing"
	"time"
	api "ux-music-sidecar/api/generated/go"
)

func TestHostStateAnchor(t *testing.T) {
	f := setup(t)
	s := f.playing()
	state := api.PlaybackPositionAnchor{PositionMs: 12500, AnchoredAt: f.c.options.Clock(), Playing: true, Rate: 1}
	if err := f.c.ObserveHostState(f.ctx, s.SessionId, *s.EngineInstanceId, s.AuthorityEpoch, state); err != nil {
		t.Fatal(err)
	}
	got := f.get(s.SessionId)
	if got.PositionAnchor != state {
		t.Fatalf("anchor=%+v want %+v", got.PositionAnchor, state)
	}
	f.c.options.Clock = func() time.Time { return state.AnchoredAt.Add(time.Minute) }
	if again := f.get(s.SessionId); again.PositionAnchor != got.PositionAnchor || again.Revision != got.Revision {
		t.Fatal("read advanced anchor")
	}
	f.cmd(s.SessionId, "pause", "pause-anchor")
	paused := f.get(s.SessionId).PositionAnchor
	if paused.Playing || paused.PositionMs <= state.PositionMs {
		t.Fatalf("pause anchor=%+v", paused)
	}
	if err := f.c.ObserveHostState(f.ctx, s.SessionId, "stale", s.AuthorityEpoch, state); err == nil {
		t.Fatal("stale engine accepted")
	}
	if err := f.c.ObserveHostState(f.ctx, s.SessionId, *s.EngineInstanceId, "0", state); err == nil {
		t.Fatal("stale epoch accepted")
	}
}

func TestSeekReanchorsUnchangedEnginePosition(t *testing.T) {
	f := setup(t)
	s := f.playing()
	before := f.get(s.SessionId).PositionAnchor
	f.c.options.Clock = func() time.Time { return before.AnchoredAt.Add(time.Minute) }
	body := decode[api.PlaybackCommand](t, `{"kind":"seek","expectedRevision":"`+f.get(s.SessionId).Revision+`","idempotencyKey":"seek-zero","positionSeconds":0}`)
	if _, err := f.c.CommandPlayback(f.ctx, f.call(), api.CommandPlaybackRequest{Path: api.CommandPlaybackPath{Id: s.SessionId}, Body: body}); err != nil {
		t.Fatal(err)
	}
	got := f.get(s.SessionId)
	if got.PositionAnchor.PositionMs != before.PositionMs {
		t.Fatalf("seek anchor=%+v want position %v", got.PositionAnchor, before.PositionMs)
	}
}
