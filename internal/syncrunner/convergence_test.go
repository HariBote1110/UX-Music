package syncrunner

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"sync"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func seedHistory(t *testing.T, h *host, track string) {
	t.Helper()
	snap, e := h.repo.Snapshot(background)
	require(t, e)
	q := repository.CommitRequest{ExpectedRevision: snap.Revision()}
	sequence := uint64(1)
	for after := ""; ; {
		rows, more := snap.List(storage.Observations, repository.ListOptions{After: after, Limit: 200})
		sequence += uint64(len(rows))
		if more == "" {
			break
		}
		after = more
	}
	snap.Close()
	o := api.PlayObservation{ObservationId: "obs_" + h.id, OriginDeviceId: h.id, DeviceSequence: number(sequence), TrackId: track, OccurredAt: h.service.options.Clock(), FinishReason: "ended", ElapsedMilliseconds: 1000}
	validate(t, "PlayObservation", o)
	entry := api.PlayHistoryEntry{Observation: o, CountContribution: "counted"}
	validate(t, "PlayHistoryEntry", entry)
	put(&q, storage.Observations, o.ObservationId, o)
	put(&q, storage.TrackStatistics, track, api.TrackStatistics{PlayCount: number(sequence), LastPlayedAt: &o.OccurredAt})
	q.Appends = []repository.AppendRecord{{Stream: storage.HistoryStream, Value: raw(entry)}}
	_, e = h.repo.Commit(background, q)
	require(t, e)
}
func history(t *testing.T, h *host) []api.PlayHistoryEntry {
	t.Helper()
	snap, e := h.repo.Snapshot(background)
	require(t, e)
	defer snap.Close()
	out := []api.PlayHistoryEntry{}
	after := ""
	for {
		rows, more := snap.ScanStream(storage.HistoryStream, after, 200)
		for _, row := range rows {
			var entry api.PlayHistoryEntry
			require(t, json.Unmarshal(row.Value, &entry))
			validate(t, "PlayHistoryEntry", entry)
			out = append(out, entry)
		}
		if more == "" {
			break
		}
		after = more
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Observation.ObservationId < out[j].Observation.ObservationId })
	return out
}
func TestSyncHistoryConvergence(t *testing.T) {
	for _, direction := range []string{"pull", "push", "both"} {
		for _, catalogue := range []bool{false, true} {
			t.Run(fmt.Sprint(direction, catalogue), func(t *testing.T) {
				a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
				pair(t, a, b)
				seed(t, a, storage.Tracks, "track_a", fixtureTrack("track_a"))
				seed(t, b, storage.Tracks, "track_b", fixtureTrack("track_b"))
				seedHistory(t, a, "track_a")
				seedHistory(t, b, "track_b")
				expectedA, expectedB := history(t, a), history(t, b)
				j := targetRun(t, a, b.id, direction, catalogue, "sync")
				if j.Status != "succeeded" {
					t.Fatalf("job: %s", raw(j))
				}
				if direction != "push" {
					expectedA = append(expectedA, expectedB...)
					sort.Slice(expectedA, func(i, j int) bool {
						return expectedA[i].Observation.ObservationId < expectedA[j].Observation.ObservationId
					})
					if got := history(t, a); !reflect.DeepEqual(got, expectedA) {
						t.Fatalf("pull history %s != %s", raw(got), raw(expectedA))
					}
				}
				if direction != "pull" {
					expected := append(history(t, b)[:0:0], history(t, a)...)
					if direction == "push" {
						expected = append(expected, expectedB...)
						sort.Slice(expected, func(i, j int) bool {
							return expected[i].Observation.ObservationId < expected[j].Observation.ObservationId
						})
					}
					if got := history(t, b); !reflect.DeepEqual(got, expected) {
						t.Fatalf("push history %s != %s", raw(got), raw(expected))
					}
				}
				beforeA, beforeB := history(t, a), history(t, b)
				targetRun(t, a, b.id, direction, catalogue, "repeat")
				if !reflect.DeepEqual(history(t, a), beforeA) || !reflect.DeepEqual(history(t, b), beforeB) {
					t.Fatal("history counted twice")
				}
			})
		}
	}
}

type notifyingJobs struct {
	*jobs.Service
	*progressRecorder
}

type progressRecorder struct {
	mu            sync.Mutex
	notifications []jobs.Notification
}

