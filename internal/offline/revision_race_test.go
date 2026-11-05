package offline

import (
	"context"
	"encoding/json"
	"reflect"
	"sync"
	"testing"
	"time"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/playback"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type finalCommitGate struct {
	repository.Repository
	before  bool
	reached chan struct{}
	release chan struct{}
}

func (g *finalCommitGate) Commit(ctx context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	finalising := false
	for _, e := range q.Entities {
		if e.Collection == storage.OfflineReconciles {
			var r api.ReconcileRecord
			if err := json.Unmarshal(e.Value, &r); err != nil {
				return repository.CommitResult{}, err
			}
			finalising = r.Phase == "finalising"
		}
	}
	pause := func() { close(g.reached); <-g.release }
	if finalising && g.before {
		pause()
	}
	result, err := g.Repository.Commit(ctx, q)
	if finalising && !g.before && err == nil {
		pause()
	}
	return result, err
}

func TestRevisionActivationRacesOldFinalReport(t *testing.T) {
	for _, before := range []bool{true, false} {
		t.Run(map[bool]string{true: "before_durable_report", false: "after_durable_report"}[before], func(t *testing.T) {
			f := setup(t, 5)
			p := must(f.plan("iPhone"))
			f.activate(p)
			revised := must(revise(f, p, revisionBody(p, "entry_0", `[]`)))
			gate := &finalCommitGate{Repository: f.repo, before: before, reached: make(chan struct{}), release: make(chan struct{})}
			f.core = playback.New(playback.Options{Repository: gate, Media: media{}, Clock: func() time.Time { return f.now }})
			f.service.options.Playback = f.core
			f.service.options.Repository = gate
			caller := f.receiver("dev_phone")
			batch := f.batch(p, 1, 1, true)
			type reply struct {
				result api.ReconcileResult
				err    error
			}
			done := make(chan reply, 1)
			go func() { result, err := f.report(caller, batch); done <- reply{result, err} }()
			select {
			case <-gate.reached:
			case <-time.After(5 * time.Second):
				t.Fatal("report did not reach commit gate")
			}
			f.activate(revised)
			close(gate.release)
			select {
			case reply := <-done:
				if before {
					assertCode(t, reply.err, "precondition_failed")
				} else if reply.err != nil || reply.result.Phase != "completed" || reply.result.PositionDisposition != "rejectedStaleAuthority" {
					t.Fatalf("old final reply=%+v error=%v", reply.result, reply.err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("report did not finish")
			}
			snapshot := must(f.core.OfflineSnapshot(f.ctx, "session"))
			session := snapshot.Session
			if snapshot.Runtime.PositionSeconds != revised.InitialState.PositionSeconds || snapshot.Runtime.CurrentEntryId == nil || *snapshot.Runtime.CurrentEntryId != revised.InitialState.EntryId {
				t.Fatal("old report changed revised position")
			}
			if session.OfflineExecution.PlanId != revised.PlanId || session.ExecutionMode != "offlineExecuting" || must(f.service.PlanRecord(f.ctx, revised.PlanId)).State != "active" {
				t.Fatal("old report changed revised execution")
			}
		})
	}
}

type revisionCommitBarrier struct {
	repository.Repository
	mu       sync.Mutex
	arrivals int
	ready    chan struct{}
}

func (b *revisionCommitBarrier) Commit(ctx context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	revision := false
	for _, e := range q.Entities {
		if e.Collection == storage.OfflinePlans {
			revision = true
		}
	}
	if revision {
		b.mu.Lock()
		b.arrivals++
		if b.arrivals == 2 {
			close(b.ready)
		}
		b.mu.Unlock()
		select {
		case <-b.ready:
		case <-ctx.Done():
			return repository.CommitResult{}, ctx.Err()
		}
	}
	return b.Repository.Commit(ctx, q)
}
func TestRevisionConcurrentServices(t *testing.T) {
	for _, replay := range []bool{false, true} {
		t.Run(map[bool]string{false: "competing_requests", true: "same_request"}[replay], func(t *testing.T) {
			f := setup(t, 3)
			p := must(f.plan("iPhone"))
			barrier := &revisionCommitBarrier{Repository: f.repo, ready: make(chan struct{})}
			options := f.service.options
			options.Repository = barrier
			options.IDs = nil
			services := []*Service{New(options), New(options)}
			callers := []application.Caller{f.call(), f.call()}
			if replay {
				callers[1] = callers[0]
			}
			body := revisionBody(p, "entry_0", `[{"kind":"append","source":{"kind":"inlineTrackIds","trackIds":["track_1"]}}]`)
			ctx, cancel := context.WithTimeout(f.ctx, 5*time.Second)
			defer cancel()
			type reply struct {
				plan api.OfflinePlaybackPlan
				err  error
			}
			results := make(chan reply, 2)
			for i, service := range services {
				go func(s *Service, c application.Caller) {
					p, e := s.ReviseOfflinePlaybackPlan(ctx, c, api.ReviseOfflinePlaybackPlanRequest{Path: api.ReviseOfflinePlaybackPlanPath{Id: p.PlanId}, Body: body})
					results <- reply{p, e}
				}(service, callers[i])
			}
			successes := []api.OfflinePlaybackPlan{}
			for range services {
				r := <-results
				if r.err == nil {
					successes = append(successes, r.plan)
				} else {
					assertCode(t, r.err, "precondition_failed")
				}
			}
			if replay {
				if len(successes) != 2 || !reflect.DeepEqual(successes[0], successes[1]) {
					t.Fatalf("concurrent replay=%+v", successes)
				}
			} else if len(successes) != 1 {
				t.Fatalf("successes=%d", len(successes))
			}
		})
	}
}

func TestRevisionSupersededPendingPlanCannotActivate(t *testing.T) {
	f := setup(t, 3)
	base := must(f.plan("iPhone"))
	f.activate(base)
	pending := must(revise(f, base, revisionBody(base, "entry_0", `[]`)))
	latest := must(revise(f, pending, revisionBody(pending, "entry_0", `[]`)))
	_, err := f.service.ActivateOfflinePlaybackPlan(f.ctx, f.call(), api.ActivateOfflinePlaybackPlanRequest{Path: api.ActivateOfflinePlaybackPlanPath{Id: pending.PlanId}, Body: api.OfflinePlanActivate{ExpectedRevision: pending.PlanRevision, TargetDeviceId: pending.TargetDeviceId}})
	assertCode(t, err, "precondition_failed")
	f.activate(latest)
}

type revisionPrepareGate struct {
	repository.Repository
	reached, release chan struct{}
}

func (g *revisionPrepareGate) Commit(ctx context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	for _, e := range q.Entities {
		if e.Collection == storage.OfflinePlans {
			select {
			case <-g.release:
			default:
				close(g.reached)
				<-g.release
			}
			break
		}
	}
	return g.Repository.Commit(ctx, q)
}
func TestRevisionBaseActivatesBeforeRevisionCommit(t *testing.T) {
	f := setup(t, 3)
	base := must(f.plan("iPhone"))
	f.activate(base)
	pending := must(revise(f, base, revisionBody(base, "entry_0", `[]`)))
	gate := &revisionPrepareGate{Repository: f.repo, reached: make(chan struct{}), release: make(chan struct{})}
	options := f.service.options
	options.Repository = gate
	options.IDs = nil
	service := New(options)
	caller := f.call()
	body := revisionBody(pending, "entry_0", `[]`)
	type reply struct {
		plan api.OfflinePlaybackPlan
		err  error
	}
	done := make(chan reply, 1)
	go func() {
		p, e := service.ReviseOfflinePlaybackPlan(f.ctx, caller, api.ReviseOfflinePlaybackPlanRequest{Path: api.ReviseOfflinePlaybackPlanPath{Id: pending.PlanId}, Body: body})
		done <- reply{p, e}
	}()
	select {
	case <-gate.reached:
	case <-time.After(5 * time.Second):
		t.Fatal("revision did not reach commit gate")
	}
	f.activate(pending)
	close(gate.release)
	result := <-done
	if result.err != nil {
		t.Fatal(result.err)
	}
	if result.plan.QueueRevision != must(f.core.OfflineSnapshot(f.ctx, "session")).Session.QueueRevision {
		t.Fatal("revision retained the queue revision from before activation")
	}
	f.activate(result.plan)
}
