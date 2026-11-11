package syncprotocol

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func snapshotPages(t *testing.T, f *fixture, c application.Caller, view api.SyncSnapshot) []api.SyncSnapshotPage {
	t.Helper()
	var pages []api.SyncSnapshotPage
	var cursor *string
	for {
		page, err := f.service.ReadSyncSnapshot(ctx, c, api.ReadSyncSnapshotRequest{Path: api.ReadSyncSnapshotPath{Id: view.SnapshotId}, Query: &api.ReadSyncSnapshotQuery{Cursor: cursor}})
		if err != nil {
			t.Fatal(err)
		}
		validate(t, "SyncSnapshotPage", page)
		if !reflect.DeepEqual(page.OriginWatermarks, view.OriginWatermarks) {
			t.Fatal("page watermarks changed")
		}
		pages = append(pages, page)
		if page.NextCursor == nil {
			return pages
		}
		cursor = page.NextCursor
	}
}

type interruptedSnapshotRepository struct {
	repository.Repository
	commits int
	failAt  int
}

func (r *interruptedSnapshotRepository) Commit(c context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	r.commits++
	if r.commits == r.failAt {
		return repository.CommitResult{}, errors.New("interrupted snapshot import")
	}
	if len(q.ChangeLog) != len(q.Entities) || len(q.Receipts) == 0 {
		panic("snapshot batch lacks atomic records")
	}
	return r.Repository.Commit(c, q)
}

func TestSnapshotRecoveryWithWatermarks(t *testing.T) {
	source, sink := setup(t), setup(t)
	sink.service.options.HostDeviceID = func() string { return "dev_sink" }
	const count = 201
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("track_%03d", i)
		source.put(storage.Tracks, id, track(id))
	}
	o := api.PlayObservation{ObservationId: "obs_snapshot", OriginDeviceId: "dev_host", DeviceSequence: number(count + 1), TrackId: "track_000", OccurredAt: source.clock.get(), FinishReason: "ended", ElapsedMilliseconds: 1000}
	source.put(storage.Observations, o.ObservationId, o)
	tr := track(o.TrackId)
	tr.Statistics.PlayCount = number(1)
	source.put(storage.Tracks, tr.Id, tr)
	source.put(storage.TrackStatistics, tr.Id, tr.Statistics)
	snap, err := source.repo.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	floor, err := changeHead(snap)
	snap.Close()
	if err != nil {
		t.Fatal(err)
	}
	source.service.options.Repository = compactRepo{source.repo, floor}
	c := source.command("dev_sink")
	view := source.snapshot(c)
	if view.OriginWatermarks == nil {
		t.Fatal("snapshot has no origin watermarks")
	}
	marks := *view.OriginWatermarks
	if len(marks) == 0 {
		t.Fatal("snapshot lost compacted observation origin")
	}
	pages := snapshotPages(t, source, c, view)
	if len(pages) < 2 {
		t.Fatal("fixture must cross a page boundary")
	}
	gate := &interruptedSnapshotRepository{Repository: sink.repo, failAt: 2}
	sink.service.options.Repository = gate
	incoming := sink.command("dev_host")
	if _, err = sink.service.ImportSyncSnapshot(ctx, incoming, pages, marks); err == nil {
		t.Fatal("interruption not observed")
	}
	ss, err := sink.repo.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	state, exists, err := receiptValue[receiveState](ss, &repository.CommitRequest{}, receiveKey("dev_host"))
	ss.Close()
	if err != nil {
		t.Fatal(err)
	}
	if exists && rangePrefix(state.Received) > 0 {
		t.Fatal("watermarks committed before final page")
	}
	sink.service = sink.newService(sink.repo, 0)
	sink.service.options.HostDeviceID = func() string { return "dev_sink" }
	if _, err = sink.service.ImportSyncSnapshot(ctx, incoming, pages, marks); err != nil {
		t.Fatal(err)
	}
	// A fresh recovery, with fresh command receipts, must also be harmless.
	if _, err = sink.service.ImportSyncSnapshot(ctx, sink.command("dev_host"), pages, marks); err != nil {
		t.Fatal(err)
	}
	var stats api.TrackStatistics
	if !sink.read(storage.TrackStatistics, tr.Id, &stats) || stats.PlayCount != number(1) {
		t.Fatal("snapshot observations counted twice", stats)
	}
	validate(t, "TrackStatistics", stats)
	old := change(t, "dev_host", count+1, 1, "observation", o.ObservationId, o)
	statuses(t, sink.importAs(sink.command("dev_host"), old), "duplicate")
	source.put(storage.Tracks, "after_snapshot", track("after_snapshot"))
	delta, err := source.service.ListSyncChanges(ctx, c, api.ListSyncChangesRequest{Query: &api.ListSyncChangesQuery{Cursor: &view.Checkpoint}})
	if err != nil {
		t.Fatal(err)
	}
	validate(t, "SyncChangePage", delta)
	if len(delta.Items) != 1 || delta.Items[0].EntityId != "after_snapshot" {
		t.Fatal("delta did not continue after compacted snapshot", delta)
	}
	sink.importAs(sink.command("dev_host"), delta.Items...)
	if !sink.read(storage.Tracks, "after_snapshot", &tr) {
		t.Fatal("post-snapshot delta lost")
	}
	if !sink.read(storage.TrackStatistics, o.TrackId, &stats) || stats.PlayCount != number(1) {
		t.Fatal("delta counted snapshot observation twice")
	}
	// The stored snapshot provenance contains entity state, not a fabricated change.
	var p api.ReplicaProvenance
	if !sink.read(storage.ReplicaProvenance, "track_000", &p) {
		t.Fatal("snapshot provenance missing")
	}
	validate(t, "ReplicaProvenance", p)
	var env map[string]json.RawMessage
	_ = json.Unmarshal(encoded(p.OriginalValue), &env)
	if _, ok := env["change"]; ok {
		t.Fatal("snapshot fabricated a delta")
	}
}

