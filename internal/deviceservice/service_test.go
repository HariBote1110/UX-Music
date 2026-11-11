package deviceservice

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/pairingservice"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

var _ SecretStore = (*pairingservice.FileSecretStore)(nil)
var ctx = context.Background()
var contractOnce sync.Once
var contract *openapi3.T
var contractError error

func validate(t *testing.T, name string, v any) {
	t.Helper()
	contractOnce.Do(func() {
		contract, contractError = openapi3.NewLoader().LoadFromFile("../../api/openapi.yaml")
	})
	if contractError != nil {
		t.Fatal(contractError)
	}
	var value any
	b, _ := json.Marshal(v)
	if e := json.Unmarshal(b, &value); e != nil {
		t.Fatal(e)
	}
	if e := contract.Components.Schemas[name].Value.VisitJSON(value); e != nil {
		t.Fatalf("%s: %v", name, e)
	}
}
func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func code(t *testing.T, e error, want string) {
	t.Helper()
	var a *apicore.APIError
	if !errors.As(e, &a) || a.Code != want {
		t.Fatalf("error=%v want %s", e, want)
	}
}
func caller(id string) application.Caller {
	return application.Caller{Principal: apicore.LocalPrincipal(), RequestID: id}
}

type discoverFunc func(context.Context, time.Duration) ([]Host, error)

func (f discoverFunc) Discover(c context.Context, d time.Duration) ([]Host, error) { return f(c, d) }

type fakePeer struct {
	pin         string
	redemptions atomic.Int32
	mu          sync.Mutex
	candidate   api.DeviceCandidate
}

func (p *fakePeer) Fingerprint(context.Context, string) (string, error) { return p.pin, nil }
func (p *fakePeer) Redeem(_ context.Context, _ string, _ string, r api.PairingRedeem) (Peer, error) {
	p.redemptions.Add(1)
	p.mu.Lock()
	p.candidate = r.Candidate
	p.mu.Unlock()
	return Peer{Identity: peerIdentity(), Credential: api.DeviceCredential{DeviceId: r.Candidate.DeviceId, CredentialGeneration: "1", CreatedAt: time.Unix(1, 0), ExpiresAt: time.Unix(2000000000, 0), Scopes: []api.FeatureScope{}}}, nil
}

func peerIdentity() api.Identity {
	return api.Identity{ApiMajor: 1, ContractFingerprint: fmt.Sprintf("%x", sha256.Sum256(registry.Spec)), ContractVersion: "1", DeviceId: "dev_peer", DisplayName: "Peer", Roles: []api.IdentityRoles{"host"}}
}

type fixture struct {
	s       *Service
	r       repository.Repository
	j       *jobs.Service
	p       *fakePeer
	now     atomic.Int64
	secrets SecretStore
}

