package main

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

func TestP3C3Contract(t *testing.T) {
	d := document(t)
	for name, fields := range map[string][]string{
		"NetworkStatus":            {"spkiFingerprint", "interfaces", "peers"},
		"NetworkInterface":         {"name", "addresses"},
		"NetworkPeer":              {"deviceId", "addresses", "spkiFingerprint", "reachable", "lastSeenAt"},
		"YouTubeThumbnail":         {"url", "width", "height"},
		"YouTubeResolutionResult":  {"thumbnails"},
		"Dependency":               {"problem"},
		"MtpTransferPlanCreate":    {"trackIds", "target"},
		"MtpTransferTarget":        {"storageId", "folderEntryId"},
		"MtpPlanItemResult":        {"duplicateReason", "unmatchedReason"},
		"DiscMetadataSearchResult": {"releases"},
		"DiscRelease":              {"releaseId", "title", "artist", "year", "trackCount", "provider"},
		"DiscMetadata":             {"revision"}, "DiscTrack": {"title"},
		"SyncCheckpointRecord": {"kind", "cursor", "direction"},
		"SyncSnapshot":         {"originWatermarks"}, "SyncSnapshotPage": {"originWatermarks"},
		"OriginWatermark":        {"originDeviceId", "sequence"},
		"SyncTransferItemResult": {"kind", "peerDeviceId", "direction", "imported", "deferred", "rejected", "pauseReason", "rejections"},
		"SyncProposalItemResult": {"kind", "entityId", "appliedOwnerRevision", "cancelOutcome"},
		"RelayStreamDescriptor":  {"lease"},
		"ListMtpStoragesQuery":   {"cursor", "limit", "snapshotRevision", "filter", "sort"},
	} {
		t.Run(name, func(t *testing.T) {
			r := d.Components.Schemas[name]
			if r == nil {
				t.Fatalf("missing schema %s", name)
			}
			for _, field := range fields {
				if r.Value.Properties[field] == nil {
					t.Errorf("missing %s.%s", name, field)
				}
			}
		})
	}
	for _, pair := range [][2]string{{"FileSelection", "cancelled"}, {"DiscMetadataSearchResult", "releasesPageRef"}, {"SyncEntity", "changeId"}, {"SyncEntity", "payloadHash"}, {"RelayCreate", "leaseTTL"}, {"RelayCreate", "leaseTtl"}} {
		if d.Components.Schemas[pair[0]].Value.Properties[pair[1]] != nil {
			t.Errorf("removed property %s.%s", pair[0], pair[1])
		}
	}
	for _, name := range []string{"SidecarAssignmentSet", "SidecarAssignment", "SidecarAssignmentRecord"} {
		if slices.Contains(d.Components.Schemas[name].Value.Required, "primaryReceiverDeviceId") {
			t.Errorf("%s must permit clearing", name)
		}
	}
	for _, name := range []string{"NetworkStatus", "NetworkInterface", "NetworkPeer"} {
		s := d.Components.Schemas[name]
		if s == nil {
			continue
		}
		b, _ := json.Marshal(s)
		for _, private := range []string{"secretRef", "token", "privateKeyRef", "filePath"} {
			if strings.Contains(string(b), `"`+private+`"`) {
				t.Errorf("%s exposes %s", name, private)
			}
		}
	}
	for _, pair := range [][2]string{{"NetworkStatus", "spkiFingerprint"}, {"NetworkPeer", "spkiFingerprint"}} {
		s := d.Components.Schemas[pair[0]]
		if s != nil && s.Value.Properties[pair[1]] != nil && s.Value.Properties[pair[1]].Ref != "#/components/schemas/SPKIFingerprint" {
			t.Errorf("%s must use SPKIFingerprint", pair[0])
		}
	}
	for _, name := range []string{"syncTransferItemResult", "syncProposalItemResult"} {
		r := d.Components.Schemas["JobItemResult"].Value.Discriminator.Mapping[name]
		if r.Ref == "" {
			t.Errorf("missing JobItemResult variant %s", name)
		}
	}
	for _, pair := range [][2]string{{"SyncRunResult", "pauseReason"}, {"SyncTransferItemResult", "pauseReason"}} {
		s := d.Components.Schemas[pair[0]]
		if s != nil && s.Value.Properties[pair[1]].Ref != "#/components/schemas/SyncPauseReason" {
			t.Errorf("%s must share SyncPauseReason", pair[0])
		}
	}
	query := d.Components.Schemas["ListMtpStoragesRequest"].Value.Properties["query"]
	if query == nil || query.Ref != "#/components/schemas/ListMtpStoragesQuery" {
		t.Error("storage request must contain paging query")
	}
	storageOp, entryOp := operations(d)["listMtpStorages"], operations(d)["listMtpEntries"]
	for _, want := range []string{"cursor", "limit", "snapshotRevision", "filter", "sort"} {
		var storageParam, entryParam *openapi3.Parameter
		for _, p := range storageOp.Parameters {
			if p.Value.Name == want {
				storageParam = p.Value
			}
		}
		for _, p := range entryOp.Parameters {
			if p.Value.Name == want {
				entryParam = p.Value
			}
		}
		if storageParam == nil || !reflect.DeepEqual(storageParam, entryParam) {
			t.Errorf("storage paging parameter %s differs", want)
		}
	}
	desc := operations(d)["readRelay"].Description
	for _, word := range []string{"300", "media.read", "primary receiver", "expires"} {
		if !strings.Contains(desc, word) {
			t.Errorf("readRelay description missing %q", word)
		}
	}
}

