package offline

import (
	"encoding/json"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/storage"
)

func revisionBody(p api.OfflinePlaybackPlan, current string, edits string) api.OfflinePlaybackPlanRevision {
	var b api.OfflinePlaybackPlanRevision
	must(0, json.Unmarshal([]byte(`{"planRevision":"`+p.PlanRevision+`","currentEntryId":"`+current+`","positionMs":4567,"edits":`+edits+`}`), &b))
	return b
}
func revise(f *fixture, p api.OfflinePlaybackPlan, b api.OfflinePlaybackPlanRevision) (api.OfflinePlaybackPlan, error) {
	return f.service.ReviseOfflinePlaybackPlan(f.ctx, f.call(), api.ReviseOfflinePlaybackPlanRequest{Path: api.ReviseOfflinePlaybackPlanPath{Id: p.PlanId}, Body: b})
}
func entryIDs(es []api.OfflineManifestEntry) []string {
	out := []string{}
	for _, e := range es {
		out = append(out, e.EntryId)
	}
	return out
}

func TestRevisionEdits(t *testing.T) {
	for _, shuffle := range []bool{false, true} {
		t.Run(map[bool]string{false: "ordered", true: "shuffle"}[shuffle], func(t *testing.T) {
			f := setup(t, 5)
			q := get[api.PlaybackQueueRecord](f, storage.PlaybackQueues, "session")
			q.Policy.Shuffle = shuffle
			f.put(storage.PlaybackQueues, "session", q)
			p := must(f.plan("iPhone"))
			f.activate(p)
			original := must(f.service.manifest(f.ctx, p.PlanId))
			orders := ordersFor(p.PlanId, original, &p.InitialState.EntryId)
			mode := 0
			if shuffle {
				mode = 1
			}
			order := orders[mode]
			current := order[1]
			edits := `[{"kind":"insertNext","source":{"kind":"inlineTrackIds","trackIds":["track_1"]}},{"kind":"append","source":{"kind":"inlineTrackIds","trackIds":["track_2"]}},{"kind":"move","entryId":"` + order[4] + `","beforeEntryId":"` + current + `"},{"kind":"remove","entryId":"` + order[3] + `"}]`
			b := revisionBody(p, current, edits)
			revised := must(revise(f, p, b))
			es := must(f.service.manifest(f.ctx, revised.PlanId))
			if revised.PlanId == p.PlanId || revised.PlanRevision == p.PlanRevision || revised.SessionId != p.SessionId || revised.InitialState.EntryId != current || revised.InitialState.PositionSeconds != float64(b.PositionMs)/1000 || revised.InitialState.Shuffle != shuffle {
				t.Fatalf("revision=%+v", revised)
			}
			ids := entryIDs(es)
			want := []string{order[0], order[4], current, ids[3], order[2], ids[5]}
			if !slices.Equal(ids, want) || slices.Contains(order, ids[3]) || slices.Contains(order, ids[5]) || es[3].TrackId != "track_1" || es[5].TrackId != "track_2" {
				t.Fatalf("entries=%+v want=%v", es, want)
			}
			for _, e := range es {
				if slices.Contains(order, e.EntryId) && e.DownloadRequirement != "cached" {
					t.Fatal("acknowledged asset not cached")
				}
			}
			if revised.TransferState.State != "verified" {
				t.Fatalf("cached transfer=%+v", revised.TransferState)
			}
			// The edited play order becomes the base for both modes, including later toggles.
			ts := must(f.service.transitions(f.ctx, revised.PlanId))
			for _, tr := range ts {
				if tr.Action == "toggleShuffle" {
					for _, target := range ts {
						if target.StateId == tr.NextStateId && target.EntryId != tr.EntryId {
							t.Fatal("shuffle changed current entry")
						}
					}
				}
			}
			f.activate(revised)
			if must(f.service.PlanRecord(f.ctx, p.PlanId)).State != "retired" {
				t.Fatal("old plan not retired")
			}
		})
	}
}
func TestRevisionAtomicityAndPreconditions(t *testing.T) {
	f := setup(t, 4)
	p := must(f.plan("iPhone"))
	before := must(f.service.manifest(f.ctx, p.PlanId))
	for _, edits := range []string{`[{"kind":"remove","entryId":"entry_0"}]`, `[{"kind":"remove","entryId":"entry_1"},{"kind":"move","entryId":"missing","beforeEntryId":null}]`} {
		_, e := revise(f, p, revisionBody(p, "entry_0", edits))
		assertCode(t, e, "invalid_request")
		if !reflect.DeepEqual(before, must(f.service.manifest(f.ctx, p.PlanId))) {
			t.Fatal("partial edits")
		}
	}
	b := revisionBody(p, "entry_0", `[{"kind":"move","entryId":"entry_1","beforeEntryId":null}]`)
	callers := []application.Caller{f.call(), f.call()}
	errors := make(chan error, 2)
	var wg sync.WaitGroup
	for _, c := range callers {
		wg.Add(1)
		go func(c application.Caller) {
			defer wg.Done()
			_, e := f.service.ReviseOfflinePlaybackPlan(f.ctx, c, api.ReviseOfflinePlaybackPlanRequest{Path: api.ReviseOfflinePlaybackPlanPath{Id: p.PlanId}, Body: b})
			errors <- e
		}(c)
	}
	wg.Wait()
	close(errors)
	successes := 0
	for e := range errors {
		if e == nil {
			successes++
		} else {
			assertCode(t, e, "precondition_failed")
		}
	}
	if successes != 1 {
		t.Fatalf("successes=%d", successes)
	}
	for _, state := range []string{"expired", "retired"} {
		t.Run(state, func(t *testing.T) {
			f := setup(t, 3)
			p := must(f.plan("iPhone"))
			if state == "expired" {
				f.now = p.ValidUntil.Add(time.Second)
			} else {
				r := must(f.service.PlanRecord(f.ctx, p.PlanId))
				r.State = "retired"
				f.put(storage.OfflinePlanRecords, p.PlanId, r)
			}
			_, e := revise(f, p, revisionBody(p, "entry_0", `[]`))
			assertCode(t, e, "precondition_failed")
		})
	}
}
func TestRevisionDownloadsCollectionAndReplay(t *testing.T) {
	f := setup(t, 2)
	p := must(f.plan("iPhone"))
	f.activate(p)
	f.put(storage.Albums, "album", api.Album{Id: "album", Revision: "1", TrackOrder: []string{"track_2", "track_3"}})
	for _, id := range []string{"track_2", "track_3"} {
		f.put(storage.Tracks, id, api.Track{Id: id})
	}
	b := revisionBody(p, "entry_0", `[{"kind":"append","source":{"kind":"album","id":"album","revision":"1"}}]`)
	c := f.call()
	req := api.ReviseOfflinePlaybackPlanRequest{Path: api.ReviseOfflinePlaybackPlanPath{Id: p.PlanId}, Body: b}
	newPlan := must(f.service.ReviseOfflinePlaybackPlan(f.ctx, c, req))
	again := must(f.service.ReviseOfflinePlaybackPlan(f.ctx, c, req))
	if !reflect.DeepEqual(newPlan, again) {
		t.Fatal("request replay")
	}
	if len(newPlan.TransferState.MissingAssetIds) != 2 {
		t.Fatalf("downloads=%+v", newPlan.TransferState)
	}
	_, e := f.service.ActivateOfflinePlaybackPlan(f.ctx, f.call(), api.ActivateOfflinePlaybackPlanRequest{Path: api.ActivateOfflinePlaybackPlanPath{Id: newPlan.PlanId}, Body: api.OfflinePlanActivate{ExpectedRevision: newPlan.PlanRevision, TargetDeviceId: newPlan.TargetDeviceId}})
	assertCode(t, e, "precondition_failed")
	f.activate(newPlan)
}
func TestPreviousRestartAndEntryIDs(t *testing.T) {
	f := setup(t, 4)
	p := must(f.plan("iPhone"))
	es := must(f.service.manifest(f.ctx, p.PlanId))
	ts := must(f.service.transitions(f.ctx, p.PlanId))
	if p.PreviousRestartThresholdMs != 3000 || p.InitialState.EntryId == "" {
		t.Fatal("missing plan policy")
	}
	orders := ordersFor(p.PlanId, es, &p.InitialState.EntryId)
	for _, tr := range ts {
		i, sh, repeat, e := parseStateID(tr.StateId)
		if e != nil {
			t.Fatal(e)
		}
		mode := 0
		if sh {
			mode = 1
		}
		if tr.EntryId != orders[mode][i] {
			t.Fatal("source entry mismatch")
		}
		if tr.Action != "previous" {
			continue
		}
		for _, position := range []int{2999, 3000, 3001} {
			action := "previous"
			if position > p.PreviousRestartThresholdMs {
				action = "restart"
			}
			next, effect, e := Step(p, es, ts, tr.StateId, action, "")
			if e != nil || effect != "play" {
				t.Fatal(next, effect, e)
			}
			ni, _, _, _ := parseStateID(next)
			want := i
			if position <= p.PreviousRestartThresholdMs && (i > 0 || repeat != "off") {
				want = (i + len(es) - 1) % len(es)
			}
			if ni != want {
				t.Fatalf("%s position=%d next=%d want=%d", tr.StateId, position, ni, want)
			}
		}
	}
}