func setup(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{}
	f.now.Store(1800000000)
	var e error
	f.r, e = repository.Open(t.TempDir(), repository.Options{})
	must(t, e)
	f.j, e = jobs.New(f.r, nil)
	must(t, e)
	f.secrets, e = pairingservice.NewFileSecretStore(t.TempDir())
	must(t, e)
	sum := sha256.Sum256([]byte("pin"))
	f.p = &fakePeer{pin: base64.RawURLEncoding.EncodeToString(sum[:])}
	f.s = New(Options{Repository: f.r, Clock: func() time.Time { return time.Unix(f.now.Load(), 0) }, Jobs: f.j, Secrets: f.secrets, Peers: f.p, HostDeviceID: func() string { return "dev_host" }})
	t.Cleanup(func() { f.j.Close(); f.r.Close() })
	return f
}
func wait(t *testing.T, f *fixture, j api.Job) api.Job {
	t.Helper()
	validate(t, "Job", j)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		v, e := f.j.Get(ctx, caller("").Principal, j.JobId)
		must(t, e)
		if v.Status != "queued" && v.Status != "running" {
			validate(t, "Job", v)
			return v
		}
		time.Sleep(time.Millisecond)
	}
	v, e := f.j.Get(ctx, caller("").Principal, j.JobId)
	t.Fatalf("job timeout: %+v error=%v", v, e)
	return api.Job{}
}
func request(pin, address string) api.PairPeerRequest {
	return api.PairPeerRequest{Body: api.PeerPairingRequest{Address: address, SpkiFingerprint: pin, InvitationId: "invite_test", Secret: "secret"}}
}
func seed(t *testing.T, f *fixture) api.Device {
	t.Helper()
	d := api.Device{DeviceId: "dev_phone", DisplayName: "Phone", Revision: "1", CredentialExpiresAt: time.Unix(2000000000, 0), Roles: []api.DeviceRoles{"receiver"}, Scopes: []api.FeatureScope{}, ReportRelayDeviceIds: []string{}}
	b, _ := json.Marshal(d)
	_, e := f.r.Commit(ctx, repository.CommitRequest{Entities: []repository.EntityChange{{Collection: storage.Devices, ID: d.DeviceId, Value: b}}})
	must(t, e)
	return d
}
func TestDiscoveryJob(t *testing.T) {
	f := setup(t)
	var duration time.Duration
	f.s.options.Discoverer = discoverFunc(func(c context.Context, d time.Duration) ([]Host, error) {
		duration = d
		if _, ok := c.Deadline(); !ok {
			t.Error("missing deadline")
		}
		return []Host{{DeviceID: "dev_peer", Address: "peer.local:8765", DisplayName: "Peer", Fingerprint: f.p.pin}}, nil
	})
	j, e := f.s.DiscoverDevices(ctx, caller("discover"), api.DiscoverDevicesRequest{})
	must(t, e)
	v := wait(t, f, j)
	if v.Status != "succeeded" || duration != 5*time.Second {
		t.Fatalf("%+v duration=%v", v, duration)
	}
	snap, e := f.r.Snapshot(ctx)
	must(t, e)
	items, _ := snap.List(storage.JobItems, repository.ListOptions{})
	snap.Close()
	if len(items) != 1 {
		t.Fatalf("items=%d", len(items))
	}
	var page api.JobItemPage
	must(t, json.Unmarshal(items[0].Value, &page))
	validate(t, "JobItemPage", page)
	if page.Items[0].ItemId != "dev_peer" {
		t.Fatal(page)
	}
	_, e = f.s.target("peer.local:8765")
	must(t, e)
	f.now.Add(601)
	_, e = f.s.target("peer.local:8765")
	code(t, e, "invalid_request")
	n := 30001
	_, e = f.s.DiscoverDevices(ctx, caller("bad"), api.DiscoverDevicesRequest{Body: api.DiscoveryRequest{TimeoutMilliseconds: &n}})
	code(t, e, "invalid_request")
}

