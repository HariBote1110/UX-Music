package migration

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"ux-music-sidecar/internal/storage"
)

const (
	rawDeviceUUID  = "3f2b8c1e-9a4d-4f6e-8b2a-1c0d9e8f7a6b"
	nullDeviceUUID = "00000000-0000-0000-0000-000000000000"
)

var contractDeviceIDPattern = regexp.MustCompile(`^dev_.+$`)

// deviceIDFixture is a legacy folder whose devices use three id shapes: a raw UUID,
// a dev_-prefixed id, and an all-zero id. The raw device is referenced from settings,
// a remote library song, its play count and a play event.
func deviceIDFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeJSON(t, dir, "settings.json", map[string]any{
		"syncDeviceId": rawDeviceUUID,
		"syncKnownPeers": []any{
			map[string]any{"deviceId": rawDeviceUUID, "displayName": "Raw phone", "token": "peer-token-raw", "baseUrl": "https://192.0.2.10:8443"},
			map[string]any{"deviceId": "dev_named", "displayName": "Named tablet"},
			map[string]any{"deviceId": nullDeviceUUID, "displayName": "Null device"},
		},
		"deviceAuthTokens": map[string]any{rawDeviceUUID: "auth-token-raw"},
	})
	local := map[string]any{"id": "track-local", "path": "music/a.flac", "title": "Alpha", "artist": "X", "album": "Y", "duration": json.Number("200"), "type": "file"}
	remote := map[string]any{"id": "track-remote", "title": "Beta", "artist": "X", "album": "Y", "duration": json.Number("200"), "type": "file",
		"syncSourceDeviceId": rawDeviceUUID, "syncSourceTrackId": "remote-b", "syncSourcePeerName": "Raw phone",
		"syncPlayCount": map[string]any{"count": 3, "history": []string{}}}
	writeJSON(t, dir, "library.json", []any{local, remote})
	writeJSON(t, dir, "sync-play-events.json", []any{map[string]any{
		"eventId": "e1", "trackId": "track-local", "matchKey": legacyMatchKey(local), "deviceId": rawDeviceUUID, "deviceSequence": 1,
		"playedAt": "2024-01-02T03:04:05Z", "countedAt": "2024-01-02T03:04:05Z", "durationPlayedMs": 40000, "completed": true,
	}})
	return dir
}

// appendedOriginDevices returns the originDeviceId of every appended history observation.
func appendedOriginDevices(t *testing.T, r *Result) []string {
	t.Helper()
	var out []string
	for _, a := range r.Appends {
		entry := object(t, a.Value)
		observation, ok := entry["observation"].(map[string]any)
		if !ok {
			t.Fatalf("append without observation: %v", entry)
		}
		out = append(out, observation["originDeviceId"].(string))
	}
	return out
}

func TestMigratedDeviceIDsAreContractValidAndConsistent(t *testing.T) {
	r, err := Plan(ctx, deviceIDFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	want := "dev_" + rawDeviceUUID

	devices := map[string]bool{}
	for _, e := range entitiesIn(r, storage.Devices) {
		if !contractDeviceIDPattern.MatchString(e.ID) {
			t.Fatalf("stored device id %q does not match ^dev_.+$", e.ID)
		}
		if object(t, e.Value)["deviceId"] != e.ID {
			t.Fatalf("device record %s carries deviceId %v", e.ID, object(t, e.Value)["deviceId"])
		}
		devices[e.ID] = true
	}
	if len(devices) != 2 || !devices[want] || !devices["dev_named"] {
		t.Fatalf("devices=%v, want %s and dev_named only", devices, want)
	}
	for _, collection := range []string{storage.LegacyDevices, storage.Credentials} {
		for _, e := range entitiesIn(r, collection) {
			if !devices[e.ID] {
				t.Fatalf("%s keyed by %q, which has no device record", collection, e.ID)
			}
		}
	}
	credentials := entitiesIn(r, storage.Credentials)
	if len(credentials) != 1 || object(t, credentials[0].Value)["deviceId"] != want {
		t.Fatalf("credentials=%v, want one credential for %s", credentials, want)
	}
	if ref := object(t, credentials[0].Value)["secretRef"]; ref != "pending:"+want {
		t.Fatalf("secretRef=%v, want pending:%s", ref, want)
	}
	if _, ok := r.secrets[want]; !ok {
		t.Fatal("secret not keyed by the migrated device id")
	}

	if got := object(t, entitiesIn(r, storage.LocalIdentity)[0].Value)["deviceId"]; got != want {
		t.Fatalf("local identity %v, want %s", got, want)
	}
	for _, e := range entitiesIn(r, storage.ReplicaProvenance) {
		if got := object(t, e.Value)["originDeviceId"]; got != want {
			t.Fatalf("replica provenance origin %v, want %s", got, want)
		}
	}
	for _, e := range entitiesIn(r, storage.LegacyOriginCountBases) {
		if got := object(t, e.Value)["originDeviceId"]; got != want {
			t.Fatalf("origin count base %v, want %s", got, want)
		}
	}
	origins := appendedOriginDevices(t, r)
	if len(origins) == 0 {
		t.Fatal("expected a history observation from the play event")
	}
	for _, got := range origins {
		if got != want {
			t.Fatalf("observation origin %q, want %s", got, want)
		}
	}

	if r.IDMappings["device:"+rawDeviceUUID] != want || r.IDMappings["device:dev_named"] != "dev_named" {
		t.Fatalf("device mappings=%v", r.IDMappings)
	}
	if _, ok := r.IDMappings["device:"+nullDeviceUUID]; ok {
		t.Fatal("an all-zero device must not be mapped")
	}
	mapped := false
	for _, e := range entitiesIn(r, storage.MigrationIDMappings) {
		m := object(t, e.Value)
		if m["kind"] == "device" && m["legacyKey"] == rawDeviceUUID && m["newId"] == want {
			mapped = true
		}
	}
	if !mapped {
		t.Fatal("no device mapping row for the raw-UUID device")
	}
}

func TestMigrationRecordsIssueForAllZeroDeviceAndStoresNothingForIt(t *testing.T) {
	r, err := Plan(ctx, deviceIDFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, issue := range r.Issues {
		if issue.LegacyValue != nil && strings.Contains(*issue.LegacyValue, nullDeviceUUID) {
			found = true
			if issue.Kind != "invalid" {
				t.Fatalf("all-zero device issue kind=%s, want invalid", issue.Kind)
			}
		}
	}
	if !found {
		t.Fatalf("no issue recorded for the all-zero device: %+v", r.Issues)
	}
	for _, e := range r.Entities {
		// The migration marker keeps the issue, which quotes the legacy value as evidence.
		if e.Collection != storage.Migrations && bytes.Contains(e.Value, []byte(nullDeviceUUID)) {
			t.Fatalf("entity %s/%s stores the all-zero device id", e.Collection, e.ID)
		}
	}
}
