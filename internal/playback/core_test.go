package playback

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func decode[T any](t *testing.T, value string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(value), &v); err != nil {
		t.Fatal(err)
	}
	return v
}
func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
func code(t *testing.T, err error, want string) {
	t.Helper()
	e, ok := err.(*apicore.APIError)
	if !ok || e.Code != want {
		t.Fatalf("error=%v, want %s", err, want)
	}
}

type fakeMedia struct {
	unavailable map[string]bool
	preparing   map[string]bool
	now         time.Time
}

func (m *fakeMedia) Resolve(_ context.Context, _ application.Caller, track api.TrackId, _ api.DeviceId, _ api.EngineProfile) (api.MediaResolution, error) {
	var v api.MediaResolution
	if m.unavailable[track] {
		_ = v.FromMediaUnavailable(api.MediaUnavailable{Kind: "unavailable", Reason: "official_player_required"})
	} else if m.preparing[track] {
		_ = v.FromMediaPreparing(api.MediaPreparing{Kind: "preparing", JobId: "job"})
	} else {
		_ = v.FromMediaReady(api.MediaReady{Kind: "ready", AssetId: "asset", RenditionId: "rendition", ByteSize: "1", ContentType: "audio/flac", Etag: "etag", Profile: "original", Sha256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Seekable: true, Lease: api.MediaLease{LeaseId: "lease", AssetId: "asset", RenditionId: "rendition", SubjectDeviceId: "dev_host", CredentialGeneration: "1", ExpiresAt: m.now.Add(5 * time.Minute), Url: "/v1/media/asset/rendition", Renewable: true, TtlSeconds: 300, Etag: "etag"}})
	}
	return v, nil
}

type fakeSink struct {
	mu      sync.Mutex
	pending map[string]api.PlaybackDirective
	commits int
	repo    repository.Repository
	t       *testing.T
}

func (s *fakeSink) Publish(ctx context.Context, ds []api.PlaybackDirective) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := must(s.repo.Snapshot(ctx))
	defer snap.Close()
	for _, d := range ds {
		var p api.PlaybackSession
		raw, _ := snap.Get(storage.PlaybackSessions, d.SessionId)
		_ = json.Unmarshal(raw, &p)
		if number(d.DirectiveSequence) > number(p.DirectiveWatermark) {
			s.t.Error("directive published before commit")
		}
		s.pending[d.DirectiveId] = d
	}
	return nil
}
func (s *fakeSink) Drop(_ context.Context, ids []api.DirectiveId) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		delete(s.pending, id)
	}
	return nil
}

type fixture struct {
	t      *testing.T
	ctx    context.Context
	c      *Core
	repo   repository.Repository
	caller application.Caller
	media  *fakeMedia
	sink   *fakeSink
	serial int
}