// A LAN peer advertises roles in its mDNS text that are not contract DeviceCandidate roles. The job must still succeed:
// the unknown roles are dropped and the peer is listed with the contract roles it does carry.
func TestDiscoveryDropsRolesOutsideContract(t *testing.T) {
	f := setup(t)
	f.s.options.Discoverer = discoverFunc(func(context.Context, time.Duration) ([]Host, error) {
		return []Host{{DeviceID: "dev_lib", Address: "lib.local:8765", DisplayName: "Library", Roles: []string{"LibraryHost", "PlaybackTarget", "host", "Controller"}}}, nil
	})
	j, e := f.s.DiscoverDevices(ctx, caller("discover-roles"), api.DiscoverDevicesRequest{})
	must(t, e)
	if v := wait(t, f, j); v.Status != "succeeded" {
		t.Fatalf("job ended %+v; a peer with non-contract roles must not fail discovery", v)
	}
	snap, e := f.r.Snapshot(ctx)
	must(t, e)
	defer snap.Close()
	items, _ := snap.List(storage.JobItems, repository.ListOptions{})
	if len(items) != 1 {
		t.Fatalf("pages=%d", len(items))
	}
	var page api.JobItemPage
	must(t, json.Unmarshal(items[0].Value, &page))
	if len(page.Items) != 1 || page.Items[0].Status != "succeeded" || page.Items[0].Result == nil {
		t.Fatalf("items=%+v", page.Items)
	}
	candidate, e := page.Items[0].Result.AsDiscoveryItemResult()
	must(t, e)
	if got := candidate.Candidate.Roles; len(got) != 1 || got[0] != api.DeviceCandidateRolesHost {
		t.Fatalf("roles=%v; want only the contract role host", got)
	}
}
func TestPairPeerTargets(t *testing.T) {
	f := setup(t)
	for _, address := range []string{"8.8.8.8:443", "https://127.0.0.1:443", "example.com:443", "peer.local:443", "127.0.0.1:0"} {
		_, e := f.s.PairPeer(ctx, caller(address), request(f.p.pin, address))
		code(t, e, "invalid_request")
	}
	snap, e := f.r.Snapshot(ctx)
	must(t, e)
	definitions, _ := snap.List(storage.JobDefinitions, repository.ListOptions{})
	snap.Close()
	if len(definitions) != 0 {
		t.Fatal("invalid targets accepted a job")
	}
	for _, address := range []string{"127.0.0.1:443", "192.168.1.2:443", "[fc00::1]:443", "[fe80::1]:443", "169.254.1.1:443"} {
		j, e := f.s.PairPeer(ctx, caller(address), request(f.p.pin, address))
		must(t, e)
		if wait(t, f, j).Status != "succeeded" {
			t.Fatal(address)
		}
	}
	f.s.remember(Host{DeviceID: "dev_peer", Address: "peer.local:443", Fingerprint: f.p.pin})
	j, e := f.s.PairPeer(ctx, caller("discovered"), request(f.p.pin, "peer.local:443"))
	must(t, e)
	if v := wait(t, f, j); v.Status != "succeeded" {
		t.Fatalf("%+v", v)
	}
	f.now.Add(600)
	replay, e := f.s.PairPeer(ctx, caller("discovered"), request(f.p.pin, "peer.local:443"))
	must(t, e)
	if replay.JobId != j.JobId {
		t.Fatal("expired discovery changed an accepted request")
	}
	_, e = f.s.PairPeer(ctx, caller("expired"), request(f.p.pin, "peer.local:443"))
	code(t, e, "invalid_request")
}
func TestPairPeerPin(t *testing.T) {
	f := setup(t)
	bad := strings.Repeat("A", 43)
	j, e := f.s.PairPeer(ctx, caller("bad"), request(bad, "127.0.0.1:443"))
	must(t, e)
	if wait(t, f, j).Status != "failed" {
		t.Fatal("pin mismatch succeeded")
	}
	if f.p.redemptions.Load() != 0 {
		t.Fatal("secret sent before pin verification")
	}
	snap, e := f.r.Snapshot(ctx)
	must(t, e)
	_, ok := snap.Get(storage.Devices, "dev_peer")
	snap.Close()
	if ok {
		t.Fatal("stored on mismatch")
	}
	j, e = f.s.PairPeer(ctx, caller("good"), request(f.p.pin, "127.0.0.1:443"))
	must(t, e)
	v := wait(t, f, j)
	if v.Status != "succeeded" {
		t.Fatalf("%+v", v)
	}
	snap, e = f.r.Snapshot(ctx)
	must(t, e)
	defer snap.Close()
	for _, col := range []string{storage.Devices, storage.PeerAuthorisations, storage.Credentials} {
		b, ok := snap.Get(col, "dev_peer")
		if !ok {
			t.Fatal(col)
		}
		var value any
		must(t, json.Unmarshal(b, &value))
		validate(t, storage.Schemas[col], value)
	}
	var cr api.CredentialRecord
	b, _ := snap.Get(storage.Credentials, "dev_peer")
	must(t, json.Unmarshal(b, &cr))
	token, e := f.secrets.Get(cr.SecretRef)
	must(t, e)
	if len(token) != 43 || len(cr.Scopes) != len(apicore.DefaultDeviceGrant()) {
		t.Fatal("default grant/token")
	}
	pages, _ := snap.List(storage.JobItems, repository.ListOptions{})
	var page api.JobItemPage
	must(t, json.Unmarshal(pages[0].Value, &page))
	validate(t, "JobItemPage", page)
	if page.Items[0].Result == nil {
		t.Fatal("missing typed pairing item result")
	}
	j2, e := f.s.PairPeer(ctx, caller("good"), request(f.p.pin, "127.0.0.1:443"))
	must(t, e)
	if j2.JobId != j.JobId || f.p.redemptions.Load() != 1 {
		t.Fatal("not idempotent")
	}
	_, e = f.s.PairPeer(ctx, caller("good"), request(f.p.pin, "127.0.0.2:443"))
	code(t, e, "precondition_failed")
}
func TestPinningClient(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(api.GetIdentityResponse{Result: peerIdentity()})
	}))
	defer server.Close()
	client := NewPinningClient()
	address := strings.TrimPrefix(server.URL, "https://")
	sum := sha256.Sum256(server.Certificate().RawSubjectPublicKeyInfo)
	pin := base64.RawURLEncoding.EncodeToString(sum[:])
	got, e := client.Fingerprint(ctx, address)
	must(t, e)
	if got != pin {
		t.Fatal(got)
	}
	identity, e := client.Identity(ctx, address, pin)
	must(t, e)
	validate(t, "Identity", identity)
	_, e = client.Identity(ctx, address, strings.Repeat("A", 43))
	if e == nil {
		t.Fatal("wrong pin accepted")
	}
}
func TestDeviceManagement(t *testing.T) {
	f := setup(t)
	d := seed(t, f)
	page, e := f.s.ListDevices(ctx, caller(""), api.ListDevicesRequest{})
	must(t, e)
	validate(t, "DevicePage", page)
	if len(page.Items) != 1 {
		t.Fatal(page)
	}
	var patch api.StringPatch
	must(t, json.Unmarshal([]byte(`{"kind":"set","value":"Renamed"}`), &patch))
	r := api.UpdateDeviceRequest{Path: api.UpdateDevicePath{Id: d.DeviceId}, Body: api.DevicePatch{ExpectedRevision: d.Revision, DisplayName: &patch}}
	out, e := f.s.UpdateDevice(ctx, caller("update"), r)
	must(t, e)
	validate(t, "Device", out)
	if out.DisplayName != "Renamed" {
		t.Fatal(out)
	}
	again, e := f.s.UpdateDevice(ctx, caller("update"), r)
	must(t, e)
	if again.Revision != out.Revision {
		t.Fatal("replay")
	}
	_, e = f.s.UpdateDevice(ctx, caller("stale"), r)
	code(t, e, "revision_conflict")
	remote := application.Caller{Principal: apicore.DevicePrincipal("dev_phone", apicore.DefaultDeviceGrant())}
	_, e = f.s.ListDevices(ctx, remote, api.ListDevicesRequest{})
	code(t, e, "permission_denied")
	_, e = f.s.UpdateDevice(ctx, remote, r)
	code(t, e, "permission_denied")
	localWithoutManagement := caller("no-management")
	delete(localWithoutManagement.Principal.Scopes, "devices.manage")
	_, e = f.s.UpdateDevice(ctx, localWithoutManagement, r)
	code(t, e, "permission_denied")
}
func TestSidecarAssignment(t *testing.T) {
	f := setup(t)
	d := seed(t, f)
	v, e := f.s.GetSidecarAssignment(ctx, caller(""), nil)
	must(t, e)
	validate(t, "SidecarAssignment", v)
	if v.PrimaryReceiverDeviceId != nil {
		t.Fatal(v)
	}
	r := api.SetSidecarAssignmentRequest{Body: api.SidecarAssignmentSet{ExpectedRevision: v.Revision, PrimaryReceiverDeviceId: d.DeviceId}}
	out, e := f.s.SetSidecarAssignment(ctx, caller("assign"), r)
	must(t, e)
	validate(t, "SidecarAssignment", out)
	if *out.PrimaryReceiverDeviceId != d.DeviceId {
		t.Fatal(out)
	}
	_, e = f.s.SetSidecarAssignment(ctx, caller("stale"), r)
	code(t, e, "revision_conflict")
	r.Body.ExpectedRevision = out.Revision
	r.Body.PrimaryReceiverDeviceId = "dev_unknown"
	_, e = f.s.SetSidecarAssignment(ctx, caller("unknown"), r)
	code(t, e, "not_found")
}

