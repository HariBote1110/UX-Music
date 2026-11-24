package deviceservice

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// startFlakyJobs fails the first Start call and delegates the rest, simulating
// a transient failure between the durable accept commit and the job starting.
type startFlakyJobs struct {
	inner *jobs.Service
	fails atomic.Int32
}

func (w *startFlakyJobs) AcceptInCommit(ctx context.Context, r jobs.AcceptRequest, x jobs.CommitExtras) (api.Job, error) {
	return w.inner.AcceptInCommit(ctx, r, x)
}
func (w *startFlakyJobs) Start(id string, runner jobs.Runner) error {
	if w.fails.Add(-1) >= 0 {
		return errors.New("start unavailable")
	}
	return w.inner.Start(id, runner)
}

// TestAcceptReplayRestartsJobAfterStartFailure covers F175: when Start fails
// after AcceptInCommit has persisted the job and the receipt, a replay of the
// same request must start the stranded job instead of returning it queued
// forever.
func TestAcceptReplayRestartsJobAfterStartFailure(t *testing.T) {
	f := setup(t)
	flaky := &startFlakyJobs{inner: f.j}
	flaky.fails.Store(1)
	s := New(Options{Repository: f.r, Clock: func() time.Time { return time.Unix(f.now.Load(), 0) }, Jobs: flaky, HostDeviceID: func() string { return "dev_host" }})
	s.options.Discoverer = discoverFunc(func(context.Context, time.Duration) ([]Host, error) { return []Host{}, nil })

	first, e := s.DiscoverDevices(ctx, caller("stranded"), api.DiscoverDevicesRequest{})
	if e == nil {
		t.Fatal("first attempt must surface the Start failure")
	}
	replayed, e := s.DiscoverDevices(ctx, caller("stranded"), api.DiscoverDevicesRequest{})
	must(t, e)
	if replayed.JobId != first.JobId {
		t.Fatalf("replay returned job %s, want the accepted job %s", replayed.JobId, first.JobId)
	}
	if v := wait(t, f, replayed); v.Status != "succeeded" {
		t.Fatalf("stranded job ended %+v, want succeeded after the replay restarted it", v)
	}
}

// TestPairPeerRePairPreservesLocalRelayConfiguration covers F176: re-pairing a
// peer refreshes its credential, but the locally configured peer authorisation
// and report-relay routing must not be reset by the fresh records the runner
// builds.
func TestPairPeerRePairPreservesLocalRelayConfiguration(t *testing.T) {
	f := setup(t)
	j, e := f.s.PairPeer(ctx, caller("first"), request(f.p.pin, "127.0.0.1:443"))
	must(t, e)
	if v := wait(t, f, j); v.Status != "succeeded" {
		t.Fatalf("initial pairing ended %+v", v)
	}
	snap, e := f.r.Snapshot(ctx)
	must(t, e)
	record, ok, e := read[api.PeerAuthorisationRecord](snap, storage.PeerAuthorisations, "dev_peer")
	must(t, e)
	if !ok {
		t.Fatal("peer record missing after pairing")
	}
	device, ok, e := read[api.Device](snap, storage.Devices, "dev_peer")
	must(t, e)
	if !ok {
		t.Fatal("device record missing after pairing")
	}
	snap.Close()
	record.RelayAllowed = true
	record.Authorisation = &api.PeerAuthorisation{PeerDeviceId: "dev_peer", AllowedOwnerIds: []string{"dev_host"}, AllowedOriginIds: []string{"dev_host"}, MayRelay: true, Revision: "1"}
	device.ReportRelayDeviceIds = []string{"dev_relay"}
	peerBytes, e := json.Marshal(record)
	must(t, e)
	deviceBytes, e := json.Marshal(device)
	must(t, e)
	_, e = f.r.Commit(ctx, repository.CommitRequest{Entities: []repository.EntityChange{
		{Collection: storage.PeerAuthorisations, ID: "dev_peer", Value: peerBytes},
		{Collection: storage.Devices, ID: "dev_peer", Value: deviceBytes},
	}})
	must(t, e)

	j, e = f.s.PairPeer(ctx, caller("second"), request(f.p.pin, "127.0.0.1:443"))
	must(t, e)
	if v := wait(t, f, j); v.Status != "succeeded" {
		t.Fatalf("re-pairing ended %+v", v)
	}
	snap, e = f.r.Snapshot(ctx)
	must(t, e)
	defer snap.Close()
	record, ok, e = read[api.PeerAuthorisationRecord](snap, storage.PeerAuthorisations, "dev_peer")
	must(t, e)
	if !ok || !record.RelayAllowed || record.Authorisation == nil || !record.Authorisation.MayRelay {
		t.Fatalf("re-pairing reset the peer authorisation: %+v", record)
	}
	device, ok, e = read[api.Device](snap, storage.Devices, "dev_peer")
	must(t, e)
	if !ok || len(device.ReportRelayDeviceIds) != 1 || device.ReportRelayDeviceIds[0] != "dev_relay" {
		t.Fatalf("re-pairing reset the report-relay routing: %+v", device.ReportRelayDeviceIds)
	}
}

// TestMDNSPinSkipsEmptyEntries covers part of F173: an empty spki= TXT entry
// must not shadow a valid pin advertised after it.
func TestMDNSPinSkipsEmptyEntries(t *testing.T) {
	if got := mdnsPin([]string{"spki=", "spki=validpin"}); got != "validpin" {
		t.Fatalf("mdnsPin=%q, want validpin", got)
	}
	if got := mdnsPin([]string{"spki="}); got != "" {
		t.Fatalf("mdnsPin=%q, want empty", got)
	}
	if got := mdnsPin([]string{"other=1"}); got != "" {
		t.Fatalf("mdnsPin=%q, want empty", got)
	}
}