func (p *progressRecorder) Notify(n jobs.Notification) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.notifications = append(p.notifications, n)
}
func TestSyncProgressAndRunDeduplication(t *testing.T) {
	a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
	pair(t, a, b)
	recorder := &progressRecorder{}
	j, e := jobs.New(a.repo, recorder)
	require(t, e)
	t.Cleanup(j.Close)
	a.jobs = j
	a.service.options.Jobs = notifyingJobs{j, recorder}
	request := api.RunSyncRequest{Body: api.SyncRunCreate{PeerIds: []string{b.id}, Direction: "both", CatalogueOnly: true, Encoding: api.DiscEncoding{Format: "flac"}}}
	initial, e := a.service.RunSync(background, local("run"), request)
	require(t, e)
	terminal := waitJob(t, a, initial.JobId)
	j.Close()
	replayed, e := a.service.RunSync(background, local("run"), request)
	require(t, e)
	validate(t, "Job", replayed)
	if !reflect.DeepEqual(initial, replayed) {
		t.Fatal("acceptance receipt changed")
	}
	request.Body.Direction = "push"
	_, e = a.service.RunSync(background, local("run"), request)
	code(t, e, "precondition_failed")
	recorder.mu.Lock()
	notifications := append([]jobs.Notification{}, recorder.notifications...)
	recorder.mu.Unlock()
	terminalNotified := false
	stages := map[api.SyncTransferProgressStage]bool{}
	for _, n := range notifications {
		validate(t, "Job", n.Job)
		if n.Job.JobId == terminal.JobId && n.Job.Status == terminal.Status {
			terminalNotified = true
		}
		if n.Progress != nil {
			validate(t, "JobProgressPayload", n.Progress)
			p, e := n.Progress.AsSyncTransferProgress()
			require(t, e)
			validate(t, "SyncTransferProgress", p)
			stages[p.Stage] = true
		}
	}
	for _, stage := range []api.SyncTransferProgressStage{"preparing", "transferring", "verifying", "committing"} {
		if !stages[stage] {
			t.Fatal(stage)
		}
	}
	if !terminalNotified {
		t.Fatal("committed terminal job was not notified")
	}
	items, e := j.ListJobItems(background, apicore.LocalPrincipal(), terminal.JobId, api.JobItemQuery{})
	require(t, e)
	validate(t, "JobItemPage", items)
	if len(items.Items) != 2 {
		t.Fatal(len(items.Items))
	}
}
func TestOriginBatchLimit(t *testing.T) {
	changes := []api.SyncChange{}
	for i := 0; i < 601; i++ {
		changes = append(changes, api.SyncChange{ChangeId: fmt.Sprint(i), OriginDeviceId: fmt.Sprintf("dev_%d", i%3)})
	}
	seen := map[string]bool{}
	for _, batch := range splitChanges(changes) {
		if len(batch) > 200 {
			t.Fatal(len(batch))
		}
		for _, ch := range batch {
			if ch.OriginDeviceId != batch[0].OriginDeviceId || seen[ch.ChangeId] {
				t.Fatal(ch)
			}
			seen[ch.ChangeId] = true
		}
	}
	if len(seen) != len(changes) {
		t.Fatal("lost change")
	}
}
func TestRejectedOnlyPartial(t *testing.T) {
	a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
	pair(t, a, b)
	seed(t, a, storage.Tracks, "reject", fixtureTrack("reject"))
	a.peer.rewrite = func(r api.SyncImportResult) api.SyncImportResult {
		for i := range r.Items {
			r.Items[i].Status = "rejected"
			dto := apicore.PermissionDenied().ErrorDTO()
			r.Items[i].Error = &dto
		}
		return r
	}
	j := targetRun(t, a, b.id, "push", true, "rejected")
	if j.Status != "partiallySucceeded" {
		t.Fatalf("rejections reported %s", j.Status)
	}
}

var _ jobs.Runner = runnerFunc(func(context.Context, jobs.JobHandle) error { return nil })

