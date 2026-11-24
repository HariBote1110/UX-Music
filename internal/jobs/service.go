// Package jobs provides durable jobs independently of transport requests.
package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"sync"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/uuid"
	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// acceptConflictRetries bounds the optimistic-concurrency retries made with
// an internally observed revision. Without a bound, a peer committing
// between every snapshot and commit would spin in AcceptInCommit forever
// while holding s.mu, blocking Cancel, Close and Recover.
const acceptConflictRetries = 100

// AcceptRequest captures the original permissions and input before acknowledgement.
// Input must be a JSON value; adapters validate operation-specific input before Accept.
type AcceptRequest struct {
	OperationID string
	Owner       apicore.Principal
	Scopes      []string
	Input       json.RawMessage
	ResultKind  string
}

// CommitExtras joins caller-owned changes to durable job acceptance.
// ExpectedRevision is optional; when supplied, conflicts are returned unchanged
// so the caller can revalidate its input and receipt against a fresh snapshot.
// Receipt.Response is stored verbatim; callers define their own receipt format.
type CommitExtras struct {
	ExpectedRevision *string
	Entities         []repository.EntityChange
	ChangeLog        []repository.ChangeLogEntry
	Receipt          *repository.Receipt
}

// Notification contains a committed snapshot. Notifications may be delivered out
// of order across callers; consumers compare Job.Revision before coalescing.
type Notification struct {
	Job      apitypes.Job
	Lane     string
	Progress *apitypes.JobProgressPayload
}
type Notifier interface{ Notify(Notification) }

type Service struct {
	repo     repository.Repository
	notifier Notifier
	schemas  map[string]*openapi3.SchemaRef
	mu       sync.Mutex
	active   map[string]context.CancelFunc
	closed   bool
	workers  sync.WaitGroup
	pages    map[string]cachedPage
}

func New(repo repository.Repository, notifier Notifier) (*Service, error) {
	spec, err := openapi3.NewLoader().LoadFromData(registry.Spec)
	if err != nil {
		return nil, err
	}
	return &Service{repo: repo, notifier: notifier, schemas: spec.Components.Schemas, active: map[string]context.CancelFunc{}, pages: map[string]cachedPage{}}, nil
}

func (s *Service) validate(name string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	var v any
	if err = json.Unmarshal(raw, &v); err != nil {
		return err
	}
	if err = s.schemas[name].Value.VisitJSON(v); err != nil {
		return apicore.InvalidRequest()
	}
	return nil
}

func (s *Service) Accept(ctx context.Context, request AcceptRequest) (apitypes.Job, error) {
	return s.AcceptInCommit(ctx, request, CommitExtras{})
}