func setup(t *testing.T) *fixture {
	t.Helper()
	r := must(repository.Open(t.TempDir(), repository.Options{}))
	t.Cleanup(func() { _ = r.Close() })
	now := time.Now().UTC().Truncate(time.Second)
	f := &fixture{t: t, ctx: context.Background(), repo: r, caller: application.Caller{Principal: apicore.LocalPrincipal()}, media: &fakeMedia{now: now, unavailable: map[string]bool{}, preparing: map[string]bool{}}}
	f.sink = &fakeSink{pending: map[string]api.PlaybackDirective{}, repo: r, t: t}
	f.c = New(Options{Repository: r, Clock: func() time.Time { return now }, IDs: func(prefix string) string { f.serial++; return fmt.Sprintf("%s_%d", prefix, f.serial) }, HostDeviceID: "dev_host", BootEpoch: "boot_new", Media: f.media, Directives: f.sink, HostOutputAvailable: func() bool { return true }})
	if err := f.c.Recover(f.ctx); err != nil {
		t.Fatal(err)
	}
	raw := must(os.ReadFile("../../api/fixtures/track-extra.json"))
	for _, id := range []string{"a", "b", "c"} {
		var track api.Track
		_ = json.Unmarshal(raw, &track)
		track.Id = id
		track.Statistics = api.TrackStatistics{PlayCount: "0"}
		f.put(storage.Tracks, id, track)
	}
	return f
}
func (f *fixture) call() application.Caller {
	f.serial++
	c := f.caller
	c.RequestID = fmt.Sprintf("req_%d", f.serial)
	return c
}
func (f *fixture) put(collection, id string, v any) {
	raw, _ := json.Marshal(v)
	s := must(f.repo.Snapshot(f.ctx))
	rev := s.Revision()
	_ = s.Close()
	_, err := f.repo.Commit(f.ctx, repository.CommitRequest{ExpectedRevision: rev, Entities: []repository.EntityChange{{Collection: collection, ID: id, Value: raw}}})
	if err != nil {
		f.t.Fatal(err)
	}
}
func (f *fixture) session(target string) api.PlaybackSession {
	return must(f.c.CreatePlaybackSession(f.ctx, f.call(), api.CreatePlaybackSessionRequest{Body: api.PlaybackSessionCreate{TargetDeviceId: target}}))
}
func (f *fixture) get(id string) api.PlaybackSession {
	return must(f.c.GetPlaybackSession(f.ctx, f.call(), api.GetPlaybackSessionRequest{Path: api.GetPlaybackSessionPath{Id: id}}))
}
func (f *fixture) queue(id string) api.QueueEntryPage {
	return must(f.c.GetQueue(f.ctx, f.call(), api.GetQueueRequest{Path: api.GetQueuePath{Id: id}}))
}
func (f *fixture) replace(id string, tracks []string) (api.QueueSnapshot, error) {
	var src api.QueueSource
	_ = src.FromInlineTrackIds(api.InlineTrackIds{Kind: "inlineTrackIds", TrackIds: tracks})
	return f.c.ReplaceQueue(f.ctx, f.call(), api.ReplaceQueueRequest{Path: api.ReplaceQueuePath{Id: id}, Body: api.QueueReplace{ExpectedRevision: f.get(id).Revision, Source: src}})
}
func (f *fixture) cmd(id, kind, key string) api.CommandReceipt {
	s := f.get(id)
	body := decode[api.PlaybackCommand](f.t, fmt.Sprintf(`{"kind":%q,"expectedRevision":%q,"idempotencyKey":%q}`, kind, s.Revision, key))
	return must(f.c.CommandPlayback(f.ctx, f.call(), api.CommandPlaybackRequest{Path: api.CommandPlaybackPath{Id: id}, Body: body}))
}
func (f *fixture) attach(target, engine string) api.EngineAttachment {
	return must(f.c.AttachPlaybackEngine(f.ctx, f.call(), api.AttachPlaybackEngineRequest{Body: api.EngineAttach{TargetDeviceId: target, EngineInstanceId: engine, BootEpoch: "engine_boot", Profile: api.EngineProfile{Kind: "host", AcceptedProfiles: []string{"original"}, SupportedActions: []string{"prepare", "play", "stop"}}, SupportedActions: []string{"prepare", "play", "stop"}}}))
}
func (f *fixture) claim(s api.PlaybackSession, target, engine string) (api.PlaybackSession, error) {
	return f.c.ClaimPlaybackTarget(f.ctx, f.call(), api.ClaimPlaybackTargetRequest{Path: api.ClaimPlaybackTargetPath{Id: s.SessionId}, Body: api.TargetClaim{TargetDeviceId: target, EngineInstanceId: engine, ExpectedRevision: s.Revision, ExpectedAuthorityEpoch: s.AuthorityEpoch}})
}
func (f *fixture) playing() api.PlaybackSession {
	s := f.session("dev_host")
	f.attach("dev_host", "engine")
	s = must(f.claim(f.get(s.SessionId), "dev_host", "engine"))
	_, err := f.replace(s.SessionId, []string{"a", "b", "c"})
	if err != nil {
		f.t.Fatal(err)
	}
	f.cmd(s.SessionId, "play", "play")
	return f.get(s.SessionId)
}
func (f *fixture) report(id string, reports ...api.EngineReport) api.ReportAck {
	var b api.EngineReportBatch
	_ = b.FromOnlineEngineReportBatch(api.OnlineEngineReportBatch{Kind: "online", Reports: reports})
	v := must(f.c.ReportPlaybackEngine(f.ctx, f.call(), api.ReportPlaybackEngineRequest{Path: api.ReportPlaybackEnginePath{Id: id}, Body: b}))
	return must(v.AsReportAck())
}
func (f *fixture) runtime(id string) api.PlaybackRuntimeRecord {
	s := must(f.repo.Snapshot(f.ctx))
	defer s.Close()
	v, _ := s.Get(storage.PlaybackRuntime, id)
	var r api.PlaybackRuntimeRecord
	_ = json.Unmarshal(v, &r)
	return r
}
func (f *fixture) position(s api.PlaybackSession, seq string, seconds float64) {
	f.report(s.SessionId, api.EngineReport{Kind: "position", EngineInstanceId: "engine", AuthorityEpoch: s.AuthorityEpoch, DeviceSequence: seq, PositionSeconds: &seconds})
}

