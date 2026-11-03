// Package deviceservice owns discovery, peer pairing and device management.
package deviceservice

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"sync"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/api/generated/registry"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/jobs"
	"ux-music-sidecar/internal/repository"
)

type SecretStore interface {
	Put(string, []byte) error
	Get(string) ([]byte, error)
	Delete(string) error
}
type Jobs interface {
	AcceptInCommit(context.Context, jobs.AcceptRequest, jobs.CommitExtras) (api.Job, error)
	Start(string, jobs.Runner) error
}
type Discoverer interface {
	Discover(context.Context, time.Duration) ([]Host, error)
}
type Host struct {
	DeviceID, DisplayName, Address, Fingerprint string
	Roles                                       []string
}
type Peer struct {
	Identity   api.Identity
	Credential api.DeviceCredential
}
type PeerClient interface {
	Fingerprint(context.Context, string) (string, error)
	Redeem(context.Context, string, string, api.PairingRedeem) (Peer, error)
}
type NetworkProbe interface {
	Status(context.Context) (api.NetworkStatus, error)
}
type Options struct {
	OnPeerReachable func(deviceID string)
	Repository      repository.Repository
	Clock           func() time.Time
	Random          io.Reader
	Jobs            Jobs
	Discoverer      Discoverer
	Peers           PeerClient
	Secrets         SecretStore
	Network         NetworkProbe
	TLSIdentity     TLSIdentity
	Interfaces      InterfaceLister
	TLSPin          func(context.Context) (string, error)
	HostDeviceID    func() string
}
type remembered struct {
	host Host
	at   time.Time
}
type Service struct {
	options     Options
	mu          sync.Mutex
	randomMu    sync.Mutex
	memoryMu    sync.Mutex
	memory      map[string]remembered
	cursorKey   []byte
	schemas     map[string]*openapi3.SchemaRef
	schemaError error
}

func New(o Options) *Service {
	if o.Clock == nil {
		o.Clock = time.Now
	}
	if o.Random == nil {
		o.Random = rand.Reader
	}
	if o.HostDeviceID == nil {
		o.HostDeviceID = func() string { return "" }
	}
	if o.Interfaces == nil {
		o.Interfaces = SystemInterfaces{}
	}
	s := &Service{options: o, memory: map[string]remembered{}}
	doc, e := openapi3.NewLoader().LoadFromData(registry.Spec)
	s.schemaError = e
	if e == nil {
		s.schemas = doc.Components.Schemas
	}
	return s
}
func (s *Service) validate(name string, v any) error {
	if s.schemaError != nil {
		return apicore.InternalError()
	}
	var value any
	if json.Unmarshal(raw(v), &value) != nil {
		return apicore.InvalidRequest()
	}
	if s.schemas[name] == nil || s.schemas[name].Value.VisitJSON(value) != nil {
		return apicore.InvalidRequest()
	}
	return nil
}
func raw(v any) []byte {
	b, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	return b
}
func digest(v any) string { h := sha256.Sum256(raw(v)); return hex.EncodeToString(h[:]) }
func failure(e error) error {
	if e == nil {
		return nil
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
func (s *Service) random(n int) ([]byte, error) {
	s.randomMu.Lock()
	defer s.randomMu.Unlock()
	b := make([]byte, n)
	_, e := io.ReadFull(s.options.Random, b)
	return b, failure(e)
}
func authorised(c application.Caller) error {
	if c.Principal.Kind == apicore.Local || c.Principal.Kind == apicore.Device && c.Principal.Scopes.Has("devices.manage") {
		return nil
	}
	return apicore.PermissionDenied()
}
func local(c application.Caller) error {
	if c.Principal.Kind != apicore.Local {
		return apicore.PermissionDenied()
	}
	return nil
}
func read[T any](snap repository.Snapshot, col, id string) (T, bool, error) {
	var v T
	b, ok := snap.Get(col, id)
	if snap.Err() != nil {
		return v, false, failure(snap.Err())
	}
	if ok && json.Unmarshal(b, &v) != nil {
		return v, false, apicore.InternalError()
	}
	return v, ok, nil
}
func put(q *repository.CommitRequest, col, id string, v any) {
	b := raw(v)
	q.Entities = append(q.Entities, repository.EntityChange{Collection: col, ID: id, Value: b})
	q.ChangeLog = append(q.ChangeLog, repository.ChangeLogEntry{Collection: col, ID: id, Value: b})
}
func conflict(v string) error { e := apicore.RevisionConflict(); e.CurrentRevision = v; return e }

type receipt struct {
	Hash     string
	Response json.RawMessage
}

func receiptKey(c application.Caller) string {
	return "deviceservice:" + digest([]string{string(c.Principal.Kind), c.Principal.DeviceID, c.Principal.CredentialGeneration, c.RequestID})
}
func mutate[T any](ctx context.Context, s *Service, c application.Caller, op string, input any, build func(repository.Snapshot, string, *repository.CommitRequest) (T, error)) (T, error) {
	var zero T
	if c.RequestID == "" {
		return zero, apicore.InvalidRequest()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := receiptKey(c)
	hash := digest([]any{op, input})
	for attempt := 0; attempt < 8; attempt++ {
		snap, e := s.options.Repository.Snapshot(ctx)
		if e != nil {
			return zero, failure(e)
		}
		saved, ok := snap.Receipt(key)
		if snap.Err() != nil {
			snap.Close()
			return zero, apicore.InternalError()
		}
		if ok {
			snap.Close()
			var r receipt
			if json.Unmarshal(saved.Response, &r) != nil {
				return zero, apicore.InternalError()
			}
			if r.Hash != hash {
				return zero, apicore.PreconditionFailed()
			}
			var out T
			if json.Unmarshal(r.Response, &out) != nil {
				return zero, apicore.InternalError()
			}
			return out, nil
		}
		rev, e := next(snap.Revision())
		if e != nil {
			snap.Close()
			return zero, e
		}
		q := repository.CommitRequest{ExpectedRevision: snap.Revision()}
		out, e := build(snap, rev, &q)
		if e == nil {
			e = snap.Err()
		}
		snap.Close()
		if e != nil {
			return zero, failure(e)
		}
		q.Receipts = append(q.Receipts, repository.Receipt{Key: key, Response: raw(receipt{Hash: hash, Response: raw(out)})})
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

func next(v string) (string, error) {
	n, e := strconv.ParseUint(v, 10, 64)
	if e != nil || n == ^uint64(0) {
		return "", apicore.ResourceBusy()
	}
	return strconv.FormatUint(n+1, 10), nil
}
