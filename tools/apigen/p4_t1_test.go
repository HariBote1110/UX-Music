package main

import "testing"

func TestP4T1Profiles(t *testing.T) {
	d := document(t)
	p := d.Components.Schemas["MediaProfile"]
	if d.Components.Schemas["UploadRendition"] == nil {
		t.Error("UploadRendition is missing")
	}
	if p == nil {
		t.Fatal("MediaProfile is missing")
	}
	if len(p.Value.Enum) != 6 {
		t.Fatal(p.Value.Enum)
	}
	for schema, field := range map[string]string{"MediaReady": "profile", "CachePolicy": "preferredProfile", "DownloadCreate": "profile"} {
		if d.Components.Schemas[schema].Value.Properties[field].Ref != "#/components/schemas/MediaProfile" {
			t.Fatal(schema, field)
		}
	}
}