func TestQueueReplace(t *testing.T) {
	f := setup(t)
	s := f.session("dev_host")
	tracks := make([]string, 5000)
	for i := range tracks {
		tracks[i] = "a"
	}
	start := time.Now()
	q, err := f.replace(s.SessionId, tracks)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("5000 entry replace: %s", time.Since(start))
	if q.TotalEntries != 5000 {
		t.Fatal(q.TotalEntries)
	}
	p := f.queue(s.SessionId)
	if p.Items[0].EntryId == p.Items[1].EntryId {
		t.Fatal("duplicate entry IDs")
	}
	_, err = f.replace(s.SessionId, append(tracks, "a"))
	code(t, err, "payload_too_large")
	_, err = f.replace(s.SessionId, []string{"missing"})
	code(t, err, "invalid_request")
	if len(f.queue(s.SessionId).Items) != 100 {
		t.Fatal("old queue changed")
	}
	f.put(storage.Albums, "album", api.Album{Id: "album", Revision: "1", TrackOrder: []string{"c", "a"}})
	src := decode[api.QueueSource](t, `{"kind":"album","id":"album","revision":"1"}`)
	a := must(f.c.ReplaceQueue(f.ctx, f.call(), api.ReplaceQueueRequest{Path: api.ReplaceQueuePath{Id: s.SessionId}, Body: api.QueueReplace{ExpectedRevision: f.get(s.SessionId).Revision, Source: src}}))
	if a.TotalEntries != 2 || f.queue(s.SessionId).Items[0].TrackId != "c" {
		t.Fatal(a)
	}
	f.put(storage.Playlists, "playlist", api.Playlist{Id: "playlist", Revision: "1", EntryCount: 2})
	f.put(storage.PlaylistEntries, "playlist/0001", api.PlaylistEntry{EntryId: "playlist/0001", TrackId: "b", Position: 1})
	f.put(storage.PlaylistEntries, "playlist/0000", api.PlaylistEntry{EntryId: "playlist/0000", TrackId: "a", Position: 0})
	src = decode[api.QueueSource](t, `{"kind":"playlist","id":"playlist","revision":"1"}`)
	must(f.c.ReplaceQueue(f.ctx, f.call(), api.ReplaceQueueRequest{Path: api.ReplaceQueuePath{Id: s.SessionId}, Body: api.QueueReplace{ExpectedRevision: f.get(s.SessionId).Revision, Source: src}}))
	if f.queue(s.SessionId).Items[0].TrackId != "a" {
		t.Fatal("playlist order")
	}
}
func TestNextDecisions(t *testing.T) {
	f := setup(t)
	s := f.playing()
	id := s.SessionId
	first := *f.runtime(id).CurrentEntryId
	f.cmd(id, "next", "next1")
	second := *f.runtime(id).CurrentEntryId
	if first == second {
		t.Fatal("next did not advance")
	}
	f.cmd(id, "next", "next1")
	if *f.runtime(id).CurrentEntryId != second {
		t.Fatal("replay advanced")
	}
	f.cmd(id, "next", "next2")
	if *f.runtime(id).CurrentEntryId == second {
		t.Fatal("different key did not advance")
	}
	f.cmd(id, "next", "end")
	if f.get(id).Phase != "stopped" {
		t.Fatal("repeat off")
	}
	f.position(f.get(id), "1", 4)
	cur := *f.runtime(id).CurrentEntryId
	f.cmd(id, "previous", "prev4")
	if *f.runtime(id).CurrentEntryId != cur {
		t.Fatal("4s must restart")
	}
	f.position(f.get(id), "2", 3)
	f.cmd(id, "previous", "prev3")
	if *f.runtime(id).CurrentEntryId != second {
		t.Fatal("3s must go back")
	}
	f.position(f.get(id), "3", 2)
	f.cmd(id, "previous", "prev2")
	if *f.runtime(id).CurrentEntryId != first {
		t.Fatal("2s must go back")
	}
	for _, mode := range []string{"all", "one"} {
		if mode == "one" {
			f.cmd(id, "previous", "before_one")
		}
		patch := decode[api.QueuePolicyPatch](t, fmt.Sprintf(`{"expectedRevision":%q,"repeat":{"kind":"set","value":%q}}`, f.get(id).Revision, mode))
		must(f.c.SetQueuePolicy(f.ctx, f.call(), api.SetQueuePolicyRequest{Path: api.SetQueuePolicyPath{Id: id}, Body: patch}))
		before := *f.runtime(id).CurrentEntryId
		occ := f.runtime(id).EntryOccurrence
		f.report(id, api.EngineReport{Kind: "ended", EngineInstanceId: "engine", AuthorityEpoch: f.get(id).AuthorityEpoch, DeviceSequence: map[string]string{"all": "4", "one": "5"}[mode]})
		if mode == "one" && (*f.runtime(id).CurrentEntryId != before || f.runtime(id).EntryOccurrence <= occ) {
			t.Fatal("repeat one")
		}
		f.cmd(id, "next", "explicit_"+mode)
		if *f.runtime(id).CurrentEntryId == before && mode == "one" {
			t.Fatal("explicit next")
		}
	}
	for _, shuffle := range []bool{true, false} {
		before := *f.runtime(id).CurrentEntryId
		patch := decode[api.QueuePolicyPatch](t, fmt.Sprintf(`{"expectedRevision":%q,"shuffle":{"kind":"set","value":%t}}`, f.get(id).Revision, shuffle))
		must(f.c.SetQueuePolicy(f.ctx, f.call(), api.SetQueuePolicyRequest{Path: api.SetQueuePolicyPath{Id: id}, Body: patch}))
		if *f.runtime(id).CurrentEntryId != before {
			t.Fatal("shuffle moved current")
		}
	}
	f.media.unavailable["b"] = true
	f.cmd(id, "play", "again")
	if f.runtime(id).PreparedEntryId == nil {
		t.Fatal("missing prefetch")
	}
}
func TestDirectiveRecovery(t *testing.T) {
	f := setup(t)
	s := f.playing()
	for i := 0; i < 205; i++ {
		f.cmd(s.SessionId, "pause", fmt.Sprintf("pause%d", i))
	}
	s = f.get(s.SessionId)
	if s.PendingDirectiveCount <= 200 || len(*s.PendingDirectives) != 200 {
		t.Fatal("projection cap")
	}
	p := must(f.c.ListPlaybackDirectives(f.ctx, f.call(), api.ListPlaybackDirectivesRequest{Path: api.ListPlaybackDirectivesPath{Id: s.SessionId}, Query: &api.ListPlaybackDirectivesQuery{Limit: ptr(200)}}))
	if len(p.Items) != 200 || p.NextCursor == nil {
		t.Fatal("page1")
	}
	p2 := must(f.c.ListPlaybackDirectives(f.ctx, f.call(), api.ListPlaybackDirectivesRequest{Path: api.ListPlaybackDirectivesPath{Id: s.SessionId}, Query: &api.ListPlaybackDirectivesQuery{Cursor: p.NextCursor, Limit: ptr(200), SnapshotRevision: &s.Revision}}))
	if len(p2.Items) != s.PendingDirectiveCount-200 {
		t.Fatal("page2")
	}
	d := p.Items[0]
	report := api.EngineReport{Kind: "directiveAck", EngineInstanceId: "engine", AuthorityEpoch: s.AuthorityEpoch, DeviceSequence: "1", DirectiveAck: &api.DirectiveAck{DirectiveId: d.DirectiveId, DirectiveSequence: d.DirectiveSequence, Outcome: "applied"}}
	a := f.report(s.SessionId, report)
	revision := f.get(s.SessionId).Revision
	b := f.report(s.SessionId, report)
	if a.AcceptedThrough != b.AcceptedThrough || revision != f.get(s.SessionId).Revision {
		t.Fatal("ack replay committed")
	}
	old := f.get(s.SessionId)
	newCore := New(Options{Repository: f.repo, Clock: f.c.options.Clock, HostDeviceID: "dev_host", BootEpoch: "restart"})
	if err := newCore.Recover(f.ctx); err != nil {
		t.Fatal(err)
	}
	f.c = newCore
	s = f.get(s.SessionId)
	if s.Phase != "interrupted" || s.AuthorityEpoch == old.AuthorityEpoch || s.PendingDirectiveCount != 0 {
		t.Fatal(s)
	}
	a = f.report(s.SessionId, api.EngineReport{Kind: "started", EngineInstanceId: "engine", AuthorityEpoch: old.AuthorityEpoch, DeviceSequence: "2"})
	if (*a.ReportReceipts)[0].Status != "rejected" {
		t.Fatal(a)
	}
}
func TestSessionTargetLifecycle(t *testing.T) {
	f := setup(t)
	s := f.playing()
	f.cmd(s.SessionId, "stop", "stop")
	if f.get(s.SessionId).State != "open" {
		t.Fatal("stop closed session")
	}
	s = f.get(s.SessionId)
	closed := must(f.c.ClosePlaybackSession(f.ctx, f.call(), api.ClosePlaybackSessionRequest{Path: api.ClosePlaybackSessionPath{Id: s.SessionId}, Body: api.SessionClose{ExpectedRevision: s.Revision}}))
	if closed.State != "closing" {
		t.Fatal(closed)
	}
	attachment := f.attach("dev_host", "engine2")
	old := f.report(s.SessionId, api.EngineReport{Kind: "started", EngineInstanceId: "engine", AuthorityEpoch: s.AuthorityEpoch, DeviceSequence: "5"})
	if (*old.ReportReceipts)[0].Status != "rejected" {
		t.Fatal("old engine accepted")
	}
	must(f.c.DetachPlaybackEngine(f.ctx, f.call(), api.DetachPlaybackEngineRequest{Path: api.DetachPlaybackEnginePath{Id: attachment.AttachmentId}, Body: api.EngineDetach{AttachmentId: attachment.AttachmentId, Reason: "test", LastReportSequence: "0"}}))
	if f.get(s.SessionId).State != "closed" {
		t.Fatal("detach did not finish close")
	}
	f.attach("dev_host", "engine3")
	a := f.session("dev_a")
	b := f.session("dev_b")
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, ss := range []api.PlaybackSession{a, b} {
		wg.Add(1)
		go func(ss api.PlaybackSession) {
			defer wg.Done()
			_, err := f.c.ClaimPlaybackTarget(f.ctx, application.Caller{Principal: apicore.LocalPrincipal(), RequestID: ss.SessionId}, api.ClaimPlaybackTargetRequest{Path: api.ClaimPlaybackTargetPath{Id: ss.SessionId}, Body: api.TargetClaim{TargetDeviceId: "dev_host", EngineInstanceId: "engine3", ExpectedRevision: ss.Revision, ExpectedAuthorityEpoch: ss.AuthorityEpoch}})
			errs <- err
		}(ss)
	}
	wg.Wait()
	close(errs)
	wins := 0
	for e := range errs {
		if e == nil {
			wins++
		} else {
			code(t, e, "resource_busy")
		}
	}
	if wins != 1 {
		t.Fatal(wins)
	}
}
func TestObservationDedup(t *testing.T) {
	f := setup(t)
	s := f.playing()
	entry := *f.runtime(s.SessionId).CurrentEntryId
	occ := f.runtime(s.SessionId).EntryOccurrence
	obs := api.PlayObservation{ObservationId: "obs", OriginDeviceId: "dev_host", DeviceSequence: "1", PlaybackSessionId: &s.SessionId, ExecutionEpoch: &s.AuthorityEpoch, EntryId: &entry, EntryOccurrence: &occ, TrackId: "a", OccurredAt: f.c.options.Clock(), ElapsedMilliseconds: 1000, FinishReason: "ended"}
	a := must(f.c.AppendPlayObservations(f.ctx, f.call(), api.AppendPlayObservationsRequest{Body: api.PlayObservationBatch{Observations: []api.PlayObservation{obs}}}))
	if a.Receipts[0].Status != "applied" {
		t.Fatal(a)
	}
	ack := f.report(s.SessionId, api.EngineReport{Kind: "position", EngineInstanceId: "engine", AuthorityEpoch: s.AuthorityEpoch, DeviceSequence: "1", Observation: &obs})
	if ack.ObservationReceipts[0].Status != "duplicate" {
		t.Fatal(ack)
	}
	hist := must(f.c.ListPlayHistory(f.ctx, f.call(), api.ListPlayHistoryRequest{}))
	if len(hist.Items) != 1 {
		t.Fatal(hist)
	}
	snap := must(f.repo.Snapshot(f.ctx))
	defer snap.Close()
	raw, _ := snap.Get(storage.TrackStatistics, "a")
	var stats api.TrackStatistics
	_ = json.Unmarshal(raw, &stats)
	if stats.PlayCount != "1" {
		t.Fatal(stats)
	}
}

