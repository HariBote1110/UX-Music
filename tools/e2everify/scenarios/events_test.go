package scenarios

import (
	"reflect"
	"testing"
)

// canned text/event-stream body, as /v1/events writes it: a comment heartbeat,
// one record split over two data lines, and a record with an id line.
const cannedEventStream = ": heartbeat\n\n" +
	"id: 17\n" +
	"event: EventEnvelope\n" +
	"data: {\"eventId\":\"evt_1\",\n" +
	"data: \"kind\":\"queue.changed\",\"sequence\":\"17\"}\n\n" +
	"retry: 1000\n" +
	"data: {\"eventId\":\"evt_2\",\"kind\":\"playback.transitioned\",\"sequence\":\"18\"}\n\n"

func TestSSEFramesKeepOnlyDataRecordsInOrder(t *testing.T) {
	got := sseFrames(cannedEventStream)
	want := []string{
		"{\"eventId\":\"evt_1\",\n\"kind\":\"queue.changed\",\"sequence\":\"17\"}",
		"{\"eventId\":\"evt_2\",\"kind\":\"playback.transitioned\",\"sequence\":\"18\"}",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sseFrames = %q, want %q", got, want)
	}
}

func TestSSEFramesIgnoresFrameWithoutDataAndTrailingPartialFrame(t *testing.T) {
	// The last record has no blank line yet, so it is not a complete frame.
	got := sseFrames("event: noop\n\n: ping\n\ndata: {\"sequence\":\"1\"}")
	if len(got) != 0 {
		t.Fatalf("sseFrames = %q, want none", got)
	}
}

func TestSSEFieldValueStripsOnlyOneLeadingSpace(t *testing.T) {
	got := sseFrames("data:  padded\n\n")
	if !reflect.DeepEqual(got, []string{" padded"}) {
		t.Fatalf("sseFrames = %q, want one value with the second space kept", got)
	}
}
