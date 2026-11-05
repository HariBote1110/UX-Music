// Package uploadservice owns resumable uploads and immutable uploaded assets.
package uploadservice

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"strconv"
	"sync"
	"syscall"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

// AssetStore is consumed by Sync and download/cache. Paths are host-private;
// neither paths nor staging references may be returned to API clients.
type AssetStore interface {
	OpenAsset(context.Context, string) (io.ReadSeekCloser, api.Asset, error)
	AssetPath(context.Context, string) (string, error)
}
type Options struct {
	Repository      repository.Repository
	Clock           func() time.Time
	Random          io.Reader
	Store           BlobStore
	HostDeviceID    func() string
	MaxUploadBytes  int64
	MaxOpenPerOwner int
	TTL             time.Duration
	FreeSpace       func(context.Context) (int64, error)
}
type Service struct {
	o        Options
	gate     sync.RWMutex
	createMu sync.Mutex
	mu       sync.Mutex
	busy     map[string]string
}

func New(o Options) *Service {
	if o.Clock == nil {
		o.Clock = time.Now
	}
	if o.Random == nil {
		o.Random = rand.Reader
	}
	if o.MaxUploadBytes <= 0 {
		o.MaxUploadBytes = 4 << 30
	}
	if o.MaxOpenPerOwner <= 0 {
		o.MaxOpenPerOwner = 16
	}
	if o.TTL <= 0 {
		o.TTL = 24 * time.Hour
	}
	return &Service{o: o, busy: map[string]string{}}
}

type bodyKey struct{}