type fixedLoudness float64

func (v fixedLoudness) IntegratedLoudness(context.Context, api.TrackId) (float64, bool, error) {
	return float64(v), true, nil
}
func TestNextDecisionsMediaAndGain(t *testing.T) {
	f := setup(t)
	s := f.playing()
	id := s.SessionId
	f.c.options.Loudness = fixedLoudness(-40)
	patch := decode[api.QueuePolicyPatch](t, fmt.Sprintf(`{"expectedRevision":%q,"analysed":{"kind":"set","value":true}}`, f.get(id).Revision))
	must(f.c.SetQueuePolicy(f.ctx, f.call(), api.SetQueuePolicyRequest{Path: api.SetQueuePolicyPath{Id: id}, Body: patch}))
	processing := api.PlaybackProcessing{Equaliser: api.Equaliser{Bands: []api.EqualiserBand{}}, Normalisation: true, TargetLufs: -14}
	must(f.c.SetPlaybackProcessing(f.ctx, f.call(), api.SetPlaybackProcessingRequest{Path: api.SetPlaybackProcessingPath{Id: id}, Body: api.PlaybackProcessingSet{ExpectedRevision: f.get(id).Revision, Processing: processing}}))
	f.media.unavailable["b"] = true
	f.cmd(id, "next", "skip_b")
	runtime := f.runtime(id)
	entry := f.queue(id).Items[2]
	if *runtime.CurrentEntryId != entry.EntryId {
		t.Fatal("unplayable entry was not skipped")
	}
	session := f.get(id)
	found := false
	for _, d := range *session.PendingDirectives {
		k, _ := d.Action.Discriminator()
		if k == "prepare" {
			p := must(d.Action.AsPrepareDirectiveAction())
			if p.EntryId == entry.EntryId {
				found = true
				if p.GainDb == nil || *p.GainDb != 12 || p.EntryOccurrence == nil {
					t.Fatal(p)
				}
			}
		}
	}
	if !found {
		t.Fatal("no prepare")
	}
	if h := must(f.c.ListPlayHistory(f.ctx, f.call(), api.ListPlayHistoryRequest{})); len(h.Items) != 0 {
		t.Fatal("skip created history")
	}
	f.media.unavailable["b"] = false
	f.position(f.get(id), "1", 3.001)
	before := *f.runtime(id).CurrentEntryId
	f.cmd(id, "previous", "boundary_above")
	if *f.runtime(id).CurrentEntryId != before {
		t.Fatal("3.001s did not restart")
	}
	f.position(f.get(id), "2", 3)
	f.cmd(id, "previous", "boundary_at")
	if *f.runtime(id).CurrentEntryId == before {
		t.Fatal("3s did not go back")
	}
}
func TestQueueReplaceLarge(t *testing.T) {
	f := setup(t)
	s := f.playing()
	ids := make([]string, 100000)
	for i := range ids {
		ids[i] = "a"
	}
	f.put(storage.Albums, "large", api.Album{Id: "large", Revision: "1", TrackOrder: ids})
	source := decode[api.QueueSource](t, `{"kind":"album","id":"large","revision":"1"}`)
	request := api.ReplaceQueueRequest{Path: api.ReplaceQueuePath{Id: s.SessionId}, Body: api.QueueReplace{ExpectedRevision: f.get(s.SessionId).Revision, Source: source}}
	start := time.Now()
	result, err := f.c.ReplaceQueue(f.ctx, f.call(), request)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("100000 entry replace: %s", elapsed)
	if result.TotalEntries != 100000 || elapsed >= 5*time.Second {
		t.Fatal("large replace budget", result.TotalEntries, elapsed)
	}
	start = time.Now()
	f.cmd(s.SessionId, "next", "large_next")
	elapsed = time.Since(start)
	t.Logf("100000 entry next: %s", elapsed)
	if elapsed >= 5*time.Second {
		t.Fatal("large command budget", elapsed)
	}
}
func TestDirectiveRecoveryNonContiguous(t *testing.T) {
	f := setup(t)
	s := f.playing()
	pending := *s.PendingDirectives
	second := pending[1]
	first := pending[0]
	f.report(s.SessionId, api.EngineReport{Kind: "directiveAck", EngineInstanceId: "engine", AuthorityEpoch: s.AuthorityEpoch, DeviceSequence: "1", DirectiveAck: &api.DirectiveAck{DirectiveId: second.DirectiveId, DirectiveSequence: second.DirectiveSequence, Outcome: "superseded"}})
	if f.get(s.SessionId).AckedDirectiveWatermark != "0" {
		t.Fatal("non-contiguous ack advanced watermark")
	}
	f.report(s.SessionId, api.EngineReport{Kind: "directiveAck", EngineInstanceId: "engine", AuthorityEpoch: s.AuthorityEpoch, DeviceSequence: "2", DirectiveAck: &api.DirectiveAck{DirectiveId: first.DirectiveId, DirectiveSequence: first.DirectiveSequence, Outcome: "applied"}})
	if f.get(s.SessionId).AckedDirectiveWatermark != second.DirectiveSequence {
		t.Fatal("contiguous range did not advance")
	}
	valid := map[string]bool{"prepare": true, "play": true, "pause": true, "stop": true, "seek": true, "setVolume": true, "setProcessing": true, "activateOfflinePlan": true, "officialEmbed": true}
	for _, d := range f.memoryPending(s.SessionId) {
		k, err := d.Action.Discriminator()
		if err != nil || !valid[k] {
			t.Fatal("unknown directive", k, err)
		}
	}
}
func (f *fixture) memoryPending(id string) []api.PlaybackDirective {
	m := f.c.memory(id)
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]api.PlaybackDirective{}, m.pending...)
}
func TestSessionTargetLifecycleLateObservation(t *testing.T) {
	f := setup(t)
	s := f.playing()
	attachment := *f.runtime(s.SessionId).AttachmentId
	obs := api.PlayObservation{ObservationId: "late", OriginDeviceId: "dev_host", DeviceSequence: "1", TrackId: "a", OccurredAt: f.c.options.Clock(), FinishReason: "ended"}
	must(f.c.DetachPlaybackEngine(f.ctx, f.call(), api.DetachPlaybackEngineRequest{Path: api.DetachPlaybackEnginePath{Id: attachment}, Body: api.EngineDetach{AttachmentId: attachment, Reason: "lost", LastReportSequence: "0"}}))
	ack := f.report(s.SessionId, api.EngineReport{Kind: "started", EngineInstanceId: "engine", AuthorityEpoch: s.AuthorityEpoch, DeviceSequence: "1", Observation: &obs})
	if (*ack.ReportReceipts)[0].Status != "rejected" || ack.ObservationReceipts[0].Status != "applied" || f.get(s.SessionId).Phase != "interrupted" {
		t.Fatal(ack)
	}
	if len(must(f.c.ListPlayHistory(f.ctx, f.call(), api.ListPlayHistoryRequest{})).Items) != 1 {
		t.Fatal("late history lost")
	}
}

