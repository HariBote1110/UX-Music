package playback

import (
	"encoding/json"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
)

// hostOutputsFixture wires the event sink and returns the repository revision
// helper used by the host output observation tests.
func hostOutputsFixture(t *testing.T) (*fixture, *eventSink) {
	t.Helper()
	f := setup(t)
	sink := &eventSink{t: t, spec: must(openapi3.NewLoader().LoadFromData(registry.Spec))}
	f.c.options.Events = sink
	return f, sink
}

func revisionOf(t *testing.T, f *fixture) string {
	t.Helper()
	s := must(f.repo.Snapshot(f.ctx))
	defer s.Close()
	return s.Revision()
}

func outputEvents(sink *eventSink) []Invalidation {
	var out []Invalidation
	for _, e := range sink.events {
		if e.Topic == "outputs" {
			out = append(out, e)
		}
	}
	return out
}

// observeBaseline records the first observation, which always commits because
// no earlier state exists to compare with.
func observeBaseline(t *testing.T, f *fixture) HostOutputState {
	t.Helper()
	base := HostOutputState{DeviceFingerprint: "Built-in\x00USB", DefaultName: "Built-in", Available: true}
	if err := f.c.ObserveHostOutputs(f.ctx, base); err != nil {
		t.Fatal(err)
	}
	return base
}

func TestObserveHostOutputsChangedStateCommitsOnceAndPublishesListedRevision(t *testing.T) {
	f, sink := hostOutputsFixture(t)
	base := observeBaseline(t, f)
	sink.events = nil
	before := revisionOf(t, f)

	changed := base
	changed.DeviceFingerprint = "Built-in\x00USB\x00Headphones"
	changed.DefaultName = "Headphones"
	if err := f.c.ObserveHostOutputs(f.ctx, changed); err != nil {
		t.Fatal(err)
	}
	after := revisionOf(t, f)
	if after != increment(before) {
		t.Fatalf("revision %s -> %s, want exactly one commit", before, after)
	}
	events := outputEvents(sink)
	if len(events) != 1 {
		t.Fatalf("outputs.changed published %d times, want 1", len(events))
	}
	if events[0].Kind != "outputs.changed" || events[0].Revision != after {
		t.Fatalf("event = %+v, want outputs.changed at %s", events[0], after)
	}
	var payload api.OutputsChanged
	if err := json.Unmarshal(bytes(events[0].Payload), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.OutputsRevision != after || payload.DefaultOutputId == nil || *payload.DefaultOutputId != "hostAudio" {
		t.Fatalf("payload = %+v, want revision %s and hostAudio default", payload, after)
	}
	page, err := f.c.ListOutputs(f.ctx, f.call(), api.ListOutputsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if page.Revision != after || payload.OutputsRevision != page.Revision {
		t.Fatalf("listOutputs revision = %s, event revision = %s, want %s", page.Revision, payload.OutputsRevision, after)
	}
}

func TestObserveHostOutputsRepeatedStateCommitsNothing(t *testing.T) {
	f, sink := hostOutputsFixture(t)
	base := observeBaseline(t, f)
	sink.events = nil
	before := revisionOf(t, f)

	if err := f.c.ObserveHostOutputs(f.ctx, base); err != nil {
		t.Fatal(err)
	}
	if got := revisionOf(t, f); got != before {
		t.Fatalf("revision moved %s -> %s for an identical state", before, got)
	}
	if n := len(outputEvents(sink)); n != 0 {
		t.Fatalf("identical state published %d outputs events", n)
	}
}

func TestObserveHostOutputsDefaultNameAloneTriggersPublication(t *testing.T) {
	f, sink := hostOutputsFixture(t)
	base := observeBaseline(t, f)
	sink.events = nil

	next := base
	next.DefaultName = "USB DAC"
	if err := f.c.ObserveHostOutputs(f.ctx, next); err != nil {
		t.Fatal(err)
	}
	if n := len(outputEvents(sink)); n != 1 {
		t.Fatalf("default name change published %d outputs events, want 1", n)
	}
}

func TestObserveHostOutputsDeviceListAloneTriggersPublication(t *testing.T) {
	f, sink := hostOutputsFixture(t)
	base := observeBaseline(t, f)
	sink.events = nil

	next := base
	next.DeviceFingerprint = base.DeviceFingerprint + "\x00Bluetooth"
	if err := f.c.ObserveHostOutputs(f.ctx, next); err != nil {
		t.Fatal(err)
	}
	if n := len(outputEvents(sink)); n != 1 {
		t.Fatalf("device list change published %d outputs events, want 1", n)
	}
}
