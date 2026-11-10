package syncrunner

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

const legacyPeer = "legacy-peer-0001"

// seedLegacyPeer stores a peer the way legacy-migrated folders hold it: the
// device, credential and peer authorisation are all keyed by the raw legacy id,
// not by the dev_ id that listDevices shows.
// The raw legacy id does not match the contract's ^dev_.+$ pattern, so these
// records are committed directly rather than through seed's schema check.
func seedLegacyPeer(t *testing.T, h *host, pin *string, addresses []string) {
	t.Helper()
	now := h.service.options.Clock()
	scopes := []api.FeatureScope{"sync.read", "sync.write"}
	device := api.Device{DeviceId: legacyPeer, DisplayName: legacyPeer, Revision: "1", CredentialExpiresAt: now.Add(time.Hour), Scopes: scopes, Roles: []api.DeviceRoles{}, ReportRelayDeviceIds: []string{}}
	credential := api.CredentialRecord{DeviceId: legacyPeer, CredentialGeneration: "1", CreatedAt: now, ExpiresAt: now.Add(time.Hour), Scopes: scopes, SecretRef: "private", TokenHash: strings.Repeat("0", 64)}
	rec := api.PeerAuthorisationRecord{DeviceId: legacyPeer, Roles: []string{}, UpdatedAt: now}
	rec.Reachability.Addresses = addresses
	rec.Reachability.SpkiFingerprint = pin
	snap, e := h.repo.Snapshot(background)
	require(t, e)
	rev := snap.Revision()
	require(t, snap.Close())
	_, e = h.repo.Commit(background, repository.CommitRequest{ExpectedRevision: rev, Entities: []repository.EntityChange{
		{Collection: storage.Devices, ID: legacyPeer, Value: raw(device)},
		{Collection: storage.Credentials, ID: legacyPeer, Value: raw(credential)},
		{Collection: storage.PeerAuthorisations, ID: legacyPeer, Value: raw(rec)},
	}})
	require(t, e)
}

func TestSetSyncPeerAuthorisationResolvesLegacyStoredKey(t *testing.T) {
	h := newHost(t, "dev_a")
	seedLegacyPeer(t, h, nil, []string{})
	listed := "dev_" + legacyPeer
	ar := api.SetSyncPeerAuthorisationRequest{Path: api.SetSyncPeerAuthorisationPath{Id: listed}, Body: api.PeerAuthorisationSet{ExpectedRevision: "0", AllowedOwnerIds: []string{listed}, AllowedOriginIds: []string{listed}, MayRelay: true}}
	auth, e := h.service.SetSyncPeerAuthorisation(background, local("legacy-auth"), ar)
	require(t, e)
	validate(t, "PeerAuthorisation", auth)
	if auth.PeerDeviceId != listed {
		t.Fatal("response must carry the listed dev_ id", auth.PeerDeviceId)
	}

	s, e := h.repo.Snapshot(background)
	require(t, e)
	defer s.Close()
	rec, ok, e := read[api.PeerAuthorisationRecord](s, storage.PeerAuthorisations, legacyPeer)
	require(t, e)
	if !ok || rec.Authorisation == nil || rec.Authorisation.Revision != auth.Revision || !rec.RelayAllowed {
		t.Fatal("legacy authorisation not updated in place", rec)
	}
	if _, ok, e := read[api.PeerAuthorisationRecord](s, storage.PeerAuthorisations, "dev_"+legacyPeer); e != nil || ok {
		t.Fatal("second authorisation record created under the dev_ key", e)
	}

	ar.Path.Id = "dev_missing"
	_, e = h.service.SetSyncPeerAuthorisation(background, local("missing"), ar)
	code(t, e, "not_found")
}

func TestSetSyncPolicyAcceptsLegacyStoredPeerID(t *testing.T) {
	h := newHost(t, "dev_a")
	seedLegacyPeer(t, h, nil, []string{})
	p, e := h.service.GetSyncPolicy(background, local(""), api.GetSyncPolicyRequest{})
	require(t, e)
	q := api.SetSyncPolicyRequest{Body: api.SyncPolicySet{ExpectedRevision: p.Revision, Enabled: true, PeerIds: []string{"dev_" + legacyPeer}, Direction: "push", Encoding: api.DiscEncoding{Format: "mp3"}}}
	_, e = h.service.SetSyncPolicy(background, local("legacy-policy"), q)
	require(t, e)
}

func TestPeerClientResolvesLegacyStoredKey(t *testing.T) {
	h := newHost(t, "dev_a")
	var hits atomic.Int64
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		result := api.SyncChangePage{Items: []api.SyncChange{}, Revision: "1", SnapshotCursor: "cursor", EventWatermark: "0"}
		json.NewEncoder(w).Encode(map[string]any{"apiMajor": 1, "requestId": r.Header.Get("X-Request-ID"), "operation": "listSyncChanges", "result": result, "snapshotCursor": "cursor", "eventWatermark": "0"})
	}))
	srv.TLS = &tls.Config{MinVersion: tls.VersionTLS13}
	srv.StartTLS()
	defer srv.Close()
	hash := sha256.Sum256(srv.Certificate().RawSubjectPublicKeyInfo)
	pin := base64.RawURLEncoding.EncodeToString(hash[:])
	seedLegacyPeer(t, h, &pin, []string{strings.TrimPrefix(srv.URL, "https://")})

	now := h.service.options.Clock()
	client := NewPeerClient(PeerClientOptions{Repository: h.repo, Secrets: secret("private-token"), Clock: func() time.Time { return now }})
	out, e := client.ListSyncChanges(background, "dev_"+legacyPeer, local("legacy-list"), api.ListSyncChangesRequest{})
	require(t, e)
	validate(t, "SyncChangePage", out)
	if hits.Load() != 1 {
		t.Fatal("legacy peer not reached", hits.Load())
	}

	_, e = client.ListSyncChanges(background, "dev_nobody", local("unknown"), api.ListSyncChangesRequest{})
	code(t, e, "permission_denied")
}
