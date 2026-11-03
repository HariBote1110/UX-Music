package deviceservice

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/internal/uxsync"
)

type testIdentity string

func (i testIdentity) SPKIFingerprint() string { return string(i) }

type interfaceFunc func(context.Context) ([]api.NetworkInterface, error)

func (f interfaceFunc) List(c context.Context) ([]api.NetworkInterface, error) { return f(c) }
func TestNetworkStatusProjection(t *testing.T) {
	f := setup(t)
	f.s.options.Network = networkFunc(func(context.Context) (api.NetworkStatus, error) { return api.NetworkStatus{Port: 8765}, nil })
	f.s.options.TLSIdentity = testIdentity(f.p.pin)
	f.s.options.Interfaces = interfaceFunc(func(context.Context) ([]api.NetworkInterface, error) {
		return []api.NetworkInterface{{Name: "en0", Addresses: []string{"192.168.1.2"}}}, nil
	})
	now := time.Unix(f.now.Load(), 0)
	p := api.PeerAuthorisationRecord{DeviceId: "dev_peer", UpdatedAt: now, Roles: []string{}}
	p.Reachability.Addresses = []string{"peer.local:8765"}
	p.Reachability.LastSeenAt = &now
	p.Reachability.SpkiFingerprint = &f.p.pin
	b := map[string]any{}
	must(t, json.Unmarshal(raw(p), &b))
	b["token"] = "private-token"
	b["secretRef"] = "private-ref"
	b["path"] = "/private/location"
	_, e := f.r.Commit(ctx, repository.CommitRequest{Entities: []repository.EntityChange{{Collection: storage.PeerAuthorisations, ID: p.DeviceId, Value: raw(b)}}})
	must(t, e)
	v, e := f.s.GetNetworkStatus(ctx, caller(""), nil)
	must(t, e)
	validate(t, "NetworkStatus", v)
	if v.SpkiFingerprint == nil || *v.SpkiFingerprint != f.p.pin || v.Interfaces == nil || len(*v.Interfaces) != 1 || v.Peers == nil || len(*v.Peers) != 1 || !(*v.Peers)[0].Reachable {
		t.Fatalf("projection: %+v", v)
	}
	for _, secret := range []string{"token", "secretRef", "path", "private-token", "private-ref", "/private/location"} {
		if strings.Contains(string(raw(v)), secret) {
			t.Fatal("private field exposed")
		}
	}
	f.now.Add(int64((10 * time.Minute) / time.Second))
	v, e = f.s.GetNetworkStatus(ctx, caller(""), nil)
	must(t, e)
	validate(t, "NetworkStatus", v)
	if (*v.Peers)[0].Reachable {
		t.Fatal("stale contact reachable")
	}
	f.s.remember(Host{DeviceID: p.DeviceId, Address: "peer.local:8765", Fingerprint: f.p.pin})
	v, e = f.s.GetNetworkStatus(ctx, caller(""), nil)
	must(t, e)
	validate(t, "NetworkStatus", v)
	if !(*v.Peers)[0].Reachable {
		t.Fatal("recent discovery unreachable")
	}

}
func TestSidecarClear(t *testing.T) {
	f := setup(t)
	d := seed(t, f)
	v, e := f.s.SetSidecarAssignment(ctx, caller("set"), api.SetSidecarAssignmentRequest{Body: api.SidecarAssignmentSet{ExpectedRevision: "0", PrimaryReceiverDeviceId: d.DeviceId}})
	must(t, e)
	validate(t, "SidecarAssignment", v)
	var r api.SetSidecarAssignmentRequest
	must(t, json.Unmarshal(raw(map[string]any{"body": map[string]any{"expectedRevision": v.Revision}}), &r))
	out, e := f.s.SetSidecarAssignment(ctx, caller("clear"), r)
	must(t, e)
	validate(t, "SidecarAssignment", out)
	got, e := f.s.GetSidecarAssignment(ctx, caller(""), nil)
	must(t, e)
	validate(t, "SidecarAssignment", got)
	if out.PrimaryReceiverDeviceId != nil || got.PrimaryReceiverDeviceId != nil {
		t.Fatal("assignment not cleared")
	}
	again, e := f.s.SetSidecarAssignment(ctx, caller("clear"), r)
	must(t, e)
	if string(raw(out)) != string(raw(again)) {
		t.Fatal("replay changed")
	}
}
func TestMDNSPinMismatch(t *testing.T) {
	f := setup(t)
	now := time.Unix(f.now.Load(), 0)
	p := api.PeerAuthorisationRecord{DeviceId: "dev_peer", UpdatedAt: now, Roles: []string{}}
	p.Reachability.Addresses = []string{}
	p.Reachability.SpkiFingerprint = &f.p.pin
	_, e := f.r.Commit(ctx, repository.CommitRequest{Entities: []repository.EntityChange{{Collection: storage.PeerAuthorisations, ID: p.DeviceId, Value: raw(p)}}})
	must(t, e)
	other := strings.Repeat("B", 43)
	txt, e := MDNSText(uxsync.MDNSAdvertiseInfo{DeviceID: p.DeviceId}, testIdentity(other))
	must(t, e)
	if mdnsPin(txt) != other {
		t.Fatal("spki TXT not round tripped")
	}
	f.s.options.Discoverer = discoverFunc(func(context.Context, time.Duration) ([]Host, error) {
		return []Host{{DeviceID: p.DeviceId, DisplayName: "Peer", Address: "peer.local:8765", Fingerprint: mdnsPin(txt)}}, nil
	})
	j, e := f.s.DiscoverDevices(ctx, caller("discover"), api.DiscoverDevicesRequest{})
	must(t, e)
	wait(t, f, j)
	snap, e := f.r.Snapshot(ctx)
	must(t, e)
	defer snap.Close()
	saved, _, e := read[api.PeerAuthorisationRecord](snap, storage.PeerAuthorisations, p.DeviceId)
	must(t, e)
	if *saved.Reachability.SpkiFingerprint != f.p.pin {
		t.Fatal("stored pin replaced")
	}
	entries, _ := snap.List(storage.JobItems, repository.ListOptions{})
	var page api.JobItemPage
	must(t, json.Unmarshal(entries[0].Value, &page))
	validate(t, "JobItemPage", page)
	if page.Items[0].Status != "failed" || page.Items[0].Error == nil || page.Items[0].Error.Code != "precondition_failed" {
		t.Fatal("pin mismatch not marked")
	}
	_, e = f.s.target("peer.local:8765")
	code(t, e, "invalid_request")
}

