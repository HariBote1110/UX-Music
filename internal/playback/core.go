// Package playback owns playback authority, queue transitions and engine fencing.
package playback

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type MediaResolver interface {
	Resolve(context.Context, application.Caller, api.TrackId, api.DeviceId, api.EngineProfile) (api.MediaResolution, error)
}
type DirectiveSink interface {
	Publish(context.Context, []api.PlaybackDirective) error
	Drop(context.Context, []api.DirectiveId) error
}
type Invalidation struct {
	Topic, Kind, ResourceID string
	Revision                api.Revision
	RequestID               string
	Payload                 api.EventPayload
	OccurredAt              time.Time
}
type InvalidationSink interface {
	Invalidate(context.Context, []Invalidation) error
}
type LoudnessSource interface {
	IntegratedLoudness(context.Context, api.TrackId) (float64, bool, error)
}
type CollectionResolver interface {
	ResolveCollection(context.Context, application.Caller, api.CollectionRef) ([]api.TrackId, error)
}
type Options struct {
	Repository          repository.Repository
	Clock               func() time.Time
	IDs                 func(string) string
	Media               MediaResolver
	Directives          DirectiveSink
	Events              InvalidationSink
	Loudness            LoudnessSource
	Collections         CollectionResolver
	HostDeviceID        api.DeviceId
	BootEpoch           api.BootId
	HostOutputAvailable func() bool
	// HostOutputSelect moves the host player to a physical output. An empty name
	// follows the system default. It runs after the engine claim succeeds.
	HostOutputSelect func(name string) error
	// PersistPreferredOutput stores the chosen host output (hostAudio or
	// hostDevice/<name>) as the platform preference after a successful selection.
	PersistPreferredOutput func(ctx context.Context, outputID string) error
}
type sessionMemory struct {
	mu         sync.Mutex
	pending    []api.PlaybackDirective
	acked      map[string]bool
	retryDrops []api.DirectiveId
}
type Core struct {
	options       Options
	lifecycleMu   sync.Mutex
	lifecycle     map[*lifecycleCallback]struct{}
	sessions      sync.Map
	topology      sync.RWMutex
	idsMu         sync.Mutex
	cursorKey     []byte
	recoverMu     sync.Mutex
	recovered     bool
	deliveryMu    sync.Mutex
	deliveryError error
	// hostOutputsMu serialises host output observations; hostOutputs is the
	// last state that was committed, valid only once hostOutputsSeen is set.
	hostOutputsMu   sync.Mutex
	hostOutputs     HostOutputState
	hostOutputsSeen bool
	// hostDeviceNames is the device list of the last committed observation. It
	// has its own lock so projections never wait on hostOutputsMu.
	hostDevicesMu   sync.RWMutex
	hostDeviceNames []string
}