// AcceptInCommit persists the job and extras in one repository transaction.
// Start must only be called after acceptance succeeds.
func (s *Service) AcceptInCommit(ctx context.Context, request AcceptRequest, extras CommitExtras) (apitypes.Job, error) {
	if request.Owner.Kind != apicore.Local && (request.Owner.Kind != apicore.Device || request.Owner.DeviceID == "") {
		return apitypes.Job{}, apicore.InvalidRequest()
	}
	op, known := registry.Lookup(request.OperationID)
	if !known || op.CallClass != "job" {
		return apitypes.Job{}, apicore.InvalidRequest()
	}
	// Never let an adapter accidentally omit the operation's original scopes.
	grants := map[string]bool{}
	for _, scope := range request.Scopes {
		grants[scope] = true
	}
	for _, scope := range op.Scopes {
		grants[scope] = true
	}
	request.Scopes = nil
	for scope := range grants {
		request.Scopes = append(request.Scopes, scope)
	}
	// Map order is random; persist the grants in a deterministic order so
	// equivalent requests produce byte-identical definitions.
	slices.Sort(request.Scopes)
	if len(request.Input) > 0 && !json.Valid(request.Input) {
		return apitypes.Job{}, apicore.InvalidRequest()
	}
	for _, scope := range request.Scopes {
		if request.Owner.Kind != apicore.Local && (scope == "local" || scope == "devices.manage" || !request.Owner.Scopes.Has(scope)) {
			return apitypes.Job{}, apicore.PermissionDenied()
		}
	}
	owner := request.Owner.DeviceID
	if owner == "" {
		owner = "local"
	}
	job := apitypes.Job{JobId: uuid.NewString(), OperationId: apitypes.OperationId(request.OperationID), OwnerDeviceId: owner, Status: "queued", Revision: "1", Progress: apitypes.JobProgress{Stage: "queued"}, ResumeCapability: "none"}
	if request.ResultKind != "" {
		job.ResultKind = &request.ResultKind
	}
	d := apitypes.JobDefinition{JobId: job.JobId, OperationId: request.OperationID, OwnerDeviceId: &owner, OwnerKind: apitypes.JobDefinitionOwnerKind(request.Owner.Kind), Scopes: append([]string{}, request.Scopes...), Input: append(json.RawMessage(nil), request.Input...), ProgressRevision: "0"}
	if err := s.validate("Job", job); err != nil {
		return apitypes.Job{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return apitypes.Job{}, repository.ErrClosed
	}
	raw, err := json.Marshal(job)
	if err != nil {
		return apitypes.Job{}, err
	}
	meta, err := json.Marshal(d)
	if err != nil {
		return apitypes.Job{}, err
	}
	entities := append([]repository.EntityChange(nil), extras.Entities...)
	entities = append(entities, repository.EntityChange{Collection: storage.JobDefinitions, ID: job.JobId, Value: meta})
	commit := repository.CommitRequest{
		Jobs:      []repository.JobRecord{{ID: job.JobId, Value: raw}},
		Entities:  entities,
		ChangeLog: append(append([]repository.ChangeLogEntry(nil), extras.ChangeLog...), jobChanges(entities[len(extras.Entities):])...),
	}
	if extras.Receipt != nil {
		commit.Receipts = []repository.Receipt{*extras.Receipt}
	}
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return apitypes.Job{}, err
		}
		if extras.ExpectedRevision != nil {
			commit.ExpectedRevision = *extras.ExpectedRevision
		} else {
			snap, err := s.repo.Snapshot(ctx)
			if err != nil {
				return apitypes.Job{}, err
			}
			commit.ExpectedRevision = snap.Revision()
			err = snap.Err()
			snap.Close()
			if err != nil {
				return apitypes.Job{}, err
			}
		}
		_, err := s.repo.Commit(ctx, commit)
		if extras.ExpectedRevision == nil && errors.Is(err, repository.ErrRevisionConflict) && attempt < acceptConflictRetries {
			continue
		}
		return job, err
	}
}

func load(snap repository.Snapshot, id string) (apitypes.Job, apitypes.JobDefinition, error) {
	var job apitypes.Job
	var d apitypes.JobDefinition
	record, ok := snap.Job(id)
	meta, has := snap.Get(storage.JobDefinitions, id)
	if err := snap.Err(); err != nil {
		return job, d, err
	}
	if !ok || !has {
		return job, d, apicore.NotFound()
	}
	if err := json.Unmarshal(record.Value, &job); err != nil {
		return job, d, err
	}
	decoder := json.NewDecoder(bytes.NewReader(meta))
	decoder.UseNumber()
	err := decoder.Decode(&d)
	return job, d, err
}
func authorised(p apicore.Principal, j apitypes.Job, d apitypes.JobDefinition) bool {
	if p.Kind == apicore.Local {
		return true
	}
	if p.Kind != apicore.Device || string(d.OwnerKind) != string(p.Kind) || p.DeviceID != j.OwnerDeviceId {
		return false
	}
	for _, scope := range d.Scopes {
		if scope == "local" || scope == "devices.manage" || !p.Scopes.Has(scope) {
			return false
		}
	}
	return true
}
func (s *Service) Get(ctx context.Context, p apicore.Principal, id string) (apitypes.Job, error) {
	snap, err := s.repo.Snapshot(ctx)
	if err != nil {
		return apitypes.Job{}, err
	}
	defer snap.Close()
	j, d, err := load(snap, id)
	if err != nil {
		return j, err
	}
	if !authorised(p, j, d) {
		return apitypes.Job{}, apicore.NotFound()
	}
	return j, nil
}
func terminal(status apitypes.JobStatus) bool {
	return status != "queued" && status != "running" && status != "cancelling" && status != "waitingForOwner"
}
func increment(value string) (string, error) {
	n, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		return "", err
	}
	if n == ^uint64(0) {
		return "", apicore.PreconditionFailed()
	}
	return strconv.FormatUint(n+1, 10), nil
}