func TestOriginWatermarksFixed(t *testing.T) {
	f := setup(t)
	remote := change(t, "dev_remote", 7, 3, "track", "remote", track("remote"))
	f.importAs(f.command("dev_remote"), remote)
	f.put(storage.Tracks, "local", track("local"))
	snap, err := f.repo.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	head, err := changeHead(snap)
	snap.Close()
	if err != nil {
		t.Fatal(err)
	}
	c := f.command("dev_reader")
	view := f.snapshot(c)
	if view.OriginWatermarks == nil {
		t.Fatal("missing watermarks")
	}
	want := map[string]string{"dev_host": head, "dev_remote": remote.OriginSequence}
	got := map[string]string{}
	for _, m := range *view.OriginWatermarks {
		got[m.OriginDeviceId] = m.Sequence
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("marks=%v want=%v", got, want)
	}
	f.put(storage.Tracks, "later", track("later"))
	f.service = f.newService(f.repo, 0)
	snapshotPages(t, f, c, view)
}

func TestSnapshotMarksDoNotDiscardNewEntity(t *testing.T) {
	f := setup(t)
	remote := track("remote")
	entity := api.SyncEntity{EntityId: remote.Id, EntityType: "track", OwnerDeviceId: "dev_a", OwnerRevision: remote.Revision}
	entity.Payload, _ = payload("track", encoded(remote))
	marks := []api.OriginWatermark{{OriginDeviceId: "dev_a", Sequence: number(100)}}
	page := api.SyncSnapshotPage{SnapshotId: "snapshot", Checkpoint: "checkpoint", Revision: "1", EventWatermark: "0", SnapshotCursor: "page", Items: []api.SyncEntity{entity}, OwnerWatermarks: []api.OwnerWatermark{}, OriginWatermarks: &marks}
	validate(t, "SyncSnapshotPage", page)
	if _, err := f.service.ImportSyncSnapshot(ctx, f.command("dev_a"), []api.SyncSnapshotPage{page}, marks); err != nil {
		t.Fatal(err)
	}
	// Observation device sequences and catalogue log sequences currently share an origin.
	// A valid subsequent catalogue delta can therefore have a smaller numeric sequence.
	next := change(t, "dev_a", 2, 2, "track", "new_track", track("new_track"))
	statuses(t, f.importAs(f.command("dev_a"), next), "applied")
	var tr api.Track
	if !f.read(storage.Tracks, next.EntityId, &tr) {
		t.Fatal("watermark discarded an unseen entity")
	}
}

