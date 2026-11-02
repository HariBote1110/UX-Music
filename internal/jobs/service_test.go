package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type runnerFunc func(context.Context, JobHandle) error

func (f runnerFunc) Run(ctx context.Context, h JobHandle) error { return f(ctx, h) }

type notices struct {
	mu     sync.Mutex
	values []Notification
}

func (n *notices) Notify(v Notification) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.values = append(n.values, v)
}

func fixture(t *testing.T) (*Service, repository.Repository, apicore.Principal) {
	t.Helper()
	r, err := repository.Open(t.TempDir(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(r, &notices{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close(); r.Close() })
	return s, r, apicore.DevicePrincipal("dev_owner", apicore.ScopeSet{"library.write": {}})
}
func accept(t *testing.T, s *Service, p apicore.Principal, kind string) apitypes.Job {
	t.Helper()
	j, err := s.Accept(context.Background(), AcceptRequest{OperationID: "updateTrackMetadata", Owner: p, Scopes: []string{"library.write"}, Input: json.RawMessage(`{"writeTags":true}`), ResultKind: kind})
	if err != nil {
		t.Fatal(err)
	}
	return j
}
func contract(t *testing.T, name string, v any) {
	t.Helper()
	spec, err := openapi3.NewLoader().LoadFromData(registry.Spec)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var value any
	if err = json.Unmarshal(b, &value); err != nil {
		t.Fatal(err)
	}
	if err = spec.Components.Schemas[name].Value.VisitJSON(value); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}
func waitStatus(t *testing.T, s *Service, p apicore.Principal, id string, status apitypes.JobStatus) apitypes.Job {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		j, err := s.Get(context.Background(), p, id)
		if err != nil {
			t.Fatal(err)
		}
		if j.Status == status {
			return j
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("job did not reach %s", status)
	return apitypes.Job{}
}
func checkCode(t *testing.T, err error, code string) {
	t.Helper()
	var api *apicore.APIError
	if !errors.As(err, &api) || api.Code != code {
		t.Fatalf("want %s, got %v", code, err)
	}
}

func TestJobLifecycle(t *testing.T) {
	for _, status := range []apitypes.JobStatus{"succeeded", "partiallySucceeded", "failed"} {
		t.Run(string(status), func(t *testing.T) {
			s, r, p := fixture(t)
			j := accept(t, s, p, "metadataUpdateResult")
			contract(t, "Job", j)
			done := make(chan error, 1)
			err := s.Start(j.JobId, runnerFunc(func(ctx context.Context, h JobHandle) error {
				var progress apitypes.JobProgressPayload
				_ = progress.FromMetadataUpdateProgress(apitypes.MetadataUpdateProgress{JobId: j.JobId, CurrentItemId: "track1", ItemsDone: 1, Stage: "writing"})
				if err := h.ReportProgress(ctx, "1", progress); err != nil {
					done <- err
					return err
				}
				check := h.ReportProgress(ctx, "1", progress)
				if check == nil {
					done <- errors.New("duplicate progress revision accepted")
					return nil
				}
				if err := h.AppendItems(ctx, []apitypes.JobItem{{ItemId: "track1", Status: "succeeded"}}); err != nil {
					done <- err
					return err
				}
				var result apitypes.JobResult
				_ = result.FromMetadataUpdateResult(apitypes.MetadataUpdateResult{LibraryOnly: true, UpdatedTracksRef: pageRef(), FailedItemsRef: pageRef()})
				if err := h.SetResult(ctx, result); err != nil {
					done <- err
					return err
				}
				var failure *apitypes.ApiError
				if status != "succeeded" {
					v := apicore.InternalError().ErrorDTO()
					failure = &v
				}
				err := h.Finish(ctx, status, failure)
				done <- err
				return err
			}))
			if err != nil {
				t.Fatal(err)
			}
			if err = <-done; err != nil {
				t.Fatal(err)
			}
			j = waitStatus(t, s, p, j.JobId, status)
			contract(t, "Job", j)
			items, err := s.ListJobItems(context.Background(), p, j.JobId, apitypes.JobItemQuery{})
			if err != nil {
				t.Fatal(err)
			}
			contract(t, "JobItemPage", items)
			if len(items.Items) != 1 {
				t.Fatal(items)
			}
			page, err := s.List(context.Background(), p, apitypes.JobQuery{})
			if err != nil {
				t.Fatal(err)
			}
			contract(t, "JobPage", page)
			snap, _ := r.Snapshot(context.Background())
			record, ok := snap.Job(j.JobId)
			snap.Close()
			if !ok {
				t.Fatal("missing durable job")
			}
			var stored apitypes.Job
			if err = json.Unmarshal(record.Value, &stored); err != nil {
				t.Fatal(err)
			}
			contract(t, "Job", stored)
			_, err = s.Cancel(context.Background(), p, j.JobId)
			checkCode(t, err, "precondition_failed")
		})
	}
}
func pageRef() apitypes.PageRef {
	return apitypes.PageRef{Resource: "/jobs/items", Cursor: "page", SnapshotRevision: "1"}
}

func TestJobCancellation(t *testing.T) {
	t.Run("single_commit", testCancellationSingleCommit)
	t.Run("concurrent_progress", testCancellationConcurrentProgress)
	t.Run("bounded_conflicts", testCancellationBoundedConflicts)
	t.Run("failed_commit_keeps_runner", testCancellationFailedCommit)
	t.Run("expected_revision", testCancellationExpectedRevision)

	s, r, p := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	j, err := s.Accept(ctx, AcceptRequest{OperationID: "updateTrackMetadata", Owner: p, Scopes: []string{"library.write"}, ResultKind: "metadataUpdateResult"})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	started := make(chan context.Context, 1)
	release := make(chan struct{})
	finished := make(chan error, 1)
	if err = s.Start(j.JobId, runnerFunc(func(ctx context.Context, h JobHandle) error {
		started <- ctx
		<-release
		finished <- h.Finish(context.Background(), "succeeded", nil)
		return nil
	})); err != nil {
		t.Fatal(err)
	}
	runnerContext := <-started
	if runnerContext.Err() != nil {
		t.Fatal("acceptance request cancelled runner")
	}
	other := apicore.DevicePrincipal("dev_other", p.Scopes)
	_, err = s.Get(context.Background(), other, j.JobId)
	checkCode(t, err, "not_found")
	_, err = s.Cancel(context.Background(), other, j.JobId)
	checkCode(t, err, "not_found")
	_, err = s.ListJobItems(context.Background(), other, j.JobId, apitypes.JobItemQuery{})
	checkCode(t, err, "not_found")
	page, err := s.List(context.Background(), other, apitypes.JobQuery{})
	if err != nil || len(page.Items) != 0 {
		t.Fatal(page, err)
	}
	stripped := apicore.DevicePrincipal(p.DeviceID, apicore.ScopeSet{})
	_, err = s.Get(context.Background(), stripped, j.JobId)
	checkCode(t, err, "not_found")
	var mu sync.Mutex
	var states []apitypes.JobStatus
	unsubscribe := r.Subscribe(func(repository.CommitResult) {
		snap, e := r.Snapshot(context.Background())
		if e != nil {
			return
		}
		defer snap.Close()
		record, ok := snap.Job(j.JobId)
		if ok {
			var value apitypes.Job
			_ = json.Unmarshal(record.Value, &value)
			mu.Lock()
			states = append(states, value.Status)
			mu.Unlock()
		}
	})
	defer unsubscribe()
	got, err := s.Cancel(context.Background(), p, j.JobId)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "cancelled" || got.CancelOutcome == nil || *got.CancelOutcome != "cancelled" {
		t.Fatal(got)
	}
	contract(t, "Job", got)
	if runnerContext.Err() == nil {
		t.Fatal("runner was not cancelled")
	}
	close(release)
	checkCode(t, <-finished, "precondition_failed")
	waitStatus(t, s, p, j.JobId, "cancelled")
	mu.Lock()
	defer mu.Unlock()
	if len(states) != 1 || states[0] != "cancelled" {
		t.Fatal(states)
	}
}

func TestTypedResults(t *testing.T) {
	s, r, p := fixture(t)
	for _, kind := range []string{"discRipResult", "metadataUpdateResult"} {
		j := accept(t, s, p, kind)
		done := make(chan error, 1)
		if err := s.Start(j.JobId, runnerFunc(func(ctx context.Context, h JobHandle) error {
			var result apitypes.JobResult
			if kind == "discRipResult" {
				warning := "Artwork unavailable"
				_ = result.FromDiscRipResult(apitypes.DiscRipResult{ArtworkWarning: &warning, AddedTrackIdsRef: pageRef(), FailedItemsRef: pageRef()})
			} else {
				_ = result.FromMetadataUpdateResult(apitypes.MetadataUpdateResult{LibraryOnly: true, UpdatedTracksRef: pageRef(), FailedItemsRef: pageRef()})
			}
			err := h.SetResult(ctx, result)
			if err == nil {
				err = h.Finish(ctx, "succeeded", nil)
			}
			done <- err
			return err
		})); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		reloaded, err := New(r, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := reloaded.Get(context.Background(), p, j.JobId)
		reloaded.Close()
		if err != nil {
			t.Fatal(err)
		}
		contract(t, "Job", got)
		if kind == "discRipResult" {
			v, err := got.Result.AsDiscRipResult()
			if err != nil || v.ArtworkWarning == nil || *v.ArtworkWarning != "Artwork unavailable" {
				t.Fatal(v, err)
			}
		} else {
			v, err := got.Result.AsMetadataUpdateResult()
			if err != nil || !v.LibraryOnly {
				t.Fatal(v, err)
			}
		}
	}
}

func TestJobRestart(t *testing.T) {
	dir := t.TempDir()
	r, err := repository.Open(dir, repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := apicore.DevicePrincipal("dev_owner", apicore.ScopeSet{"library.write": {}})
	queued := accept(t, s, p, "metadataUpdateResult")
	running := accept(t, s, p, "metadataUpdateResult")
	cancelling := accept(t, s, p, "metadataUpdateResult")
	resumable := accept(t, s, p, "metadataUpdateResult")
	completed := accept(t, s, p, "metadataUpdateResult")
	cancelling.Status = "cancelling"
	resumable.ResumeCapability = "offset"
	completed.Status = "succeeded"
	snapshot, e := r.Snapshot(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	expected := snapshot.Revision()
	snapshot.Close()
	var records []repository.JobRecord
	for _, j := range []apitypes.Job{cancelling, resumable, completed} {
		raw, e := json.Marshal(j)
		if e != nil {
			t.Fatal(e)
		}
		records = append(records, repository.JobRecord{ID: j.JobId, Value: raw})
	}
	if _, e = r.Commit(context.Background(), repository.CommitRequest{ExpectedRevision: expected, Jobs: records}); e != nil {
		t.Fatal(e)
	}
	started := make(chan struct{})
	if err = s.Start(running.JobId, runnerFunc(func(ctx context.Context, h JobHandle) error { close(started); <-ctx.Done(); return ctx.Err() })); err != nil {
		t.Fatal(err)
	}
	<-started
	s.Close()
	if err = r.Close(); err != nil {
		t.Fatal(err)
	}
	r, err = repository.Open(dir, repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	s, err = New(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	before, _ := r.Snapshot(context.Background())
	revision := before.Revision()
	before.Close()
	if err = s.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{queued.JobId, running.JobId, cancelling.JobId} {
		got := waitStatus(t, s, p, id, "interrupted")
		contract(t, "Job", got)
	}
	after, _ := r.Snapshot(context.Background())
	defer after.Close()
	previous, _ := strconv.ParseUint(revision, 10, 64)
	if after.Revision() != strconv.FormatUint(previous+1, 10) {
		t.Fatal("recovery must use exactly one commit")
	}
	waitStatus(t, s, p, resumable.JobId, "queued")
	waitStatus(t, s, p, completed.JobId, "succeeded")
	if err = s.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestJobLifecyclePages(t *testing.T) {
	s, r, p := fixture(t)
	j := accept(t, s, p, "metadataUpdateResult")
	done := make(chan error, 1)
	if err := s.Start(j.JobId, runnerFunc(func(ctx context.Context, h JobHandle) error {
		input, err := h.Input(ctx)
		if err != nil || string(input) != `{"writeTags":true}` {
			done <- errors.New("input was not preserved")
			return nil
		}
		items := make([]apitypes.JobItem, 205)
		for i := range items {
			items[i] = apitypes.JobItem{ItemId: strconv.Itoa(i), Status: "succeeded"}
		}
		err = h.AppendItems(ctx, items)
		if err == nil {
			err = h.Finish(ctx, "succeeded", nil)
		}
		done <- err
		return err
	})); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	got := waitStatus(t, s, p, j.JobId, "succeeded")
	ref := got.ItemsPageRef
	if ref == nil {
		t.Fatal("missing page reference")
	}
	first, err := s.ListJobItems(context.Background(), p, j.JobId, apitypes.JobItemQuery{Cursor: &ref.Cursor, SnapshotRevision: &ref.SnapshotRevision})
	if err != nil {
		t.Fatal(err)
	}
	contract(t, "JobItemPage", first)
	if len(first.Items) != 100 || first.NextCursor == nil {
		t.Fatal(first)
	}
	first.Items[0].ItemId = "modified"
	replay, err := s.ListJobItems(context.Background(), p, j.JobId, apitypes.JobItemQuery{Cursor: &first.SnapshotCursor, SnapshotRevision: &ref.SnapshotRevision})
	if err != nil || replay.Items[0].ItemId != "0" {
		t.Fatal(replay, err)
	}
	second, err := s.ListJobItems(context.Background(), p, j.JobId, apitypes.JobItemQuery{Cursor: first.NextCursor, SnapshotRevision: &ref.SnapshotRevision})
	if err != nil {
		t.Fatal(err)
	}
	third, err := s.ListJobItems(context.Background(), p, j.JobId, apitypes.JobItemQuery{Cursor: second.NextCursor, SnapshotRevision: &ref.SnapshotRevision})
	if err != nil || len(third.Items) != 5 || third.NextCursor != nil {
		t.Fatal(third, err)
	}
	snap, err := r.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	pages, _ := snap.List(storage.JobItems, repository.ListOptions{Limit: 200})
	if len(pages) != 2 {
		t.Fatal(len(pages))
	}
	for _, page := range pages {
		var value apitypes.JobItemPage
		if err = json.Unmarshal(page.Value, &value); err != nil {
			t.Fatal(err)
		}
		contract(t, "JobItemPage", value)
	}
	// Cursors are bound to the original principal, permissions and resource.
	other := apicore.DevicePrincipal("dev_other", p.Scopes)
	_, err = s.ListJobItems(context.Background(), other, j.JobId, apitypes.JobItemQuery{Cursor: first.NextCursor})
	checkCode(t, err, "not_found")
	one := 1
	accept(t, s, p, "metadataUpdateResult")
	listed, err := s.List(context.Background(), p, apitypes.JobQuery{Limit: &one})
	if err != nil || listed.NextCursor == nil {
		t.Fatal(listed, err)
	}
	_, err = s.List(context.Background(), other, apitypes.JobQuery{Limit: &one, Cursor: listed.NextCursor})
	checkCode(t, err, "invalid_request")
}

func TestJobLifecycleConcurrentAcceptance(t *testing.T) {
	s, r, p := fixture(t)
	second, err := New(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	var wg sync.WaitGroup
	failures := make(chan error, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			service := s
			if i%2 == 1 {
				service = second
			}
			_, err := service.Accept(context.Background(), AcceptRequest{OperationID: "updateTrackMetadata", Owner: p, ResultKind: "metadataUpdateResult"})
			failures <- err
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		if err != nil {
			t.Fatal(err)
		}
	}
	page, err := s.List(context.Background(), p, apitypes.JobQuery{})
	if err != nil || len(page.Items) != 12 {
		t.Fatal(page, err)
	}
	stripped := apicore.DevicePrincipal(p.DeviceID, apicore.ScopeSet{})
	hidden, err := s.List(context.Background(), stripped, apitypes.JobQuery{})
	if err != nil || len(hidden.Items) != 0 {
		t.Fatal(hidden, err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = s.Accept(cancelled, AcceptRequest{OperationID: "updateTrackMetadata", Owner: p})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestGeneratedJobDefinitionRoundTrip(t *testing.T) {
	s, repo, owner := fixture(t)
	job := accept(t, s, owner, "")
	snap, err := repo.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	raw, ok := snap.Get(storage.JobDefinitions, job.JobId)
	if !ok {
		t.Fatal("missing definition")
	}
	var d apitypes.JobDefinition
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	contract(t, "JobDefinition", d)
	if d.JobId != job.JobId || d.OperationId != string(job.OperationId) || d.OwnerDeviceId == nil || *d.OwnerDeviceId != owner.DeviceID || string(d.OwnerKind) != string(owner.Kind) {
		t.Fatalf("incomplete definition: %+v", d)
	}
	encoded, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var value any
	if err := json.Unmarshal(encoded, &value); err != nil {
		t.Fatal(err)
	}
	if value.(map[string]any)["input"].(map[string]any)["writeTags"] != true {
		t.Fatal("input lost")
	}
}

func TestGeneratedDefinitionPreservesInputNumbers(t *testing.T) {
	s, repo, owner := fixture(t)
	input := json.RawMessage(`{"sequence":9007199254740993}`)
	job, err := s.Accept(context.Background(), AcceptRequest{OperationID: "updateTrackMetadata", Owner: owner, Input: input})
	if err != nil {
		t.Fatal(err)
	}
	// Cancellation rewrites the generated definition after reading it from storage.
	if _, err := s.Cancel(context.Background(), owner, job.JobId); err != nil {
		t.Fatal(err)
	}
	h := JobHandle{service: s, id: job.JobId}
	got, err := h.Input(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(input) {
		t.Fatalf("input rounded: %s", got)
	}
	snap, err := repo.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	_, d, err := load(snap, job.JobId)
	if err != nil {
		t.Fatal(err)
	}
	contract(t, "JobDefinition", d)
}