func New(o Options) *Core {
	if o.Clock == nil {
		o.Clock = time.Now
	}
	if o.IDs == nil {
		o.IDs = func(prefix string) string {
			b := make([]byte, 16)
			if _, err := rand.Read(b); err != nil {
				panic(err)
			}
			return prefix + "_" + hex.EncodeToString(b)
		}
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		panic(err)
	}
	return &Core{options: o, cursorKey: key}
}
func (c *Core) id(prefix string) string {
	c.idsMu.Lock()
	defer c.idsMu.Unlock()
	return c.options.IDs(prefix)
}
func (c *Core) memory(id string) *sessionMemory {
	v, _ := c.sessions.LoadOrStore(id, &sessionMemory{pending: []api.PlaybackDirective{}, acked: map[string]bool{}})
	return v.(*sessionMemory)
}
func ptr[T any](v T) *T         { return &v }
func number(v string) uint64    { n, _ := strconv.ParseUint(v, 10, 64); return n }
func increment(v string) string { return strconv.FormatUint(number(v)+1, 10) }
func bytes(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
func read[T any](s repository.Snapshot, col, id string) (T, bool, error) {
	var v T
	b, ok := s.Get(col, id)
	if err := s.Err(); err != nil {
		return v, false, err
	}
	if !ok {
		return v, false, nil
	}
	err := json.Unmarshal(b, &v)
	return v, true, err
}
func all[T any](s repository.Snapshot, col string) ([]T, error) {
	vs := []T{}
	after := ""
	for {
		es, next := s.List(col, repository.ListOptions{After: after, Limit: 1000})
		for _, e := range es {
			var v T
			if err := json.Unmarshal(e.Value, &v); err != nil {
				return nil, err
			}
			vs = append(vs, v)
		}
		if next == "" {
			break
		}
		after = next
	}
	return vs, s.Err()
}
func scope(caller application.Caller, s string) error {
	if (caller.Principal.Kind != apicore.Local && caller.Principal.Kind != apicore.Device) || !caller.Principal.Scopes.Has(s) {
		return apicore.PermissionDenied()
	}
	return nil
}
func principalKey(caller application.Caller) string {
	return string(bytes([]string{string(caller.Principal.Kind), caller.Principal.DeviceID}))
}
func receiptKey(caller application.Caller, op, key string) string {
	if key == "" {
		key = caller.RequestID
	}
	return string(bytes([]string{principalKey(caller), op, key}))
}
func precondition(revision, reason string) *apicore.APIError {
	e := apicore.PreconditionFailed()
	e.CurrentRevision = revision
	e.Details = api.ConflictErrorDetails{Kind: "conflict", CurrentRevision: &revision, Reason: reason}
	return e
}
func missing() *apicore.APIError {
	e := apicore.CapabilityUnavailable()
	e.Details = api.CapabilityErrorDetails{Kind: "capability", Reason: "missingService"}
	return e
}
func maximum(actual, max int) *apicore.APIError {
	e := apicore.PayloadTooLarge()
	e.Details = api.LimitErrorDetails{Kind: "limit", Actual: actual, Maximum: max}
	return e
}

type transaction struct {
	anchorRuntimePosition float64
	hostAnchor            bool
	positionSampled       bool
	c                     *Core
	ctx                   context.Context
	caller                application.Caller
	snap                  repository.Snapshot
	request               repository.CommitRequest
	session               api.PlaybackSession
	runtime               api.PlaybackRuntimeRecord
	queue                 api.PlaybackQueueRecord
	pending               []api.PlaybackDirective
	acked                 map[string]bool
	published             []api.PlaybackDirective
	dropped               []api.DirectiveId
	queueChanged          bool
	topics                map[string]bool
	changed               bool
	others                map[string]*transaction
	previousRevision      string
	noPlayable            bool
	observationSeq        map[string]uint64
	decisionError         *apicore.APIError
	root                  *transaction
	reason                string
}

func (t *transaction) put(col, id string, v any) {
	b := bytes(v)
	t.request.Entities = append(t.request.Entities, repository.EntityChange{Collection: col, ID: id, Value: b})
	t.request.ChangeLog = append(t.request.ChangeLog, repository.ChangeLogEntry{Collection: col, ID: id, Value: b})
	t.changed = true
}
func (t *transaction) attachment(id string) (api.EngineAttachmentRecord, error) {
	root := t
	if t.root != nil {
		root = t.root
	}
	for i := len(root.request.Entities) - 1; i >= 0; i-- {
		e := root.request.Entities[i]
		if e.Collection == storage.EngineAttachments && e.ID == id {
			var a api.EngineAttachmentRecord
			err := json.Unmarshal(e.Value, &a)
			return a, err
		}
	}
	if root != t {
		for i := len(t.request.Entities) - 1; i >= 0; i-- {
			e := t.request.Entities[i]
			if e.Collection == storage.EngineAttachments && e.ID == id {
				var a api.EngineAttachmentRecord
				err := json.Unmarshal(e.Value, &a)
				return a, err
			}
		}
	}
	v, ok, err := read[api.EngineAttachmentRecord](t.snap, storage.EngineAttachments, id)
	if err != nil {
		return v, err
	}
	if !ok {
		return v, apicore.NotFound()
	}
	return v, nil
}

func (t *transaction) currentAttachment() (api.EngineAttachmentRecord, error) {
	if t.runtime.AttachmentId == nil {
		return api.EngineAttachmentRecord{}, precondition(t.session.Revision, "engine_required")
	}
	return t.attachment(*t.runtime.AttachmentId)
}
func (t *transaction) projectSession() error {
	if err := t.projectController(); err != nil {
		return err
	}
	t.session.PendingDirectiveCount = len(t.pending)
	v := append([]api.PlaybackDirective{}, t.pending[:min(200, len(t.pending))]...)
	t.session.PendingDirectives = &v
	t.session.PendingDirectivesPageRef = nil
	if len(t.pending) > 200 {
		ref := t.c.pageRef(t.caller, "directives/"+t.session.SessionId, t.session.Revision)
		t.session.PendingDirectivesPageRef = &ref
	}
	return nil
}
func mutate[T any](ctx context.Context, c *Core, caller application.Caller, op, key, id, expected string, terminal bool, fn func(*transaction) (T, error)) (T, error) {
	m := c.memory(id)
	m.mu.Lock()
	defer m.mu.Unlock()
	return mutateLocked(ctx, c, caller, op, key, id, expected, terminal, m, fn)
}
func mutateLocked[T any](ctx context.Context, c *Core, caller application.Caller, op, key, id, expected string, terminal bool, m *sessionMemory, fn func(*transaction) (T, error)) (T, error) {
	var zero T
	if c.options.Repository == nil {
		return zero, missing()
	}
	for attempt := 0; attempt < 4; attempt++ {
		snap, err := c.options.Repository.Snapshot(ctx)
		if err != nil {
			return zero, err
		}
		rk := receiptKey(caller, op, key)
		if r, ok := snap.Receipt(rk); ok {
			var failure api.FailureResponse
			if json.Unmarshal(r.Response, &failure) == nil && failure.Error.Code != "" {
				_ = snap.Close()
				return zero, restoreError(failure.Error)
			}
			err = json.Unmarshal(r.Response, &zero)
			_ = snap.Close()
			return zero, err
		}
		t := &transaction{c: c, ctx: ctx, caller: caller, snap: snap, request: repository.CommitRequest{ExpectedRevision: snap.Revision()}, topics: map[string]bool{}, reason: op, pending: append([]api.PlaybackDirective{}, m.pending...), acked: map[string]bool{}}
		for k, v := range m.acked {
			t.acked[k] = v
		}
		if id != "" {
			var ok bool
			t.session, ok, err = read[api.PlaybackSession](snap, storage.PlaybackSessions, id)
			if err == nil && !ok {
				err = apicore.NotFound()
			}
			if err == nil && expected != "" && expected != t.session.Revision {
				err = precondition(t.session.Revision, "revision_mismatch")
			}
			if err == nil && !terminal && t.session.State != "open" {
				err = precondition(t.session.Revision, "session_closed")
			}
			if err == nil {
				t.runtime, _, err = read[api.PlaybackRuntimeRecord](snap, storage.PlaybackRuntime, id)
			}
			if err == nil {
				t.queue, _, err = read[api.PlaybackQueueRecord](snap, storage.PlaybackQueues, id)
			}
			if err != nil {
				_ = snap.Close()
				return zero, err
			}
			t.advancePositionAnchor()
			t.previousRevision = t.session.Revision
			t.session.Revision = increment(t.session.Revision)
		}
		result, err := fn(t)
		if err == nil {
			err = snap.Err()
		}
		if err != nil {
			_ = snap.Close()
			return zero, err
		}
		if !t.changed && len(t.topics) == 0 {
			_ = snap.Close()
			return result, nil
		}
		if err := t.saveInto(t); err != nil {
			_ = snap.Close()
			return zero, err
		}
		for _, other := range t.others {
			if other.changed || len(other.topics) > 0 {
				if err := other.saveInto(t); err != nil {
					_ = snap.Close()
					return zero, err
				}
			}
		}
		if _, ok := any(result).(api.PlaybackSession); ok {
			result = any(c.engineProjection(caller, t.session)).(T)
		}

		response := bytes(result)
		if t.decisionError != nil {
			response = bytes(t.decisionError.ToDTO(caller.RequestID))
		}
		t.request.Receipts = append(t.request.Receipts, repository.Receipt{Key: rk, Response: response})
		lifecycleChanges := t.lifecycleChanges()
		_ = snap.Close()
		committed, commitErr := c.options.Repository.Commit(ctx, t.request)
		err = commitErr
		if errors.Is(err, repository.ErrRevisionConflict) {
			continue
		}
		if err != nil {
			// A response can be lost after durability. Keep the in-memory lane
			// aligned when the same transaction's receipt proves the commit.
			if check, readErr := c.options.Repository.Snapshot(context.WithoutCancel(ctx)); readErr == nil {
				if receipt, ok := check.Receipt(rk); ok && string(receipt.Response) == string(response) {
					t.acceptMemory(m)
				}
				_ = check.Close()
			}
			return zero, err
		}
		t.acceptMemory(m)
		if batch, _ := ctx.Value(lifecycleKey{}).(*lifecycleBatch); batch != nil {
			batch.changes = append(batch.changes, lifecycleChanges...)
		}
		// Delivery follows durability; a failed sink leaves pending available for resynchronisation.
		deliveryErr := c.deliver(ctx, m, t.published)
		if c.options.Events != nil {
			events := t.invalidations(committed.Revision)
			for _, other := range t.others {
				if other.changed || len(other.topics) > 0 {
					events = append(events, other.invalidations(committed.Revision)...)
				}
			}
			deliveryErr = errors.Join(deliveryErr, c.options.Events.Invalidate(ctx, events))
		}
		c.deliveryMu.Lock()
		c.deliveryError = deliveryErr
		c.deliveryMu.Unlock()

		if t.decisionError != nil {
			return zero, t.decisionError
		}
		return result, nil
	}
	return zero, apicore.RevisionConflict()
}
func (c *Core) Recover(ctx context.Context) error {
	c.recoverMu.Lock()
	defer c.recoverMu.Unlock()
	if c.recovered {
		return nil
	}
	if c.options.Repository == nil {
		return missing()
	}
	snap, err := c.options.Repository.Snapshot(ctx)
	if err != nil {
		return err
	}
	sessions, err := all[api.PlaybackSession](snap, storage.PlaybackSessions)
	_ = snap.Close()
	if err != nil {
		return err
	}
	for _, session := range sessions {
		if session.State == "closed" {
			continue
		}
		_, err := mutate(ctx, c, application.Caller{Principal: apicore.LocalPrincipal(), RequestID: "recover/" + c.options.BootEpoch + "/" + session.SessionId}, "recover", "", session.SessionId, "", true, func(t *transaction) (bool, error) {
			t.session.Phase = "interrupted"
			t.session.AuthorityEpoch = increment(t.session.AuthorityEpoch)
			t.session.BootEpoch = c.options.BootEpoch
			t.session.PendingClaim = nil
			t.session.EngineInstanceId = nil
			t.session.DirectiveWatermark = t.session.AckedDirectiveWatermark
			t.pending = []api.PlaybackDirective{}
			t.acked = map[string]bool{}
			t.runtime.InterruptedReason = ptr(api.PlaybackRuntimeRecordInterruptedReason("hostRestart"))
			t.runtime.PreparedEntryId = nil
			t.runtime.AttachmentId = nil
			attachments, err := all[api.EngineAttachmentRecord](t.snap, storage.EngineAttachments)
			if err != nil {
				return false, err
			}
			for _, a := range attachments {
				if a.TargetDeviceId == session.TargetDeviceId && a.State != "detached" {
					t.detachRecord(&a, "hostRestart")
					t.put(storage.EngineAttachments, a.AttachmentId, a)
				}
			}
			t.topics["playback"] = true
			t.topics["outputs"] = true
			return true, nil
		})
		if err != nil {
			return err
		}
	}
	c.recovered = true
	return nil
}
func (t *transaction) detachRecord(a *api.EngineAttachmentRecord, reason string) {
	a.State = "detached"
	a.DetachedAt = ptr(t.c.options.Clock())
	a.DetachReason = &reason
}
func (c *Core) owns(caller application.Caller, target string) bool {
	return caller.Principal.Kind == apicore.Device && caller.Principal.DeviceID == target || caller.Principal.Kind == apicore.Local && target == c.options.HostDeviceID
}
func (c *Core) engineProjection(caller application.Caller, s api.PlaybackSession) api.PlaybackSession {
	if scope(caller, "receiver.report") != nil || !c.owns(caller, s.TargetDeviceId) {
		s.PendingDirectives = nil
		s.PendingDirectivesPageRef = nil
	}
	return s
}

var _ application.PlaybackService = (*Core)(nil)
