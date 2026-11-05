package offline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/playback"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
func ptr[T any](v T) *T { return &v }
func raw(v any) []byte  { return must(json.Marshal(v)) }
func assertCode(t *testing.T, err error, code string) {
	t.Helper()
	var e *apicore.APIError
	if !errors.As(err, &e) || e.Code != code {
		t.Fatalf("error=%v, want %s", err, code)
	}
}

type media struct{}

func (media) Resolve(_ context.Context, _ application.Caller, _ api.TrackId, _ api.DeviceId, _ api.EngineProfile) (api.MediaResolution, error) {
	var resolution api.MediaResolution
	resolution.FromMediaReady(api.MediaReady{Kind: "ready", AssetId: "asset", RenditionId: "original", ByteSize: "10", Sha256: hex.EncodeToString(make([]byte, 32))})
	return resolution, nil
}

type assets struct{ unavailable map[string]bool }

func (a assets) ResolveAsset(_ context.Context, _ application.Caller, id api.TrackId, _ api.EngineProfile) (api.OfflineManifestEntry, bool, error) {
	return api.OfflineManifestEntry{AssetId: "asset_" + id, RenditionId: "original", ByteSize: "10", Sha256: hex.EncodeToString(make([]byte, 32)), Processing: api.PlaybackProcessing{}, DownloadRequirement: "required"}, !a.unavailable[id], nil
}

type crashRepo struct {
	repository.Repository
	mu        sync.Mutex
	when      string
	remaining int
}

func (r *crashRepo) Commit(ctx context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	r.mu.Lock()
	w := r.when
	if r.remaining > 1 {
		r.remaining--
		w = ""
	} else {
		r.when = ""
	}
	r.mu.Unlock()
	if w == "before" {
		return repository.CommitResult{}, errors.New("simulated crash before commit")
	}
	v, e := r.Repository.Commit(ctx, q)
	if e == nil && w == "after" {
		return v, errors.New("simulated crash after commit")
	}
	return v, e
}
func (r *crashRepo) fail(w string) { r.mu.Lock(); r.when = w; r.mu.Unlock() }

type fixture struct {
	t       *testing.T
	ctx     context.Context
	repo    *crashRepo
	core    *playback.Core
	service *Service
	now     time.Time
	serial  int
	caller  application.Caller
}

