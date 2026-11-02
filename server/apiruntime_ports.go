package server

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/google/uuid"
	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/events"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/nativebridge"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type runtimeJobs struct{ service *jobs.Service }

func (s runtimeJobs) GetJob(ctx context.Context, c application.Caller, q apitypes.GetJobRequest) (apitypes.Job, error) {
	return s.service.Get(ctx, c.Principal, q.Path.Id)
}
func (s runtimeJobs) CancelJob(ctx context.Context, c application.Caller, q apitypes.CancelJobRequest) (apitypes.Job, error) {
	return s.service.CancelAtRevision(ctx, c.Principal, q.Path.Id, q.Body.ExpectedRevision)
}
func (s runtimeJobs) ListJobs(ctx context.Context, c application.Caller, q apitypes.ListJobsRequest) (apitypes.JobPage, error) {
	var query apitypes.JobQuery
	if q.Query != nil {
		query = apitypes.JobQuery(*q.Query)
	}
	return s.service.List(ctx, c.Principal, query)
}
func (s runtimeJobs) ListJobItems(ctx context.Context, c application.Caller, q apitypes.ListJobItemsRequest) (apitypes.JobItemPage, error) {
	var query apitypes.JobItemQuery
	if q.Query != nil {
		query = apitypes.JobItemQuery(*q.Query)
	}
	return s.service.ListJobItems(ctx, c.Principal, q.Path.Id, query)
}

type runtimeDevice struct{ repo repository.Repository }

func (s *runtimeDevice) OperationAvailability(id string) (bool, string) {
	if id == "getIdentity" {
		return true, ""
	}
	return false, "missingService"
}
func (s *runtimeDevice) DiscoverDevices(context.Context, application.Caller, apitypes.DiscoverDevicesRequest) (apitypes.Job, error) {
	return apitypes.Job{}, &application.UnavailableError{Reason: "missingService"}
}
func (s *runtimeDevice) PairPeer(context.Context, application.Caller, apitypes.PairPeerRequest) (apitypes.Job, error) {
	return apitypes.Job{}, &application.UnavailableError{Reason: "missingService"}
}
func (s *runtimeDevice) GetIdentity(ctx context.Context, _ application.Caller, _ apitypes.GetIdentityRequest) (apitypes.Identity, error) {
	runtimeMutationMu.Lock()
	defer runtimeMutationMu.Unlock()
	snap, err := s.repo.Snapshot(ctx)
	if err != nil {
		return apitypes.Identity{}, err
	}
	raw, exists := snap.Get(storage.LocalIdentity, storage.SingletonID)
	revision := snap.Revision()
	readErr := snap.Err()
	snap.Close()
	if readErr != nil {
		return apitypes.Identity{}, readErr
	}
	var identity apitypes.LocalIdentity
	if exists {
		err = json.Unmarshal(raw, &identity)
	} else {
		identity.DeviceId = "dev_" + uuid.NewString()
		raw, err = json.Marshal(identity)
		if err == nil {
			_, err = s.repo.Commit(ctx, repository.CommitRequest{ExpectedRevision: revision, Entities: []repository.EntityChange{{Collection: storage.LocalIdentity, ID: storage.SingletonID, Value: raw}}})
		}
	}
	if err != nil {
		return apitypes.Identity{}, err
	}
	name, err := os.Hostname()
	if err != nil {
		return apitypes.Identity{}, err
	}
	return apitypes.Identity{ApiMajor: 1, ContractVersion: "1.0.0", DeviceId: identity.DeviceId, DisplayName: name, Roles: []apitypes.IdentityRoles{"host"}}, nil
}

type runtimeEvents struct{ broker *events.Broker }

func (s runtimeEvents) ReadEventBatch(ctx context.Context, c application.Caller, q apitypes.ReadEventBatchRequest) (apitypes.EventBatch, error) {
	req := events.SubscribeRequest{Principal: c.Principal, Topics: q.Query.Topics}
	if q.Query.Cursor != nil {
		req.After = *q.Query.Cursor
	}
	if q.Query.EngineInstanceId != nil {
		req.EngineInstanceID = *q.Query.EngineInstanceId
	}
	sub, err := s.broker.Subscribe(ctx, req)
	if err != nil {
		return apitypes.EventBatch{}, err
	}
	defer sub.Close()
	cursor := sub.Cursor()
	out := apitypes.EventBatch{Items: []apitypes.EventEnvelope{}, SnapshotCursor: cursor, EventWatermark: cursorSequence(cursor)}
	limit := 100
	if q.Query.Limit != nil {
		limit = *q.Query.Limit
	}
	// Next is a blocking stream API. A cancelled probe would suppress queued
	// frames, so use the subscription's finite queue with a short idle deadline.
	for len(out.Items) < limit {
		probe, cancel := context.WithTimeout(ctx, eventBatchIdleTimeout)
		frame, e := sub.Next(probe)
		cancel()
		if e != nil {
			if ctx.Err() != nil {
				return out, ctx.Err()
			}
			if e == context.DeadlineExceeded {
				break
			}
			return out, e
		}
		if frame.Error != nil {
			return out, frame.Error
		}
		out.Items = append(out.Items, *frame.Envelope)
		out.EventWatermark = frame.Envelope.Sequence
	}
	next := sub.Cursor()
	out.EventWatermark = cursorSequence(next)
	out.NextCursor = &next
	return out, nil
}

// The broker authenticates a cursor before this reads its public watermark.
func cursorSequence(cursor string) string {
	raw, err := decodeCursorPayload(strings.SplitN(cursor, ".", 2)[0])
	if err != nil {
		return "0"
	}
	var v struct {
		Sequence string `json:"sequence"`
	}
	if json.Unmarshal(raw, &v) != nil {
		return "0"
	}
	if _, err = strconv.ParseUint(v.Sequence, 10, 64); err != nil {
		return "0"
	}
	return v.Sequence
}

type runtimeEventSource struct{ runtime *APIRuntime }

func (s runtimeEventSource) Subscribe(ctx context.Context, q events.SubscribeRequest) (nativebridge.Subscription, error) {
	r := s.runtime
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, repository.ErrClosed
	}
	r.streams.Add(1)
	r.mu.Unlock()
	lifetime, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(r.ctx, cancel)
	sub, err := r.Broker.Subscribe(lifetime, q)
	if err != nil {
		stop()
		cancel()
		r.streams.Done()
		return nil, err
	}
	return &runtimeSubscription{Subscription: sub, cancel: cancel, stop: stop, finished: r.streams.Done}, nil
}

type runtimeSubscription struct {
	*events.Subscription
	cancel   context.CancelFunc
	stop     func() bool
	finished func()
	once     sync.Once
}

func (s *runtimeSubscription) Close() {
	s.once.Do(func() { s.Subscription.Close(); s.stop(); s.cancel(); s.finished() })
}