func TestSidecarAssignmentReadableByPairedDevice(t *testing.T) {
	f := setup(t)
	d := seed(t, f)
	_, e := f.s.SetSidecarAssignment(ctx, caller("assign"), api.SetSidecarAssignmentRequest{Body: api.SidecarAssignmentSet{ExpectedRevision: "0", PrimaryReceiverDeviceId: d.DeviceId}})
	must(t, e)
	want, e := f.s.GetSidecarAssignment(ctx, caller(""), nil)
	must(t, e)
	paired := application.Caller{Principal: apicore.DevicePrincipal("dev_phone", apicore.ScopeSet{"playback.read": {}}), RequestID: "paired"}
	got, e := f.s.GetSidecarAssignment(ctx, paired, nil)
	must(t, e)
	validate(t, "SidecarAssignment", got)
	if string(raw(got)) != string(raw(want)) {
		t.Fatalf("paired read differs: got %s want %s", raw(got), raw(want))
	}
}

func TestPeerRePairingGeneration(t *testing.T) {
	f := setup(t)
	for i := 1; i <= 2; i++ {
		j, e := f.s.PairPeer(ctx, caller(fmt.Sprint(i)), request(f.p.pin, "127.0.0.1:443"))
		must(t, e)
		if v := wait(t, f, j); v.Status != "succeeded" {
			t.Fatalf("%+v", v)
		}
		snap, e := f.r.Snapshot(ctx)
		must(t, e)
		cr, ok, e := read[api.CredentialRecord](snap, storage.Credentials, "dev_peer")
		snap.Close()
		must(t, e)
		if !ok || cr.CredentialGeneration != fmt.Sprint(i) {
			t.Fatalf("generation=%s", cr.CredentialGeneration)
		}
	}
}