func TestSnapshotCannotReplaceLocalTombstone(t *testing.T) {
	f := setup(t)
	tomb := api.TombstoneRecord{Collection: storage.Tracks, EntityId: "owned", Revision: number(5), DeletedAt: f.clock.get(), OwnerDeviceId: ptr("dev_host")}
	f.put(storage.Tombstones, storage.Tracks+"/"+tomb.EntityId, tomb)
	marks := []api.OriginWatermark{{OriginDeviceId: "dev_a", Sequence: number(10)}}
	v := api.SyncEntity{EntityId: tomb.EntityId, EntityType: "track", OwnerDeviceId: "dev_a", OwnerRevision: number(6), Deleted: true}
	page := api.SyncSnapshotPage{SnapshotId: "snapshot", Checkpoint: "checkpoint", Revision: "1", EventWatermark: "0", SnapshotCursor: "page", Items: []api.SyncEntity{v}, OwnerWatermarks: []api.OwnerWatermark{}, OriginWatermarks: &marks}
	validate(t, "SyncSnapshotPage", page)
	_, err := f.service.ImportSyncSnapshot(ctx, f.command("dev_a"), []api.SyncSnapshotPage{page}, marks)
	code(t, err, "permission_denied")
}

func TestSnapshotCrashAfterObservationCommit(t *testing.T) {
	source, sink := setup(t), setup(t)
	sink.service.options.HostDeviceID = func() string { return "dev_sink" }
	tr := track("observed")
	source.put(storage.Tracks, tr.Id, tr)
	observations := []api.PlayObservation{}
	for i := 1; i <= 2; i++ {
		o := api.PlayObservation{ObservationId: fmt.Sprintf("obs_%d", i), OriginDeviceId: "dev_host", DeviceSequence: number(i), TrackId: tr.Id, OccurredAt: source.clock.get(), FinishReason: "ended", ElapsedMilliseconds: 1000}
		observations = append(observations, o)
		source.put(storage.Observations, o.ObservationId, o)
	}
	c := source.command("dev_sink")
	view := source.snapshot(c)
	pages := []api.SyncSnapshotPage{}
	var cursor *string
	for {
		page, err := source.service.ReadSyncSnapshot(ctx, c, api.ReadSyncSnapshotRequest{Path: api.ReadSyncSnapshotPath{Id: view.SnapshotId}, Query: &api.ReadSyncSnapshotQuery{Cursor: cursor, Limit: ptr(1)}})
		if err != nil {
			t.Fatal(err)
		}
		validate(t, "SyncSnapshotPage", page)
		pages = append(pages, page)
		if page.NextCursor == nil {
			break
		}
		cursor = page.NextCursor
	}
	gate := &interruptedSnapshotRepository{Repository: sink.repo, failAt: len(pages)}
	sink.service.options.Repository = gate
	if _, err := sink.service.ImportSyncSnapshot(ctx, sink.command("dev_host"), pages, *view.OriginWatermarks); err == nil {
		t.Fatal("final page did not fail")
	}
	var stats api.TrackStatistics
	if !sink.read(storage.TrackStatistics, tr.Id, &stats) || stats.PlayCount != number(len(observations)-1) {
		t.Fatal("fixture did not persist a partial observation page", stats)
	}
	sink.service = sink.newService(sink.repo, 0)
	sink.service.options.HostDeviceID = func() string { return "dev_sink" }
	if _, err := sink.service.ImportSyncSnapshot(ctx, sink.command("dev_host"), pages, *view.OriginWatermarks); err != nil {
		t.Fatal(err)
	}
	if !sink.read(storage.TrackStatistics, tr.Id, &stats) || stats.PlayCount != number(len(observations)) {
		t.Fatal("recovery duplicated observation count", stats)
	}
	snap, err := sink.repo.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	rows, _ := snap.ScanStream(storage.HistoryStream, "", 200)
	if len(rows) != len(observations) {
		t.Fatal("recovery duplicated history entries")
	}
	for _, row := range rows {
		validate(t, "PlayHistoryEntry", json.RawMessage(row.Value))
	}
}