// WithUploadBody supplies the transport stream without changing the generated port request.
// The caller retains ownership of the reader and closes it after WriteUpload returns.
func WithUploadBody(ctx context.Context, r io.Reader) context.Context {
	return context.WithValue(ctx, bodyKey{}, r)
}
func (s *Service) lock(id string, c application.Caller) error {
	owner, e := s.owner(c)
	if e != nil {
		return e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if held, ok := s.busy[id]; ok {
		if held != owner {
			return apicore.NotFound()
		}
		return apicore.ResourceBusy()
	}
	s.busy[id] = owner
	return nil
}
func (s *Service) unlock(id string) { s.mu.Lock(); delete(s.busy, id); s.mu.Unlock() }
func raw(v any) []byte              { b, _ := json.Marshal(v); return b }
func digest(v any) string           { h := sha256.Sum256(raw(v)); return hex.EncodeToString(h[:]) }
func failure(e error) error {
	if e == nil {
		return nil
	}
	if errors.Is(e, syscall.ENOSPC) {
		return apicore.InsufficientStorage()
	}
	if errors.Is(e, errLongBody) {
		return apicore.PayloadTooLarge()
	}
	if errors.Is(e, errShortBody) {
		return apicore.InvalidRequest()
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
func number(v string) (int64, error) {
	n, e := strconv.ParseInt(v, 10, 64)
	if e != nil || n < 0 || strconv.FormatInt(n, 10) != v {
		return 0, apicore.InvalidRequest()
	}
	return n, nil
}
func read[T any](snap repository.Snapshot, col, id string) (T, bool, error) {
	var v T
	b, ok := snap.Get(col, id)
	if e := snap.Err(); e != nil {
		return v, false, failure(e)
	}
	if ok && json.Unmarshal(b, &v) != nil {
		return v, false, apicore.InternalError()
	}
	return v, ok, nil
}
func all(snap repository.Snapshot) ([]api.UploadRecord, error) {
	out := []api.UploadRecord{}
	after := ""
	for {
		rows, next := snap.List(storage.Uploads, repository.ListOptions{After: after, Limit: 1000})
		for _, r := range rows {
			var u api.UploadRecord
			if json.Unmarshal(r.Value, &u) != nil {
				return nil, apicore.InternalError()
			}
			out = append(out, u)
		}
		if e := snap.Err(); e != nil {
			return nil, failure(e)
		}
		if next == "" {
			return out, nil
		}
		after = next
	}
}
func put(q *repository.CommitRequest, col, id string, v any) {
	b := raw(v)
	q.Entities = append(q.Entities, repository.EntityChange{Collection: col, ID: id, Value: b})
	q.ChangeLog = append(q.ChangeLog, repository.ChangeLogEntry{Collection: col, ID: id, Value: b})
}

// UploadRecord currently lacks purpose and contentType. Keep them in its opaque
// internal reference until the shared contract gains dedicated fields.
type staging struct {
	Ref         string                  `json:"ref"`
	Purpose     api.UploadCreatePurpose `json:"purpose"`
	ContentType string                  `json:"contentType"`
	Rendition   *api.UploadRendition    `json:"rendition,omitempty"`
}

func metadata(u api.UploadRecord) (staging, error) {
	var m staging
	if json.Unmarshal([]byte(u.StagingRef), &m) != nil || !safeRef(m.Ref) {
		return m, apicore.InternalError()
	}
	return m, nil
}
func (s *Service) owner(c application.Caller) (string, error) {
	switch c.Principal.Kind {
	case apicore.Local:
		if s.o.HostDeviceID != nil {
			if id := s.o.HostDeviceID(); id != "" {
				return id, nil
			}
		}
		return "", apicore.DependencyUnavailable()
	case apicore.Device:
		if c.Principal.DeviceID != "" {
			return c.Principal.DeviceID, nil
		}
	}
	return "", apicore.Unauthenticated()
}
func purpose(c application.Caller, p api.UploadCreatePurpose) error {
	scope := "library.write"
	switch p {
	case "sync":
		scope = "sync.write"
	case "library", "lyrics", "artwork":
	default:
		return apicore.InvalidRequest()
	}
	if !c.Principal.Scopes.Has(scope) {
		return apicore.PermissionDenied()
	}
	return nil
}
func (s *Service) owned(snap repository.Snapshot, c application.Caller, id string) (api.UploadRecord, staging, error) {
	owner, e := s.owner(c)
	if e != nil {
		return api.UploadRecord{}, staging{}, e
	}
	u, ok, e := read[api.UploadRecord](snap, storage.Uploads, id)
	if e != nil {
		return u, staging{}, e
	}
	if !ok || u.OwnerDeviceId != owner {
		return u, staging{}, apicore.NotFound()
	}
	m, e := metadata(u)
	if e == nil {
		e = purpose(c, m.Purpose)
	}
	return u, m, e
}
func (s *Service) open(u api.UploadRecord) error {
	if u.State != "open" || !s.o.Clock().Before(u.ExpiresAt) {
		return apicore.PreconditionFailed()
	}
	return nil
}

type receipt struct {
	Hash       string          `json:"hash"`
	Response   json.RawMessage `json:"response"`
	ErrorCode  string          `json:"errorCode,omitempty"`
	BodyHash   string          `json:"bodyHash,omitempty"`
	CleanupRef string          `json:"cleanupRef,omitempty"`
}
type outcome[T any] struct {
	value      T
	err        error
	skip       bool
	bodyHash   string
	cleanupRef string
}

func mutate[T any](ctx context.Context, s *Service, c application.Caller, op string, input any, build func(repository.Snapshot, string, *repository.CommitRequest) (outcome[T], error), replay ...func(string) error) (T, error) {
	var zero T
	if c.RequestID == "" {
		return zero, apicore.InvalidRequest()
	}
	if _, e := s.owner(c); e != nil {
		return zero, e
	}
	key := "uploadservice:" + digest([]string{string(c.Principal.Kind), c.Principal.DeviceID, c.Principal.CredentialGeneration, c.RequestID})
	hash := digest([]any{op, input})
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := s.o.Repository.Snapshot(ctx)
		if e != nil {
			return zero, failure(e)
		}
		r, ok := snap.Receipt(key)
		if e = snap.Err(); e != nil {
			snap.Close()
			return zero, failure(e)
		}
		if ok {
			var saved receipt
			e = json.Unmarshal(r.Response, &saved)
			if e == nil && saved.Hash == hash {
				var id string
				switch r := input.(type) {
				case api.WriteUploadRequest:
					id = r.Path.Id
				case api.CommitUploadRequest:
					id = r.Path.Id
				case api.CancelUploadRequest:
					id = r.Path.Id
				}
				if id != "" {
					_, _, e = s.owned(snap, c, id)
				}
			}
			snap.Close()
			if e != nil {
				return zero, failure(e)
			}
			if saved.Hash != hash {
				return zero, apicore.PreconditionFailed()
			}
			if len(replay) > 0 {
				if e = replay[0](saved.BodyHash); e != nil {
					return zero, e
				}
			}
			if saved.CleanupRef != "" {
				if e = s.o.Store.RemoveStaging(ctx, saved.CleanupRef); e != nil {
					return zero, failure(e)
				}
			}
			if saved.ErrorCode != "" {
				return zero, apicore.ErrorConstructors[saved.ErrorCode]()
			}
			var v T
			if json.Unmarshal(saved.Response, &v) != nil {
				return zero, apicore.InternalError()
			}
			return v, nil
		}
		rev, e := strconv.ParseUint(snap.Revision(), 10, 64)
		if e != nil || rev == ^uint64(0) {
			snap.Close()
			return zero, apicore.ResourceBusy()
		}
		q := repository.CommitRequest{ExpectedRevision: snap.Revision()}
		out, e := build(snap, strconv.FormatUint(rev+1, 10), &q)
		if e == nil {
			e = snap.Err()
		}
		snap.Close()
		if e != nil {
			return zero, failure(e)
		}
		if out.skip {
			return out.value, out.err
		}
		saved := receipt{Hash: hash, Response: raw(out.value), BodyHash: out.bodyHash, CleanupRef: out.cleanupRef}
		if out.err != nil {
			var a *apicore.APIError
			if !errors.As(out.err, &a) {
				return zero, failure(out.err)
			}
			saved.ErrorCode = a.Code
		}
		q.Receipts = []repository.Receipt{{Key: key, Response: raw(saved)}}
		_, e = s.o.Repository.Commit(ctx, q)
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		if e != nil {
			return zero, failure(e)
		}
		if out.cleanupRef != "" {
			if e = s.o.Store.RemoveStaging(ctx, out.cleanupRef); e != nil {
				return zero, failure(e)
			}
		}
		return out.value, out.err
	}
	return zero, apicore.ResourceBusy()
}
func (s *Service) CreateUpload(ctx context.Context, c application.Caller, r api.CreateUploadRequest) (api.Upload, error) {
	s.gate.RLock()
	defer s.gate.RUnlock()
	s.createMu.Lock()
	defer s.createMu.Unlock()
	if _, e := s.owner(c); e != nil {
		return api.Upload{}, e
	}
	if e := purpose(c, r.Body.Purpose); e != nil {
		return api.Upload{}, e
	}
	n, e := number(r.Body.ByteSize)
	if e != nil || n == 0 || n > s.o.MaxUploadBytes {
		return api.Upload{}, apicore.PayloadTooLarge()
	}
	if !validHash(r.Body.Sha256) {
		return api.Upload{}, apicore.InvalidRequest()
	}
	if _, _, e = mime.ParseMediaType(r.Body.ContentType); e != nil {
		return api.Upload{}, apicore.InvalidRequest()
	}
	if r.Body.Rendition != nil {
		if r.Body.Purpose != "sync" || (r.Body.Rendition.Profile == "mp3_320" && r.Body.ContentType != "audio/mpeg") || (r.Body.Rendition.Profile != "mp3_320" && r.Body.Rendition.Profile != "original" && r.Body.ContentType != "audio/mp4") {
			return api.Upload{}, apicore.InvalidRequest()
		}
		r := r.Body.Rendition
		if r.Profile != "aac_128" && r.Profile != "aac_192" && r.Profile != "aac_256" && r.Profile != "aac_320" && r.Profile != "mp3_320" && r.Profile != "original" {
			return api.Upload{}, apicore.InvalidRequest()
		}
		if !validHash(r.Source.Sha256) || r.Source.AssetId != "ast_"+r.Source.Sha256[:32] {
			return api.Upload{}, apicore.InvalidRequest()
		}

		if _, e := number(r.Source.ByteSize); e != nil {
			return api.Upload{}, apicore.InvalidRequest()
		}

	}
	if r.Body.Rendition != nil && r.Body.Rendition.Profile == "original" {
		source := r.Body.Rendition.Source
		if source.Sha256 != r.Body.Sha256 || source.ByteSize != r.Body.ByteSize || source.ContentType != r.Body.ContentType {
			return api.Upload{}, apicore.InvalidRequest()
		}
	}
	var id, ref string
	return mutate(ctx, s, c, "createUpload", r, func(snap repository.Snapshot, _ string, q *repository.CommitRequest) (outcome[api.Upload], error) {
		var out outcome[api.Upload]
		owner, e := s.owner(c)
		if e != nil {
			return out, e
		}
		uploads, e := all(snap)
		if e != nil {
			return out, e
		}
		count := 0
		reserved := int64(0)
		for _, u := range uploads {
			if u.State == "open" {
				if u.OwnerDeviceId == owner {
					count++
				}
				v, e := number(u.ExpectedByteSize)
				if e != nil || v > int64(^uint64(0)>>1)-reserved {
					return out, apicore.InternalError()
				}
				reserved += v
			}
		}
		if count >= s.o.MaxOpenPerOwner {
			return out, apicore.RateLimited()
		}
		if s.o.FreeSpace != nil {
			free, e := s.o.FreeSpace(ctx)
			if e != nil {
				return out, failure(e)
			}
			if free < reserved || free-reserved < n {
				return out, apicore.InsufficientStorage()
			}
		}
		if id == "" {
			b := make([]byte, 16)
			if _, e = io.ReadFull(s.o.Random, b); e != nil {
				return out, failure(e)
			}
			id = "upl_" + hex.EncodeToString(b)
			if _, exists, e := read[api.UploadRecord](snap, storage.Uploads, id); e != nil {
				return out, e
			} else if exists {
				return out, apicore.ResourceBusy()
			}
			ref, e = s.o.Store.Create(ctx)
			if e != nil {
				return out, failure(e)
			}
		}
		u := api.UploadRecord{UploadId: id, OwnerDeviceId: owner, ExpectedByteSize: r.Body.ByteSize, ExpectedSha256: r.Body.Sha256, ReceivedBytes: "0", State: "open", ExpiresAt: s.o.Clock().Add(s.o.TTL), StagingRef: string(raw(staging{Ref: ref, Purpose: r.Body.Purpose, ContentType: r.Body.ContentType, Rendition: r.Body.Rendition}))}
		put(q, storage.Uploads, id, u)
		out.value = api.Upload{UploadId: id, Offset: "0", ExpiresAt: u.ExpiresAt}
		return out, nil
	})
}
func (s *Service) WriteUpload(ctx context.Context, c application.Caller, r api.WriteUploadRequest) (api.UploadOffset, error) {
	s.gate.RLock()
	defer s.gate.RUnlock()
	if e := s.lock(r.Path.Id, c); e != nil {
		return api.UploadOffset{}, e
	}
	defer s.unlock(r.Path.Id)
	off, e := number(r.Headers.UploadOffset)
	if e != nil {
		return api.UploadOffset{}, e
	}
	n, e := number(r.Transfer.ByteSize)
	if e != nil || r.Transfer.Offset != r.Headers.UploadOffset {
		return api.UploadOffset{}, apicore.InvalidRequest()
	}
	if n > s.o.MaxUploadBytes {
		return api.UploadOffset{}, apicore.PayloadTooLarge()
	}
	appended := false
	bodyHash := ""
	return mutate(ctx, s, c, "writeUpload", r, func(snap repository.Snapshot, _ string, q *repository.CommitRequest) (outcome[api.UploadOffset], error) {
		var out outcome[api.UploadOffset]
		u, m, e := s.owned(snap, c, r.Path.Id)
		if e != nil {
			return out, e
		}
		if e = s.open(u); e != nil {
			return out, e
		}
		if u.ReceivedBytes != r.Headers.UploadOffset {
			a := apicore.RevisionConflict()
			a.Details = api.ConflictErrorDetails{Kind: "conflict", Reason: "upload_offset_" + u.ReceivedBytes}
			return out, a
		}
		expected, e := number(u.ExpectedByteSize)
		if e != nil {
			return out, e
		}
		if off > expected || n > expected-off {
			return out, apicore.PayloadTooLarge()
		}
		if !appended {
			reader, _ := ctx.Value(bodyKey{}).(io.Reader)
			if reader == nil {
				return out, apicore.InvalidRequest()
			}
			if e = s.o.Store.Truncate(ctx, m.Ref, off); e != nil {
				return out, failure(e)
			}
			h := sha256.New()
			if e = s.o.Store.Append(ctx, m.Ref, off, io.TeeReader(reader, h), n); e != nil {
				return out, failure(e)
			}
			bodyHash = hex.EncodeToString(h.Sum(nil))
			appended = true
		}
		u.ReceivedBytes = strconv.FormatInt(off+n, 10)
		put(q, storage.Uploads, u.UploadId, u)
		out.value = api.UploadOffset{Offset: u.ReceivedBytes}
		out.bodyHash = bodyHash
		return out, nil
	}, func(want string) error {
		// Replays must bind the stream as well as the generated request DTO.
		reader, _ := ctx.Value(bodyKey{}).(io.Reader)
		if reader == nil {
			return apicore.InvalidRequest()
		}
		h := sha256.New()
		count, e := io.Copy(h, io.LimitReader(contextReader{ctx, reader}, n))
		if e != nil {
			return failure(e)
		}
		var extra [1]byte
		extraN, extraErr := io.ReadFull(contextReader{ctx, reader}, extra[:])
		if extraErr != nil && extraErr != io.EOF {
			return failure(extraErr)
		}
		if count != n || extraN != 0 || hex.EncodeToString(h.Sum(nil)) != want {
			return apicore.PreconditionFailed()
		}
		return nil
	})
}
func (s *Service) CommitUpload(ctx context.Context, c application.Caller, r api.CommitUploadRequest) (api.Asset, error) {
	s.gate.RLock()
	defer s.gate.RUnlock()
	if e := s.lock(r.Path.Id, c); e != nil {
		return api.Asset{}, e
	}
	defer s.unlock(r.Path.Id)
	return mutate(ctx, s, c, "commitUpload", r, func(snap repository.Snapshot, _ string, q *repository.CommitRequest) (outcome[api.Asset], error) {
		var out outcome[api.Asset]
		u, m, e := s.owned(snap, c, r.Path.Id)
		if e != nil {
			return out, e
		}
		if !validHash(u.ExpectedSha256) {
			return out, apicore.InternalError()
		}
		id := "ast_" + u.ExpectedSha256[:32]
		if u.State == "committed" {
			a, ok, e := read[api.Asset](snap, storage.Assets, id)
			if e != nil {
				return out, e
			}
			if !ok {
				return out, apicore.InternalError()
			}
			if r.Body.Sha256 != a.Sha256 || r.Body.ExpectedByteSize != a.ByteSize {
				return out, apicore.PreconditionFailed()
			}
			return outcome[api.Asset]{value: a, skip: true}, nil
		}
		if e = s.open(u); e != nil {
			return out, e
		}
		mismatch := u.ReceivedBytes != u.ExpectedByteSize || r.Body.ExpectedByteSize != u.ExpectedByteSize || r.Body.Sha256 != u.ExpectedSha256
		if !mismatch {
			f, e := s.o.Store.OpenStaging(ctx, m.Ref)
			if e != nil {
				f, e = s.o.Store.OpenBlob(ctx, u.ExpectedSha256)
			}
			if e != nil {
				return out, failure(e)
			}
			h := sha256.New()
			n, e := io.Copy(h, contextReader{ctx, f})
			f.Close()
			if e != nil {
				return out, failure(e)
			}
			mismatch = hex.EncodeToString(h.Sum(nil)) != u.ExpectedSha256 || strconv.FormatInt(n, 10) != u.ExpectedByteSize
		}
		if mismatch {
			u.State = "cancelled"
			out.cleanupRef = m.Ref
			put(q, storage.Uploads, u.UploadId, u)
			out.err = apicore.PreconditionFailed()
			return out, nil
		}
		if e = s.o.Store.Promote(ctx, m.Ref, u.ExpectedSha256); e != nil {
			return out, failure(e)
		}
		a := api.Asset{AssetId: id, ByteSize: u.ExpectedByteSize, Sha256: u.ExpectedSha256, ContentType: m.ContentType}
		if existing, ok, e := read[api.Asset](snap, storage.Assets, id); e != nil {
			return out, e
		} else if ok {
			if existing.Sha256 != a.Sha256 || existing.ByteSize != a.ByteSize {
				return out, apicore.PreconditionFailed()
			}
			a = existing
		} else {
			put(q, storage.Assets, id, a)
		}
		if m.Rendition != nil {
			if e := CheckCacheCapacity(ctx, snap, a, s.o.FreeSpace); e != nil {
				return out, e
			}
			source := m.Rendition.Source
			if existing, ok, e := read[api.Asset](snap, storage.Assets, source.AssetId); e != nil {
				return out, e
			} else if ok && (existing.Sha256 != source.Sha256 || existing.ByteSize != source.ByteSize) {
				return out, apicore.PreconditionFailed()
			}
			put(q, storage.Assets, source.AssetId, source)
			if m.Rendition.Profile != "original" {
				put(q, RenditionCollection, source.Sha256+"/"+m.Rendition.Profile, a)
			}
			if m.Rendition.TrackId != nil {
				track, ok, e := read[api.Track](snap, storage.Tracks, *m.Rendition.TrackId)
				if e != nil {
					return out, e
				}
				if !ok {
					return out, apicore.NotFound()
				}
				src, e := track.Source.AsFileTrackSource()
				if e != nil {
					return out, apicore.InvalidRequest()
				}
				if src.AssetId != nil && *src.AssetId != source.AssetId {
					return out, apicore.PreconditionFailed()
				}
				if _, local := snap.Get(storage.FileLocators, track.Id); local {
					return out, apicore.PreconditionFailed()
				}
				put(q, TrackSourceCollection, *m.Rendition.TrackId, source)
			}
			entry, ok, e := read[api.CacheEntryRecord](snap, storage.CacheEntries, a.AssetId)
			if e != nil {
				return out, e
			}
			if !ok {
				entry = api.CacheEntryRecord{AssetId: a.AssetId, ByteSize: a.ByteSize, State: "ready"}
			}
			entry.State = "ready"
			entry.LastAccessedAt = s.o.Clock()
			put(q, storage.CacheEntries, a.AssetId, entry)
		}
		u.State = "committed"
		put(q, storage.Uploads, u.UploadId, u)
		out.value = a
		return out, nil
	})
}
func (s *Service) CancelUpload(ctx context.Context, c application.Caller, r api.CancelUploadRequest) (api.MutationReceipt, error) {
	s.gate.RLock()
	defer s.gate.RUnlock()
	if e := s.lock(r.Path.Id, c); e != nil {
		return api.MutationReceipt{}, e
	}
	defer s.unlock(r.Path.Id)
	if r.Body.Id != r.Path.Id {
		return api.MutationReceipt{}, apicore.InvalidRequest()
	}
	return mutate(ctx, s, c, "cancelUpload", r, func(snap repository.Snapshot, next string, q *repository.CommitRequest) (outcome[api.MutationReceipt], error) {
		var out outcome[api.MutationReceipt]
		u, m, e := s.owned(snap, c, r.Path.Id)
		if e != nil {
			return out, e
		}
		if u.State == "committed" {
			return out, apicore.PreconditionFailed()
		}
		out.cleanupRef = m.Ref
		u.State = "cancelled"
		put(q, storage.Uploads, u.UploadId, u)
		out.value = api.MutationReceipt{AcceptedRevision: next, CommitId: "cmt_" + next, RequestId: c.RequestID}
		return out, nil
	})
}
