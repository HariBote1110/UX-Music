package deviceservice

import (
	"encoding/json"
	"strings"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// legacyDeviceRow mirrors the shape internal/migration writes for a device
// imported from the legacy app: the id is the raw legacy id (no dev_ prefix),
// the record is revoked, and roles and scopes are empty.
func legacyDeviceRow(id, name string) []byte {
	return []byte(`{"deviceId":"` + id + `","displayName":"` + name + `","revision":"0",` +
		`"scopes":[],"credentialExpiresAt":"2026-11-10T07:30:39Z","revokedAt":"2026-11-10T07:30:39Z",` +
		`"roles":[],"reportRelayDeviceIds":[]}`)
}

func TestListDevicesAcceptsMigratedLegacyRecords(t *testing.T) {
	f := setup(t)
	seed(t, f)
	rows := []repository.EntityChange{
		{Collection: storage.Devices, ID: "aaaaaaaa-0000-4000-8000-000000000001", Value: legacyDeviceRow("aaaaaaaa-0000-4000-8000-000000000001", "Legacy phone")},
		{Collection: storage.Devices, ID: "00000000-0000-0000-0000-000000000000", Value: legacyDeviceRow("00000000-0000-0000-0000-000000000000", "")},
	}
	_, e := f.r.Commit(ctx, repository.CommitRequest{Entities: rows})
	must(t, e)

	page, e := f.s.ListDevices(ctx, caller(""), api.ListDevicesRequest{})
	must(t, e)
	validate(t, "DevicePage", page)
	if len(page.Items) != 3 {
		t.Fatalf("want 3 devices listed, got %d", len(page.Items))
	}
	for _, d := range page.Items {
		if !strings.HasPrefix(string(d.DeviceId), "dev_") || len(d.DeviceId) <= len("dev_") {
			t.Fatalf("listed device id %q does not match the contract pattern", d.DeviceId)
		}
	}
}

// TestLegacyDeviceIDFromListResolvesForDeviceOperations covers an already-migrated
// record: it is stored under the raw legacy id, while listDevices shows dev_<raw>.
// Every id that listDevices returns must work for the other device operations.
func TestLegacyDeviceIDFromListResolvesForDeviceOperations(t *testing.T) {
	f := setup(t)
	seed(t, f)
	const raw = "aaaaaaaa-0000-4000-8000-000000000002"
	paired := []byte(`{"deviceId":"` + raw + `","displayName":"Paired","revision":"1",` +
		`"scopes":[],"credentialExpiresAt":"2030-01-01T00:00:00Z","roles":[],"reportRelayDeviceIds":[]}`)
	_, e := f.r.Commit(ctx, repository.CommitRequest{Entities: []repository.EntityChange{{Collection: storage.Devices, ID: raw, Value: paired}}})
	must(t, e)

	page, e := f.s.ListDevices(ctx, caller(""), api.ListDevicesRequest{})
	must(t, e)
	listed := ""
	for _, d := range page.Items {
		if strings.HasSuffix(string(d.DeviceId), raw) {
			listed = string(d.DeviceId)
		}
	}
	if listed != "dev_"+raw {
		t.Fatalf("listed id %q, want dev_%s", listed, raw)
	}

	var patch api.StringPatch
	must(t, json.Unmarshal([]byte(`{"kind":"set","value":"Renamed"}`), &patch))
	out, e := f.s.UpdateDevice(ctx, caller("rename"), api.UpdateDeviceRequest{Path: api.UpdateDevicePath{Id: listed}, Body: api.DevicePatch{ExpectedRevision: "1", DisplayName: &patch}})
	must(t, e)
	validate(t, "Device", out)
	if out.DisplayName != "Renamed" || out.DeviceId != listed {
		t.Fatalf("renamed device=%+v", out)
	}

	v, e := f.s.GetSidecarAssignment(ctx, caller(""), nil)
	must(t, e)
	assigned, e := f.s.SetSidecarAssignment(ctx, caller("assign"), api.SetSidecarAssignmentRequest{Body: api.SidecarAssignmentSet{ExpectedRevision: v.Revision, PrimaryReceiverDeviceId: listed}})
	must(t, e)
	validate(t, "SidecarAssignment", assigned)
	if assigned.PrimaryReceiverDeviceId == nil || *assigned.PrimaryReceiverDeviceId != listed {
		t.Fatalf("sidecar assignment=%+v", assigned)
	}
}