func setup(t *testing.T, n int) *fixture {
	t.Helper()
	r := must(repository.Open(t.TempDir(), repository.Options{}))
	t.Cleanup(func() { r.Close() })
	f := &fixture{t: t, ctx: context.Background(), repo: &crashRepo{Repository: r}, now: time.Now().UTC().Truncate(time.Second), caller: application.Caller{Principal: apicore.LocalPrincipal()}}
	f.core = playback.New(playback.Options{Repository: f.repo, Media: media{}, Clock: func() time.Time { return f.now }, IDs: func(p string) string { f.serial++; return fmt.Sprintf("%s_%d", p, f.serial) }})
	f.service = New(Options{Repository: f.repo, Playback: f.core, Assets: assets{}, Clock: func() time.Time { return f.now }, IDs: func(p string) string { f.serial++; return fmt.Sprintf("%s_%d", p, f.serial) }})
	f.put(storage.Devices, "dev_phone", api.Device{DeviceId: "dev_phone", Scopes: []api.FeatureScope{"receiver.report", "history.append"}, CredentialExpiresAt: f.now.Add(365 * 24 * time.Hour), Revision: "1"})
	es := []api.QueueEntry{}
	order := []string{}
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("entry_%d", i)
		track := fmt.Sprintf("track_%d", i%4)
		es = append(es, api.QueueEntry{EntryId: id, TrackId: track})
		order = append(order, id)
		if i < 4 {
			f.put(storage.Tracks, track, api.Track{Id: track})
		}
	}
	f.put(storage.PlaybackSessions, "session", api.PlaybackSession{SessionId: "session", TargetDeviceId: "dev_phone", AuthorityDeviceId: "dev_host", AuthorityEpoch: "1", Revision: "1", QueueRevision: "1", State: "open", ExecutionMode: "online", EngineInstanceId: ptr("engine"), DirectiveWatermark: "0", AckedDirectiveWatermark: "0", Phase: "paused"})
	f.put(storage.PlaybackQueues, "session", api.PlaybackQueueRecord{SessionId: "session", QueueRevision: "1", Entries: es, PlayOrder: order, CurrentEntryId: ptr("entry_0"), Policy: api.QueuePolicy{Repeat: "off"}})
	f.put(storage.EngineAttachments, "attachment", api.EngineAttachmentRecord{AttachmentId: "attachment", TargetDeviceId: "dev_phone", EngineInstanceId: "engine", Profile: api.EngineProfile{Kind: "dev_phone"}, State: "claimed", ReportSequence: "0"})
	f.put(storage.PlaybackRuntime, "session", api.PlaybackRuntimeRecord{AttachmentId: ptr("attachment"), SessionId: "session", CurrentEntryId: ptr("entry_0"), LastAcceptedReportSequence: "0"})
	return f
}
func (f *fixture) call() application.Caller {
	f.serial++
	c := f.caller
	c.RequestID = fmt.Sprint(f.serial)
	return c
}
func (f *fixture) receiver(id string) application.Caller {
	c := f.call()
	c.Principal = apicore.DevicePrincipal(id, apicore.DefaultDeviceGrant())
	return c
}
func (f *fixture) put(col, id string, v any) {
	s := must(f.repo.Snapshot(f.ctx))
	rev := s.Revision()
	s.Close()
	_, e := f.repo.Commit(f.ctx, repository.CommitRequest{ExpectedRevision: rev, Entities: []repository.EntityChange{{Collection: col, ID: id, Value: raw(v)}}})
	if e != nil {
		f.t.Fatal(e)
	}
}
func get[T any](f *fixture, col, id string) T {
	s := must(f.repo.Snapshot(f.ctx))
	defer s.Close()
	b, ok := s.Get(col, id)
	if !ok {
		f.t.Fatalf("missing %s/%s", col, id)
	}
	var v T
	if e := json.Unmarshal(b, &v); e != nil {
		f.t.Fatal(e)
	}
	return v
}
func (f *fixture) plan(kind api.OfflineTargetKind) (api.OfflinePlaybackPlan, error) {
	return f.service.BuildPlan(f.ctx, f.call(), api.OfflinePlaybackPlanCreate{SessionId: "session", TargetDeviceId: "dev_phone", TargetKind: kind, EngineProfile: api.EngineProfile{Kind: api.EngineProfileKind(kind), AcceptedProfiles: []string{}, SupportedActions: []string{}}}, "")
}
func (f *fixture) activate(p api.OfflinePlaybackPlan) {
	f.t.Helper()
	entries := must(f.service.manifest(f.ctx, p.PlanId))
	receipts := []api.AssetReceipt{}
	for _, e := range entries {
		receipts = append(receipts, api.AssetReceipt{AssetId: e.AssetId, Sha256: e.Sha256, ByteSize: e.ByteSize})
	}
	_, e := f.service.AckOfflinePlaybackPlan(f.ctx, f.receiver("dev_phone"), api.AckOfflinePlaybackPlanRequest{Path: api.AckOfflinePlaybackPlanPath{Id: p.PlanId}, Body: api.OfflinePlanAck{ManifestHash: p.ManifestHash, ExecutionEpoch: p.ExecutionEpoch, AssetReceipts: receipts}})
	if e != nil {
		f.t.Fatal(e)
	}
	_, e = f.service.ActivateOfflinePlaybackPlan(f.ctx, f.call(), api.ActivateOfflinePlaybackPlanRequest{Path: api.ActivateOfflinePlaybackPlanPath{Id: p.PlanId}, Body: api.OfflinePlanActivate{ExpectedRevision: p.PlanRevision, TargetDeviceId: p.TargetDeviceId}})
	if e != nil {
		f.t.Fatal(e)
	}
}
func TestOfflinePlanOnly(t *testing.T) {
	t.Run("all transitions", func(t *testing.T) {
		f := setup(t, 5)
		p := must(f.plan("iPhone"))
		es := must(f.service.manifest(f.ctx, p.PlanId))
		ts := must(f.service.transitions(f.ctx, p.PlanId))
		if len(ts) != 5*2*3*len(actionNames) {
			t.Fatalf("transitions=%d", len(ts))
		}
		h := sha256.New()
		for _, e := range es {
			h.Write(raw(e))
			h.Write([]byte("\n"))
		}
		if p.ManifestHash != hex.EncodeToString(h.Sum(nil)) {
			t.Fatal("manifest hash")
		}
		orders := ordersFor(p.PlanId, es, &p.InitialState.EntryId)
		t.Logf("hash=%s orders=%v transitions=%d", p.ManifestHash, orders, len(ts))
		if p.ManifestHash != "334a06f7b018d8d7cd36f6ea055f89df14f6dfa481e01cde5aefb1d0996fa275" || !slices.Equal(orders[1], []string{"entry_0", "entry_1", "entry_4", "entry_2", "entry_3"}) {
			t.Fatal("canonical fixture changed")
		}
		if !slices.Equal(p.AllowedActions, []api.OfflineAction{"play", "pause", "stop", "next", "previous", "restart", "ended", "toggleShuffle", "setRepeatOff", "setRepeatAll", "setRepeatOne", "select"}) {
			t.Fatal(p.AllowedActions)
		}
		for shuffle := 0; shuffle < 2; shuffle++ {
			for _, repeat := range []string{"off", "all", "one"} {
				for i, entry := range orders[shuffle] {
					state := stateID(i, shuffle == 1, repeat)
					for _, action := range actionNames {
						next, effect, e := Step(p, es, ts, state, action, "")
						if action == "select" {
							_, _, e = Step(p, es, ts, state, action, "outside")
							assertCode(t, e, "invalid_request")
							next, _, e = Step(p, es, ts, state, action, entry)
							if e != nil || next != state {
								t.Fatal("select moved current entry")
							}
							for selectedIndex, selected := range orders[shuffle] {
								next, _, e = Step(p, es, ts, state, action, selected)
								if e != nil || next != stateID(selectedIndex, shuffle == 1, repeat) {
									t.Fatal("select did not map manifest entry")
								}
							}
							continue
						}
						if e != nil {
							t.Fatal(e)
						}
						ni, ns, nr := mustState(t, next)
						wantI, wantS, wantR := i, shuffle == 1, repeat
						wantEffect := "retain"
						switch action {
						case "restart":
							wantEffect = "play"
						case "play", "pause", "stop":
							wantEffect = action
						case "next", "ended":
							if action == "ended" && repeat == "one" {
								wantEffect = "play"
							} else if i+1 < len(orders[shuffle]) {
								wantI++
								wantEffect = "play"
							} else if repeat == "all" {
								wantI = 0
								wantEffect = "play"
							} else {
								wantEffect = "stop"
							}
						case "previous":
							if i > 0 || repeat != "off" {
								wantI = (i + len(orders[shuffle]) - 1) % len(orders[shuffle])
							}
							wantEffect = "play"
						case "toggleShuffle":
							wantS = !wantS
							other := 0
							if wantS {
								other = 1
							}
							wantI = slices.Index(orders[other], entry)
						case "setRepeatOff":
							wantR = "off"
						case "setRepeatAll":
							wantR = "all"
						case "setRepeatOne":
							wantR = "one"
						}
						if ni != wantI || ns != wantS || nr != wantR || effect != wantEffect {
							t.Fatalf("%s %s => %s/%s want %d/%v/%s/%s", state, action, next, effect, wantI, wantS, wantR, wantEffect)
						}
					}
				}
			}
		}
		for _, a := range p.AllowedActions {
			if a == "seek" || a == "setVolume" || a == "volume" {
				t.Fatal(a)
			}
		}
		page := must(f.service.ListOfflinePlanTransitions(f.ctx, f.call(), api.ListOfflinePlanTransitionsRequest{Path: api.ListOfflinePlanTransitionsPath{Id: p.PlanId}}))
		if len(page.Items) != 200 || page.NextCursor == nil {
			t.Fatal("paging")
		}
		f.now = p.ValidUntil
		record := must(f.service.PlanRecord(f.ctx, p.PlanId))
		if record.State != "expired" {
			t.Fatal(record.State)
		}
		_, e := f.service.GetOfflinePlaybackPlan(f.ctx, f.call(), api.GetOfflinePlaybackPlanRequest{Path: api.GetOfflinePlaybackPlanPath{Id: p.PlanId}})
		assertCode(t, e, "capability_unavailable")
	})
	t.Run("limits", func(t *testing.T) {
		f := setup(t, 1001)
		_, e := f.plan("iPhone")
		assertCode(t, e, "payload_too_large")
		f = setup(t, 5)
		_, e = f.plan("tv")
		assertCode(t, e, "capability_unavailable")
		var ae *apicore.APIError
		errors.As(e, &ae)
		if ae.Details.(api.CapabilityErrorDetails).Reason != "offline_target_unsupported" {
			t.Fatal(e)
		}
		f.service.options.MaxOfflineBytes = 49
		_, e = f.plan("watch")
		assertCode(t, e, "payload_too_large")
	})
}
func mustState(t *testing.T, id string) (int, bool, string) {
	t.Helper()
	i, s, r, e := parseStateID(id)
	if e != nil {
		t.Fatal(e)
	}
	return i, s, r
}
func (f *fixture) batch(p api.OfflinePlaybackPlan, first, last int, final bool) api.OfflineReconcileBatch {
	b := api.OfflineReconcileBatch{Kind: "offline", ReconcileId: "reconcile", PlanId: p.PlanId, ExecutionEpoch: p.ExecutionEpoch, FirstSequence: fmt.Sprint(first), LastSequence: fmt.Sprint(last), Reports: []api.EngineReport{}, Observations: []api.PlayObservation{}, IsFinal: final}
	for i := first; i <= last; i++ {
		entry := fmt.Sprintf("entry_%d", (i-1)%5)
		track := fmt.Sprintf("track_%d", ((i-1)%5)%4)
		b.Observations = append(b.Observations, api.PlayObservation{ObservationId: fmt.Sprintf("obs_%d", i), OriginDeviceId: "dev_phone", DeviceSequence: fmt.Sprint(i), PlaybackSessionId: ptr("session"), PlanId: ptr(p.PlanId), ExecutionEpoch: ptr(p.ExecutionEpoch), EntryId: ptr(entry), EntryOccurrence: ptr(1), TrackId: track, OccurredAt: f.now, FinishReason: "ended"})
	}
	if final {
		state := p.InitialState
		state.PositionSeconds = 17
		b.FinalState = &state
	}
	return b
}
func (f *fixture) report(c application.Caller, b api.OfflineReconcileBatch) (api.ReconcileResult, error) {
	var body api.EngineReportBatch
	body.FromOfflineReconcileBatch(b)
	v, e := f.service.ReconcileReport(f.ctx, c, api.ReportPlaybackEngineRequest{Path: api.ReportPlaybackEnginePath{Id: "session"}, Body: body})
	if e != nil {
		return api.ReconcileResult{}, e
	}
	return v.AsReconcileResult()
}
func history(f *fixture) ([]repository.StreamEntry, api.TrackStatistics) {
	s := must(f.repo.Snapshot(f.ctx))
	defer s.Close()
	h, _ := s.ScanStream(storage.HistoryStream, "", 100)
	return h, get[api.TrackStatistics](f, storage.TrackStatistics, "track_0")
}
func TestOfflineReconcileDurability(t *testing.T) {
	for _, crash := range []string{"", "before", "after"} {
		t.Run("batches/"+crash, func(t *testing.T) {
			f := setup(t, 5)
			p := must(f.plan("iPhone"))
			f.activate(p)
			b := f.batch(p, 3, 5, true)
			r := must(f.report(f.receiver("dev_phone"), b))
			if r.Phase != "collecting" || len(r.MissingRanges) != 1 || r.MissingRanges[0].First != "1" {
				t.Fatalf("gap=%+v", r)
			}
			again := must(f.report(f.receiver("dev_phone"), b))
			if string(raw(again)) != string(raw(r)) {
				t.Fatal("lost response replay changed")
			}
			if crash != "" {
				f.repo.fail(crash)
			}
			fill := f.batch(p, 1, 2, false)
			r, e := f.report(f.receiver("dev_phone"), fill)
			if crash != "" {
				if e == nil {
					t.Fatal("crash did not fail")
				}
				r, e = f.report(f.receiver("dev_phone"), fill)
			}
			if e != nil {
				t.Fatal(e)
			}
			if r.Phase != "completed" || r.PositionDisposition != "accepted" {
				t.Fatalf("result=%+v", r)
			}
			before, stats := history(f)
			replayed := must(f.report(f.receiver("dev_phone"), fill))
			after, stats2 := history(f)
			if string(raw(before)) != string(raw(after)) || string(raw(stats)) != string(raw(stats2)) || string(raw(replayed)) != string(raw(r)) {
				t.Fatal("replay changed durable result")
			}
			if len(after) != 5 || stats.PlayCount != "2" {
				t.Fatalf("history=%d stats=%+v", len(after), stats)
			}
			_, e = f.report(f.receiver("dev_phone"), f.batch(p, 6, 6, false))
			assertCode(t, e, "precondition_failed")
			snap := must(f.core.OfflineSnapshot(f.ctx, "session"))
			if snap.Runtime.PositionSeconds != 17 || snap.Session.AuthorityEpoch != "2" || snap.Session.ExecutionMode != "online" {
				t.Fatalf("snapshot=%+v", snap)
			}
		})
	}
	t.Run("stale target", func(t *testing.T) {
		f := setup(t, 5)
		p := must(f.plan("watch"))
		f.activate(p)
		s := get[api.PlaybackSession](f, storage.PlaybackSessions, "session")
		s.TargetDeviceId = "dev_other"
		s.AuthorityEpoch = "7"
		f.put(storage.PlaybackSessions, "session", s)
		r := must(f.report(f.receiver("dev_phone"), f.batch(p, 1, 5, true)))
		if r.PositionDisposition != "rejectedStaleAuthority" {
			t.Fatal(r)
		}
		h, stats := history(f)
		if len(h) != 5 || stats.PlayCount != "2" {
			t.Fatal("stale history lost")
		}
		snap := must(f.core.OfflineSnapshot(f.ctx, "session"))
		if snap.Runtime.PositionSeconds != 0 {
			t.Fatal("stale position adopted")
		}
	})
	t.Run("activation crash", func(t *testing.T) {
		for _, w := range []string{"before", "after"} {
			f := setup(t, 5)
			p := must(f.plan("iPhone"))
			rec := get[api.OfflinePlanRecord](f, storage.OfflinePlanRecords, p.PlanId)
			rec.State = "verified"
			f.put(storage.OfflinePlanRecords, p.PlanId, rec)
			c := f.call()
			req := api.ActivateOfflinePlaybackPlanRequest{Path: api.ActivateOfflinePlaybackPlanPath{Id: p.PlanId}, Body: api.OfflinePlanActivate{ExpectedRevision: p.PlanRevision, TargetDeviceId: "dev_phone"}}
			f.repo.fail(w)
			_, e := f.service.ActivateOfflinePlaybackPlan(f.ctx, c, req)
			if e == nil {
				t.Fatal("activation crash missing")
			}
			_, e = f.service.ActivateOfflinePlaybackPlan(f.ctx, c, req)
			if e != nil {
				t.Fatal(e)
			}
			s := must(f.core.OfflineSnapshot(f.ctx, "session"))
			r := must(f.service.PlanRecord(f.ctx, p.PlanId))
			if r.State != "active" || s.Session.OfflineExecution == nil || s.Session.OfflineExecution.ExecutionEpoch != "1" {
				t.Fatal("partial activation")
			}
		}
	})
}
func TestForwardedBatch(t *testing.T) {
	f := setup(t, 5)
	p := must(f.plan("watch"))
	f.activate(p)
	b := f.batch(p, 1, 5, true)
	forward := api.ForwardedEngineReportBatch{Kind: "forwarded", OriginDeviceId: "dev_phone", RelayDeviceId: "dev_relay", ReportBatch: b}
	var body api.EngineReportBatch
	body.FromForwardedEngineReportBatch(forward)
	req := api.ReportPlaybackEngineRequest{Path: api.ReportPlaybackEnginePath{Id: "session"}, Body: body}
	_, e := f.service.ReconcileReport(f.ctx, f.receiver("dev_relay"), req)
	assertCode(t, e, "permission_denied")
	d := get[api.Device](f, storage.Devices, "dev_phone")
	d.ReportRelayDeviceIds = []string{"dev_relay"}
	d.RevokedAt = &f.now
	f.put(storage.Devices, "dev_phone", d)
	_, e = f.service.ReconcileReport(f.ctx, f.receiver("dev_relay"), req)
	assertCode(t, e, "unauthenticated")
	d.RevokedAt = nil
	f.put(storage.Devices, "dev_phone", d)
	r := must(f.service.ReconcileReport(f.ctx, f.receiver("dev_relay"), req))
	result := must(r.AsReconcileResult())
	if result.Phase != "completed" {
		t.Fatal(result)
	}
	s := must(f.repo.Snapshot(f.ctx))
	defer s.Close()
	h, _ := s.ScanStream(storage.HistoryStream, "", 100)
	for _, item := range h {
		var v api.PlayHistoryEntry
		json.Unmarshal(item.Value, &v)
		if v.Observation.OriginDeviceId != "dev_phone" {
			t.Fatal("relay attribution")
		}
	}
}