func TestSnapshotRevisionAndIdempotency(t *testing.T) {
	f := setup(t)
	marks := []api.OriginWatermark{{OriginDeviceId: "dev_a", Sequence: number(9)}}
	tr := track("replica")
	tr.Revision = number(2)
	p, _ := payload("track", encoded(tr))
	entity := api.SyncEntity{EntityId: tr.Id, EntityType: "track", OwnerDeviceId: "dev_a", OwnerRevision: tr.Revision, Payload: p}
	page := api.SyncSnapshotPage{SnapshotId: "snapshot", Checkpoint: "checkpoint", Revision: "2", EventWatermark: "0", SnapshotCursor: "page", Items: []api.SyncEntity{entity}, OwnerWatermarks: []api.OwnerWatermark{}, OriginWatermarks: &marks}
	pages := []api.SyncSnapshotPage{page}
	c := f.command("dev_a")
	first, err := f.service.ImportSyncSnapshot(ctx, c, pages, marks)
	if err != nil {
		t.Fatal(err)
	}
	snap, _ := f.repo.Snapshot(ctx)
	revision := snap.Revision()
	snap.Close()
	second, err := f.service.ImportSyncSnapshot(ctx, c, pages, marks)
	if err != nil || first != second {
		t.Fatal("snapshot request replay changed", err)
	}
	snap, _ = f.repo.Snapshot(ctx)
	if snap.Revision() != revision {
		t.Fatal("replay committed again")
	}
	snap.Close()
	tr.Title = "changed"
	tr.Revision = number(3)
	p, _ = payload("track", encoded(tr))
	pages[0].Items = []api.SyncEntity{{EntityId: tr.Id, EntityType: "track", OwnerDeviceId: "dev_a", OwnerRevision: tr.Revision, Payload: p}}
	_, err = f.service.ImportSyncSnapshot(ctx, c, pages, marks)
	code(t, err, "precondition_failed")
	if _, err = f.service.ImportSyncSnapshot(ctx, f.command("dev_a"), pages, marks); err != nil {
		t.Fatal(err)
	}
	pages[0].Items[0].OwnerRevision = number(2)
	stale := tr
	stale.Title = "stale"
	stale.Revision = number(2)
	pages[0].Items[0].Payload, _ = payload("track", encoded(stale))
	if _, err = f.service.ImportSyncSnapshot(ctx, f.command("dev_a"), pages, marks); err != nil {
		t.Fatal(err)
	}
	var got api.Track
	if !f.read(storage.Tracks, tr.Id, &got) || got.Title != tr.Title {
		t.Fatal("older snapshot replaced newer replica")
	}
	validate(t, "Track", got)
	// Matching revisions are ignored even when an older fixed view differs.
	pages[0].Items[0].OwnerRevision = tr.Revision
	if _, err = f.service.ImportSyncSnapshot(ctx, f.command("dev_a"), pages, marks); err != nil {
		t.Fatal(err)
	}
	if !f.read(storage.Tracks, tr.Id, &got) || got.Title != tr.Title {
		t.Fatal("equal revision replaced replica")
	}
	_, err = f.service.ImportSyncSnapshot(ctx, caller("dev_a"), pages, marks)
	code(t, err, "invalid_request")
	_, err = f.service.ImportSyncSnapshot(ctx, f.command("dev_a"), pages, nil)
	code(t, err, "resync_required")
}

