// Package pairingservice owns invitations, device credentials and host TLS identity.
package pairingservice

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/netip"
	"sort"
	"strconv"
	"sync"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
)

type SecretStore interface {
	Put(ref string, data []byte) error
	Get(ref string) ([]byte, error)
	Delete(ref string) error
}
type DeviceRevoker interface{ RevokeDevice(deviceID string) }

// LANStatus reports the LAN listener this process owns (port and addresses; port 0 while not listening).
// It is the same probe getNetworkStatus reads, so the QR hosts and port agree with it.
type LANStatus interface {
	Status(context.Context) (api.NetworkStatus, error)
}
type Options struct {
	Repository   repository.Repository
	Clock        func() time.Time
	Random       io.Reader
	Secrets      SecretStore
	Revoker      DeviceRevoker
	HostDeviceID func() string
	// Network is nil when no LAN listener is wired; pairingUri is then never filled.
	Network LANStatus
}
type Service struct {
	options Options
	// Serialises local transactions, sessions and TLS creation; repository revisions
	// still arbitrate against other services and processes.
	mu              sync.Mutex
	randomMu        sync.Mutex
	cursorKey       []byte
	sessions        map[string]session
	limiterMu       sync.Mutex
	attempts        map[netip.Addr][]time.Time
	verifierMu      sync.Mutex
	indexRevision   string
	credentialIndex map[string]api.CredentialRecord
}
type session struct {
	DTO          api.PairingSession
	InvitationID string
	Candidate    api.DeviceCandidate
	Nonce        string
}

func New(o Options) *Service {
	if o.Clock == nil {
		o.Clock = time.Now
	}
	if o.Random == nil {
		o.Random = rand.Reader
	}
	if o.HostDeviceID == nil {
		o.HostDeviceID = func() string { return "dev_host" }
	}
	return &Service{options: o, sessions: map[string]session{}, attempts: map[netip.Addr][]time.Time{}}
}

type sourceAddressKey struct{}

func WithSourceAddress(ctx context.Context, address netip.Addr) context.Context {
	return context.WithValue(ctx, sourceAddressKey{}, address.Unmap())
}
func (s *Service) limit(ctx context.Context) error {
	address, ok := ctx.Value(sourceAddressKey{}).(netip.Addr)
	if !ok || !address.IsValid() {
		return nil
	}
	s.limiterMu.Lock()
	defer s.limiterMu.Unlock()
	now := s.options.Clock()
	for addr, times := range s.attempts {
		i := 0
		for i < len(times) && !times[i].After(now.Add(-time.Minute)) {
			i++
		}
		if i == len(times) {
			delete(s.attempts, addr)
		} else {
			s.attempts[addr] = times[i:]
		}
	}
	total := 0
	var oldest time.Time
	for _, times := range s.attempts {
		total += len(times)
		if len(times) > 0 && (oldest.IsZero() || times[0].Before(oldest)) {
			oldest = times[0]
		}
	}
	if total >= 60 {
		e := apicore.RateLimited()
		e.RetryAfter = oldest.Add(time.Minute).Sub(now)
		return e
	}
	times := s.attempts[address]
	if len(times) >= 10 {
		e := apicore.RateLimited()
		e.RetryAfter = times[0].Add(time.Minute).Sub(now)
		return e
	}
	s.attempts[address] = append(times, now)
	return nil
}

type randomReader struct{ service *Service }

func (r randomReader) Read(b []byte) (int, error) {
	r.service.randomMu.Lock()
	defer r.service.randomMu.Unlock()
	return r.service.options.Random.Read(b)
}
func (s *Service) random(n int) ([]byte, error) {
	b := make([]byte, n)
	_, e := io.ReadFull(randomReader{s}, b)
	return b, failure(e)
}
func raw(v any) []byte {
	b, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	return b
}
func hashBytes(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func digest(v any) string       { return hashBytes(raw(v)) }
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
func next(v string) (string, error) {
	n, e := strconv.ParseUint(v, 10, 64)
	if e != nil || n == math.MaxUint64 {
		return "", apicore.ResourceBusy()
	}
	return strconv.FormatUint(n+1, 10), nil
}
func conflict(v string) *apicore.APIError {
	e := apicore.RevisionConflict()
	e.CurrentRevision = v
	return e
}
func local(c application.Caller, scope string) error {
	if c.Principal.Kind != apicore.Local || !c.Principal.Scopes.Has(scope) {
		return apicore.PermissionDenied()
	}
	return nil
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
func all[T any](snap repository.Snapshot, col string) ([]T, error) {
	out := []T{}
	after := ""
	for {
		entities, more := snap.List(col, repository.ListOptions{After: after, Limit: 1000})
		if e := snap.Err(); e != nil {
			return nil, failure(e)
		}
		for _, entity := range entities {
			var v T
			if json.Unmarshal(entity.Value, &v) != nil {
				return nil, apicore.InternalError()
			}
			out = append(out, v)
		}
		if more == "" {
			return out, nil
		}
		after = more
	}
}
func put(q *repository.CommitRequest, col, id string, v any) {
	b := raw(v)
	q.Entities = append(q.Entities, repository.EntityChange{Collection: col, ID: id, Value: b})
	q.ChangeLog = append(q.ChangeLog, repository.ChangeLogEntry{Collection: col, ID: id, Value: b})
}
func scopes(c []api.FeatureScope) apicore.ScopeSet {
	out := apicore.ScopeSet{}
	for _, v := range c {
		out[string(v)] = struct{}{}
	}
	return out
}
func grant(input *[]api.FeatureScope) ([]api.FeatureScope, error) {
	allowed := apicore.DefaultDeviceGrant()
	out := []api.FeatureScope{}
	if input == nil {
		for scope := range allowed {
			out = append(out, api.FeatureScope(scope))
		}
	} else {
		seen := map[api.FeatureScope]bool{}
		for _, scope := range *input {
			if !allowed.Has(string(scope)) {
				return nil, apicore.InvalidRequest()
			}
			if !seen[scope] {
				out = append(out, scope)
				seen[scope] = true
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}
