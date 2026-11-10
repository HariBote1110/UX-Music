package scenarios

import (
	"encoding/json"
	"reflect"
	"testing"
)

// canned QueueEntry items, shaped as getQueue returns them (QueueEntryPage.items).
const cannedQueueItems = `[
 {"entryId":"qe_3","trackId":"fixture-track-03","position":2,"playPosition":1},
 {"entryId":"qe_1","trackId":"fixture-track-01","position":0,"playPosition":2},
 {"entryId":"qe_2","trackId":"fixture-track-02","position":1,"playPosition":0}
]`

func TestPlayOrderSortsByPlayPositionNotOriginalOrder(t *testing.T) {
	var raw []map[string]any
	if err := json.Unmarshal([]byte(cannedQueueItems), &raw); err != nil {
		t.Fatal(err)
	}
	got := playOrder(queueItemsOf(raw))
	want := []string{"qe_2", "qe_3", "qe_1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("playOrder = %v, want %v", got, want)
	}
}

func TestNeighbourStopsAtEdgesWithoutWrap(t *testing.T) {
	order := []string{"a", "b", "c"}
	if got, ok := neighbour(order, "b", 1, false); !ok || got != "c" {
		t.Fatalf("next of b = %q %v", got, ok)
	}
	if _, ok := neighbour(order, "c", 1, false); ok {
		t.Fatal("next of the last entry must not exist without wrap")
	}
	if got, ok := neighbour(order, "c", 1, true); !ok || got != "a" {
		t.Fatalf("wrapped next of c = %q %v", got, ok)
	}
	if got, ok := neighbour(order, "b", -1, false); !ok || got != "a" {
		t.Fatalf("previous of b = %q %v", got, ok)
	}
	if _, ok := neighbour(order, "z", 1, true); ok {
		t.Fatal("unknown current entry must not resolve")
	}
}

func TestPendingForSelectsOwnEngineAfterAckedSequenceInOrder(t *testing.T) {
	raw := []map[string]any{
		{"directiveId": "d3", "engineInstanceId": "eng_a", "directiveSequence": "3", "action": map[string]any{"kind": "play"}},
		{"directiveId": "d1", "engineInstanceId": "eng_a", "directiveSequence": "1", "action": map[string]any{"kind": "prepare"}},
		{"directiveId": "dx", "engineInstanceId": "eng_other", "directiveSequence": "2", "action": map[string]any{"kind": "pause"}},
		{"directiveId": "d2", "engineInstanceId": "eng_a", "directiveSequence": "2", "action": map[string]any{"kind": "seek"}},
	}
	got := pendingFor(raw, "eng_a", 1)
	var ids []string
	for _, d := range got {
		ids = append(ids, str(d, "directiveId"))
	}
	if want := []string{"d2", "d3"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("pendingFor = %v, want %v", ids, want)
	}
}

func TestDirectiveKindReadsActionDiscriminator(t *testing.T) {
	d := map[string]any{"kind": "engine.directive", "action": map[string]any{"kind": "setProcessing"}}
	if got := directiveKind(d); got != "setProcessing" {
		t.Fatalf("directiveKind = %q", got)
	}
	if got := directiveKind(map[string]any{"kind": "engine.directive"}); got != "" {
		t.Fatalf("missing action must give an empty kind, got %q", got)
	}
}