func TestPeerReachableAfterCommit(t *testing.T) {
	f := setup(t)
	pin := f.p.pin
	p := api.PeerAuthorisationRecord{DeviceId: "dev_peer", Roles: []string{}, UpdatedAt: time.Unix(f.now.Load(), 0)}
	p.Reachability.SpkiFingerprint = &pin
	_, e := f.r.Commit(ctx, repository.CommitRequest{Entities: []repository.EntityChange{{Collection: storage.PeerAuthorisations, ID: p.DeviceId, Value: raw(p)}}})
	must(t, e)
	calls := make(chan string, 4)
	f.s.options.OnPeerReachable = func(id string) {
		if !f.s.mu.TryLock() {
			t.Error("callback holds command lock")
			return
		}
		f.s.mu.Unlock()
		if !f.s.memoryMu.TryLock() {
			t.Error("callback holds memory lock")
			return
		}
		f.s.memoryMu.Unlock()
		snap, err := f.r.Snapshot(ctx)
		if err != nil {
			t.Error(err)
			return
		}
		defer snap.Close()
		saved, _, err := read[api.PeerAuthorisationRecord](snap, storage.PeerAuthorisations, id)
		if err != nil || saved.Reachability.LastSeenAt == nil || saved.Reachability.LastSeenAt.Unix() != f.now.Load() {
			t.Error("callback before durable reachability")
		}
		calls <- id
	}
	f.s.options.Discoverer = discoverFunc(func(context.Context, time.Duration) ([]Host, error) {
		return []Host{{DeviceID: p.DeviceId, DisplayName: "Peer", Address: "peer.local:8765", Fingerprint: pin}}, nil
	})
	discover := func(id string) {
		j, err := f.s.DiscoverDevices(ctx, caller(id), api.DiscoverDevicesRequest{})
		must(t, err)
		wait(t, f, j)
	}
	discover("first")
	if len(calls) != 1 {
		t.Fatalf("first transition: %d", len(calls))
	}
	discover("again")
	if len(calls) != 1 {
		t.Fatal("duplicate reachable callback")
	}
	f.now.Add(int64((10 * time.Minute) / time.Second))
	discover("return")
	if len(calls) != 2 {
		t.Fatal("missing reachable transition")
	}
}