type networkFunc func(context.Context) (api.NetworkStatus, error)

func (f networkFunc) Status(c context.Context) (api.NetworkStatus, error) { return f(c) }

func TestNetworkStatus(t *testing.T) {
	f := setup(t)
	f.s.options.Network = networkFunc(func(context.Context) (api.NetworkStatus, error) {
		return api.NetworkStatus{Addresses: []string{"192.168.0.2"}, Port: 8765}, nil
	})
	f.s.options.TLSPin = func(context.Context) (string, error) { return f.p.pin, nil }
	v, e := f.s.GetNetworkStatus(ctx, caller(""), nil)
	must(t, e)
	validate(t, "NetworkStatus", v)
	if v.Port != 8765 || len(v.Addresses) != 1 || !v.TlsRequired {
		t.Fatal(v)
	}
	f.s.options.Network = networkFunc(func(context.Context) (api.NetworkStatus, error) { return api.NetworkStatus{}, errors.New("probe") })
	_, e = f.s.GetNetworkStatus(ctx, caller(""), nil)
	code(t, e, "internal_error")
	f.s.options.Network = nil
	_, e = f.s.GetNetworkStatus(ctx, caller(""), nil)
	code(t, e, "dependency_unavailable")
}

func TestDiscoveryDeadlineAndBatches(t *testing.T) {
	f := setup(t)
	f.s.options.Discoverer = discoverFunc(func(c context.Context, d time.Duration) ([]Host, error) {
		if d != time.Millisecond {
			return nil, fmt.Errorf("unexpected duration %v", d)
		}
		<-c.Done()
		hosts := make([]Host, 201)
		for i := range hosts {
			hosts[i] = Host{DeviceID: fmt.Sprintf("dev_%03d", i), DisplayName: "Peer", Address: fmt.Sprintf("peer-%d.local:8765", i)}
		}
		return hosts, c.Err()
	})
	timeout := 1
	j, e := f.s.DiscoverDevices(ctx, caller("discover"), api.DiscoverDevicesRequest{Body: api.DiscoveryRequest{TimeoutMilliseconds: &timeout}})
	must(t, e)
	v := wait(t, f, j)
	if v.Status != "succeeded" {
		t.Fatalf("%+v", v)
	}
	snap, e := f.r.Snapshot(ctx)
	must(t, e)
	defer snap.Close()
	pages, _ := snap.List(storage.JobItems, repository.ListOptions{})
	if len(pages) != 2 {
		t.Fatalf("pages=%d", len(pages))
	}
	count := 0
	for _, entity := range pages {
		var page api.JobItemPage
		must(t, json.Unmarshal(entity.Value, &page))
		validate(t, "JobItemPage", page)
		if len(page.Items) > 200 {
			t.Fatal("oversized batch")
		}
		count += len(page.Items)
	}
	if count != 201 {
		t.Fatal(count)
	}
}

