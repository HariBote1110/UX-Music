package syncrunner

import (
	"context"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/internal/syncprotocol"
)

type compactedRepository struct {
	repository.Repository
	floor string
}
type compactedSnapshot struct {
	repository.Snapshot
	floor string
}

func (r compactedRepository) Snapshot(ctx context.Context) (repository.Snapshot, error) {
	snap, err := r.Repository.Snapshot(ctx)
	return compactedSnapshot{snap, r.floor}, err
}
func (s compactedSnapshot) ChangeLog(after string, limit int) ([]repository.ChangeLogEntry, string) {
	a, _ := strconv.ParseUint(after, 10, 64)
	f, _ := strconv.ParseUint(s.floor, 10, 64)
	if a < f {
		after = s.floor
	}
	return s.Snapshot.ChangeLog(after, limit)
}

type snapshotDeltaPeer struct {
	*fakePeer
	afterSnapshot func()
}

func (p snapshotDeltaPeer) CreateSyncSnapshot(ctx context.Context, peer string, c application.Caller, q api.CreateSyncSnapshotRequest) (api.SyncSnapshot, error) {
	view, err := p.fakePeer.CreateSyncSnapshot(ctx, peer, c, q)
	if err == nil && p.afterSnapshot != nil {
		p.afterSnapshot()
	}
	return view, err
}
func TestSnapshotRecoveryWithWatermarks(t *testing.T) {
	a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
	pair(t, a, b)
	tr := fixtureTrack("compacted")
	seed(t, b, storage.Tracks, tr.Id, tr)
	seedHistory(t, b, tr.Id)
	snap, err := b.repo.Snapshot(background)
	require(t, err)
	floor := "0"
	for {
		rows, more := snap.ChangeLog(floor, 200)
		if len(rows) > 0 {
			floor = rows[len(rows)-1].Sequence
		}
		if more == "" {
			break
		}
	}
	snap.Close()
	spool, err := syncprotocol.NewFileSnapshotSpool(filepath.Join(t.TempDir(), "recovery-spool"))
	require(t, err)
	protocol, err := syncprotocol.New(syncprotocol.Options{Repository: compactedRepository{b.repo, floor}, Spool: spool, Clock: func() time.Time { return now }, HostDeviceID: func() string { return b.id }})
	require(t, err)
	a.peer.protocol = protocol
	a.service.options.Peers = snapshotDeltaPeer{a.peer, func() { seed(t, b, storage.Tracks, "after_snapshot", fixtureTrack("after_snapshot")) }}
	j := targetRun(t, a, b.id, "pull", false, "recover")
	if j.Status != "succeeded" {
		t.Fatal(string(raw(j)))
	}
	for _, id := range []string{tr.Id, "after_snapshot"} {
		if _, ok := getTrack(t, a, id); !ok {
			t.Fatal("recovery lost entity", id)
		}
	}
	if len(history(t, a)) != len(history(t, b)) {
		t.Fatal("compacted observation lost")
	}
	a.service.options.Peers = a.peer
	a.peer.mu.Lock()
	a.peer.expired = true
	a.peer.mu.Unlock()
	j = targetRun(t, a, b.id, "pull", true, "recover-again")
	if j.Status != "succeeded" {
		t.Fatal(string(raw(j)))
	}
	if len(history(t, a)) != len(history(t, b)) {
		t.Fatal("recovery counted history twice")
	}
	snap, err = a.repo.Snapshot(background)
	require(t, err)
	stats, ok, err := read[api.TrackStatistics](snap, storage.TrackStatistics, tr.Id)
	snap.Close()
	require(t, err)
	if !ok || stats.PlayCount != number(uint64(len(history(t, b)))) {
		t.Fatal("recovery counted statistics twice", stats)
	}
	validate(t, "TrackStatistics", stats)
}
