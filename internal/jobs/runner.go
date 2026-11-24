package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type Runner interface {
	Run(context.Context, JobHandle) error
}

// JobHandle is issued only to a started runner. A zero handle has no authority.
// Each method persists its own atomic change; Finish never overrides cancellation.
type JobHandle struct {
	service *Service
	id      string
}

// Start uses a service-owned context, never the acceptance request context.
// A nil return from Run defaults to success; an error defaults to failure unless
// the runner has already called Finish or the job has been cancelled.
func (s *Service) Start(id string, runner Runner) error {
	if runner == nil {
		return apicore.InvalidRequest()
	}
	s.mu.Lock()
	_, err := s.updateLocked(context.Background(), id, func(j *apitypes.Job, _ *apitypes.JobDefinition, _ repository.Snapshot) ([]repository.EntityChange, error) {
		if j.Status != "queued" {
			return nil, apicore.PreconditionFailed()
		}
		j.Status = "running"
		return nil, nil
	})
	if err != nil {
		s.mu.Unlock()
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.active[id] = cancel
	s.workers.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.workers.Done()
		defer cancel()
		h := JobHandle{service: s, id: id}
		err := runJob(ctx, runner, h)
		var failure *apitypes.ApiError
		status := apitypes.JobStatus("succeeded")
		if err != nil {
			status = "failed"
			v := s.failureDTO(err)
			failure = &v
		}
		s.finishOrRecover(id, status, failure)
		s.mu.Lock()
		delete(s.active, id)
		s.mu.Unlock()
	}()
	return nil
}

// runJob converts a runner panic into an ordinary failure, so the job still
// reaches a terminal state through finishOrRecover and the panic cannot take
// down the process from an unrecovered worker goroutine.
func runJob(ctx context.Context, runner Runner, h JobHandle) (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("job runner panic: %v", v)
		}
	}()
	return runner.Run(ctx, h)
}

// failureDTO keeps the original error code of a runner failure. Details the ApiError
// contract rejects are dropped, and a failure the contract still rejects becomes internal_error,
// so the terminal write cannot fail on the payload alone.
func (s *Service) failureDTO(err error) apitypes.ApiError {
	var api *apicore.APIError
	if !errors.As(err, &api) {
		api = apicore.InternalError()
	}
	v := api.ErrorDTO()
	if s.validate("ApiError", v) == nil {
		return v
	}
	v.Details = nil
	if s.validate("ApiError", v) == nil {
		return v
	}
	return apicore.InternalError().ErrorDTO()
}

// finishOrRecover never drops a Finish error: it retries once, then writes a minimal
// failed state with internal_error so the job does not stay running and release its slot.
// A precondition failure means the job has already left running (for example cancelled), so it stops.
func (s *Service) finishOrRecover(id string, status apitypes.JobStatus, failure *apitypes.ApiError) {
	ctx := context.Background()
	h := JobHandle{service: s, id: id}
	err := h.Finish(ctx, status, failure)
	if err == nil || isPreconditionFailed(err) {
		return
	}
	operation := s.operationOf(id)
	slog.Error("job finish failed, retrying", "job_id", id, "operation", operation, "error", err)
	err = h.Finish(ctx, status, failure)
	if err == nil || isPreconditionFailed(err) {
		return
	}
	slog.Error("job finish failed again, writing internal failure", "job_id", id, "operation", operation, "error", err)
	internal := apicore.InternalError().ErrorDTO()
	if err = h.Finish(ctx, "failed", &internal); err != nil {
		slog.Error("job internal failure write failed", "job_id", id, "operation", operation, "error", err)
	}
}

func isPreconditionFailed(err error) bool {
	var api *apicore.APIError
	return errors.As(err, &api) && api.Code == "precondition_failed"
}

func (s *Service) operationOf(id string) string {
	snap, err := s.repo.Snapshot(context.Background())
	if err != nil {
		return "unknown"
	}
	defer snap.Close()
	_, d, err := load(snap, id)
	if err != nil {
		return "unknown"
	}
	return d.OperationId
}

func (h JobHandle) Input(ctx context.Context) (json.RawMessage, error) {
	if h.service == nil {
		return nil, apicore.PreconditionFailed()
	}
	snap, err := h.service.repo.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	defer snap.Close()
	_, d, err := load(snap, h.id)
	if err != nil {
		return nil, err
	}
	if d.Input == nil {
		return nil, nil
	}
	return json.Marshal(d.Input)
}
func (h JobHandle) mutate(ctx context.Context, fn mutation) (apitypes.Job, error) {
	if h.service == nil {
		return apitypes.Job{}, apicore.PreconditionFailed()
	}
	s := h.service
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.updateLocked(ctx, h.id, func(j *apitypes.Job, d *apitypes.JobDefinition, snap repository.Snapshot) ([]repository.EntityChange, error) {
		if j.Status != "running" {
			return nil, apicore.PreconditionFailed()
		}
		return fn(j, d, snap)
	})
}

