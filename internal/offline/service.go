// Package offline prepares immutable playback plans and reconciles durable reports.
package offline

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/playback"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// DefaultMaxOfflineBytes is 10 GiB. P2-05 must advertise the same limit.
const DefaultMaxOfflineBytes uint64 = 10 * 1024 * 1024 * 1024

type JobAcceptor interface {
	Accept(context.Context, jobs.AcceptRequest) (api.Job, error)
	Start(string, jobs.Runner) error
}
type AssetResolver interface {
	ResolveAsset(context.Context, application.Caller, api.TrackId, api.EngineProfile) (api.OfflineManifestEntry, bool, error)
}

// SnapshotAssetResolver resolves against the immutable session used to build a plan.
type SnapshotAssetResolver interface {
	ResolveSnapshotAsset(context.Context, application.Caller, api.TrackId, api.EngineProfile, playback.OfflineSnapshot) (api.OfflineManifestEntry, bool, error)
}
type Options struct {
	Repository       repository.Repository
	Playback         *playback.Core
	Jobs             JobAcceptor
	Assets           AssetResolver
	Clock            func() time.Time
	IDs              func(string) string
	MaxOfflineBytes  uint64
	CredentialExpiry func(api.DeviceId) (time.Time, bool)
}
type Service struct {
	options   Options
	mu        sync.Mutex
	locks     sync.Map
	idsMu     sync.Mutex
	cursorKey [32]byte
}

func New(o Options) *Service {
	if o.Clock == nil {
		o.Clock = time.Now
	}
	if o.IDs == nil {
		o.IDs = func(prefix string) string {
			b := make([]byte, 16)
			if _, e := rand.Read(b); e != nil {
				panic(e)
			}
			return prefix + "_" + hex.EncodeToString(b)
		}
	}
	if o.MaxOfflineBytes == 0 {
		o.MaxOfflineBytes = DefaultMaxOfflineBytes
	}
	s := &Service{options: o}
	if _, e := rand.Read(s.cursorKey[:]); e != nil {
		panic(e)
	}
	return s
}
func (s *Service) id(p string) string {
	s.idsMu.Lock()
	defer s.idsMu.Unlock()
	return s.options.IDs(p)
}
func (s *Service) lock(id string) func() {
	v, _ := s.locks.LoadOrStore(id, &sync.Mutex{})
	m := v.(*sync.Mutex)
	m.Lock()
	return m.Unlock
}
func encode(v any) []byte {
	b, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	return b
}
func pointer[T any](v T) *T { return &v }
func load[T any](snap repository.Snapshot, col, id string) (T, error) {
	var v T
	b, ok := snap.Get(col, id)
	if e := snap.Err(); e != nil {
		return v, e
	}
	if !ok {
		return v, unavailable("offline_plan_unknown")
	}
	e := json.Unmarshal(b, &v)
	return v, e
}
func change(col, id string, v any) repository.EntityChange {
	return repository.EntityChange{Collection: col, ID: id, Value: encode(v)}
}
func add(q *repository.CommitRequest, col, id string, v any) {
	e := change(col, id, v)
	q.Entities = append(q.Entities, e)
	q.ChangeLog = append(q.ChangeLog, repository.ChangeLogEntry{Collection: col, ID: id, Value: e.Value})
}
func number(v string) (uint64, error) {
	n, e := strconv.ParseUint(v, 10, 64)
	if e != nil || fmt.Sprint(n) != v {
		return 0, apicore.InvalidRequest()
	}
	return n, nil
}
func next(v string) string { n, _ := number(v); return fmt.Sprint(n + 1) }
func scope(c application.Caller, name string) error {
	if (c.Principal.Kind != apicore.Local && c.Principal.Kind != apicore.Device) || !c.Principal.Scopes.Has(name) {
		return apicore.PermissionDenied()
	}
	return nil
}
func unavailable(reason string) *apicore.APIError {
	e := apicore.CapabilityUnavailable()
	e.Details = api.CapabilityErrorDetails{Kind: "capability", Reason: reason}
	return e
}
func precondition(reason string) *apicore.APIError {
	e := apicore.PreconditionFailed()
	e.Details = api.ConflictErrorDetails{Kind: "conflict", Reason: reason}
	return e
}
func maximum(actual, limit uint64) *apicore.APIError {
	e := apicore.PayloadTooLarge()
	e.Details = api.LimitErrorDetails{Kind: "limit", Actual: limitValue(actual), Maximum: limitValue(limit)}
	return e
}