func TestDeviceScopesAndPagination(t *testing.T) {
	f := setup(t)
	d := seed(t, f)
	cr := api.CredentialRecord{DeviceId: d.DeviceId, CreatedAt: time.Unix(1, 0), ExpiresAt: d.CredentialExpiresAt, CredentialGeneration: "1", Scopes: []api.FeatureScope{}, SecretRef: "none", TokenHash: strings.Repeat("a", 64)}
	other := d
	other.DeviceId = "dev_tv"
	_, e := f.r.Commit(ctx, repository.CommitRequest{Entities: []repository.EntityChange{
		{Collection: storage.Credentials, ID: cr.DeviceId, Value: raw(cr)},
		{Collection: storage.Devices, ID: other.DeviceId, Value: raw(other)},
	}})
	must(t, e)
	limit := 1
	page, e := f.s.ListDevices(ctx, caller(""), api.ListDevicesRequest{Query: &api.ListDevicesQuery{Limit: &limit}})
	must(t, e)
	validate(t, "DevicePage", page)
	if page.NextCursor == nil {
		t.Fatal("missing next cursor")
	}
	nextPage, e := f.s.ListDevices(ctx, caller(""), api.ListDevicesRequest{Query: &api.ListDevicesQuery{Cursor: page.NextCursor}})
	must(t, e)
	validate(t, "DevicePage", nextPage)
	if len(nextPage.Items) != 1 || nextPage.Items[0].DeviceId == page.Items[0].DeviceId {
		t.Fatal(nextPage)
	}
	different := caller("")
	different.Principal.CredentialGeneration = "2"
	_, e = f.s.ListDevices(ctx, different, api.ListDevicesRequest{Query: &api.ListDevicesQuery{Cursor: page.NextCursor}})
	code(t, e, "cursor_expired")
	var scopePatch api.FeatureScopeListPatch
	must(t, json.Unmarshal([]byte(`{"kind":"set","value":["library.read"]}`), &scopePatch))
	r := api.UpdateDeviceRequest{Path: api.UpdateDevicePath{Id: d.DeviceId}, Body: api.DevicePatch{ExpectedRevision: d.Revision, Scopes: &scopePatch}}
	updated, e := f.s.UpdateDevice(ctx, caller("scopes"), r)
	must(t, e)
	validate(t, "Device", updated)
	snap, e := f.r.Snapshot(ctx)
	must(t, e)
	saved, ok, e := read[api.CredentialRecord](snap, storage.Credentials, d.DeviceId)
	snap.Close()
	must(t, e)
	validate(t, "CredentialRecord", saved)
	if !ok || len(saved.Scopes) != 1 || saved.Scopes[0] != "library.read" {
		t.Fatal(saved)
	}
	_, e = f.s.ListDevices(ctx, caller(""), api.ListDevicesRequest{Query: &api.ListDevicesQuery{Cursor: page.NextCursor}})
	code(t, e, "cursor_expired")
	var relayPatch api.StringListPatch
	must(t, json.Unmarshal([]byte(`{"kind":"set","value":["bad id"]}`), &relayPatch))
	r.Body = api.DevicePatch{ExpectedRevision: updated.Revision, ReportRelayDeviceIds: &relayPatch}
	_, e = f.s.UpdateDevice(ctx, caller("invalid-relay"), r)
	code(t, e, "invalid_request")
}

