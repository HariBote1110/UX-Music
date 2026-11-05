package main

import (
	"slices"
	"testing"
)

func TestP4K2Contract(t *testing.T) {
	d := document(t)
	for name, fields := range map[string][]string{
		"Equaliser":              {"preampDb"},
		"EmbedSessionDescriptor": {"engineInstanceId", "authorityEpoch", "deviceSequence", "documentUrl"},
		"PlaybackSession":        {"outputId"},
		"PlaybackPositionAnchor": {"durationMs"},
	} {
		s := d.Components.Schemas[name].Value
		for _, field := range fields {
			if s.Properties[field] == nil || !slices.Contains(s.Required, field) {
				t.Errorf("missing required %s.%s", name, field)
			}
		}
	}
	eq := d.Components.Schemas["Equaliser"].Value.Properties["preampDb"]
	if eq != nil && (eq.Value.Min == nil || *eq.Value.Min != -24 || eq.Value.Max == nil || *eq.Value.Max != 24) {
		t.Error("preamp range")
	}
	if d.Components.Schemas["EmbedSessionDescriptor"].Value.Properties["localDocumentHandle"] != nil {
		t.Error("obsolete document handle")
	}
	for name, field := range map[string]string{"PlaybackSession": "outputId", "PlaybackPositionAnchor": "durationMs"} {
		p := d.Components.Schemas[name].Value.Properties[field]
		if p != nil && !p.Value.Nullable {
			t.Errorf("%s.%s must be nullable", name, field)
		}
	}
}