func advanceJob(j *apitypes.Job) error {
	revision, err := increment(j.Revision)
	if err != nil {
		return err
	}
	j.Revision = revision
	if j.ItemsPageRef != nil {
		j.ItemsPageRef.SnapshotRevision = revision
	}
	return nil
}

type mutation func(*apitypes.Job, *apitypes.JobDefinition, repository.Snapshot) ([]repository.EntityChange, error)

// updateLocked retries only optimistic conflicts. The mutation must have no side effects.
func (s *Service) updateLocked(ctx context.Context, id string, change mutation) (apitypes.Job, error) {
	return s.updateWithRetryLimitLocked(ctx, id, change, -1)
}

// A negative retry limit preserves the existing retry policy for runner writes.
func (s *Service) updateWithRetryLimitLocked(ctx context.Context, id string, change mutation, maxRetries int) (apitypes.Job, error) {
	if s.closed {
		return apitypes.Job{}, repository.ErrClosed
	}
	for attempt := 0; ; attempt++ {
		snap, err := s.repo.Snapshot(ctx)
		if err != nil {
			return apitypes.Job{}, err
		}
		revision := snap.Revision()
		j, d, err := load(snap, id)
		var entities []repository.EntityChange
		if err == nil {
			entities, err = change(&j, &d, snap)
		}
		if err == nil {
			err = snap.Err()
		}
		snap.Close()
		if err != nil {
			return apitypes.Job{}, err
		}
		err = advanceJob(&j)
		if err != nil {
			return apitypes.Job{}, err
		}
		if err = s.validate("Job", j); err != nil {
			return apitypes.Job{}, err
		}
		raw, _ := json.Marshal(j)
		meta, err := json.Marshal(d)
		if err != nil {
			return apitypes.Job{}, err
		}
		entities = append(entities, repository.EntityChange{Collection: storage.JobDefinitions, ID: id, Value: meta})
		_, err = s.repo.Commit(ctx, repository.CommitRequest{ExpectedRevision: revision, Jobs: []repository.JobRecord{{ID: id, Value: raw}}, Entities: entities, ChangeLog: jobChanges(entities)})
		if errors.Is(err, repository.ErrRevisionConflict) && (maxRetries < 0 || attempt < maxRetries) {
			continue
		}
		return j, err
	}
}
func (s *Service) notify(j apitypes.Job, lane string, p *apitypes.JobProgressPayload) {
	if s.notifier != nil {
		s.notifier.Notify(Notification{Job: j, Lane: lane, Progress: p})
	}
}

// Cancel persists the terminal state before signalling the runner. Only
// optimistic conflicts are retried, with a fresh snapshot, at most three times.
func (s *Service) Cancel(ctx context.Context, p apicore.Principal, id string) (apitypes.Job, error) {
	return s.cancel(ctx, p, id, "")
}