type jobNotifier struct{ done chan api.Job }

func (n jobNotifier) Notify(v jobs.Notification) {
	if v.Lane == "invalidation" {
		n.done <- v.Job
	}
}
func TestOfflineJobAndTransfer(t *testing.T) {
	t.Run("job runner", func(t *testing.T) {
		f := setup(t, 5)
		notifier := jobNotifier{done: make(chan api.Job, 1)}
		j := must(jobs.New(f.repo, notifier))
		t.Cleanup(func() { j.Close() })
		f.service.options.Jobs = j
		f.service.options.Assets = assets{unavailable: map[string]bool{"track_1": true}}
		job := must(f.service.CreateOfflinePlaybackPlan(f.ctx, f.call(), api.CreateOfflinePlaybackPlanRequest{Body: api.OfflinePlaybackPlanCreate{SessionId: "session", TargetDeviceId: "dev_phone", TargetKind: "iPhone", EngineProfile: api.EngineProfile{Kind: "iPhone"}}}))
		completed := <-notifier.done
		if completed.JobId != job.JobId || completed.Status != "succeeded" || completed.Result == nil || completed.ItemsPageRef == nil {
			t.Fatalf("job=%+v", completed)
		}
		v := must(completed.Result.AsOfflinePlanBuildResult())
		p := get[api.OfflinePlaybackPlan](f, storage.OfflinePlans, v.PlanRef.Cursor)
		if p.EntryCount != 4 {
			t.Fatal(p.EntryCount)
		}
	})
	t.Run("ack pages", func(t *testing.T) {
		f := setup(t, 205)
		q := get[api.PlaybackQueueRecord](f, storage.PlaybackQueues, "session")
		for i := range q.Entries {
			q.Entries[i].TrackId = fmt.Sprintf("unique_%d", i)
		}
		f.put(storage.PlaybackQueues, "session", q)
		p := must(f.plan("iPhone"))
		es := must(f.service.manifest(f.ctx, p.PlanId))
		request := func(entries []api.OfflineManifestEntry) error {
			receipts := []api.AssetReceipt{}
			for _, e := range entries {
				receipts = append(receipts, api.AssetReceipt{AssetId: e.AssetId, Sha256: e.Sha256, ByteSize: e.ByteSize})
			}
			_, e := f.service.AckOfflinePlaybackPlan(f.ctx, f.receiver("dev_phone"), api.AckOfflinePlaybackPlanRequest{Path: api.AckOfflinePlaybackPlanPath{Id: p.PlanId}, Body: api.OfflinePlanAck{ManifestHash: p.ManifestHash, ExecutionEpoch: p.ExecutionEpoch, AssetReceipts: receipts}})
			return e
		}
		assertCode(t, request(es[:200]), "precondition_failed")
		record := must(f.service.PlanRecord(f.ctx, p.PlanId))
		if record.State != "transferring" {
			t.Fatal(record.State)
		}
		if e := request(es[200:]); e != nil {
			t.Fatal(e)
		}
		record = must(f.service.PlanRecord(f.ctx, p.PlanId))
		if record.State != "verified" {
			t.Fatal(record.State)
		}
	})
	t.Run("credential cap and unavailable", func(t *testing.T) {
		f := setup(t, 5)
		expiry := f.now.Add(2 * time.Hour)
		f.service.options.CredentialExpiry = func(string) (time.Time, bool) { return expiry, true }
		p := must(f.plan("watch"))
		if !p.ValidUntil.Equal(expiry) {
			t.Fatal(p.ValidUntil)
		}
		f.service.options.Assets = assets{unavailable: map[string]bool{"track_0": true, "track_1": true, "track_2": true, "track_3": true}}
		_, e := f.plan("iPhone")
		assertCode(t, e, "capability_unavailable")
	})
}
func TestOfflineConcurrentBatches(t *testing.T) {
	f := setup(t, 5)
	p := must(f.plan("iPhone"))
	f.activate(p)
	batches := []api.OfflineReconcileBatch{f.batch(p, 1, 2, false), f.batch(p, 3, 4, false)}
	callers := []application.Caller{f.receiver("dev_phone"), f.receiver("dev_phone")}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := range batches {
		wg.Add(1)
		go func(i int) { defer wg.Done(); _, e := f.report(callers[i], batches[i]); errs <- e }(i)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		if e != nil {
			t.Fatal(e)
		}
	}
	r := must(f.report(f.receiver("dev_phone"), f.batch(p, 5, 5, true)))
	if r.Phase != "completed" {
		t.Fatal(r)
	}
	h, _ := history(f)
	if len(h) != 5 {
		t.Fatal(len(h))
	}
}

