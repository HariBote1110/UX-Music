package syncprotocol

import (
	"context"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// F427/F428: the ack must merge stored ranges before deriving the prefix and the
// missing set; unmerged adjacent ranges used to under-report both.
func TestAckMergesUnmergedRanges(t *testing.T) {
	s := &Service{}
	ack := s.ack("dev_x", receiveState{
		Received: []api.SequenceRange{{First: "3", Last: "4"}, {First: "1", Last: "2"}},
		Applied:  []api.SequenceRange{{First: "1", Last: "2"}, {First: "3", Last: "4"}},
		Rejected: []api.SequenceRange{},
	}, "cp")
	if ack.ReceivedThrough != "4" || ack.AppliedThrough != "4" {
		t.Fatalf("through=%s/%s want 4/4", ack.ReceivedThrough, ack.AppliedThrough)
	}
	if len(ack.MissingRanges) != 0 {
		t.Fatalf("missing=%v want none", ack.MissingRanges)
	}
	overlap := s.ack("dev_x", receiveState{
		Received: []api.SequenceRange{{First: "3", Last: "5"}, {First: "1", Last: "3"}},
		Applied:  []api.SequenceRange{},
		Rejected: []api.SequenceRange{},
	}, "cp")
	if overlap.ReceivedThrough != "5" || len(overlap.MissingRanges) != 0 {
		t.Fatalf("overlap through=%s missing=%v", overlap.ReceivedThrough, overlap.MissingRanges)
	}
}

type emptyKeySpool struct{ SnapshotSpool }

func (emptyKeySpool) Key(context.Context) ([]byte, error) { return []byte{}, nil }

// F429: a spool that hands back an empty key must not silently make every
// cursor and receipt signature forgeable.
func TestNewRejectsEmptySpoolKey(t *testing.T) {
	f := setup(t)
	if _, e := New(Options{Repository: f.repo, Spool: emptyKeySpool{}, HostDeviceID: func() string { return "dev_host" }}); e == nil {
		t.Fatal("empty spool key accepted")
	}
}

// F421: an observation tombstone carries no payload; its kind must still resolve.
func TestTombstoneKindFindsObservation(t *testing.T) {
	f := setup(t)
	f.put(storage.Observations, "obs1", api.PlayObservation{ObservationId: "obs1", OriginDeviceId: "dev_a", DeviceSequence: "1", TrackId: "trk", OccurredAt: f.clock.get()})
	snap, e := f.repo.Snapshot(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer snap.Close()
	kind, e := tombstoneKind(snap, &repository.CommitRequest{}, api.SyncChange{EntityId: "obs1", Kind: "tombstone"})
	if e != nil || kind != "observation" {
		t.Fatalf("kind=%q err=%v", kind, e)
	}
}

// F424: a stale tombstone must not lower the stored tombstone revision, and the
// barrier against older upserts must stay at the higher revision. The tombstone
// is seeded directly so no provenance envelope guards the path.
func TestStaleTombstoneDoesNotLowerBarrier(t *testing.T) {
	f := setup(t)
	id := "gone2"
	f.put(storage.Tombstones, storage.Tracks+"/"+id, api.TombstoneRecord{Collection: storage.Tracks, EntityId: id, Revision: "10", OwnerDeviceId: ptr("dev_a"), DeletedAt: f.clock.get()})
	statuses(t, f.importAs(f.command("dev_a"), change(t, "dev_a", 3, 5, "track", id, nil)), "rejected")
	statuses(t, f.importAs(f.command("dev_a"), change(t, "dev_a", 4, 6, "track", id, track(id))), "rejected")
	var tomb api.TombstoneRecord
	if !f.read(storage.Tombstones, storage.Tracks+"/"+id, &tomb) || tomb.Revision != "10" {
		t.Fatalf("tombstone=%+v", tomb)
	}
}

// F425: the same logical occurrence under a fresh observation ID and device
// sequence is a duplicate, not a second play.
func TestObservationIdentityDedup(t *testing.T) {
	f := setup(t)
	id := "trk1"
	f.put(storage.Tracks, id, track(id))
	base := api.PlayObservation{ObservationId: "obs_a", OriginDeviceId: "dev_a", DeviceSequence: "1", TrackId: id, OccurredAt: f.clock.get(), FinishReason: "ended", ElapsedMilliseconds: 1000, PlaybackSessionId: ptr("ses1"), EntryId: ptr("ent1"), EntryOccurrence: ptr(3)}
	statuses(t, f.importAs(f.command("dev_a"), change(t, "dev_a", 1, 1, "observation", base.ObservationId, base)), "applied")
	again := base
	again.ObservationId = "obs_b"
	again.DeviceSequence = "2"
	statuses(t, f.importAs(f.command("dev_a"), change(t, "dev_a", 2, 1, "observation", again.ObservationId, again)), "duplicate")
	var stats api.TrackStatistics
	if !f.read(storage.TrackStatistics, id, &stats) || stats.PlayCount != "1" {
		t.Fatalf("stats=%+v", stats)
	}
}

// F430: a command receipt must be found again after the caller's credential
// generation changes; the retry returns the stored result without re-committing.
func TestCommandReceiptSurvivesCredentialRotation(t *testing.T) {
	f := setup(t)
	body := api.SyncAck{StreamId: "sync", OriginDeviceId: "dev_host", ReceivedThrough: "0", AppliedThrough: "0", RejectedRanges: []api.SequenceRange{}, MissingRanges: []api.SequenceRange{}}
	first := caller("dev_a")
	first.RequestID = "req_rotation"
	first.Principal.CredentialGeneration = "1"
	out1, e := f.service.AckSyncChanges(ctx, first, api.AckSyncChangesRequest{Body: body})
	if e != nil {
		t.Fatal(e)
	}
	snap, e := f.repo.Snapshot(ctx)
	if e != nil {
		t.Fatal(e)
	}
	revAfterFirst := snap.Revision()
	snap.Close()
	second := caller("dev_a")
	second.RequestID = "req_rotation"
	second.Principal.CredentialGeneration = "2"
	out2, e := f.service.AckSyncChanges(ctx, second, api.AckSyncChangesRequest{Body: body})
	if e != nil {
		t.Fatal(e)
	}
	if out2 != out1 {
		t.Fatalf("replay returned %+v, want stored %+v", out2, out1)
	}
	snap, e = f.repo.Snapshot(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer snap.Close()
	if snap.Revision() != revAfterFirst {
		t.Fatalf("replay re-committed: revision %s -> %s", revAfterFirst, snap.Revision())
	}
}

// F434: reading an intermediate snapshot page must not mark the snapshot as
// delivered; only the final page does.
func TestSnapshotDeliveredOnlyAfterFinalPage(t *testing.T) {
	f := setup(t)
	for i := 0; i < 203; i++ {
		id := "trk_" + number(1000+i)
		f.put(storage.Tracks, id, track(id))
	}
	c := f.command("dev_a")
	view := f.snapshot(c)
	key := subject(c)
	page, e := f.service.ReadSyncSnapshot(ctx, c, api.ReadSyncSnapshotRequest{Path: api.ReadSyncSnapshotPath{Id: view.SnapshotId}, Query: &api.ReadSyncSnapshotQuery{}})
	if e != nil {
		t.Fatal(e)
	}
	if page.NextCursor == nil {
		t.Fatal("expected more pages")
	}
	if got := f.service.delivered[key]; got != 0 {
		t.Fatalf("delivered=%d after intermediate page", got)
	}
	cursor := page.NextCursor
	for cursor != nil {
		page, e = f.service.ReadSyncSnapshot(ctx, c, api.ReadSyncSnapshotRequest{Path: api.ReadSyncSnapshotPath{Id: view.SnapshotId}, Query: &api.ReadSyncSnapshotQuery{Cursor: cursor}})
		if e != nil {
			t.Fatal(e)
		}
		cursor = page.NextCursor
	}
	if got, want := f.service.delivered[key], numeric(page.EventWatermark); got != want {
		t.Fatalf("delivered=%d after final page, want %d", got, want)
	}
}

// F420: a second replacePlaylist in the same commit must remove the entries the
// first replacement wrote, which exist only as pending changes in q.
func TestReplacePlaylistSeesPendingEntries(t *testing.T) {
	f := setup(t)
	snap, e := f.repo.Snapshot(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer snap.Close()
	q := &repository.CommitRequest{}
	pl := api.Playlist{Id: "pl1", Title: "pl1", Revision: "1", EntryCount: 2}
	first := []api.PlaylistEntry{{EntryId: "e1", TrackId: "t1", Position: 0}, {EntryId: "e2", TrackId: "t2", Position: 1}}
	if e := replacePlaylist(snap, q, pl, first); e != nil {
		t.Fatal(e)
	}
	pl.EntryCount = 1
	second := []api.PlaylistEntry{{EntryId: "e3", TrackId: "t3", Position: 0}}
	if e := replacePlaylist(snap, q, pl, second); e != nil {
		t.Fatal(e)
	}
	removed := map[string]bool{}
	for _, change := range q.Entities {
		if change.Collection == storage.PlaylistEntries && change.Delete {
			removed[change.ID] = true
		}
	}
	if !removed["pl1/e1"] || !removed["pl1/e2"] {
		t.Fatalf("pending entries not removed: %v", removed)
	}
}

// F431: when the live entity cannot be emitted (oversized playlist), its
// tombstone must still be emitted instead of being silently consumed.
func TestWalkSyncEntitiesEmitsTombstoneForOmittedLive(t *testing.T) {
	f := setup(t)
	snap, e := f.repo.Snapshot(ctx)
	if e != nil {
		t.Fatal(e)
	}
	rev := snap.Revision()
	snap.Close()
	changes := []repository.EntityChange{{Collection: storage.Playlists, ID: "pl1", Value: encoded(api.Playlist{Id: "pl1", Title: "pl1", Revision: "1", EntryCount: maxPlaylistEntries + 1})}}
	for i := 0; i <= maxPlaylistEntries; i++ {
		entry := api.PlaylistEntry{EntryId: "e" + number(i), TrackId: "t", Position: i}
		changes = append(changes, repository.EntityChange{Collection: storage.PlaylistEntries, ID: "pl1/e" + number(i), Value: encoded(entry)})
	}
	tomb := api.TombstoneRecord{Collection: storage.Playlists, EntityId: "pl1", Revision: "3", DeletedAt: f.clock.get()}
	changes = append(changes, repository.EntityChange{Collection: storage.Tombstones, ID: storage.Playlists + "/pl1", Value: encoded(tomb)})
	if _, e := f.repo.Commit(ctx, repository.CommitRequest{ExpectedRevision: rev, Entities: changes}); e != nil {
		t.Fatal(e)
	}
	snap, e = f.repo.Snapshot(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer snap.Close()
	visited := []api.SyncEntity{}
	e = f.service.walkSyncEntities(snap, "playlist", func(v api.SyncEntity) error {
		visited = append(visited, v)
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	if len(visited) != 1 || !visited[0].Deleted || visited[0].EntityId != "pl1" {
		t.Fatalf("visited=%+v", visited)
	}
}
