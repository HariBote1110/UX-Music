package contracttest

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/offline"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/server"
)

func eachPhase2Transport(t *testing.T, fn func(*testing.T, transport)) {
	t.Helper()
	for _, tr := range transports {
		if !allows(t, tr, "createPlaybackSession") {
			continue
		}
		t.Run(string(tr), func(t *testing.T) { fn(t, tr) })
	}
}
func TestPhase2EndToEnd(t *testing.T) {
	eachPhase2Transport(t, func(t *testing.T, tr transport) {
		f := phase2Fixture(t, server.APIRuntimeOptions{})
		e := newEndpoint(t, f, tr)
		tracks := invoke[api.TrackPage](t, e, "listTracks", map[string]any{})
		if len(tracks.Items) != 3 {
			t.Fatal(tracks)
		}
		e.subscribe(t, []string{"playback", "queue", "library"})
		id := newSession(t, e, "dev_contract", []string{tracks.Items[0].Id, tracks.Items[1].Id, tracks.Items[2].Id})
		g := attachFake(t, f, id, "eng_e2e", e)
		claim(t, e, id, "dev_contract", g.instance)
		entries := queue(t, e, id)
		command(t, e, id, "play", "start")
		g.applyPending(t)
		if g.entry != entries[0].EntryId {
			t.Fatal("wrong initial entry")
		}
		g.observation(t, "started")
		g.tick(t, 17*time.Second)
		record := stored[api.PlaybackRuntimeRecord](t, f, storage.PlaybackRuntime, id)
		if record.PositionSeconds != g.position {
			t.Fatal(record)
		}
		checkMedia(t, e)
		g.observation(t, "ended")
		g.applyPending(t)
		if current(t, f, id) != entries[1].EntryId || g.entry != entries[1].EntryId {
			t.Fatal("core did not advance")
		}
		h := history(t, e)
		if len(h) != 1 || h[0].Observation.TrackId != entries[0].TrackId {
			t.Fatal(h)
		}
		// Verify matching invalidations through the controlling transport as well.
		kinds := g.events
		eventDeadline := time.After(waitLimit)
		for !(kinds["playback.transitioned"] && kinds["queue.changed"] && kinds["library.statisticsChanged"]) {
			select {
			case raw := <-e.frames:
				validateHTTPResponse(t, "subscribeEvents", 200, raw)
				var ev api.EventEnvelope
				if err := json.Unmarshal(raw, &ev); err != nil {
					t.Fatal(err)
				}
				kinds[ev.Kind] = true
			case <-eventDeadline:
				t.Fatalf("missing events: %v", kinds)
			}
		}
	})
}
func TestDirectiveRecovery(t *testing.T) {
	eachPhase2Transport(t, func(t *testing.T, tr transport) {
		f := phase2Fixture(t, server.APIRuntimeOptions{})
		e := newEndpoint(t, f, tr)
		id := newSession(t, e, "dev_contract", []string{"track_a", "track_b", "track_c"})
		g := attachFake(t, f, id, "eng_recovery", e)
		entries := queue(t, e, id)
		command(t, e, id, "play", "start")
		g.applyPending(t)
		input := commandInput(t, e, id, "next", "doubled", nil)
		first := e.call(t, "commandPlayback", "next_first", jsonBytes(t, input))
		requireCode(t, first, "")
		after := snapshot(t, f.repo)
		again := e.call(t, "commandPlayback", "next_second", jsonBytes(t, input))
		requireCode(t, again, "")
		requireSame(t, "idempotent next", resultDTO(t, first.Result), resultDTO(t, again.Result))
		requireNoEffect(t, after, snapshot(t, f.repo))
		if current(t, f, id) != entries[1].EntryId {
			t.Fatal("doubled next advanced twice")
		}
		command(t, e, id, "next", "different")
		if current(t, f, id) != entries[2].EntryId {
			t.Fatal("new key did not advance")
		}
		pending := g.pending(t)
		if len(pending) == 0 {
			t.Fatal("missing pending")
		}
		g.awaitDirectives(t, pending)
		g.reconnect(t)
		g.applyPending(t)
		for _, d := range pending {
			if !g.seen[d.DirectiveId] {
				t.Fatal("pending not redelivered")
			}
		}
		old := session(t, g.endpoint, id)
		g.sequence++
		stale := api.EngineReport{Kind: "position", EngineInstanceId: g.instance, AuthorityEpoch: old.AuthorityEpoch, DeviceSequence: fmt.Sprint(g.sequence), PositionSeconds: ptr(999.0)}
		fresh := attachFake(t, f, id, "eng_replacement", e)
		s := session(t, fresh.endpoint, id)
		ack := fresh.report(t, stale, api.EngineReport{Kind: "position", EngineInstanceId: fresh.instance, AuthorityEpoch: s.AuthorityEpoch, DeviceSequence: "1", PositionSeconds: ptr(9.0)})
		if ack.ReportReceipts == nil || len(*ack.ReportReceipts) != 2 || (*ack.ReportReceipts)[0].Status != "rejected" || (*ack.ReportReceipts)[0].Error == nil || (*ack.ReportReceipts)[1].Status != "applied" {
			t.Fatalf("stale batch=%+v", ack)
		}
		if stored[api.PlaybackRuntimeRecord](t, f, storage.PlaybackRuntime, id).PositionSeconds != 9 || len(history(t, e)) != 0 {
			t.Fatal("stale report changed state/history")
		}
	})
}
func TestSessionTargetLifecycle(t *testing.T) {
	eachPhase2Transport(t, func(t *testing.T, tr transport) {
		p := &fakeHost{}
		f := phase2Fixture(t, server.APIRuntimeOptions{HostPlayer: p})
		e := newEndpoint(t, f, tr)
		identity := invoke[api.Identity](t, e, "getIdentity", map[string]any{})
		id := newSession(t, e, identity.DeviceId, []string{"track_a", "track_b", "track_c"})
		waitFor(t, func() bool { return session(t, e, id).EngineInstanceId != nil })
		command(t, e, id, "play", "host_start")
		waitFor(t, func() bool { return p.playCount() > 0 })
		host := session(t, e, id)
		hostInstance := *host.EngineInstanceId
		g := attachFake(t, f, id, "eng_lifecycle", e)
		claim(t, e, id, "dev_contract", g.instance)
		waitFor(t, func() bool { return session(t, e, id).TargetDeviceId == "dev_contract" })
		g.applyPending(t)
		local := newEndpoint(t, f, ipc)
		stale := invoke[api.ReportAck](t, local, "reportPlaybackEngine", pathInput(id, api.OnlineEngineReportBatch{Kind: "online", Reports: []api.EngineReport{{Kind: "position", EngineInstanceId: hostInstance, AuthorityEpoch: host.AuthorityEpoch, DeviceSequence: "999", PositionSeconds: ptr(999.0)}}}))
		if stale.ReportReceipts == nil || (*stale.ReportReceipts)[0].Status != "rejected" {
			t.Fatal("old host attachment not fenced")
		}
		claim(t, e, id, identity.DeviceId, hostInstance)
		g.applyPending(t)
		waitFor(t, func() bool { return session(t, e, id).TargetDeviceId == identity.DeviceId })
		// Move back to the phone, then detach. No output is chosen implicitly.
		claim(t, e, id, "dev_contract", g.instance)
		waitFor(t, func() bool { return session(t, e, id).TargetDeviceId == "dev_contract" })
		g.applyPending(t)
		plays := p.playCount()
		beforeHistory := jsonBytes(t, history(t, e))
		invoke[api.MutationReceipt](t, g.endpoint, "detachPlaybackEngine", map[string]any{"path": map[string]string{"id": g.attachment.AttachmentId}, "body": api.EngineDetach{AttachmentId: g.attachment.AttachmentId, LastReportSequence: fmt.Sprint(g.sequence), Reason: "disconnected"}})
		s := session(t, e, id)
		if s.TargetDeviceId != "dev_contract" || s.Phase != "interrupted" || p.playCount() != plays {
			t.Fatal("disconnect auto-played elsewhere", s)
		}
		requireSame(t, "detach history", jsonBytes(t, history(t, e)), beforeHistory)
	})
}
func TestHostRestartRecovery(t *testing.T) {
	eachPhase2Transport(t, func(t *testing.T, tr transport) {
		dir := t.TempDir()
		f := phase2Fixture(t, server.APIRuntimeOptions{DataDir: dir})
		e := newEndpoint(t, f, tr)
		id := newSession(t, e, "dev_contract", []string{"track_a", "track_b", "track_c"})
		g := attachFake(t, f, id, "eng_restart", e)
		command(t, e, id, "play", "start")
		g.applyPending(t)
		g.observation(t, "ended")
		g.applyPending(t)
		g.observation(t, "started")
		command(t, e, id, "next", "pending_before_restart")
		before := session(t, e, id)
		oldBoot := before.BootEpoch
		h := jsonBytes(t, history(t, e))
		f.close()
		reopened := newFixture(t, server.APIRuntimeOptions{DataDir: dir})
		next := newEndpoint(t, reopened, tr)
		s := session(t, next, id)

		epoch, _ := strconv.ParseUint(before.AuthorityEpoch, 10, 64)
		if s.Phase != "interrupted" || s.AuthorityEpoch != fmt.Sprint(epoch+1) || s.BootEpoch == oldBoot || s.PendingDirectives != nil && len(*s.PendingDirectives) != 0 {
			t.Fatalf("recovery=%+v", s)
		}
		oldEndpoint := newEndpoint(t, reopened, lan)
		old := &fakeRemoteEngine{endpoint: oldEndpoint, session: id, instance: g.instance}
		ack := old.report(t, api.EngineReport{Kind: "position", EngineInstanceId: g.instance, AuthorityEpoch: before.AuthorityEpoch, DeviceSequence: fmt.Sprint(g.sequence + 1), PositionSeconds: ptr(999.0)})
		if ack.ReportReceipts == nil || (*ack.ReportReceipts)[0].Status != "rejected" {
			t.Fatal("restart accepted old report")
		}
		requireSame(t, "restart history", jsonBytes(t, history(t, next)), h)
		if session(t, next, id).Phase != "interrupted" {
			t.Fatal("restart auto-played")
		}
	})
}
func TestLargeQueueSelection(t *testing.T) {
	eachPhase2Transport(t, func(t *testing.T, tr transport) {
		f := phase2Fixture(t, server.APIRuntimeOptions{})
		e := newEndpoint(t, f, tr)
		id := newSession(t, e, "dev_contract", []string{"track_a"})
		g := attachFake(t, f, id, "eng_large", e)
		ids := make([]string, 5000)
		for i := range ids {
			ids[i] = []string{"track_a", "track_b", "track_c"}[i%3]
		}
		q := replace(t, e, id, ids)
		if q.TotalEntries != len(ids) {
			t.Fatal(q)
		}
		before := snapshot(t, f.repo)
		tooMany := append(slices.Clone(ids), "track_a")
		r := e.call(t, "replaceQueue", "too_many", jsonBytes(t, pathInput(id, map[string]any{"expectedRevision": session(t, e, id).Revision, "source": map[string]any{"kind": "inlineTrackIds", "trackIds": tooMany}})))
		requireCode(t, r, "invalid_request")
		requireNoEffect(t, before, snapshot(t, f.repo))
		// The online contract calls selection jump; offline calls it select.
		var all []api.QueueEntry
		input := pathInput(id, nil)
		for {
			page := invoke[api.QueueEntryPage](t, e, "getQueue", input)
			all = append(all, page.Items...)
			if page.NextCursor == nil {
				break
			}
			input["query"] = map[string]any{"cursor": *page.NextCursor}
		}
		if len(all) != len(ids) {
			t.Fatal("queue pagination lost entries")
		}
		selected := all[4999].EntryId
		invoke[api.CommandReceipt](t, e, "commandPlayback", commandInput(t, e, id, "jump", "select_last", map[string]any{"entryId": selected}))
		g.applyPending(t)
		if current(t, f, id) != selected || g.entry != selected {
			t.Fatal("selection did not play last entry")
		}
	})
}
func TestOutputReadModelIsolation(t *testing.T) {
	eachPhase2Transport(t, func(t *testing.T, tr transport) {
		f := phase2Fixture(t, server.APIRuntimeOptions{})
		e := newEndpoint(t, f, tr)
		id := newSession(t, e, "dev_contract", []string{"track_a", "track_b"})
		g := attachFake(t, f, id, "eng_isolation", e)
		command(t, e, id, "play", "start")
		blind := newEndpoint(t, f, lan)
		blind.token = "blind"
		for _, op := range []string{"getPlaybackSession", "listPlaybackSessions", "listOutputs"} {
			input := map[string]any{}
			if op == "getPlaybackSession" {
				input = pathInput(id, nil)
			}
			r := blind.call(t, op, "blind_"+op, jsonBytes(t, input))
			requireCode(t, r, "permission_denied")
		}
		r := blind.call(t, "subscribeEvents", "blind_events", []byte(`{"query":{"topics":["playback","queue","outputs"]}}`))
		requireCode(t, r, "permission_denied")
		observer := newEndpoint(t, f, lan)
		observer.token = "observer"
		s := session(t, observer, id)
		// playback.read permits all session metadata in the current core. Only the
		// target with receiver.report may see pending directives or engine events.
		if s.PendingDirectives != nil || s.PendingDirectivesPageRef != nil {
			t.Fatal("other target received pending directives")
		}
		page := invoke[api.PlaybackSessionPage](t, observer, "listPlaybackSessions", map[string]any{})
		if len(page.Items) != 1 || page.Items[0].PendingDirectives != nil {
			t.Fatal(page)
		}
		observer.engineInstance = g.instance
		observer.subscribe(t, []string{"engine", "playback"})
		g.applyPending(t)
		pause := command(t, e, id, "pause", "visibility")
		eventDeadline := time.After(waitLimit)
		for {
			select {
			case raw := <-observer.frames:
				validateHTTPResponse(t, "subscribeEvents", 200, raw)
				var ev api.EventEnvelope
				if err := json.Unmarshal(raw, &ev); err != nil {
					t.Fatal(err)
				}
				if ev.Kind == "engine.directive" {
					t.Fatal("other target received directive")
				}
				if ev.Kind == "playback.transitioned" && ev.CausationId != nil && *ev.CausationId == pause.RequestId {
					return
				}
			case <-eventDeadline:
				t.Fatal("observer did not receive permitted event")
			}
		}
	})
}
func TestOfflineToOnline(t *testing.T) {
	eachPhase2Transport(t, func(t *testing.T, tr transport) {
		f := phase2Fixture(t, server.APIRuntimeOptions{})
		e := newEndpoint(t, f, tr)
		id := newSession(t, e, "dev_contract", []string{"track_a", "track_b", "track_c"})
		g := attachFake(t, f, id, "eng_offline", e)
		command(t, e, id, "play", "start")
		g.applyPending(t)
		create := func(kind string) api.Job {
			return invoke[api.Job](t, e, "createOfflinePlaybackPlan", map[string]any{"body": map[string]any{"sessionId": id, "targetDeviceId": "dev_contract", "targetKind": kind, "source": map[string]any{"kind": "inlineTrackIds", "trackIds": []string{"track_a", "track_b", "track_c"}}, "engineProfile": api.EngineProfile{Kind: api.EngineProfileKind(kind), AcceptedProfiles: []string{"original"}, SupportedActions: []string{"prepare", "play", "pause", "stop", "activateOfflinePlan"}}}})
		}
		awaitJob := func(j api.Job) api.Job {
			waitFor(t, func() bool {
				j = invoke[api.Job](t, e, "getJob", pathInput(j.JobId, nil))
				return j.Status == "succeeded" || j.Status == "failed"
			})
			return j
		}
		// TV is a valid profile but not an OfflineTargetKind. Validate the immediate
		// schema error and exercise the service's unsupported reason with an iPhone
		// target paired to a TV engine profile in the accepted job.
		bad := e.call(t, "createOfflinePlaybackPlan", "tv_offline", jsonBytes(t, map[string]any{"body": map[string]any{"sessionId": id, "targetDeviceId": "dev_contract", "targetKind": "tv", "source": map[string]any{"kind": "inlineTrackIds", "trackIds": []string{"track_a"}}, "engineProfile": api.EngineProfile{Kind: "tv", AcceptedProfiles: []string{"original"}, SupportedActions: []string{}}}}))
		requireCode(t, bad, "invalid_request")
		mismatch := invoke[api.Job](t, e, "createOfflinePlaybackPlan", map[string]any{"body": map[string]any{"sessionId": id, "targetDeviceId": "dev_contract", "targetKind": "iPhone", "source": map[string]any{"kind": "inlineTrackIds", "trackIds": []string{"track_a"}}, "engineProfile": api.EngineProfile{Kind: "tv", AcceptedProfiles: []string{"original"}, SupportedActions: []string{}}}})
		rejected := awaitJob(mismatch)
		if rejected.Status != "failed" || rejected.Error == nil || rejected.Error.Code != "capability_unavailable" {
			t.Fatalf("TV job=%+v", rejected)
		}
		details := jsonBytes(t, rejected.Error.Details)
		if !bytes.Contains(details, []byte("offline_target_unsupported")) {
			t.Fatalf("TV reason=%s", details)
		}
		j := awaitJob(create("iPhone"))
		if j.Status != "succeeded" || j.Result == nil {
			t.Fatalf("plan job=%+v", j)
		}
		built, err := j.Result.AsOfflinePlanBuildResult()
		if err != nil {
			t.Fatal(err)
		}
		planID := built.PlanRef.Cursor
		p := invoke[api.OfflinePlaybackPlan](t, e, "getOfflinePlaybackPlan", pathInput(planID, nil))
		if !p.ValidUntil.Equal(fixedTime.Add(24 * time.Hour)) {
			t.Fatalf("credential expiry not applied: %s", p.ValidUntil)
		}
		var entries []api.OfflineManifestEntry
		var transitions []api.OfflineTransition
		input := pathInput(planID, nil)
		input["query"] = map[string]any{"limit": 2}
		for {
			page := invoke[api.OfflineManifestPage](t, e, "listOfflinePlanEntries", input)
			entries = append(entries, page.Items...)
			if page.NextCursor == nil {
				break
			}
			input["query"] = map[string]any{"limit": 2, "cursor": *page.NextCursor}
		}
		input = pathInput(planID, nil)
		input["query"] = map[string]any{"limit": 17}
		for {
			page := invoke[api.OfflineTransitionPage](t, e, "listOfflinePlanTransitions", input)
			transitions = append(transitions, page.Items...)
			if page.NextCursor == nil {
				break
			}
			input["query"] = map[string]any{"limit": 17, "cursor": *page.NextCursor}
		}
		h := sha256.New()
		receipts := []api.AssetReceipt{}
		for _, entry := range entries {
			h.Write(jsonBytes(t, entry))
			h.Write([]byte("\n"))
			receipts = append(receipts, api.AssetReceipt{AssetId: entry.AssetId, ByteSize: entry.ByteSize, Sha256: entry.Sha256})
		}
		if hex.EncodeToString(h.Sum(nil)) != p.ManifestHash || len(transitions) != len(entries)*2*3*len(p.AllowedActions) {
			t.Fatal("manifest/transition mismatch")
		}
		invoke[api.OfflinePlanTransferState](t, g.endpoint, "ackOfflinePlaybackPlan", pathInput(planID, api.OfflinePlanAck{ManifestHash: p.ManifestHash, ExecutionEpoch: p.ExecutionEpoch, AssetReceipts: receipts}))
		invoke[api.CommandReceipt](t, e, "activateOfflinePlaybackPlan", pathInput(planID, api.OfflinePlanActivate{ExpectedRevision: p.PlanRevision, TargetDeviceId: "dev_contract"}))
		g.applyPending(t)
		activated := session(t, e, id)
		if activated.OfflineExecution == nil || activated.ExecutionMode != "offlineExecuting" {
			t.Fatal(activated)
		}
		start, err := strconv.ParseUint(activated.OfflineExecution.StartingDeviceSequence, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		state, effect, err := offline.Step(p, entries, transitions, p.InitialState.StateId, "play", "")
		if err != nil || effect != "play" {
			t.Fatalf("initial offline step: %s %v", effect, err)
		}
		observations := []api.PlayObservation{}
		for i := range 3 {
			if i > 0 {
				var effect string
				state, effect, err = offline.Step(p, entries, transitions, state, "ended", "")
				if err != nil || effect != "play" {
					t.Fatalf("offline step: %s %v", effect, err)
				}
			}
			entry := entries[i]
			observations = append(observations, api.PlayObservation{ObservationId: fmt.Sprintf("obs_offline_%d", i), OriginDeviceId: "dev_contract", DeviceSequence: fmt.Sprint(start + uint64(i)), TrackId: entry.TrackId, PlaybackSessionId: &id, PlanId: &planID, ExecutionEpoch: &p.ExecutionEpoch, EntryId: &entry.EntryId, EntryOccurrence: ptr(i + 1), FinishReason: "ended", OccurredAt: fixedTime.Add(time.Duration(i) * time.Second), ElapsedMilliseconds: 180000})
		}
		finalState := api.OfflineState{StateId: state, EntryId: &entries[2].EntryId, Repeat: "off", PositionSeconds: 19, Phase: ptr(api.OfflineStatePhase("paused"))}
		batches := []api.OfflineReconcileBatch{}
		for i, o := range observations {
			b := api.OfflineReconcileBatch{Kind: "offline", PlanId: planID, ExecutionEpoch: p.ExecutionEpoch, ReconcileId: "reconcile_p2", FirstSequence: o.DeviceSequence, LastSequence: o.DeviceSequence, Reports: []api.EngineReport{}, Observations: []api.PlayObservation{o}, IsFinal: i == 2}
			if b.IsFinal {
				b.FinalState = &finalState
			}
			batches = append(batches, b)
		}
		report := func(b api.OfflineReconcileBatch) api.ReconcileResult {
			return invoke[api.ReconcileResult](t, g.endpoint, "reportPlaybackEngine", pathInput(id, b))
		}
		r := report(batches[1])
		if r.Phase != "collecting" || len(r.MissingRanges) == 0 {
			t.Fatal(r)
		}
		r = report(batches[2])
		if r.Phase != "collecting" || len(r.MissingRanges) == 0 {
			t.Fatal(r)
		}
		r = report(batches[0])
		if r.Phase != "completed" || r.PositionDisposition != "accepted" {
			t.Fatal(r)
		}
		online := session(t, e, id)
		if online.ExecutionMode != "online" || online.Phase != "paused" || online.AuthorityEpoch == activated.AuthorityEpoch || current(t, f, id) != entries[2].EntryId {
			t.Fatal(online)
		}
		g.applyPending(t)
		statsBefore := snapshot(t, f.repo).entities[storage.TrackStatistics]
		expected := map[string]int{}
		seen := map[string]int{}
		for _, observation := range observations {
			expected[observation.TrackId]++
			seen[observation.ObservationId] = 0
		}
		for _, entry := range history(t, e) {
			if _, ok := seen[entry.Observation.ObservationId]; !ok {
				t.Fatal("unexpected observation")
			}
			seen[entry.Observation.ObservationId]++
		}
		for _, count := range seen {
			if count != 1 {
				t.Fatal("observation not recorded exactly once")
			}
		}
		for track, count := range expected {
			if stored[api.TrackStatistics](t, f, storage.TrackStatistics, track).PlayCount != fmt.Sprint(count) {
				t.Fatal("statistics differ from history")
			}
		}
		before := jsonBytes(t, history(t, e))
		if len(history(t, e)) != len(observations) {
			t.Fatal("missing offline history")
		}
		for _, b := range batches {
			report(b)
		}
		requireSame(t, "replayed offline history", jsonBytes(t, history(t, e)), before)
		requireSame(t, "replayed offline statistics", jsonBytes(t, snapshot(t, f.repo).entities[storage.TrackStatistics]), jsonBytes(t, statsBefore))
		command(t, e, id, "play", "online_again")
		g.applyPending(t)
		if g.entry != entries[2].EntryId {
			t.Fatal("online directive not applied")
		}
		g.observation(t, "started")
		if session(t, e, id).Phase != "playing" {
			t.Fatal("session did not return online")
		}
	})
}