func (h JobHandle) ReportProgress(ctx context.Context, revision string, payload apitypes.JobProgressPayload) error {
	if h.service == nil {
		return apicore.PreconditionFailed()
	}
	if err := h.service.validate("Revision", revision); err != nil {
		return err
	}
	if err := h.service.validate("JobProgressPayload", payload); err != nil {
		return err
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	var common struct {
		JobID string `json:"jobId"`
		apitypes.JobProgress
	}
	if err = json.Unmarshal(raw, &common); err != nil {
		return err
	}
	if common.JobID != h.id {
		return apicore.InvalidRequest()
	}
	j, err := h.mutate(ctx, func(j *apitypes.Job, d *apitypes.JobDefinition, _ repository.Snapshot) ([]repository.EntityChange, error) {
		previous, e := strconv.ParseUint(d.ProgressRevision, 10, 64)
		if e != nil {
			return nil, e
		}
		next, _ := strconv.ParseUint(revision, 10, 64)
		if next <= previous {
			return nil, apicore.PreconditionFailed()
		}
		j.Progress = common.JobProgress
		d.ProgressRevision = revision
		d.Progress = &payload
		return nil, nil
	})
	if err == nil {
		h.service.notify(j, "progress", &payload)
	}
	return err
}
func (h JobHandle) SetResult(ctx context.Context, result apitypes.JobResult) error {
	if h.service == nil {
		return apicore.PreconditionFailed()
	}
	if err := h.service.validate("JobResult", result); err != nil {
		return err
	}
	kind, err := result.Discriminator()
	if err != nil {
		return err
	}
	_, err = h.mutate(ctx, func(j *apitypes.Job, _ *apitypes.JobDefinition, _ repository.Snapshot) ([]repository.EntityChange, error) {
		if j.ResultKind == nil || *j.ResultKind != kind {
			return nil, apicore.InvalidRequest()
		}
		j.Result = &result
		return nil, nil
	})
	return err
}
func itemPageID(id string, page int) string { return fmt.Sprintf("%s/%020d", id, page) }
func readItems(snap repository.Snapshot, id string, d apitypes.JobDefinition) ([]apitypes.JobItem, error) {
	items := []apitypes.JobItem{}
	for i := 0; i < d.ItemPages; i++ {
		raw, ok := snap.Get(storage.JobItems, itemPageID(id, i))
		if !ok {
			if err := snap.Err(); err != nil {
				return nil, err
			}
			return nil, errors.New("missing job item page")
		}
		var page apitypes.JobItemPage
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, err
		}
		items = append(items, page.Items...)
	}
	return items, snap.Err()
}
func (h JobHandle) AppendItems(ctx context.Context, items []apitypes.JobItem) error {
	if h.service == nil {
		return apicore.PreconditionFailed()
	}
	if len(items) == 0 {
		return nil
	}
	for _, item := range items {
		if err := h.service.validate("JobItem", item); err != nil {
			return err
		}
	}
	_, err := h.mutate(ctx, func(j *apitypes.Job, d *apitypes.JobDefinition, snap repository.Snapshot) ([]repository.EntityChange, error) {
		existing, err := readItems(snap, h.id, *d)
		if err != nil {
			return nil, err
		}
		ids := map[string]bool{}
		for _, item := range existing {
			ids[item.ItemId] = true
		}
		for _, item := range items {
			if ids[item.ItemId] {
				return nil, apicore.PreconditionFailed()
			}
			ids[item.ItemId] = true
		}
		revision, err := increment(j.Revision)
		if err != nil {
			return nil, err
		}
		watermark, err := increment(snap.Revision())
		if err != nil {
			return nil, err
		}
		var changes []repository.EntityChange
		for offset := 0; offset < len(items); offset += 200 {
			end := offset + 200
			if end > len(items) {
				end = len(items)
			}
			page := apitypes.JobItemPage{Items: items[offset:end], Revision: revision, SnapshotCursor: itemPageID(h.id, d.ItemPages), EventWatermark: watermark}
			raw, e := json.Marshal(page)
			if e != nil {
				return nil, e
			}
			changes = append(changes, repository.EntityChange{Collection: storage.JobItems, ID: itemPageID(h.id, d.ItemPages), Value: raw})
			d.ItemPages++
		}
		j.ItemsPageRef = &apitypes.PageRef{Resource: "/jobs/" + h.id + "/items", Cursor: h.id, SnapshotRevision: revision}
		return changes, nil
	})
	return err
}
func (h JobHandle) Finish(ctx context.Context, status apitypes.JobStatus, failure *apitypes.ApiError) error {
	if status != "succeeded" && status != "partiallySucceeded" && status != "failed" {
		return apicore.InvalidRequest()
	}
	if status == "failed" && failure == nil {
		return apicore.InvalidRequest()
	}
	if failure != nil && h.service != nil {
		if err := h.service.validate("ApiError", failure); err != nil {
			return err
		}
	}
	j, err := h.mutate(ctx, func(j *apitypes.Job, _ *apitypes.JobDefinition, _ repository.Snapshot) ([]repository.EntityChange, error) {
		j.Status = status
		j.Error = failure
		return nil, nil
	})
	if err == nil {
		h.service.notify(j, "invalidation", nil)
	}
	return err
}