func validateStored(t *testing.T, h *host) {
	t.Helper()
	snap, e := h.repo.Snapshot(background)
	require(t, e)
	defer snap.Close()
	for col, name := range storage.Schemas {
		require(t, walk(snap, col, func(row repository.Entity) error {
			validate(t, name, json.RawMessage(row.Value))
			if col == storage.JobDefinitions {
				var d api.JobDefinition
				require(t, json.Unmarshal(row.Value, &d))
				record, ok := snap.Job(d.JobId)
				if !ok {
					t.Fatal("missing job")
				}
				validate(t, "Job", json.RawMessage(record.Value))
			}
			return nil
		}))
	}
}
func TestOwnerProposalTypesAndStoredDTOs(t *testing.T) {
	for _, kind := range []string{"album", "playlist"} {
		t.Run(kind, func(t *testing.T) {
			a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
			pair(t, a, b)
			var p api.SyncEntityPayload
			switch kind {
			case "album":
				v := api.Album{Id: "entity", Revision: "1", Title: "before", Artists: []api.ArtistCredit{}, TrackOrder: []string{}, TracksPageRef: api.PageRef{Resource: "/albums/entity/tracks", Cursor: "entity", SnapshotRevision: "1"}}
				seed(t, a, storage.Albums, v.Id, v)
				v.Title = "after"
				require(t, p.FromSyncAlbumPayload(api.SyncAlbumPayload{Kind: "album", Value: v}))
			case "playlist":
				v := api.Playlist{Id: "entity", Revision: "1", Title: "before", EntriesPageRef: api.PageRef{Resource: "/playlists/entity/entries", Cursor: "entity", SnapshotRevision: "1"}}
				seed(t, a, storage.Playlists, v.Id, v)
				v.Title = "after"
				require(t, p.FromSyncPlaylistPayload(api.SyncPlaylistPayload{Kind: "playlist", Value: v, Entries: []api.PlaylistEntry{}}))
			}
			j, e := a.service.ProposeSyncMutation(background, device(b.id, "proposal"), api.ProposeSyncMutationRequest{Body: api.SyncMutationProposal{OwnerDeviceId: a.id, EntityId: "entity", ExpectedOwnerRevision: "1", Mutation: p}})
			require(t, e)
			j = waitJob(t, a, j.JobId)
			if j.Status != "succeeded" {
				t.Fatal(string(raw(j)))
			}
			a.jobs.Close()
			validateStored(t, a)
		})
	}
}
func TestRunCancellationResult(t *testing.T) {
	a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
	pair(t, a, b)
	g := gatedJobs{a.jobs, make(chan struct{}), make(chan struct{})}
	a.service.options.Jobs = g
	j, e := a.service.RunSync(background, local("start"), api.RunSyncRequest{Body: api.SyncRunCreate{PeerIds: []string{b.id}, Direction: "pull", CatalogueOnly: true, Encoding: api.DiscEncoding{Format: "flac"}}})
	require(t, e)
	<-g.entered
	_, e = a.jobs.Cancel(background, apicore.LocalPrincipal(), j.JobId)
	require(t, e)
	close(g.release)
	a.jobs.Close()
	j, e = a.jobs.Get(background, apicore.LocalPrincipal(), j.JobId)
	require(t, e)
	validate(t, "Job", j)
	if j.Result == nil {
		t.Fatal("cancelled run has no resumable result")
	}
	r, e := j.Result.AsSyncRunResult()
	require(t, e)
	validate(t, "SyncRunResult", r)
	if j.Status != "cancelled" || r.PauseReason == nil || *r.PauseReason != "cancelled" || !r.Resumable {
		t.Fatal(string(raw(j)))
	}
	validateStored(t, a)
}