func TestRevisionReconcileAndPendingChain(t *testing.T) {
	f := setup(t, 5)
	p := must(f.plan("iPhone"))
	f.activate(p)
	revised := must(revise(f, p, revisionBody(p, "entry_0", `[]`)))
	oldBatch := f.batch(p, 1, 1, false)
	must(f.report(f.receiver("dev_phone"), oldBatch))
	newBatch := f.batch(revised, 2, 2, false)
	newBatch.ReconcileId = "new-reconcile"
	must(f.report(f.receiver("dev_phone"), newBatch))
	// Another revision is legal before the first revised plan has been activated.
	latest := must(revise(f, revised, revisionBody(revised, "entry_0", `[{"kind":"remove","entryId":"entry_4"}]`)))
	f.activate(latest)
	for _, old := range []api.OfflinePlaybackPlan{p, revised} {
		if must(f.service.PlanRecord(f.ctx, old.PlanId)).State != "retired" {
			t.Fatal("ancestor not retired")
		}
	}
	stale := f.batch(p, 3, 3, false)
	_, err := f.report(f.receiver("dev_phone"), stale)
	assertCode(t, err, "precondition_failed")
	batch := f.batch(latest, 3, 3, false)
	batch.ReconcileId = "latest-reconcile"
	must(f.report(f.receiver("dev_phone"), batch))
	// Revision after an earlier activation remains legal and adopts edited entries.
	newest := must(revise(f, latest, revisionBody(latest, "entry_0", `[{"kind":"append","source":{"kind":"inlineTrackIds","trackIds":["track_3"]}}]`)))
	f.activate(newest)
	es := must(f.service.manifest(f.ctx, newest.PlanId))
	last := es[len(es)-1]
	final := f.batch(newest, 4, 4, true)
	final.ReconcileId = "final-reconcile"
	final.FinalState.EntryId = last.EntryId
	final.FinalState.StateId = stateID(len(es)-1, newest.InitialState.Shuffle, string(newest.InitialState.Repeat))
	result := must(f.report(f.receiver("dev_phone"), final))
	if result.Phase != "completed" {
		t.Fatal(result)
	}
	snapshot := must(f.core.OfflineSnapshot(f.ctx, "session"))
	if snapshot.Runtime.CurrentEntryId == nil || *snapshot.Runtime.CurrentEntryId != last.EntryId {
		t.Fatal("edited queue not adopted")
	}
}

