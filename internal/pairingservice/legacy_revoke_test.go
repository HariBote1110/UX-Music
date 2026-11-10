package pairingservice

import (
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// seedLegacyPairedDevice stores a device migrated from the legacy app the way
// older folders hold it: the device record and its credential are both keyed by
// the raw legacy id, not by the dev_ id that listDevices shows.
func seedLegacyPairedDevice(t *testing.T, f *fixture, legacyID string, tok string) {
	t.Helper()
	expires := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	device := api.Device{DeviceId: api.DeviceId(legacyID), DisplayName: "Legacy", Revision: "1", CredentialExpiresAt: expires}
	credential := api.CredentialRecord{
		DeviceId:             api.DeviceId(legacyID),
		TokenHash:            api.Sha256(hashBytes([]byte(tok))),
		Scopes:               []api.FeatureScope{},
		CreatedAt:            expires.Add(-time.Hour),
		ExpiresAt:            expires,
		CredentialGeneration: "1",
		SecretRef:            "none",
	}
	_, e := f.r.Commit(ctx, repository.CommitRequest{Entities: []repository.EntityChange{
		{Collection: storage.Devices, ID: legacyID, Value: raw(device)},
		{Collection: storage.Credentials, ID: legacyID, Value: raw(credential)},
	}})
	if e != nil {
		t.Fatal(e)
	}
}

func TestRevokeDeviceResolvesLegacyStoredKey(t *testing.T) {
	f := newFixture(t)
	const legacy = "aaaaaaaa-0000-4000-8000-000000000003"
	seedLegacyPairedDevice(t, f, legacy, token(9))

	if _, e := f.s.Verify(ctx, token(9)); e != nil {
		t.Fatal("legacy credential must authenticate before revoke", e)
	}
	listed := api.DeviceId("dev_" + legacy)
	req := api.RevokeDeviceRequest{Path: api.RevokeDevicePath{Id: listed}, Body: api.DeviceIdRequest{Id: listed}}
	out, e := f.s.RevokeDevice(ctx, f.caller(true), req)
	if e != nil {
		t.Fatal("revoke with listed id", e)
	}
	valid(t, "MutationReceipt", out)

	_, e = f.s.Verify(ctx, token(9))
	code(t, e, "unauthenticated")
	device := readRecord[api.Device](t, f.r, storage.Devices, legacy)
	if device.RevokedAt == nil {
		t.Fatal("legacy device record not revoked")
	}
	if f.revoked.Load() != 1 {
		t.Fatal("revoker not called once", f.revoked.Load())
	}
}

func TestRevokeDeviceUnknownIDIsNotFound(t *testing.T) {
	f := newFixture(t)
	const missing = "dev_bbbbbbbb-0000-4000-8000-000000000004"
	req := api.RevokeDeviceRequest{Path: api.RevokeDevicePath{Id: api.DeviceId(missing)}, Body: api.DeviceIdRequest{Id: api.DeviceId(missing)}}
	_, e := f.s.RevokeDevice(ctx, f.caller(true), req)
	code(t, e, "not_found")
}