func TestSessionTargetLifecycleHandoff(t *testing.T) {
	f := setup(t)
	s := f.playing()
	local := f.caller
	f.caller.Principal = apicore.DevicePrincipal("dev_new", apicore.DefaultDeviceGrant())
	f.attach("dev_new", "new_engine")
	f.caller = local
	s = f.get(s.SessionId)
	claimed := must(f.claim(s, "dev_new", "new_engine"))
	if claimed.PendingClaim == nil || claimed.TargetDeviceId != "dev_host" {
		t.Fatal("new engine must wait", claimed)
	}
	var stop api.PlaybackDirective
	for _, d := range f.memoryPending(s.SessionId) {
		k, _ := d.Action.Discriminator()
		if k == "stop" {
			stop = d
		}
	}
	if stop.DirectiveId == "" {
		t.Fatal("missing handoff stop")
	}
	f.report(s.SessionId, api.EngineReport{Kind: "directiveAck", EngineInstanceId: "engine", AuthorityEpoch: claimed.AuthorityEpoch, DeviceSequence: "1", DirectiveAck: &api.DirectiveAck{DirectiveId: stop.DirectiveId, DirectiveSequence: stop.DirectiveSequence, Outcome: "applied"}})
	result := f.get(s.SessionId)
	if result.PendingClaim != nil || result.TargetDeviceId != "dev_new" || result.Phase != "playing" {
		t.Fatal(result)
	}
	if f.runtime(s.SessionId).LastAcceptedReportSequence != "0" {
		t.Fatal("old sequence leaked to new engine")
	}
}
func TestSessionTargetLifecycleReleasePrevious(t *testing.T) {
	f := setup(t)
	old := f.playing()
	next := f.session("dev_other")
	r := api.ClaimPlaybackTargetRequest{Path: api.ClaimPlaybackTargetPath{Id: next.SessionId}, Body: api.TargetClaim{TargetDeviceId: "dev_host", EngineInstanceId: "engine", ExpectedRevision: next.Revision, ExpectedAuthorityEpoch: next.AuthorityEpoch, ReleasePrevious: true}}
	result, err := f.c.ClaimPlaybackTarget(f.ctx, f.call(), r)
	if err != nil {
		t.Fatal(err)
	}
	if result.PendingClaim == nil {
		t.Fatal("previous owner must stop first")
	}
	old = f.get(old.SessionId)
	if old.State != "closing" {
		t.Fatal("previous session not releasing")
	}
	var stop api.PlaybackDirective
	for _, d := range f.memoryPending(old.SessionId) {
		k, _ := d.Action.Discriminator()
		if k == "stop" {
			stop = d
		}
	}
	f.report(old.SessionId, api.EngineReport{Kind: "directiveAck", EngineInstanceId: "engine", AuthorityEpoch: old.AuthorityEpoch, DeviceSequence: "1", DirectiveAck: &api.DirectiveAck{DirectiveId: stop.DirectiveId, DirectiveSequence: stop.DirectiveSequence, Outcome: "applied"}})
	if f.get(old.SessionId).State != "closed" || f.get(next.SessionId).PendingClaim != nil || f.get(next.SessionId).TargetDeviceId != "dev_host" {
		t.Fatal("slot was not transferred")
	}
}

