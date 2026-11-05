package playback

import (
	"github.com/getkin/kin-openapi/openapi3"
	"reflect"
	"testing"
	"time"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
)

func TestP4K2ControllerEvents(t *testing.T) {
	f := setup(t)
	s := f.playing()
	sink := &eventSink{t: t, spec: must(openapi3.NewLoader().LoadFromData(registry.Spec))}
	f.c.options.Events = sink
	for _, kind := range []string{"pause", "play", "seek"} {
		sink.events = nil
		input := `{"kind":"` + kind + `","expectedRevision":"` + f.get(s.SessionId).Revision + `","idempotencyKey":"event-` + kind + `","positionSeconds":1}`
		_, err := f.c.CommandPlayback(f.ctx, f.call(), api.CommandPlaybackRequest{Path: api.CommandPlaybackPath{Id: s.SessionId}, Body: decode[api.PlaybackCommand](t, input)})
		if err != nil {
			t.Fatal(err)
		}
		if len(sink.events) == 0 || sink.events[len(sink.events)-1].Topic != "playback" {
			t.Fatalf("%s: missing playback invalidation", kind)
		}
	}
	sink.events = nil
	anchor := f.get(s.SessionId).PositionAnchor
	anchor.Rate = 0.5
	anchor.AnchoredAt = anchor.AnchoredAt.Add(time.Second)
	if err := f.c.ObserveHostState(f.ctx, s.SessionId, *s.EngineInstanceId, s.AuthorityEpoch, anchor); err != nil {
		t.Fatal(err)
	}
	if len(sink.events) == 0 || !reflect.DeepEqual(f.get(s.SessionId).PositionAnchor, anchor) {
		t.Fatal("rate change was not published")
	}
}
