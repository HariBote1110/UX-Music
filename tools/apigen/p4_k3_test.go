package main

import (
	"slices"
	"testing"
)

func TestP4K3Contract(t *testing.T) {
	d := document(t)
	op := operations(d)["reviseOfflinePlaybackPlan"]
	if op == nil {
		t.Error("missing reviseOfflinePlaybackPlan")
	} else {
		if ext[string](t, op, "x-call-class") != "command" {
			t.Error("revision must be a command")
		}
		create := operations(d)["createOfflinePlaybackPlan"]
		if !slices.Equal(ext[[]string](t, op, "x-scopes"), ext[[]string](t, create, "x-scopes")) {
			t.Error("revision scopes")
		}
	}
	for name, fields := range map[string][]string{
		"OfflineState": {"entryId"}, "OfflineTransition": {"entryId", "shuffle", "repeat"},
		"OfflinePlaybackPlan":         {"previousRestartThresholdMs", "transferState"},
		"OfflinePlaybackPlanRevision": {"planRevision", "currentEntryId", "positionMs", "edits"},
	} {
		s := d.Components.Schemas[name]
		if s == nil {
			t.Errorf("missing schema %s", name)
			continue
		}
		for _, field := range fields {
			if s.Value.Properties[field] == nil || !slices.Contains(s.Value.Required, field) {
				t.Errorf("missing required %s.%s", name, field)
			}
		}
	}
}