func TestOfflineFinalisingCrash(t *testing.T) {
	for _, when := range []string{"before", "after"} {
		t.Run(when, func(t *testing.T) {
			f := setup(t, 5)
			p := must(f.plan("iPhone"))
			f.activate(p)
			f.repo.mu.Lock()
			f.repo.when = when
			f.repo.remaining = 2
			f.repo.mu.Unlock()
			b := f.batch(p, 1, 5, true)
			_, e := f.report(f.receiver("dev_phone"), b)
			if e == nil {
				t.Fatal("final commit crash missing")
			}
			f.service = New(f.service.options)
			r := must(f.report(f.receiver("dev_phone"), b))
			if r.Phase != "completed" || r.AuthorityEpoch != "2" {
				t.Fatal(r)
			}
			h, _ := history(f)
			if len(h) != 5 {
				t.Fatal(len(h))
			}
			snap := must(f.core.OfflineSnapshot(f.ctx, "session"))
			command := api.PlaybackCommand{}
			json.Unmarshal([]byte(fmt.Sprintf(`{"kind":"pause","expectedRevision":%q,"idempotencyKey":"after-final"}`, snap.Session.Revision)), &command)
			_, e = f.core.CommandPlayback(f.ctx, f.call(), api.CommandPlaybackRequest{Path: api.CommandPlaybackPath{Id: "session"}, Body: command})
			if e != nil {
				t.Fatal(e)
			}
			snap = must(f.core.OfflineSnapshot(f.ctx, "session"))
			for _, d := range *snap.Session.PendingDirectives {
				kind := must(d.Action.Discriminator())
				if kind == "activateOfflinePlan" {
					t.Fatal("uncertain commit retained stale activation directive")
				}
			}
		})
	}
}

