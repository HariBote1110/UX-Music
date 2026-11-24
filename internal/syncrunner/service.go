// Package syncrunner coordinates paired hosts through the Sync protocol.
package syncrunner

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/devicekey"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/internal/transcode"
)

type Protocol interface {
	CreateSyncSnapshot(context.Context, application.Caller, api.CreateSyncSnapshotRequest) (api.SyncSnapshot, error)
	ReadSyncSnapshot(context.Context, application.Caller, api.ReadSyncSnapshotRequest) (api.SyncSnapshotPage, error)
	ListSyncChanges(context.Context, application.Caller, api.ListSyncChangesRequest) (api.SyncChangePage, error)
	ImportSyncChanges(context.Context, application.Caller, api.ImportSyncChangesRequest) (api.SyncImportResult, error)
	AckSyncChanges(context.Context, application.Caller, api.AckSyncChangesRequest) (api.MutationReceipt, error)
}
type PeerSync interface {
	CreateSyncSnapshot(context.Context, string, application.Caller, api.CreateSyncSnapshotRequest) (api.SyncSnapshot, error)
	ReadSyncSnapshot(context.Context, string, application.Caller, api.ReadSyncSnapshotRequest) (api.SyncSnapshotPage, error)
	ListSyncChanges(context.Context, string, application.Caller, api.ListSyncChangesRequest) (api.SyncChangePage, error)
	ImportSyncChanges(context.Context, string, application.Caller, api.ImportSyncChangesRequest) (api.SyncImportResult, error)
	AckSyncChanges(context.Context, string, application.Caller, api.AckSyncChangesRequest) (api.MutationReceipt, error)
	CreateUpload(context.Context, string, application.Caller, api.CreateUploadRequest) (api.Upload, error)
	WriteUpload(context.Context, string, application.Caller, api.WriteUploadRequest, io.Reader) (api.UploadOffset, error)
	CommitUpload(context.Context, string, application.Caller, api.CommitUploadRequest) (api.Asset, error)
}
type Downloader interface {
	DownloadTracks(context.Context, application.Caller, api.DownloadTracksRequest) (api.Job, error)
}