type recordedRepository struct {
	repository.Repository
	mu       sync.Mutex
	writes   []repository.CommitRequest
	conflict bool
}

func (r *recordedRepository) Commit(c context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, entity := range q.Entities {
		if entity.Collection == storage.Devices && r.conflict {
			r.conflict = false
			return repository.CommitResult{}, repository.ErrRevisionConflict
		}
	}
	result, e := r.Repository.Commit(c, q)
	if e == nil {
		r.writes = append(r.writes, q)
	}
	return result, e
}

func TestPairPeerAtomicCommit(t *testing.T) {
	f := setup(t)
	recorded := &recordedRepository{Repository: f.r, conflict: true}
	f.s.options.Repository = recorded
	j, e := f.s.PairPeer(ctx, caller("atomic"), request(f.p.pin, "127.0.0.1:443"))
	must(t, e)
	if v := wait(t, f, j); v.Status != "succeeded" {
		t.Fatalf("%+v", v)
	}
	recorded.mu.Lock()
	defer recorded.mu.Unlock()
	commits := 0
	for _, q := range recorded.writes {
		cols := map[string]bool{}
		for _, entity := range q.Entities {
			cols[entity.Collection] = true
		}
		if !cols[storage.Devices] {
			continue
		}
		commits++
		for _, col := range []string{storage.Devices, storage.Credentials, storage.PeerAuthorisations, storage.JobItems, storage.JobDefinitions} {
			if !cols[col] {
				t.Fatal("missing collection", col)
			}
			logged := false
			for _, entry := range q.ChangeLog {
				if entry.Collection == col {
					logged = true
				}
			}
			if !logged {
				t.Fatal("missing change log", col)
			}
		}
		if len(q.Jobs) != 1 || len(q.Receipts) != 1 || q.ExpectedRevision == "" {
			t.Fatal("incomplete atomic commit")
		}
	}
	if commits != 1 || f.p.redemptions.Load() != 1 {
		t.Fatalf("commits=%d redemptions=%d", commits, f.p.redemptions.Load())
	}
}

func TestDiscoveryCancellation(t *testing.T) {
	f := setup(t)
	entered, release := make(chan struct{}), make(chan struct{})
	f.s.options.Discoverer = discoverFunc(func(c context.Context, d time.Duration) ([]Host, error) {
		close(entered)
		<-release
		return []Host{{DeviceID: "dev_peer", Address: "peer.local:443"}}, nil
	})
	j, e := f.s.DiscoverDevices(ctx, caller("cancel"), api.DiscoverDevicesRequest{})
	must(t, e)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("runner did not start")
	}
	cancelled, e := f.j.Cancel(ctx, caller("").Principal, j.JobId)
	must(t, e)
	validate(t, "Job", cancelled)
	close(release)
	f.j.Close()
	snap, e := f.r.Snapshot(ctx)
	must(t, e)
	defer snap.Close()
	items, _ := snap.List(storage.JobItems, repository.ListOptions{})
	if len(items) != 0 {
		t.Fatal("items committed after cancellation")
	}
}

