// Package syncprotocol owns immutable catalogue snapshots and atomic Sync imports.
package syncprotocol

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
)

type AssetSource interface {
	OpenAsset(context.Context, string) (io.ReadSeekCloser, api.Asset, error)
}
type Options struct {
	Repository    repository.Repository
	Clock         func() time.Time
	Random        io.Reader
	HostDeviceID  func() string
	Spool         SnapshotSpool
	Assets        AssetSource
	SnapshotTTL   time.Duration
	MaxSpoolBytes int64
}
type Service struct {
	options Options
	key     []byte
	mu      sync.Mutex
	// Snapshot creation and expiry share this lock; readers retain open page handles.
	spoolMu   sync.RWMutex
	delivered map[string]uint64
	randomMu  sync.Mutex
}

func New(o Options) (*Service, error) {
	if o.Repository == nil || o.Spool == nil || o.HostDeviceID == nil || o.HostDeviceID() == "" {
		return nil, apicore.InvalidRequest()
	}
	if o.Clock == nil {
		o.Clock = time.Now
	}
	if o.Random == nil {
		o.Random = rand.Reader
	}
	if o.SnapshotTTL == 0 {
		o.SnapshotTTL = 15 * time.Minute
	}
	if o.MaxSpoolBytes == 0 {
		o.MaxSpoolBytes = 2 << 30
	}
	if o.SnapshotTTL < 0 || o.MaxSpoolBytes < 0 {
		return nil, apicore.InvalidRequest()
	}
	key, e := o.Spool.Key(context.Background())
	if e != nil {
		return nil, failure(e)
	}
	if len(key) == 0 {
		// Cursor and receipt HMACs are only as strong as this key; an empty key
		// would make every signature forgeable.
		return nil, apicore.InternalError()
	}
	s := &Service{options: o, key: key, delivered: map[string]uint64{}}
	if e = s.cleanSpools(context.Background()); e != nil {
		return nil, e
	}
	return s, nil
}
func encoded(v any) []byte {
	b, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	return b
}
func digest(v any) string     { b := sha256.Sum256(encoded(v)); return hex.EncodeToString(b[:]) }
func numeric(v string) uint64 { n, _ := strconv.ParseUint(v, 10, 64); return n }
func decimal(n uint64) string { return strconv.FormatUint(n, 10) }
func validNumber(v string) bool {
	n, e := strconv.ParseUint(v, 10, 64)
	return e == nil && decimal(n) == v
}
func pointer[T any](v T) *T { return &v }
func failure(e error) error {
	if e == nil {
		return nil
	}
	var a *apicore.APIError
	if errors.As(e, &a) {
		return a
	}
	if errors.Is(e, syscall.ENOSPC) || errors.Is(e, syscall.EDQUOT) {
		return apicore.InsufficientStorage()
	}
	// modernc SQLite exposes the primary result in the low byte (SQLITE_FULL=13).
	var sql interface{ Code() int }
	if errors.As(e, &sql) && sql.Code()&255 == 13 {
		return apicore.InsufficientStorage()
	}
	if errors.Is(e, context.Canceled) {
		return apicore.Cancelled()
	}
	if errors.Is(e, context.DeadlineExceeded) {
		return apicore.DeadlineExceeded()
	}
	return apicore.InternalError()
}
func access(c application.Caller, write bool) error {
	if c.Principal.Kind != apicore.Local && c.Principal.Kind != apicore.Device {
		return apicore.Unauthenticated()
	}
	if write && c.Principal.Kind != apicore.Device {
		return apicore.PermissionDenied()
	}
	if c.Principal.Kind == apicore.Device && c.Principal.DeviceID == "" {
		return apicore.PermissionDenied()
	}
	return nil
}
func subject(c application.Caller) string {
	scopes := []string{}
	for k := range c.Principal.Scopes {
		scopes = append(scopes, k)
	}
	sort.Strings(scopes)
	return digest([]any{c.Principal.Kind, c.Principal.DeviceID, c.Principal.CredentialGeneration, scopes})
}
func peer(c application.Caller) string {
	if c.Principal.Kind == apicore.Local {
		return "local"
	}
	return c.Principal.DeviceID
}

type cursorState struct {
	Kind, Subject, Resource, Revision, After string
	Through                                  string `json:",omitempty"`
	Snapshot                                 bool   `json:",omitempty"`
	Issued                                   int64
}

func (s *Service) cursor(c application.Caller, kind, resource, revision, after string) string {
	return s.signCursor(cursorState{Kind: kind, Subject: subject(c), Resource: resource, Revision: revision, After: after, Issued: s.options.Clock().Unix()})
}
func (s *Service) signCursor(v cursorState) string {
	b := encoded(v)
	m := hmac.New(sha256.New, s.key)
	m.Write(b)
	return base64.RawURLEncoding.EncodeToString(b) + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}
func (s *Service) parseCursor(c application.Caller, token, kind, resource string) (cursorState, error) {
	var v cursorState
	if len(token) > 8192 {
		return v, apicore.CursorExpired()
	}
	p := strings.Split(token, ".")
	if len(p) != 2 {
		return v, apicore.CursorExpired()
	}
	b, e := base64.RawURLEncoding.DecodeString(p[0])
	sig, e2 := base64.RawURLEncoding.DecodeString(p[1])
	m := hmac.New(sha256.New, s.key)
	m.Write(b)
	if e != nil || e2 != nil || !hmac.Equal(sig, m.Sum(nil)) || json.Unmarshal(b, &v) != nil || v.Kind != kind || v.Subject != subject(c) || v.Resource != resource || v.Issued > s.options.Clock().Unix() || s.options.Clock().Sub(time.Unix(v.Issued, 0)) > s.options.SnapshotTTL {
		return v, apicore.CursorExpired()
	}
	return v, nil
}

