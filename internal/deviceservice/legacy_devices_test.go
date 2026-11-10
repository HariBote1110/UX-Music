package deviceservice

import (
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