func TestSnapshotRelayRequiresOwnerAllowlist(t *testing.T) {
	f := setup(t)
	authorise(f, "dev_relay", "dev_owner")
	var auth api.PeerAuthorisationRecord
	if !f.read(storage.PeerAuthorisations, "dev_relay", &auth) {
		t.Fatal("missing authorisation")
	}
	auth.Authorisation.AllowedOwnerIds = []string{}
	f.put(storage.PeerAuthorisations, auth.DeviceId, auth)
	marks := []api.OriginWatermark{{OriginDeviceId: "dev_owner", Sequence: number(1)}}
	tr := track("foreign")
	p, _ := payload("track", encoded(tr))
	page := api.SyncSnapshotPage{SnapshotId: "snapshot", Checkpoint: "checkpoint", Revision: "1", EventWatermark: "0", SnapshotCursor: "page", Items: []api.SyncEntity{{EntityId: tr.Id, EntityType: "track", OwnerDeviceId: "dev_owner", OwnerRevision: "1", Payload: p}}, OwnerWatermarks: []api.OwnerWatermark{}, OriginWatermarks: &marks}
	_, err := f.service.ImportSyncSnapshot(ctx, f.command("dev_relay"), []api.SyncSnapshotPage{page}, marks)
	code(t, err, "permission_denied")
}

// A migrated album keeps revision "0" until it is first written. A snapshot carries that state as
// it is, but a live change must still advance the revision, so zero stays invalid there.
func TestSnapshotAcceptsZeroOwnerRevisionButChangesDoNot(t *testing.T) {
	f := setup(t)
	album := api.Album{Id: "album_zero", Title: "Zero", Artists: []api.ArtistCredit{}, Revision: "0", TrackCount: 0, TrackOrder: []api.TrackId{}, TracksPageRef: api.PageRef{Cursor: "cursor_album", Resource: "albums/album_zero/tracks", SnapshotRevision: "0"}}
	entity := api.SyncEntity{EntityId: album.Id, EntityType: "album", OwnerDeviceId: "dev_a", OwnerRevision: "0"}
	entity.Payload, _ = payload("album", encoded(album))
	marks := []api.OriginWatermark{{OriginDeviceId: "dev_a", Sequence: number(10)}}
	page := api.SyncSnapshotPage{SnapshotId: "snapshot", Checkpoint: "checkpoint", Revision: "1", EventWatermark: "0", SnapshotCursor: "page", Items: []api.SyncEntity{entity}, OwnerWatermarks: []api.OwnerWatermark{}, OriginWatermarks: &marks}
	validate(t, "SyncSnapshotPage", page)
	count, err := f.service.ImportSyncSnapshot(ctx, f.command("dev_a"), []api.SyncSnapshotPage{page}, marks)
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("applied %d, want 1", count)
	}
	var got api.Album
	if !f.read(storage.Albums, album.Id, &got) {
		t.Fatal("zero-revision album was not stored")
	}
	live := change(t, "dev_a", 3, 0, "album", "album_live", album)
	_, err = f.service.ImportSyncChanges(ctx, f.command("dev_a"), api.ImportSyncChangesRequest{Body: api.SyncImportBatch{Changes: []api.SyncChange{live}}})
	code(t, err, "invalid_request")
}

func playlistValue(id string, count int) api.Playlist {
	return api.Playlist{Id: id, Title: id, Revision: "1", EntryCount: count, EntriesPageRef: api.PageRef{Cursor: "cursor_" + id, Resource: "playlists/" + id + "/entries", SnapshotRevision: "1"}}
}

func entryRow(playlist, suffix, track string, position int) api.PlaylistEntry {
	return api.PlaylistEntry{EntryId: playlist + "/" + suffix, TrackId: track, Position: position}
}

// receivedEntries lists the entries the sink stores for a playlist, in position order.
func receivedEntries(t *testing.T, f *fixture, playlist string) []api.PlaylistEntry {
	t.Helper()
	s, err := f.repo.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rows, _ := s.List(storage.PlaylistEntries, repository.ListOptions{Limit: 1000})
	out := []api.PlaylistEntry{}
	for _, row := range rows {
		var e api.PlaylistEntry
		if err := json.Unmarshal(row.Value, &e); err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(row.ID, playlist+"/") {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Position < out[j].Position })
	return out
}