type pageQuery struct {
	Cursor                         *string
	Limit                          *int
	Filter, Sort, SnapshotRevision *string
}

func query(v any) pageQuery {
	var q pageQuery
	if v != nil {
		_ = json.Unmarshal(encoded(v), &q)
	}
	return q
}
func pageLimit(q pageQuery) (int, error) {
	n := 200
	if q.Limit != nil {
		n = *q.Limit
	}
	if n < 1 || n > 200 || q.Filter != nil && *q.Filter != "" || q.Sort != nil && *q.Sort != "" {
		return 0, apicore.InvalidRequest()
	}
	return n, nil
}
func (s *Service) id() (string, error) {
	s.randomMu.Lock()
	defer s.randomMu.Unlock()
	b := make([]byte, 24)
	if _, e := io.ReadFull(s.options.Random, b); e != nil {
		return "", failure(e)
	}
	return "snp_" + hex.EncodeToString(b), nil
}

type receipt struct {
	Hash   string
	Result json.RawMessage
}

// commandSubject identifies the caller for command receipts. Unlike subject it
// excludes the credential generation and scope set: a receipt exists so that a
// retried command returns its stored result, and a retry after a credential
// rotation or scope change is still the same command from the same device.
func commandSubject(c application.Caller) string {
	return digest([]any{c.Principal.Kind, c.Principal.DeviceID})
}

func mutate[T any](ctx context.Context, s *Service, c application.Caller, op string, input any, build func(repository.Snapshot, string, *repository.CommitRequest) (T, error)) (T, error) {
	var zero T
	if c.RequestID == "" {
		return zero, apicore.InvalidRequest()
	}
	key := "syncprotocol:command:" + digest([]string{commandSubject(c), op, c.RequestID})
	hash := digest(input)
	for attempt := 0; attempt < 8; attempt++ {
		if e := ctx.Err(); e != nil {
			return zero, failure(e)
		}
		snap, e := s.options.Repository.Snapshot(ctx)
		if e != nil {
			return zero, failure(e)
		}
		r, ok := snap.Receipt(key)
		if ok {
			var stored receipt
			e = json.Unmarshal(r.Response, &stored)
			snap.Close()
			if e != nil {
				return zero, apicore.InternalError()
			}
			if stored.Hash != hash {
				return zero, apicore.PreconditionFailed()
			}
			if json.Unmarshal(stored.Result, &zero) != nil {
				return zero, apicore.InternalError()
			}
			return zero, nil
		}
		rev := numeric(snap.Revision())
		if rev == math.MaxUint64 {
			snap.Close()
			return zero, apicore.ResourceBusy()
		}
		q := repository.CommitRequest{ExpectedRevision: snap.Revision()}
		out, e := build(snap, decimal(rev+1), &q)
		if e == nil {
			e = failure(snap.Err())
		}
		snap.Close()
		if e != nil {
			return zero, e
		}
		q.Receipts = append(q.Receipts, repository.Receipt{Key: key, Response: encoded(receipt{hash, encoded(out)})})
		_, e = s.options.Repository.Commit(ctx, q)
		if errors.Is(e, repository.ErrRevisionConflict) {
			continue
		}
		if e != nil {
			return zero, failure(e)
		}
		return out, nil
	}
	return zero, apicore.ResourceBusy()
}
func put(q *repository.CommitRequest, col, id string, v any) {
	b := encoded(v)
	q.Entities = append(q.Entities, repository.EntityChange{Collection: col, ID: id, Value: b})
	q.ChangeLog = append(q.ChangeLog, repository.ChangeLogEntry{Collection: col, ID: id, Value: b})
}
func remove(q *repository.CommitRequest, col, id string) {
	q.Entities = append(q.Entities, repository.EntityChange{Collection: col, ID: id, Delete: true})
	q.ChangeLog = append(q.ChangeLog, repository.ChangeLogEntry{Collection: col, ID: id, Delete: true})
}
func read[T any](snap repository.Snapshot, col, id string) (T, bool, error) {
	var v T
	b, ok := snap.Get(col, id)
	if ok && json.Unmarshal(b, &v) != nil {
		return v, false, apicore.InternalError()
	}
	return v, ok, failure(snap.Err())
}
func walk(snap repository.Snapshot, col string, visit func(repository.Entity) error) error {
	after := ""
	for {
		items, next := snap.List(col, repository.ListOptions{After: after, Limit: 200})
		for _, e := range items {
			if err := visit(e); err != nil {
				return err
			}
		}
		if e := snap.Err(); e != nil {
			return failure(e)
		}
		if next == "" {
			return nil
		}
		after = next
	}
}
func receiptValue[T any](snap repository.Snapshot, q *repository.CommitRequest, key string) (T, bool, error) {
	var v T
	for i := len(q.Receipts) - 1; i >= 0; i-- {
		r := q.Receipts[i]
		if r.Key == key {
			e := json.Unmarshal(r.Response, &v)
			return v, true, failure(e)
		}
	}
	r, ok := snap.Receipt(key)
	if ok && json.Unmarshal(r.Response, &v) != nil {
		return v, false, apicore.InternalError()
	}
	return v, ok, failure(snap.Err())
}
func storeReceipt(q *repository.CommitRequest, key string, v any) {
	q.Receipts = append(q.Receipts, repository.Receipt{Key: key, Response: encoded(v)})
}