func TestP3C3SchemaValidation(t *testing.T) {
	d := document(t)
	cases := []struct {
		name, field    string
		valid, invalid any
	}{
		{"FileSelection", "status", "timedOut", "timeout"},
		{"Dependency", "problem", "probeFailed", "/usr/bin/tool"},
		{"YouTubeThumbnail", "url", "https://i.ytimg.com/vi/video/default.jpg", "http://i.ytimg.com/a.jpg"},
		{"MtpTransferPlanCreate", "duplicatePolicy", "rename", "unknown"},
		{"MtpPlanItemResult", "duplicateReason", "alreadyOnDevice", "unknown"},
		{"MtpPlanItemResult", "unmatchedReason", "missingLocalFile", "unknown"},
		{"SyncCheckpointRecord", "kind", "pullCursor", "pull:peer"},
		{"SyncCheckpointRecord", "direction", "pull", "unknown"},
		{"SyncTransferItemResult", "imported", float64(0), float64(-1)},
		{"SyncTransferItemResult", "pauseReason", "peerUnreachable", "unknown"},
		{"SyncProposalItemResult", "cancelOutcome", "tooLate", "unknown"},
		{"NetworkStatus", "spkiFingerprint", strings.Repeat("a", 43), strings.Repeat("a", 64)},
		{"NetworkPeer", "spkiFingerprint", strings.Repeat("a", 43), "/private/key"},
		{"YouTubeThumbnail", "width", float64(1), float64(0)},
		{"YouTubeThumbnail", "height", float64(1), float64(-1)},
		{"OriginWatermark", "sequence", "17", "-1"},
	}
	for _, c := range cases {
		t.Run(c.name+"."+c.field, func(t *testing.T) {
			s := d.Components.Schemas[c.name]
			if s == nil || s.Value.Properties[c.field] == nil {
				t.Fatal("missing property")
			}
			prop := s.Value.Properties[c.field].Value
			if err := prop.VisitJSON(c.valid); err != nil {
				t.Error(err)
			}
			if err := prop.VisitJSON(c.invalid); err == nil {
				t.Error("invalid value accepted")
			}
		})
	}
	for _, c := range []struct {
		name, field string
		limit       int
	}{{"YouTubeResolutionResult", "thumbnails", 8}, {"DiscMetadataSearchResult", "releases", 25}, {"MtpTransferPlanCreate", "trackIds", 5000}, {"SyncTransferItemResult", "rejections", 50}} {
		t.Run(c.name+"."+c.field, func(t *testing.T) {
			s := d.Components.Schemas[c.name]
			if s == nil || s.Value.Properties[c.field] == nil {
				t.Fatal("missing array")
			}
			prop := s.Value.Properties[c.field].Value
			if prop.MaxItems == nil || *prop.MaxItems != uint64(c.limit) {
				t.Fatalf("wrong array limit: %v", prop.MaxItems)
			}
			samples := map[string]any{
				"thumbnails": map[string]any{"url": "https://i.ytimg.com/image.jpg", "width": float64(120), "height": float64(90)},
				"releases":   map[string]any{"releaseId": "release_test", "title": "Album", "artist": "Artist", "trackCount": float64(1), "provider": "test"},
				"trackIds":   "trk_test",
				"rejections": map[string]any{"entityId": "trk_test", "code": "permission_denied"},
			}
			items := make([]any, c.limit)
			for i := range items {
				items[i] = samples[c.field]
			}
			if err := prop.VisitJSON(items); err != nil {
				t.Fatal(err)
			}
			if err := prop.VisitJSON(append(items, samples[c.field])); err == nil {
				t.Error("array beyond limit accepted")
			}
		})
	}
}

func TestP3C3SharedEnums(t *testing.T) {
	d := document(t)
	for _, pair := range [][4]string{
		{"SyncProposalItemResult", "cancelOutcome", "Job", "cancelOutcome"},
		{"SyncCheckpointRecord", "direction", "SyncTransferItemResult", "direction"},
	} {
		left := d.Components.Schemas[pair[0]].Value.Properties[pair[1]].Value.Enum
		right := d.Components.Schemas[pair[2]].Value.Properties[pair[3]].Value.Enum
		if !reflect.DeepEqual(left, right) {
			t.Errorf("enum mismatch %v: %v != %v", pair, left, right)
		}
	}
	for _, field := range []string{"cursor", "direction"} {
		if slices.Contains(d.Components.Schemas["SyncCheckpointRecord"].Value.Required, field) {
			t.Errorf("checkpoint %s must remain optional", field)
		}
	}
	for _, name := range []string{"selected", "cancelled", "timedOut"} {
		if err := d.Components.Schemas["FileSelection"].Value.VisitJSON(map[string]any{"status": name, "grants": []any{}}); err != nil {
			t.Error(err)
		}
	}
	for _, name := range []string{"notFound", "notExecutable", "versionUnsupported", "probeFailed"} {
		if err := d.Components.Schemas["Dependency"].Value.VisitJSON(map[string]any{"name": "tool", "available": false, "problem": name}); err != nil {
			t.Error(err)
		}
	}
}
