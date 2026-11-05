// Package mediadownloads manages the host's content-addressed media cache.
package mediadownloads

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/getkin/kin-openapi/openapi3"
	"io"
	"strconv"
	"sync"
	"syscall"
	"time"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/internal/transcode"
	"ux-music-sidecar/internal/uploadservice"
)

type BlobStore interface {
	Create(context.Context) (string, error)
	Append(context.Context, string, int64, io.Reader, int64) error
	OpenStaging(context.Context, string) (io.ReadSeekCloser, error)
	Promote(context.Context, string, string) error
	RemoveStaging(context.Context, string) error
	BlobPath(context.Context, string) (string, error)
	DeleteBlob(context.Context, string) error
	ListBlobs(context.Context) ([]string, error)
	WithBlobLock(context.Context, string, func() error) error
}

var _ BlobStore = (*uploadservice.FileBlobStore)(nil)

type PeerMedia interface {
	Resolve(context.Context, string, string) (api.MediaReady, error)
	Read(context.Context, string, api.MediaReady, int64) (io.ReadCloser, error)
}
type LeaseChecker interface{ ActiveLease(string) bool }

// QueueReader must enforce session ownership using the supplied caller and snapshot.
type QueueReader interface {
	ReadQueue(context.Context, application.Caller, repository.Snapshot, string) (api.PlaybackQueueRecord, error)
}
type JobAcceptor interface {
	AcceptInCommit(context.Context, jobs.AcceptRequest, jobs.CommitExtras) (api.Job, error)
	Start(string, jobs.Runner) error
}
type Options struct {
	Transcoder   *transcode.Service
	Repository   repository.Repository
	Clock        func() time.Time
	Random       io.Reader
	Jobs         JobAcceptor
	Blobs        BlobStore
	Peers        PeerMedia
	Leases       LeaseChecker
	Sessions     QueueReader
	HostDeviceID func() string
	FreeSpace    func(context.Context) (int64, error)
}
type Service struct {
	o        Options
	mu       sync.Mutex
	randomMu sync.Mutex
	schemas  map[string]*openapi3.SchemaRef
}

var contractOnce sync.Once
var contractSchemas map[string]*openapi3.SchemaRef