func TestOfflineFinalStateAndFencing(t *testing.T) {
	t.Run("playing position", func(t *testing.T) {
		f := setup(t, 5)
		p := must(f.plan("iPhone"))
		f.activate(p)
		b := f.batch(p, 1, 5, true)
		b.FinalState.EntryId = "entry_4"
		b.FinalState.StateId = stateID(4, false, "off")
		b.Reports = []api.EngineReport{{Kind: "started", EngineInstanceId: "engine", AuthorityEpoch: "1", DeviceSequence: "5"}}
		r := must(f.report(f.receiver("dev_phone"), b))
		if r.PositionDisposition != "accepted" {
			t.Fatal(r)
		}
		snapshot := must(f.core.OfflineSnapshot(f.ctx, "session"))
		if snapshot.Session.Phase != "playing" || *snapshot.Runtime.CurrentEntryId != "entry_4" || snapshot.Runtime.PositionSeconds != 17 {
			t.Fatal(snapshot)
		}
		kinds := []string{}
		for _, d := range *snapshot.Session.PendingDirectives {
			kinds = append(kinds, must(d.Action.Discriminator()))
		}
		if !slices.Equal(kinds, []string{"prepare", "seek", "play"}) {
			t.Fatal(kinds)
		}
	})
	for _, state := range []string{"epoch", "closed"} {
		t.Run(state, func(t *testing.T) {
			f := setup(t, 5)
			p := must(f.plan("watch"))
			f.activate(p)
			session := get[api.PlaybackSession](f, storage.PlaybackSessions, "session")
			if state == "epoch" {
				session.AuthorityEpoch = "7"
			} else {
				session.State = "closed"
			}
			f.put(storage.PlaybackSessions, "session", session)
			r := must(f.report(f.receiver("dev_phone"), f.batch(p, 1, 5, true)))
			if r.PositionDisposition != "rejectedStaleAuthority" {
				t.Fatal(r)
			}
			h, _ := history(f)
			if len(h) != 5 {
				t.Fatal(len(h))
			}
		})
	}
	t.Run("origin scope and credential", func(t *testing.T) {
		f := setup(t, 5)
		p := must(f.plan("watch"))
		f.activate(p)
		device := get[api.Device](f, storage.Devices, "dev_phone")
		device.Scopes = []api.FeatureScope{"receiver.report"}
		f.put(storage.Devices, "dev_phone", device)
		_, e := f.report(f.receiver("dev_phone"), f.batch(p, 1, 5, true))
		assertCode(t, e, "permission_denied")
		device.Scopes = append(device.Scopes, "history.append")
		f.put(storage.Devices, "dev_phone", device)
		f.put(storage.Credentials, "dev_phone", api.CredentialRecord{DeviceId: "dev_phone", RevokedAt: &f.now, ExpiresAt: f.now.Add(time.Hour)})
		_, e = f.report(f.receiver("dev_phone"), f.batch(p, 1, 5, true))
		assertCode(t, e, "unauthenticated")
	})
	t.Run("online and offline occurrence namespaces", func(t *testing.T) {
		f := setup(t, 5)
		observation := api.PlayObservation{ObservationId: "online", OriginDeviceId: "dev_phone", DeviceSequence: "1", PlaybackSessionId: ptr("session"), ExecutionEpoch: ptr("1"), EntryId: ptr("entry_0"), EntryOccurrence: ptr(1), TrackId: "track_0", OccurredAt: f.now, FinishReason: "ended"}
		_, e := f.core.AppendPlayObservations(f.ctx, f.receiver("dev_phone"), api.AppendPlayObservationsRequest{Body: api.PlayObservationBatch{Observations: []api.PlayObservation{observation}}})
		if e != nil {
			t.Fatal(e)
		}
		p := must(f.plan("iPhone"))
		f.activate(p)
		b := f.batch(p, 2, 5, true)
		b.Observations[0].EntryId = ptr("entry_0")
		b.Observations[0].TrackId = "track_0"
		r := must(f.report(f.receiver("dev_phone"), b))
		if r.DurableThroughSequence != "5" {
			t.Fatal(r)
		}
		_, stats := history(f)
		if stats.PlayCount != "3" {
			t.Fatal(stats)
		}
	})
}