type uncertainRepository struct{ repository.Repository }

func (r uncertainRepository) Commit(c context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	result, e := r.Repository.Commit(c, q)
	if e != nil {
		return result, e
	}
	for _, entity := range q.Entities {
		if entity.Collection == storage.Devices {
			return repository.CommitResult{}, repository.ErrRecoveryRequired
		}
	}
	return result, nil
}

func TestPairPeerUncertainCommitPreservesSecret(t *testing.T) {
	f := setup(t)
	f.s.options.Repository = uncertainRepository{f.r}
	j, e := f.s.PairPeer(ctx, caller("uncertain"), request(f.p.pin, "127.0.0.1:443"))
	must(t, e)
	if v := wait(t, f, j); v.Status != "failed" {
		t.Fatalf("%+v", v)
	}
	snap, e := f.r.Snapshot(ctx)
	must(t, e)
	cr, ok, e := read[api.CredentialRecord](snap, storage.Credentials, "dev_peer")
	snap.Close()
	must(t, e)
	if !ok {
		t.Fatal("fixture must simulate a durable but uncertain commit")
	}
	_, e = f.secrets.Get(cr.SecretRef)
	must(t, e)
}

func TestMissingHostIdentity(t *testing.T) {
	f := setup(t)
	f.s.options.HostDeviceID = func() string { return "" }
	f.s.options.Discoverer = discoverFunc(func(context.Context, time.Duration) ([]Host, error) { return nil, nil })
	_, e := f.s.DiscoverDevices(ctx, caller("missing-host"), api.DiscoverDevicesRequest{})
	code(t, e, "dependency_unavailable")
}

func TestPairPeerRecordsSyncPeerRole(t *testing.T) {
	f := setup(t)
	j, e := f.s.PairPeer(ctx, caller("sync-role"), request(f.p.pin, "127.0.0.1:443"))
	must(t, e)
	if v := wait(t, f, j); v.Status != "succeeded" {
		t.Fatalf("%+v", v)
	}
	f.p.mu.Lock()
	candidateRoles := f.p.candidate.Roles
	f.p.mu.Unlock()
	if !hasRole(candidateRoles, "syncPeer") || !hasRole(candidateRoles, "host") {
		t.Fatalf("candidate roles=%v want host and syncPeer", candidateRoles)
	}
	snap, e := f.r.Snapshot(ctx)
	must(t, e)
	defer snap.Close()
	b, ok := snap.Get(storage.Devices, "dev_peer")
	if !ok {
		t.Fatal("device not stored")
	}
	var d api.Device
	must(t, json.Unmarshal(b, &d))
	if !deviceHasRole(d.Roles, "syncPeer") || !deviceHasRole(d.Roles, "host") {
		t.Fatalf("stored device roles=%v want host and syncPeer", d.Roles)
	}
	b, ok = snap.Get(storage.PeerAuthorisations, "dev_peer")
	if !ok {
		t.Fatal("peer authorisation not stored")
	}
	var pa api.PeerAuthorisationRecord
	must(t, json.Unmarshal(b, &pa))
	if !stringsContain(pa.Roles, "syncPeer") {
		t.Fatalf("peer authorisation roles=%v want syncPeer", pa.Roles)
	}
}

func hasRole(roles []api.DeviceCandidateRoles, want string) bool {
	for _, r := range roles {
		if string(r) == want {
			return true
		}
	}
	return false
}

func stringsContain(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

func deviceHasRole(roles []api.DeviceRoles, want string) bool {
	for _, r := range roles {
		if string(r) == want {
			return true
		}
	}
	return false
}