func TestSessionTargetLifecycleDetachHandoff(t *testing.T) {
	f := setup(t)
	s := f.playing()
	oldAttachment := *f.runtime(s.SessionId).AttachmentId
	local := f.caller
	f.caller.Principal = apicore.DevicePrincipal("dev_new", apicore.DefaultDeviceGrant())
	f.attach("dev_new", "new_engine")
	f.caller = local
	must(f.claim(f.get(s.SessionId), "dev_new", "new_engine"))
	must(f.c.DetachPlaybackEngine(f.ctx, f.call(), api.DetachPlaybackEngineRequest{Path: api.DetachPlaybackEnginePath{Id: oldAttachment}, Body: api.EngineDetach{AttachmentId: oldAttachment, Reason: "gone", LastReportSequence: "0"}}))
	s = f.get(s.SessionId)
	if s.PendingClaim != nil || s.TargetDeviceId != "dev_new" || s.Phase != "playing" {
		t.Fatal(s)
	}
}

func TestNextDecisionsNoPlayable(t *testing.T) {
	f := setup(t)
	s := f.playing()
	for _, id := range []string{"a", "b", "c"} {
		f.media.unavailable[id] = true
	}
	cmd := decode[api.PlaybackCommand](t, fmt.Sprintf(`{"kind":"next","expectedRevision":%q,"idempotencyKey":"no_playable"}`, s.Revision))
	request := api.CommandPlaybackRequest{Path: api.CommandPlaybackPath{Id: s.SessionId}, Body: cmd}
	_, err := f.c.CommandPlayback(f.ctx, f.call(), request)
	code(t, err, "capability_unavailable")
	if f.get(s.SessionId).Phase != "stopped" {
		t.Fatal("all unavailable did not stop")
	}
	revision := f.get(s.SessionId).Revision
	_, err = f.c.CommandPlayback(f.ctx, f.call(), request)
	code(t, err, "capability_unavailable")
	if f.get(s.SessionId).Revision != revision {
		t.Fatal("failed command receipt replay committed")
	}
}