// limitValue clamps a count to what the error contract can carry: JSON
// numbers stay exact up to 2^53-1, and on 32-bit platforms int is only
// 31 bits wide, where casting the 2^53-1 bound directly would wrap.
func limitValue(v uint64) int {
	const jsonSafe = uint64(9007199254740991)
	if v > jsonSafe {
		v = jsonSafe
	}
	if strconv.IntSize == 32 && v > uint64(1<<31-1) {
		v = uint64(1<<31 - 1)
	}
	return int(v)
}
func (s *Service) update(ctx context.Context, fn func(repository.Snapshot, *repository.CommitRequest) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := s.options.Repository.Snapshot(ctx)
		if e != nil {
			return e
		}
		q := repository.CommitRequest{ExpectedRevision: snap.Revision()}
		e = fn(snap, &q)
		if e == nil {
			e = snap.Err()
		}
		snap.Close()
		if e != nil {
			return e
		}
		if len(q.Entities) == 0 && len(q.Receipts) == 0 {
			return nil
		}
		_, e = s.options.Repository.Commit(ctx, q)
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		return e
	}
	return apicore.RevisionConflict()
}
func (s *Service) planAt(snap repository.Snapshot, id string) (api.OfflinePlaybackPlan, api.OfflinePlanRecord, error) {
	p, e := load[api.OfflinePlaybackPlan](snap, storage.OfflinePlans, id)
	if e != nil {
		return p, api.OfflinePlanRecord{}, e
	}
	r, e := load[api.OfflinePlanRecord](snap, storage.OfflinePlanRecords, id)
	if e == nil && !s.options.Clock().Before(p.ValidUntil) {
		r.State = "expired"
	}
	return p, r, e
}

// PlanRecord projects lazy expiry; the public plan has no lifecycle field.
func (s *Service) PlanRecord(ctx context.Context, id api.PlanId) (api.OfflinePlanRecord, error) {
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return api.OfflinePlanRecord{}, e
	}
	defer snap.Close()
	_, r, e := s.planAt(snap, id)
	return r, e
}
func valid(r api.OfflinePlanRecord) error {
	if r.State == "expired" {
		return unavailable("offline_plan_expired")
	}
	return nil
}
func pageID(id string, n int) string { return fmt.Sprintf("%s/%020d", id, n) }
func readPages[T any](snap repository.Snapshot, col, id string, pages int) ([]T, error) {
	items := []T{}
	for i := 0; i < pages; i++ {
		b, ok := snap.Get(col, pageID(id, i))
		if !ok {
			if e := snap.Err(); e != nil {
				return nil, e
			}
			return nil, apicore.InternalError()
		}
		var page struct {
			Items []T `json:"items"`
		}
		if e := json.Unmarshal(b, &page); e != nil {
			return nil, e
		}
		items = append(items, page.Items...)
	}
	return items, snap.Err()
}
func (s *Service) manifest(ctx context.Context, id string) ([]api.OfflineManifestEntry, error) {
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return nil, e
	}
	defer snap.Close()
	_, r, e := s.planAt(snap, id)
	if e != nil {
		return nil, e
	}
	if e = valid(r); e != nil {
		return nil, e
	}
	return readPages[api.OfflineManifestEntry](snap, storage.OfflineManifestPages, id, r.ManifestPages)
}
func (s *Service) transitions(ctx context.Context, id string) ([]api.OfflineTransition, error) {
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return nil, e
	}
	defer snap.Close()
	_, r, e := s.planAt(snap, id)
	if e != nil {
		return nil, e
	}
	if e = valid(r); e != nil {
		return nil, e
	}
	return readPages[api.OfflineTransition](snap, storage.OfflineTransitionPages, id, r.TransitionPages)
}

var _ application.OfflineService = (*Service)(nil)