func TestPlanExecutionUsesOpaqueStateIDs(t *testing.T) {
	f := setup(t, 4)
	p := must(f.plan("iPhone"))
	es := must(f.service.manifest(f.ctx, p.PlanId))
	ts := must(f.service.transitions(f.ctx, p.PlanId))
	names := map[string]string{}
	for _, tr := range ts {
		if _, ok := names[tr.StateId]; !ok {
			names[tr.StateId] = f.service.id("opaque")
		}
	}
	initial := p.InitialState.StateId
	p.InitialState.StateId = names[initial]
	for i := range ts {
		ts[i].StateId = names[ts[i].StateId]
		ts[i].NextStateId = names[ts[i].NextStateId]
	}
	for _, action := range []string{"select", "toggleShuffle", "next", "previous", "restart"} {
		next, _, err := Step(p, es, ts, p.InitialState.StateId, action, es[2].EntryId)
		if err != nil || next == "" {
			t.Fatalf("opaque state execution %s: %s %v", action, next, err)
		}
	}
}

func TestRevisionPreservesDeviceModes(t *testing.T) {
	f := setup(t, 5)
	p := must(f.plan("iPhone"))
	es := must(f.service.manifest(f.ctx, p.PlanId))
	ts := must(f.service.transitions(f.ctx, p.PlanId))
	order := ordersFor(p.PlanId, es, &p.InitialState.EntryId)[1]
	current := order[1]
	var state string
	for _, tr := range ts {
		if tr.EntryId == current && tr.Shuffle && tr.Repeat == "all" {
			state = tr.StateId
			break
		}
	}
	b := revisionBody(p, current, `[]`)
	b.CurrentStateId = &state
	revised := must(revise(f, p, b))
	if !revised.InitialState.Shuffle || revised.InitialState.Repeat != "all" || !slices.Equal(entryIDs(must(f.service.manifest(f.ctx, revised.PlanId))), order) {
		t.Fatalf("device modes not retained: %+v", revised.InitialState)
	}
}

