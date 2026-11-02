package nativebridge

import (
	"context"
	"encoding/json"
	"testing"
	"time"
	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/events"
)

func TestEventDeliveryAndUnsubscribe(t *testing.T) {
	broker, e := events.NewBroker(events.Options{})
	if e != nil {
		t.Fatal(e)
	}
	defer broker.Close()
	ch := make(chan []byte, 4)
	actions := make(chan uint32, 4)
	c := NewCore(nil, BrokerSource{broker}, Options{Event: func(_ uint64, a uint32, b []byte) { ch <- b; actions <- a }})
	r, e := DecodeSubscription([]byte(`{"topics":["library"],"lanes":["invalidation"]}`))
	if e != nil {
		t.Fatal(e)
	}
	if e = c.Subscribe(context.Background(), r, 1); e != nil {
		t.Fatal(e)
	}
	var p apitypes.EventPayload
	p.FromLibraryChanged(apitypes.LibraryChanged{Kind: "library.changed", LibraryRevision: "1", CommitId: "commit"})
	topic := "library"
	rev := "1"
	if e = broker.Publish(context.Background(), events.Envelope{EventEnvelope: apitypes.EventEnvelope{Topic: &topic, Lane: "invalidation", Kind: "library.changed", Revision: &rev, Payload: p}, ResourceID: "library"}); e != nil {
		t.Fatal(e)
	}
	b := receive(t, ch)
	var dto apitypes.EventEnvelope
	if json.Unmarshal(b, &dto) != nil || dto.Kind != "library.changed" {
		t.Fatalf("%s", b)
	}
	if a := <-actions; a != EventData {
		t.Fatal(a)
	}
	c.Unsubscribe(1)
	receive(t, ch)
	if a := <-actions; a != EventClosed {
		t.Fatal(a)
	}
	if c.Shutdown(time.Second) != OK {
		t.Fatal("shutdown")
	}
	if len(ch) != 0 {
		t.Fatal("late event")
	}
}
