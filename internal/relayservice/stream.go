package relayservice

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"strconv"
	"sync"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/apihttp"
	"ux-music-sidecar/internal/application"
)

type subscriber struct {
	mu      sync.Mutex
	frames  chan []byte
	done    chan struct{}
	closed  bool
	service *Service
	relay   *relay
	lease   *lease
}

func (r *subscriber) send(b []byte) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return false
	}
	select {
	case r.frames <- b:
		return true
	default:
		return false
	}
}
func (r *subscriber) end() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.closed {
		r.closed = true
		close(r.done)
	}
}
func (r *subscriber) Close() error {
	r.end()
	s := r.service
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := r.relay.subs[r]; ok {
		delete(r.relay.subs, r)
		if len(r.relay.subs) == 0 && r.relay.run != nil {
			s.armGraceLocked(r.relay)
		}
	}
	return nil
}
func (r *subscriber) Next(ctx context.Context) ([]byte, error) {
	if !r.service.options.Clock().Before(r.lease.value.ExpiresAt) {
		r.Close()
		return nil, io.EOF
	}
	select {
	case <-r.done:
		return nil, io.EOF
	case <-r.lease.done:
		r.Close()
		return nil, io.EOF
	default:
	}
	select {
	case <-ctx.Done():
		r.Close()
		return nil, ctx.Err()
	case <-r.done:
		return nil, io.EOF
	case <-r.lease.done:
		r.Close()
		return nil, io.EOF
	case b := <-r.frames:
		select {
		case <-r.done:
			return nil, io.EOF
		case <-r.lease.done:
			r.Close()
			return nil, io.EOF
		default:
		}
		if !r.service.options.Clock().Before(r.lease.value.ExpiresAt) {
			r.Close()
			return nil, io.EOF
		}
		return append([]byte(nil), b...), nil
	}
}
func decode(req *apicore.Request) (api.ReadRelayRequest, error) {
	var q api.ReadRelayRequest
	var extra struct {
		Headers map[string]string `json:"headers"`
		Range   string            `json:"range"`
	}
	if json.Unmarshal(req.Input, &q) != nil || q.Path.Id == "" {
		return q, apicore.InvalidRequest()
	}
	_ = json.Unmarshal(req.Input, &extra)
	for k, v := range extra.Headers {
		if (k == "Range" || k == "range") && v != "" {
			return q, apicore.RangeNotSupported()
		}
	}
	if extra.Range != "" {
		return q, apicore.RangeNotSupported()
	}
	return q, nil
}
func (s *Service) verifyLocked(q api.ReadRelayRequest, p apicore.Principal, secret string) (*relay, *lease, error) {
	l := s.leases[sha256.Sum256([]byte(secret))]
	if l == nil || l.revoked {
		return nil, nil, apicore.Unauthenticated()
	}
	if !s.options.Clock().Before(l.value.ExpiresAt) {
		return nil, nil, apicore.CredentialExpired()
	}
	if l.value.AssetId != q.Path.Id {
		return nil, nil, apicore.PermissionDenied()
	}
	// An absent principal is the HTTP lease-authentication path. An authenticated
	// principal must match both the subject and its exact credential generation.
	if p.Kind != "" && p.Kind != apicore.Anonymous && (p.DeviceID != l.value.SubjectDeviceId || p.CredentialGeneration != l.value.CredentialGeneration) {
		return nil, nil, apicore.PermissionDenied()
	}
	r := s.relays[q.Path.Id]
	if r == nil || r.value.State == "stopped" {
		return nil, nil, apicore.Unauthenticated()
	}
	return r, l, nil
}
func (s *Service) VerifyLease(ctx context.Context, secret string, req *apicore.Request) (apihttp.LeaseGrant, error) {
	q, e := decode(req)
	if e != nil {
		return apihttp.LeaseGrant{}, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, l, e := s.verifyLocked(q, req.Principal, secret)
	if e != nil {
		return apihttp.LeaseGrant{}, e
	}
	return apihttp.LeaseGrant{Principal: apicore.Principal{Kind: apicore.Device, DeviceID: l.value.SubjectDeviceId, CredentialGeneration: l.value.CredentialGeneration, Scopes: apicore.ScopeSet{"media.read": {}}}, ExpiresAt: l.value.ExpiresAt, Done: l.done}, nil
}
func secret(q api.ReadRelayRequest) string {
	if q.Query != nil && q.Query.Lease != nil {
		return *q.Query.Lease
	}
	return ""
}
func (s *Service) prepareLocked(q api.ReadRelayRequest, p apicore.Principal) (*relay, *lease, error) {
	r, l, e := s.verifyLocked(q, p, secret(q))
	if e != nil {
		return nil, nil, e
	}
	if r.failure != nil {
		return nil, nil, r.failure
	}
	if r.run == nil {
		if e = s.startLocked(r); e != nil {
			r.value.State = "failed"
			r.failure = failure(e)
			return nil, nil, r.failure
		}
	}
	return r, l, nil
}
func (s *Service) ReadRelay(ctx context.Context, c application.Caller, q api.ReadRelayRequest) (api.RelayStreamDescriptor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// HTTP selects lease authentication whenever the lease query is present.
	if q.Query != nil && q.Query.Lease != nil {
		return api.RelayStreamDescriptor{}, apicore.PermissionDenied()
	}
	p := c.Principal
	if p.Kind != apicore.Device {
		return api.RelayStreamDescriptor{}, apicore.Unauthenticated()
	}
	if !p.Scopes.Has("media.read") {
		return api.RelayStreamDescriptor{}, apicore.PermissionDenied()
	}
	r := s.relays[q.Path.Id]
	if r == nil {
		return api.RelayStreamDescriptor{}, apicore.NotFound()
	}
	if s.closed || r.value.State == "stopped" {
		return api.RelayStreamDescriptor{}, apicore.Unauthenticated()
	}
	if p.DeviceID != r.value.PrimaryReceiverDeviceId {
		return api.RelayStreamDescriptor{}, apicore.PermissionDenied()
	}
	generation, paired, e := s.options.Devices.Paired(ctx, p.DeviceID)
	if e != nil {
		return api.RelayStreamDescriptor{}, failure(e)
	}
	if !paired || generation != p.CredentialGeneration {
		return api.RelayStreamDescriptor{}, apicore.PermissionDenied()
	}
	if r.failure != nil {
		return api.RelayStreamDescriptor{}, r.failure
	}
	if r.run == nil {
		if e := s.startLocked(r); e != nil {
			r.value.State = "failed"
			r.failure = failure(e)
			return api.RelayStreamDescriptor{}, r.failure
		}
	}
	lease, e := s.issue(r, generation)
	if e != nil {
		return api.RelayStreamDescriptor{}, e
	}
	return api.RelayStreamDescriptor{RelayId: r.value.RelayId, Generation: strconv.FormatUint(r.generation, 10), ContentType: "audio/aac", Lease: &lease}, nil
}
func (s *Service) OpenRelay(ctx context.Context, req *apicore.Request) (apihttp.FrameReader, error) {
	q, e := decode(req)
	if e != nil {
		return nil, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, l, e := s.prepareLocked(q, req.Principal)
	if e != nil {
		return nil, e
	}
	sub := &subscriber{frames: make(chan []byte, s.options.SubscriberBuffer), done: make(chan struct{}), service: s, relay: r, lease: l}
	r.subs[sub] = struct{}{}
	if r.timer != nil {
		r.timer.Stop()
	}
	return sub, nil
}

// RevokeSubject immediately invalidates all receiver leases and streams.
func (s *Service) RevokeSubject(id string)                { s.revoke(id, "") }
func (s *Service) RevokeGeneration(id, generation string) { s.revoke(id, generation) }
func (s *Service) revoke(id, generation string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range s.leases {
		if l.value.SubjectDeviceId == id && (generation == "" || l.value.CredentialGeneration == generation) && !l.revoked {
			l.revoked = true
			if !l.expired {
				close(l.done)
			}
			l.timer.Stop()
		}
	}
	s.detachInactiveLocked()
}

var _ apihttp.RelaySource = (*Service)(nil)
var _ apihttp.LeaseVerifier = (*Service)(nil)