func New(o Options) *Service {
	if o.Transcoder == nil {
		o.Transcoder = transcode.FromRepository(o.Repository)
	}
	if o.Clock == nil {
		o.Clock = time.Now
	}
	if o.Random == nil {
		o.Random = rand.Reader
	}
	s := &Service{o: o}
	contractOnce.Do(func() {
		doc, e := openapi3.NewLoader().LoadFromData(registry.Spec)
		if e == nil {
			contractSchemas = doc.Components.Schemas
		}
	})
	s.schemas = contractSchemas
	return s
}
func (s *Service) validate(name string, v any) error {
	var x any
	if json.Unmarshal(raw(v), &x) != nil {
		return apicore.InvalidRequest()
	}
	schema := s.schemas[name]
	if schema == nil {
		return apicore.InternalError()
	}
	if schema.Value.VisitJSON(x) != nil {
		return apicore.InvalidRequest()
	}
	return nil
}
func raw(v any) []byte       { b, _ := json.Marshal(v); return b }
func ptr[T any](v T) *T      { return &v }
func digest(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func assetID(h string) string {
	if len(h) < 32 {
		return ""
	}
	return "ast_" + h[:32]
}
func number(s string) (uint64, error) {
	v, e := strconv.ParseUint(s, 10, 64)
	if e != nil {
		return 0, apicore.InternalError()
	}
	return v, nil
}
func next(s string) string { v, _ := number(s); return strconv.FormatUint(v+1, 10) }
func read[T any](snap repository.Snapshot, c, id string) (T, bool, error) {
	var v T
	b, ok := snap.Get(c, id)
	if snap.Err() != nil {
		return v, false, apicore.InternalError()
	}
	if ok && json.Unmarshal(b, &v) != nil {
		return v, false, apicore.InternalError()
	}
	return v, ok, nil
}
func list[T any](snap repository.Snapshot, c string) ([]T, error) {
	out := []T{}
	for after := ""; ; {
		rows, more := snap.List(c, repository.ListOptions{After: after, Limit: 200})
		for _, row := range rows {
			var v T
			if json.Unmarshal(row.Value, &v) != nil {
				return nil, apicore.InternalError()
			}
			out = append(out, v)
		}
		if snap.Err() != nil {
			return nil, apicore.InternalError()
		}
		if more == "" {
			return out, nil
		}
		after = more
	}
}
func failure(e error) error {
	if e == nil {
		return nil
	}
	if errors.Is(e, syscall.ENOSPC) {
		return apicore.InsufficientStorage()
	}
	var a *apicore.APIError
	if errors.As(e, &a) {
		return a
	}
	if errors.Is(e, context.Canceled) {
		return apicore.Cancelled()
	}
	if errors.Is(e, context.DeadlineExceeded) {
		return apicore.DeadlineExceeded()
	}
	return apicore.InternalError()
}
func add(c *repository.CommitRequest, changes ...repository.EntityChange) {
	for _, v := range changes {
		c.Entities = append(c.Entities, v)
		c.ChangeLog = append(c.ChangeLog, repository.ChangeLogEntry{Collection: v.Collection, ID: v.ID, Value: v.Value, Delete: v.Delete})
	}
}
func entity(c, id string, v any) repository.EntityChange {
	return repository.EntityChange{Collection: c, ID: id, Value: raw(v)}
}

type receipt struct {
	Hash   string          `json:"hash"`
	Result json.RawMessage `json:"result,omitempty"`
	Key    string          `json:"key,omitempty"`
}

func key(c application.Caller, op string) string {
	return "mediadownloads:" + digest(raw([]string{string(c.Principal.Kind), c.Principal.DeviceID, c.Principal.CredentialGeneration, op, c.RequestID}))
}
func replay(s repository.Snapshot, k, h string, out any) (bool, error) {
	r, ok := s.Receipt(k)
	if s.Err() != nil {
		return false, apicore.InternalError()
	}
	if !ok {
		return false, nil
	}
	var v receipt
	if json.Unmarshal(r.Response, &v) != nil {
		return true, apicore.InternalError()
	}
	if v.Hash != h {
		return true, apicore.PreconditionFailed()
	}
	if out != nil && json.Unmarshal(v.Result, out) != nil {
		return true, apicore.InternalError()
	}
	return true, nil
}
func defaultPolicy() api.CachePolicy {
	return api.CachePolicy{MinimumFreeBytes: "0", QuotaBytes: "0", EvictionPolicy: "manual", PreferredProfile: "original"}
}
func defaultSettings() api.Settings {
	return api.Settings{Revision: "0", Cache: defaultPolicy(), Playback: api.PlaybackSettings{DefaultRepeat: "off", DefaultVolume: 1, TargetLufs: -18, SelectionPolicy: "normal", Equaliser: api.Equaliser{Bands: []api.EqualiserBand{}}}, Library: api.LibrarySettings{ScanPolicy: "manual", ImportPolicy: "copy"}, Import: api.ImportSettings{CdRipMode: "secure", DiscEncoding: api.DiscEncoding{Format: "flac"}}, Platform: api.PlatformSettings{HiddenOutputIds: []string{}}}
}
func settings(snap repository.Snapshot) (api.Settings, error) {
	v, ok, e := read[api.Settings](snap, storage.Settings, storage.SingletonID)
	if !ok && e == nil {
		v = defaultSettings()
	}
	return v, e
}
func (s *Service) free(ctx context.Context) (uint64, error) {
	if s.o.FreeSpace == nil {
		return 0, apicore.DependencyUnavailable()
	}
	n, e := s.o.FreeSpace(ctx)
	if e != nil {
		return 0, failure(e)
	}
	if n < 0 {
		return 0, apicore.InternalError()
	}
	return uint64(n), nil
}
func used(snap repository.Snapshot) (uint64, error) {
	entries, e := list[api.CacheEntryRecord](snap, storage.CacheEntries)
	if e != nil {
		return 0, e
	}
	var sum uint64
	for _, v := range entries {
		if v.State == "ready" {
			n, e := number(v.ByteSize)
			if e != nil || sum > ^uint64(0)-n {
				return 0, apicore.InternalError()
			}
			sum += n
		}
	}
	return sum, nil
}
func (s *Service) state(ctx context.Context, snap repository.Snapshot) (api.CacheState, error) {
	v, e := settings(snap)
	if e != nil {
		return api.CacheState{}, e
	}
	u, e := used(snap)
	if e != nil {
		return api.CacheState{}, e
	}
	free, e := s.free(ctx)
	return api.CacheState{Revision: snap.Revision(), Policy: v.Cache, UsedBytes: strconv.FormatUint(u, 10), FreeBytes: strconv.FormatUint(free, 10)}, e
}
func (s *Service) GetCache(ctx context.Context, c application.Caller, q api.GetCacheRequest) (api.CacheState, error) {
	if c.Principal.Kind != apicore.Local {
		return api.CacheState{}, apicore.PermissionDenied()
	}
	if e := s.validate("GetCacheRequest", q); e != nil {
		return api.CacheState{}, e
	}
	snap, e := s.o.Repository.Snapshot(ctx)
	if e != nil {
		return api.CacheState{}, failure(e)
	}
	defer snap.Close()
	return s.state(ctx, snap)
}
func patch(p any, old, def string) (string, error) {
	if p == nil {
		return old, nil
	}
	b := raw(p)
	if string(b) == "null" {
		return old, nil
	}
	var v struct {
		Kind  string `json:"kind"`
		Value string `json:"value"`
	}
	if json.Unmarshal(b, &v) != nil {
		return "", apicore.InvalidRequest()
	}
	switch v.Kind {
	case "set":
		return v.Value, nil
	case "clear":
		return def, nil
	default:
		return "", apicore.InvalidRequest()
	}
}
func (s *Service) SetCachePolicy(ctx context.Context, c application.Caller, q api.SetCachePolicyRequest) (api.CacheState, error) {
	var out api.CacheState
	if c.Principal.Kind != apicore.Local {
		return out, apicore.PermissionDenied()
	}
	if c.RequestID == "" {
		return out, apicore.InvalidRequest()
	}
	if e := s.validate("SetCachePolicyRequest", q); e != nil {
		return out, e
	}
	k, h := key(c, "setCachePolicy"), digest(raw(q))
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := s.o.Repository.Snapshot(ctx)
		if e != nil {
			return out, failure(e)
		}
		if ok, e := replay(snap, k, h, &out); ok || e != nil {
			snap.Close()
			return out, e
		}
		if snap.Revision() != q.Body.ExpectedRevision {
			e := apicore.RevisionConflict()
			e.CurrentRevision = snap.Revision()
			snap.Close()
			return out, e
		}
		v, e := settings(snap)
		if e != nil {
			snap.Close()
			return out, e
		}
		p, d := v.Cache, defaultPolicy()
		p.MinimumFreeBytes, e = patch(q.Body.MinimumFreeBytes, p.MinimumFreeBytes, d.MinimumFreeBytes)
		if e == nil {
			p.QuotaBytes, e = patch(q.Body.QuotaBytes, p.QuotaBytes, d.QuotaBytes)
		}
		if e == nil {
			p.PreferredProfile, e = patch(q.Body.PreferredProfile, p.PreferredProfile, d.PreferredProfile)
		}
		var policy string
		if e == nil {
			policy, e = patch(q.Body.EvictionPolicy, string(p.EvictionPolicy), string(d.EvictionPolicy))
			p.EvictionPolicy = api.CachePolicyEvictionPolicy(policy)
		}
		minimum, me := number(p.MinimumFreeBytes)
		quota, qe := number(p.QuotaBytes)
		if e != nil || me != nil || qe != nil || minimum > quota && quota != 0 || s.validate("CachePolicy", p) != nil {
			snap.Close()
			return out, apicore.InvalidRequest()
		}
		out, e = s.state(ctx, snap)
		if e != nil {
			snap.Close()
			return out, e
		}
		revision := snap.Revision()
		out.Revision = next(revision)
		out.Policy = p
		v.Cache = p
		v.Revision = out.Revision
		snap.Close()
		commit := repository.CommitRequest{ExpectedRevision: revision, Receipts: []repository.Receipt{{Key: k, Response: raw(receipt{Hash: h, Result: raw(out)})}}}
		add(&commit, entity(storage.Settings, storage.SingletonID, v))
		_, e = s.o.Repository.Commit(ctx, commit)
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		return out, failure(e)
	}
	return out, apicore.ResourceBusy()
}

// Touch coalesces successful cached reads to at most one durable update per minute.
func (s *Service) Touch(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := s.o.Repository.Snapshot(ctx)
		if e != nil {
			return failure(e)
		}
		v, ok, e := read[api.CacheEntryRecord](snap, storage.CacheEntries, id)
		rev := snap.Revision()
		snap.Close()
		if e != nil {
			return e
		}
		if !ok || v.State != "ready" || s.o.Clock().Sub(v.LastAccessedAt) < time.Minute {
			return nil
		}
		v.LastAccessedAt = s.o.Clock()
		commit := repository.CommitRequest{ExpectedRevision: rev}
		add(&commit, entity(storage.CacheEntries, id, v))
		_, e = s.o.Repository.Commit(ctx, commit)
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		return failure(e)
	}
	return apicore.ResourceBusy()
}

// WithLeaseGuard serialises lease issuance with cache removal. Composition must
// wrap the complete media ResolveMedia call, and call Touch after this returns.
// The callback must not call another method of this service.
func (s *Service) WithLeaseGuard(ctx context.Context, issue func() error) error {
	if issue == nil {
		return apicore.InvalidRequest()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := ctx.Err(); e != nil {
		return failure(e)
	}
	return failure(issue())
}