func TestRevisionReplayIgnoresObjectKeyOrder(t *testing.T) {
	f := setup(t, 3)
	p := must(f.plan("iPhone"))
	caller := f.call()
	first := revisionBody(p, "entry_0", `[{"kind":"append","source":{"kind":"inlineTrackIds","trackIds":["track_1"]}}]`)
	reordered := revisionBody(p, "entry_0", `[{"source":{"trackIds":["track_1"],"kind":"inlineTrackIds"},"kind":"append"}]`)
	request := api.ReviseOfflinePlaybackPlanRequest{Path: api.ReviseOfflinePlaybackPlanPath{Id: p.PlanId}, Body: first}
	expected := must(f.service.ReviseOfflinePlaybackPlan(f.ctx, caller, request))
	request.Body = reordered
	actual, err := f.service.ReviseOfflinePlaybackPlan(f.ctx, caller, request)
	if err != nil || !reflect.DeepEqual(expected, actual) {
		t.Fatalf("reordered replay: %v", err)
	}
}

func TestRevisionRetiredPlanReplaysDurableReports(t *testing.T) {
	f := setup(t, 5)
	p := must(f.plan("iPhone"))
	f.activate(p)
	batch := f.batch(p, 1, 1, false)
	expected := must(f.report(f.receiver("dev_phone"), batch))
	revised := must(revise(f, p, revisionBody(p, "entry_0", `[]`)))
	f.activate(revised)
	actual, err := f.report(f.receiver("dev_phone"), batch)
	if err != nil || !reflect.DeepEqual(expected, actual) {
		t.Fatalf("durable report replay: %v", err)
	}
	_, err = f.report(f.receiver("dev_phone"), f.batch(p, 2, 2, false))
	assertCode(t, err, "precondition_failed")
}