// exportPlaylists takes a snapshot from source for sink and returns its pages and watermarks.
func exportPlaylists(t *testing.T, source *fixture) ([]api.SyncSnapshotPage, []api.OriginWatermark) {
	t.Helper()
	c := source.command("dev_sink")
	view := source.snapshot(c)
	if view.OriginWatermarks == nil {
		t.Fatal("snapshot without origin watermarks")
	}
	return snapshotPages(t, source, c, view), *view.OriginWatermarks
}

func TestSnapshotImportsPlaylistEntriesInOrder(t *testing.T) {
	source, sink := setup(t), setup(t)
	sink.service.options.HostDeviceID = func() string { return "dev_sink" }
	source.put(storage.Tracks, "tr_a", track("tr_a"))
	source.put(storage.Tracks, "tr_b", track("tr_b"))
	source.put(storage.Playlists, "playlist_one", playlistValue("playlist_one", 2))
	source.put(storage.PlaylistEntries, "playlist_one/e1", entryRow("playlist_one", "e1", "tr_b", 0))
	source.put(storage.PlaylistEntries, "playlist_one/e2", entryRow("playlist_one", "e2", "tr_a", 1))
	pages, marks := exportPlaylists(t, source)
	if _, err := sink.service.ImportSyncSnapshot(ctx, sink.command("dev_host"), pages, marks); err != nil {
		t.Fatal(err)
	}
	want := []api.PlaylistEntry{entryRow("playlist_one", "e1", "tr_b", 0), entryRow("playlist_one", "e2", "tr_a", 1)}
	if got := receivedEntries(t, sink, "playlist_one"); !reflect.DeepEqual(got, want) {
		t.Fatalf("entries=%v want=%v", got, want)
	}
}

func TestSnapshotRejectsPlaylistEntryCountMismatch(t *testing.T) {
	cases := map[string]struct {
		count     int
		positions []int
	}{
		"count":    {count: 3, positions: []int{0, 1}},
		"position": {count: 2, positions: []int{0, 2}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			source, sink := setup(t), setup(t)
			sink.service.options.HostDeviceID = func() string { return "dev_sink" }
			source.put(storage.Tracks, "tr_a", track("tr_a"))
			source.put(storage.Playlists, "playlist_bad", playlistValue("playlist_bad", tc.count))
			for i, p := range tc.positions {
				id := fmt.Sprintf("e%d", i)
				source.put(storage.PlaylistEntries, "playlist_bad/"+id, entryRow("playlist_bad", id, "tr_a", p))
			}
			pages, marks := exportPlaylists(t, source)
			_, err := sink.service.ImportSyncSnapshot(ctx, sink.command("dev_host"), pages, marks)
			code(t, err, "invalid_request")
		})
	}
}

func TestSnapshotDefersOnlyPlaylistWithMissingTrack(t *testing.T) {
	source, sink := setup(t), setup(t)
	sink.service.options.HostDeviceID = func() string { return "dev_sink" }
	source.put(storage.Tracks, "tr_ok", track("tr_ok"))
	source.put(storage.Playlists, "playlist_good", playlistValue("playlist_good", 1))
	source.put(storage.PlaylistEntries, "playlist_good/e1", entryRow("playlist_good", "e1", "tr_ok", 0))
	source.put(storage.Playlists, "playlist_bad", playlistValue("playlist_bad", 1))
	source.put(storage.PlaylistEntries, "playlist_bad/e1", entryRow("playlist_bad", "e1", "tr_missing", 0))
	pages, marks := exportPlaylists(t, source)
	if _, err := sink.service.ImportSyncSnapshot(ctx, sink.command("dev_host"), pages, marks); err != nil {
		t.Fatalf("snapshot stopped: %v", err)
	}
	if got := receivedEntries(t, sink, "playlist_good"); len(got) != 1 || got[0].TrackId != "tr_ok" {
		t.Fatalf("good playlist entries=%v", got)
	}
	var tr api.Track
	if !sink.read(storage.Tracks, "tr_ok", &tr) {
		t.Fatal("track in the same snapshot was not imported")
	}
	var pl api.Playlist
	if sink.read(storage.Playlists, "playlist_bad", &pl) {
		t.Fatal("playlist with a missing track was imported")
	}
}