// CancelAtRevision checks the public job revision in the same snapshot as the
// cancellation. A retry must recheck this condition after concurrent progress.
func (s *Service) CancelAtRevision(ctx context.Context, p apicore.Principal, id, expectedRevision string) (apitypes.Job, error) {
	if err := s.validate("Revision", expectedRevision); err != nil {
		return apitypes.Job{}, err
	}
	return s.cancel(ctx, p, id, expectedRevision)
}
func (s *Service) cancel(ctx context.Context, p apicore.Principal, id, expectedRevision string) (apitypes.Job, error) {
	s.mu.Lock()
	j, err := s.updateWithRetryLimitLocked(ctx, id, func(j *apitypes.Job, d *apitypes.JobDefinition, _ repository.Snapshot) ([]repository.EntityChange, error) {
		if !authorised(p, *j, *d) {
			return nil, apicore.NotFound()
		}
		if expectedRevision != "" && j.Revision != expectedRevision {
			conflict := apicore.RevisionConflict()
			conflict.CurrentRevision = j.Revision
			return nil, conflict
		}
		if terminal(j.Status) {
			return nil, apicore.PreconditionFailed()
		}
		j.Status = "cancelled"
		outcome := apitypes.JobCancelOutcome("cancelled")
		j.CancelOutcome = &outcome
		return nil, nil
	}, 3)
	if err == nil {
		if cancel := s.active[id]; cancel != nil {
			cancel()
		}
	}
	s.mu.Unlock()
	if err == nil {
		s.notify(j, "invalidation", nil)
	}
	return j, err
}

// Recover runs before adapters start runners. Every non-resumable active job is
// interrupted in a single atomic commit, including jobs accepted before a crash.
func (s *Service) Recover(ctx context.Context) error {
	changed, err := s.recoverJobs(ctx)
	if err == nil {
		for _, j := range changed {
			s.notify(j, "invalidation", nil)
		}
	}
	return err
}

func (s *Service) recoverJobs(ctx context.Context) ([]apitypes.Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, repository.ErrClosed
	}
	if len(s.active) > 0 {
		return nil, apicore.PreconditionFailed()
	}
	for {
		snap, err := s.repo.Snapshot(ctx)
		if err != nil {
			return nil, err
		}
		revision := snap.Revision()
		var records []repository.JobRecord
		var definitions []repository.EntityChange
		var changed []apitypes.Job
		after := ""
		for {
			entries, next := snap.List(storage.JobDefinitions, repository.ListOptions{After: after, Limit: 200})
			for _, e := range entries {
				j, d, e := load(snap, e.ID)
				if e != nil {
					err = e
					break
				}
				if !terminal(j.Status) && j.ResumeCapability == "none" {
					j.Status = "interrupted"
					e = advanceJob(&j)
					if e != nil {
						err = e
						break
					}
					raw, e := json.Marshal(j)
					if e != nil {
						err = e
						break
					}
					meta, marshalErr := json.Marshal(d)
					if marshalErr != nil {
						err = marshalErr
						break
					}
					definitions = append(definitions, repository.EntityChange{Collection: storage.JobDefinitions, ID: j.JobId, Value: meta})
					records = append(records, repository.JobRecord{ID: j.JobId, Value: raw})
					changed = append(changed, j)
				}
			}
			if err != nil || next == "" {
				break
			}
			after = next
		}
		if err == nil {
			err = snap.Err()
		}
		snap.Close()
		if err != nil {
			return nil, err
		}
		if len(records) == 0 {
			return nil, nil
		}
		_, err = s.repo.Commit(ctx, repository.CommitRequest{ExpectedRevision: revision, Jobs: records, Entities: definitions, ChangeLog: jobChanges(definitions)})
		if errors.Is(err, repository.ErrRevisionConflict) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return changed, nil
	}
}

// Close stops runners without changing durable status, allowing Recover on restart.
// Runners must honour context cancellation to permit an orderly shutdown.
func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	for _, cancel := range s.active {
		cancel()
	}
	s.mu.Unlock()
	s.workers.Wait()
}

// jobChanges records the exact durable entity mutations in their commit order.
func jobChanges(entities []repository.EntityChange) []repository.ChangeLogEntry {
	var changes []repository.ChangeLogEntry
	for _, entity := range entities {
		if entity.Collection == storage.JobDefinitions || entity.Collection == storage.JobItems {
			changes = append(changes, repository.ChangeLogEntry{Collection: entity.Collection, ID: entity.ID, Value: entity.Value, Delete: entity.Delete})
		}
	}
	return changes
}