type proposalRaceRepository struct {
	repository.Repository
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (r *proposalRaceRepository) Commit(ctx context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	for _, entity := range q.Entities {
		if entity.Collection == storage.Tracks {
			r.once.Do(func() { close(r.entered); <-r.release })
			break
		}
	}
	return r.Repository.Commit(ctx, q)
}
func TestProposalCancelAgainstCommit(t *testing.T) {
	a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
	pair(t, a, b)
	track := fixtureTrack("track")
	seed(t, a, storage.Tracks, track.Id, track)
	gate := &proposalRaceRepository{Repository: a.repo, entered: make(chan struct{}), release: make(chan struct{})}
	a.service.options.Repository = gate
	replacement := track
	replacement.Title = "changed"
	j, e := a.service.ProposeSyncMutation(background, device(b.id, "race"), proposal(t, replacement, a.id, track.Revision))
	require(t, e)
	<-gate.entered
	_, e = a.jobs.Cancel(background, apicore.LocalPrincipal(), j.JobId)
	require(t, e)
	close(gate.release)
	a.jobs.Close()
	got, _ := getTrack(t, a, track.Id)
	if got.Title != track.Title {
		t.Fatal("cancel lost atomic apply race")
	}
	validateStored(t, a)
}

func TestSnapshotCannotSilentlySkipMissingLog(t *testing.T) {
	a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
	pair(t, a, b)
	seed(t, b, storage.Tracks, "retained", fixtureTrack("retained"))
	a.peer.hideChanges = true
	a.peer.omitWatermarks = true
	j := targetRun(t, a, b.id, "pull", true, "missing-log")
	if j.Status != "failed" || j.Error == nil || j.Error.Code != "resync_required" {
		t.Fatal("snapshot entity without authentic delta was reported complete", string(raw(j)))
	}
}

// countedPlay records one counted play of track on h, as playback does: the observation,
// its statistics and the change-log entries that let a peer pull them. The device sequence of a
// play is the engine's report sequence, which is not the change-log sequence of the same origin.
func countedPlay(t *testing.T, h *host, track, observation string, deviceSequence uint64) {
	t.Helper()
	snap, e := h.repo.Snapshot(background)
	require(t, e)
	rev := snap.Revision()
	stats := api.TrackStatistics{PlayCount: "0"}
	if sb, ok := snap.Get(storage.TrackStatistics, track); ok {
		require(t, json.Unmarshal(sb, &stats))
	}
	require(t, snap.Close())
	if stats.PlayCount == "" {
		stats.PlayCount = "0"
	}
	count, e := strconv.ParseUint(stats.PlayCount, 10, 64)
	require(t, e)
	occurred := h.service.options.Clock()
	o := api.PlayObservation{ObservationId: observation, OriginDeviceId: h.id, DeviceSequence: number(deviceSequence), TrackId: track, OccurredAt: occurred, FinishReason: "ended", ElapsedMilliseconds: 1000}
	validate(t, "PlayObservation", o)
	stats.PlayCount = number(count + 1)
	stats.LastPlayedAt = &occurred
	q := repository.CommitRequest{ExpectedRevision: rev}
	put(&q, storage.Observations, o.ObservationId, o)
	put(&q, storage.TrackStatistics, track, stats)
	q.Appends = []repository.AppendRecord{{Stream: storage.HistoryStream, Value: raw(api.PlayHistoryEntry{Observation: o, CountContribution: "counted"})}}
	_, e = h.repo.Commit(background, q)
	require(t, e)
}

// playCountOf reads the play count of track as stored on h.
func playCountOf(t *testing.T, h *host, track string) string {
	t.Helper()
	snap, e := h.repo.Snapshot(background)
	require(t, e)
	defer snap.Close()
	var stats api.TrackStatistics
	if sb, ok := snap.Get(storage.TrackStatistics, track); ok {
		require(t, json.Unmarshal(sb, &stats))
	} else if tb, ok := snap.Get(storage.Tracks, track); ok {
		var tr api.Track
		require(t, json.Unmarshal(tb, &tr))
		stats = tr.Statistics
	}
	if stats.PlayCount == "" {
		return "0"
	}
	return stats.PlayCount
}

// TestPullAfterPeerPlayObservation mirrors scenario 87. A already holds a play whose device sequence
// is a nanosecond-sized number, B pulls, A records one more play, and B pulls again. The second pull
// must finish with an item result and count the new play once; a third pull adds nothing.
func TestPullAfterPeerPlayObservation(t *testing.T) {
	const earlier, later = uint64(1794416456796387000), uint64(1794416468741876000)
	a, b := newHost(t, "dev_a"), newHost(t, "dev_b")
	pair(t, a, b)
	seed(t, a, storage.Tracks, "track_a", fixtureTrack("track_a"))
	countedPlay(t, a, "track_a", "obs_a_1", earlier)

	first := targetRun(t, b, a.id, "pull", false, "first")
	if first.Status != "succeeded" {
		t.Fatalf("first pull: %s", raw(first))
	}
	before := playCountOf(t, b, "track_a")

	seed(t, a, storage.Tracks, "track_c", fixtureTrack("track_c"))
	countedPlay(t, a, "track_a", "obs_a_2", later)
	second := targetRun(t, b, a.id, "pull", false, "second")
	if second.Status != "succeeded" {
		t.Fatalf("second pull: %s", raw(second))
	}
	items, e := b.jobs.ListJobItems(background, apicore.LocalPrincipal(), second.JobId, api.JobItemQuery{})
	require(t, e)
	if len(items.Items) == 0 {
		t.Fatalf("second pull has no item result: %s", raw(second))
	}
	if _, ok := getTrack(t, b, "track_c"); !ok {
		t.Fatal("a change-log sequence after the bootstrap was not pulled")
	}
	after := playCountOf(t, b, "track_a")
	if after != number(mustParse(t, before)+1) {
		t.Fatalf("play count %s -> %s, want +1", before, after)
	}

	third := targetRun(t, b, a.id, "pull", false, "third")
	if third.Status != "succeeded" {
		t.Fatalf("third pull: %s", raw(third))
	}
	if again := playCountOf(t, b, "track_a"); again != after {
		t.Fatalf("third pull counted again: %s -> %s", after, again)
	}
}

func mustParse(t *testing.T, s string) uint64 {
	t.Helper()
	n, e := strconv.ParseUint(s, 10, 64)
	require(t, e)
	return n
}
