package playback

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
)

type eventSink struct {
	t      *testing.T
	events []Invalidation
	spec   *openapi3.T
}

func (s *eventSink) Invalidate(_ context.Context, events []Invalidation) error {
	for _, event := range events {
		if event.Revision == "" || event.ResourceID == "" {
			s.t.Error("incomplete invalidation metadata", event)
		}
		var payload any
		err := json.Unmarshal(bytes(event.Payload), &payload)
		if err != nil {
			s.t.Error(err)
		}
		schema := map[string]string{"playback": "PlaybackTransitioned", "queue": "QueueChanged", "outputs": "OutputsChanged", "library": "StatisticsChanged"}[event.Topic]
		if err := s.spec.Components.Schemas[schema].Value.VisitJSON(payload); err != nil {
			s.t.Error(err)
		}
		s.events = append(s.events, event)
	}
	return nil
}
func TestDirectiveRecoveryEvents(t *testing.T) {
	f := setup(t)
	sink := &eventSink{t: t, spec: must(openapi3.NewLoader().LoadFromData(registry.Spec))}
	f.c.options.Events = sink
	s := f.playing()
	obs := api.PlayObservation{ObservationId: "event", OriginDeviceId: "dev_host", DeviceSequence: "1", TrackId: "a", OccurredAt: f.c.options.Clock(), FinishReason: "ended"}
	must(f.c.AppendPlayObservations(f.ctx, f.call(), api.AppendPlayObservationsRequest{Body: api.PlayObservationBatch{Observations: []api.PlayObservation{obs}}}))
	seen := map[string]bool{}
	for _, e := range sink.events {
		seen[e.Topic] = true
	}
	for _, topic := range []string{"playback", "queue", "outputs", "library"} {
		if !seen[topic] {
			t.Fatal("missing invalidation", topic)
		}
	}
	if s.PendingDirectiveCount != len(f.sink.pending) {
		t.Fatal("directive sink lost pending entries")
	}
}