// PeerUploader opens the immutable original; the runner owns its Close.
type PeerUploader interface {
	OpenAsset(context.Context, string) (io.ReadSeekCloser, api.Asset, error)
}
type Jobs interface {
	AcceptInCommit(context.Context, jobs.AcceptRequest, jobs.CommitExtras) (api.Job, error)
	Start(string, jobs.Runner) error
}
type Options struct {
	Transcoder   *transcode.Service
	Repository   repository.Repository
	Clock        func() time.Time
	Random       io.Reader
	Jobs         Jobs
	Protocol     Protocol
	Peers        PeerSync
	Downloader   Downloader
	Uploader     PeerUploader
	HostDeviceID func() string
	FreeSpace    func(context.Context) (int64, error)
}
type Service struct {
	options   Options
	schemas   map[string]*openapi3.SchemaRef
	schemaErr error
	mu        sync.Mutex
	randomMu  sync.Mutex
}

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
	s := &Service{options: o}
	spec, e := openapi3.NewLoader().LoadFromData(registry.Spec)
	s.schemaErr = e
	if e == nil {
		s.schemas = spec.Components.Schemas
	}
	return s
}
func raw(v any) []byte {
	b, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	return b
}
func digest(v any) string    { h := sha256.Sum256(raw(v)); return hex.EncodeToString(h[:]) }
func ptr[T any](v T) *T      { return &v }
func number(v uint64) string { return strconv.FormatUint(v, 10) }
func next(v string) (string, error) {
	n, e := strconv.ParseUint(v, 10, 64)
	if e != nil {
		return "", apicore.InternalError()
	}
	if n == math.MaxUint64 {
		return "", apicore.ResourceBusy()
	}
	return number(n + 1), nil
}
func failure(e error) error {
	if e == nil {
		return nil
	}
	if errors.Is(e, syscall.ENOSPC) || errors.Is(e, syscall.EDQUOT) {
		return apicore.InsufficientStorage()
	}
	var sql interface{ Code() int }
	if errors.As(e, &sql) && sql.Code()&255 == 13 {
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
func (s *Service) validate(name string, v any) error {
	if s.schemaErr != nil {
		return apicore.InternalError()
	}
	ref := s.schemas[name]
	if ref == nil {
		return apicore.InternalError()
	}
	var value any
	if json.Unmarshal(raw(v), &value) != nil || ref.Value.VisitJSON(value) != nil {
		return apicore.InvalidRequest()
	}
	return nil
}
func read[T any](snap repository.Snapshot, col, id string) (T, bool, error) {
	var v T
	b, ok := snap.Get(col, id)
	if ok && json.Unmarshal(b, &v) != nil {
		return v, false, apicore.InternalError()
	}
	return v, ok, failure(snap.Err())
}
func put(q *repository.CommitRequest, col, id string, v any) {
	b := raw(v)
	q.Entities = append(q.Entities, repository.EntityChange{Collection: col, ID: id, Value: b})
	q.ChangeLog = append(q.ChangeLog, repository.ChangeLogEntry{Collection: col, ID: id, Value: b})
}
func walk(snap repository.Snapshot, col string, fn func(repository.Entity) error) error {
	after := ""
	for {
		items, more := snap.List(col, repository.ListOptions{After: after, Limit: 200})
		for _, item := range items {
			if e := fn(item); e != nil {
				return e
			}
		}
		if e := snap.Err(); e != nil {
			return failure(e)
		}
		if more == "" {
			return nil
		}
		after = more
	}
}
func localOnly(c application.Caller) error {
	if c.Principal.Kind == apicore.Anonymous || c.Principal.Kind == "" {
		return apicore.Unauthenticated()
	}
	if c.Principal.Kind != apicore.Local {
		return apicore.PermissionDenied()
	}
	return nil
}
func receiptKey(c application.Caller) string {
	return "syncrunner:request:" + digest([]any{c.Principal.Kind, c.Principal.DeviceID, c.Principal.CredentialGeneration, c.RequestID})
}

type receipt struct {
	Hash   string
	Result json.RawMessage
}

func mutate[T any](ctx context.Context, s *Service, c application.Caller, op string, input any, build func(repository.Snapshot, string, *repository.CommitRequest) (T, error)) (T, error) {
	var zero T
	if c.RequestID == "" {
		return zero, apicore.InvalidRequest()
	}
	if s.options.Repository == nil {
		return zero, apicore.DependencyUnavailable()
	}
	key := receiptKey(c)
	hash := digest([]any{op, input})
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := s.options.Repository.Snapshot(ctx)
		if e != nil {
			return zero, failure(e)
		}
		stored, ok := snap.Receipt(key)
		if ok {
			var r receipt
			e = json.Unmarshal(stored.Response, &r)
			snap.Close()
			if e != nil {
				return zero, apicore.InternalError()
			}
			if r.Hash != hash {
				return zero, apicore.PreconditionFailed()
			}
			if json.Unmarshal(r.Result, &zero) != nil {
				return zero, apicore.InternalError()
			}
			if j, ok := any(zero).(api.Job); ok {
				// A replayed receipt returns the committed job; deliver the same
				// invalidation notification the original commit sent, since the
				// first attempt's notification may never have gone out.
				s.notifyCommitted(j)
			}
			return zero, nil
		}
		revision, e := next(snap.Revision())
		if e != nil {
			snap.Close()
			return zero, e
		}
		q := repository.CommitRequest{ExpectedRevision: snap.Revision()}
		out, e := build(snap, revision, &q)
		if e == nil {
			e = failure(snap.Err())
		}
		snap.Close()
		if e != nil {
			return zero, e
		}
		q.Receipts = append(q.Receipts, repository.Receipt{Key: key, Response: raw(receipt{hash, raw(out)})})
		_, e = s.options.Repository.Commit(ctx, q)
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		if e == nil {
			if j, ok := any(out).(api.Job); ok {
				s.notifyCommitted(j)
			}
		}
		return out, failure(e)
	}
	return zero, apicore.ResourceBusy()
}

// peerKey resolves a peer id, as given by a client or as stored in a policy or
// job, to the key its records are stored under. Records migrated from the legacy
// app keep the raw legacy id as their key while listDevices shows dev_<raw>.
func peerKey(snap repository.Snapshot, given string) (string, bool, error) {
	return devicekey.Resolve(given, func(key string) (bool, error) {
		_, ok, e := read[api.PeerAuthorisationRecord](snap, storage.PeerAuthorisations, key)
		return ok, e
	})
}

// listedPeerID returns the dev_ form a peer id takes in API responses.
func listedPeerID(stored string) string {
	if strings.HasPrefix(stored, "dev_") {
		return stored
	}
	return "dev_" + stored
}

func (s *Service) peer(snap repository.Snapshot, given string) (api.PeerAuthorisationRecord, application.Caller, error) {
	id, found, e := peerKey(snap, given)
	if e != nil {
		return api.PeerAuthorisationRecord{}, application.Caller{}, e
	}
	if !found {
		return api.PeerAuthorisationRecord{}, application.Caller{}, apicore.NotFound()
	}
	p, ok, e := read[api.PeerAuthorisationRecord](snap, storage.PeerAuthorisations, id)
	if e != nil {
		return p, application.Caller{}, e
	}
	if !ok {
		return p, application.Caller{}, apicore.NotFound()
	}
	if p.DeviceId != id || p.Authorisation != nil && (p.Authorisation.PeerDeviceId != id || p.Authorisation.MayRelay != p.RelayAllowed) {
		return p, application.Caller{}, apicore.PreconditionFailed()
	}
	d, ok, e := read[api.Device](snap, storage.Devices, id)
	if e != nil {
		return p, application.Caller{}, e
	}
	if !ok || d.DeviceId != id || d.RevokedAt != nil || !d.CredentialExpiresAt.After(s.options.Clock()) {
		return p, application.Caller{}, apicore.NotFound()
	}
	cr, ok, e := read[api.CredentialRecord](snap, storage.Credentials, id)
	if e != nil {
		return p, application.Caller{}, e
	}
	if !ok || cr.DeviceId != id || cr.RevokedAt != nil || cr.NeedsPairing || !cr.ExpiresAt.After(s.options.Clock()) {
		return p, application.Caller{}, apicore.NotFound()
	}
	scopes := apicore.ScopeSet{}
	for _, scope := range cr.Scopes {
		scopes[string(scope)] = struct{}{}
	}
	c := application.Caller{Principal: apicore.DevicePrincipal(id, scopes)}
	c.Principal.CredentialGeneration = cr.CredentialGeneration
	return p, c, nil
}
func (s *Service) id() (string, error) {
	s.randomMu.Lock()
	defer s.randomMu.Unlock()
	b := make([]byte, 24)
	if _, e := io.ReadFull(s.options.Random, b); e != nil {
		return "", failure(e)
	}
	return "sync_" + hex.EncodeToString(b), nil
}
