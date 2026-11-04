package main

import (
	"slices"
	"testing"
)

func TestP4K1Contract(t *testing.T) {
	d := document(t)
	for name, fields := range map[string][]string{
		"PlaybackSession":           {"currentEntryId", "volume", "positionAnchor"},
		"PlaybackPositionAnchor":    {"positionMs", "anchoredAt", "playing", "rate"},
		"QueueEntry":                {"playPosition"},
		"GetQueueQuery":             {"order"},
		"ListPlaybackSessionsQuery": {"target"},
	} {
		s := d.Components.Schemas[name]
		if s == nil {
			t.Errorf("missing schema %s", name)
			continue
		}
		for _, field := range fields {
			if s.Value.Properties[field] == nil {
				t.Errorf("missing %s.%s", name, field)
			}
		}
	}
	for _, id := range []string{"listPlaylistRecommendationTracks", "listPairingSessions", "approvePairingSession", "rejectPairingSession"} {
		found := false
		for _, p := range d.Paths.Map() {
			for _, op := range p.Operations() {
				if op.OperationID != id {
					continue
				}
				found = true
				transports, err := extension[[]string](op, "x-transports")
				if err != nil {
					t.Fatal(err)
				}
				if id != "listPlaylistRecommendationTracks" && slices.Contains(transports, "lan") {
					t.Errorf("local operation exposed to LAN: %s", id)
				}
			}
		}
		if !found {
			t.Errorf("missing operation %s", id)
		}
	}
}