type faultRepository struct {
	repository.Repository
	conflicts int
	failure   error
	attempts  int
}

func (r *faultRepository) Commit(ctx context.Context, request repository.CommitRequest) (repository.CommitResult, error) {
	r.attempts++
	if r.failure != nil {
		return repository.CommitResult{}, r.failure
	}
	if r.conflicts > 0 {
		r.conflicts--
		return repository.CommitResult{}, repository.ErrRevisionConflict
	}
	return r.Repository.Commit(ctx, request)
}
func TestQueueReplaceAtomicCommitAndConflicts(t *testing.T) {
	f := setup(t)
	s := f.playing()
	before := f.queue(s.SessionId)
	fault := &faultRepository{Repository: f.repo, failure: fmt.Errorf("injected commit failure")}
	f.c.options.Repository = fault
	_, err := f.replace(s.SessionId, []string{"c"})
	if err == nil {
		t.Fatal("failure not returned")
	}
	if string(bytes(before.Items)) != string(bytes(f.queue(s.SessionId).Items)) {
		t.Fatal("queue changed on failed commit")
	}
	fault.failure = nil
	fault.conflicts = 3
	fault.attempts = 0
	_, err = f.replace(s.SessionId, []string{"b"})
	if err != nil || fault.attempts != 4 {
		t.Fatal(err, fault.attempts)
	}
	fault.conflicts = 4
	fault.attempts = 0
	_, err = f.replace(s.SessionId, []string{"c"})
	code(t, err, "revision_conflict")
	if fault.attempts != 4 {
		t.Fatal("retry bound", fault.attempts)
	}
	if f.queue(s.SessionId).Items[0].TrackId != "b" {
		t.Fatal("conflict changed queue")
	}
}
func TestNextDecisionsRevisionAndConcurrency(t *testing.T) {
	f := setup(t)
	s := f.playing()
	body := decode[api.PlaybackCommand](t, fmt.Sprintf(`{"kind":"next","expectedRevision":%q,"idempotencyKey":"concurrent_a"}`, s.Revision))
	other := decode[api.PlaybackCommand](t, fmt.Sprintf(`{"kind":"next","expectedRevision":%q,"idempotencyKey":"concurrent_b"}`, s.Revision))
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for _, b := range []api.PlaybackCommand{body, other} {
		wg.Add(1)
		go func(b api.PlaybackCommand) {
			defer wg.Done()
			_, err := f.c.CommandPlayback(f.ctx, application.Caller{Principal: apicore.LocalPrincipal(), RequestID: "concurrent"}, api.CommandPlaybackRequest{Path: api.CommandPlaybackPath{Id: s.SessionId}, Body: b})
			errs <- err
		}(b)
	}
	wg.Wait()
	close(errs)
	wins := 0
	for err := range errs {
		if err == nil {
			wins++
		} else {
			code(t, err, "precondition_failed")
			e := err.(*apicore.APIError)
			if e.CurrentRevision != f.get(s.SessionId).Revision {
				t.Fatal("wrong current revision")
			}
		}
	}
	if wins != 1 {
		t.Fatal(wins)
	}
}
func TestObservationDedupRangesAndScope(t *testing.T) {
	f := setup(t)
	observation := func(seq, id string) api.PlayObservation {
		return api.PlayObservation{ObservationId: id, OriginDeviceId: "dev_host", DeviceSequence: seq, TrackId: "a", OccurredAt: f.c.options.Clock(), FinishReason: "ended"}
	}
	request := func(os ...api.PlayObservation) api.AppendPlayObservationsRequest {
		return api.AppendPlayObservationsRequest{Body: api.PlayObservationBatch{Observations: os}}
	}
	ack := must(f.c.AppendPlayObservations(f.ctx, f.call(), request(observation("3", "third"))))
	if ack.DurableThrough != "0" || len(ack.MissingRanges) != 1 || ack.MissingRanges[0].First != "1" || ack.MissingRanges[0].Last != "2" {
		t.Fatal(ack)
	}
	ack = must(f.c.AppendPlayObservations(f.ctx, f.call(), request(observation("1", "first"))))
	if ack.DurableThrough != "1" {
		t.Fatal(ack)
	}
	ack = must(f.c.AppendPlayObservations(f.ctx, f.call(), request(observation("2", "second"))))
	if ack.DurableThrough != "3" || len(ack.MissingRanges) != 0 {
		t.Fatal(ack)
	}
	caller := application.Caller{Principal: apicore.DevicePrincipal("dev_host", apicore.ScopeSet{"receiver.report": {}}), RequestID: "denied"}
	_, err := f.c.AppendPlayObservations(f.ctx, caller, request(observation("4", "forbidden")))
	code(t, err, "permission_denied")
	caller.Principal = apicore.DevicePrincipal("dev_other", apicore.DefaultDeviceGrant())
	_, err = f.c.AppendPlayObservations(f.ctx, caller, request(observation("4", "forged")))
	code(t, err, "permission_denied")
}
func TestSessionTargetLifecycleCloseAfterDetach(t *testing.T) {
	f := setup(t)
	s := f.playing()
	attachment := *f.runtime(s.SessionId).AttachmentId
	must(f.c.DetachPlaybackEngine(f.ctx, f.call(), api.DetachPlaybackEngineRequest{Path: api.DetachPlaybackEnginePath{Id: attachment}, Body: api.EngineDetach{AttachmentId: attachment, Reason: "test", LastReportSequence: "0"}}))
	s = f.get(s.SessionId)
	s = must(f.c.ClosePlaybackSession(f.ctx, f.call(), api.ClosePlaybackSessionRequest{Path: api.ClosePlaybackSessionPath{Id: s.SessionId}, Body: api.SessionClose{ExpectedRevision: s.Revision}}))
	if s.State != "closed" {
		t.Fatal("already detached engine cannot acknowledge another stop")
	}
	body := decode[api.PlaybackCommand](t, fmt.Sprintf(`{"kind":"play","expectedRevision":%q,"idempotencyKey":"closed"}`, s.Revision))
	_, err := f.c.CommandPlayback(f.ctx, f.call(), api.CommandPlaybackRequest{Path: api.CommandPlaybackPath{Id: s.SessionId}, Body: body})
	code(t, err, "precondition_failed")
}
