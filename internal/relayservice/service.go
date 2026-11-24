// Package relayservice carries host-produced audio to a primary receiver.
package relayservice

import (
	"context"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"sync"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/apihttp"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
)

// PCMSource supplies interleaved f32le samples. Close must unblock Read.
type PCMFormat struct{ SampleRate, Channels int }
type PCMSource interface {
	io.ReadCloser
	Format() PCMFormat
}
type AudioTap interface {
	Open(context.Context, string) (PCMSource, error)
}

// Encoder returns complete ADTS frames. Close must unblock Next and reap workers.
type Encoder interface {
	Open(context.Context, PCMSource) (apihttp.FrameReader, error)
}
type SessionReader interface {
	GetPlaybackSession(context.Context, application.Caller, api.GetPlaybackSessionRequest) (api.PlaybackSession, error)
}

// Paired returns the current credential generation and excludes revoked devices.
type DeviceChecker interface {
	Paired(context.Context, string) (generation string, paired bool, err error)
}
type Options struct {
	Repository                   repository.Repository
	Clock                        func() time.Time
	Random                       io.Reader
	Sessions                     SessionReader
	Devices                      DeviceChecker
	HostAudio, EmbedAudio        AudioTap
	Encoder                      Encoder
	Headless                     bool
	RingFrames, SubscriberBuffer int
	Grace                        time.Duration
}

const relayLeaseTTL = 300 * time.Second

type receipt struct {
	input  [32]byte
	result []byte
}
type lease struct {
	value            api.MediaLease
	done             chan struct{}
	expired, revoked bool
	timer            *time.Timer
}
type relay struct {
	value      api.Relay
	url        []byte
	owner      string
	source     api.RelayCreateSource
	generation uint64
	run        *run
	subs       map[*subscriber]struct{}
	idle       time.Time
	timer      *time.Timer
	failure    *apicore.APIError
	ring       [][]byte
	ringNext   int
}
type run struct {
	cancel context.CancelFunc
	pcm    PCMSource
	frames apihttp.FrameReader
	once   sync.Once
}

func (r *run) close() { r.once.Do(func() { r.cancel(); r.pcm.Close(); r.frames.Close() }) }

type Service struct {
	options      Options
	mu           sync.Mutex
	relays       map[string]*relay
	sessions     map[string]*relay
	leases       map[[32]byte]*lease
	receipts     map[string]receipt
	cursors      map[string]cursor
	closed       bool
	sealed       cipher.AEAD
	sealSequence uint64
	initialError error
	wg           sync.WaitGroup
}

func New(o Options) *Service {
	if o.Clock == nil {
		o.Clock = time.Now
	}
	if o.Random == nil {
		o.Random = rand.Reader
	}
	if o.Grace <= 0 {
		o.Grace = 10 * time.Second
	}
	if o.SubscriberBuffer <= 0 {
		o.SubscriberBuffer = 64
	}
	if o.RingFrames <= 0 {
		o.RingFrames = 512
	}
	service := &Service{options: o, relays: map[string]*relay{}, sessions: map[string]*relay{}, leases: map[[32]byte]*lease{}, receipts: map[string]receipt{}, cursors: map[string]cursor{}}
	service.initialiseSealing()
	return service
}
func failure(e error) *apicore.APIError {
	var a *apicore.APIError
	if errors.As(e, &a) {
		return a
	}
	return apicore.CapabilityUnavailable()
}
func subject(c application.Caller) string {
	b, _ := json.Marshal([]any{c.Principal.Kind, c.Principal.DeviceID, c.Principal.CredentialGeneration})
	return string(b)
}
func fingerprint(v any) [32]byte { b, _ := json.Marshal(v); return sha256.Sum256(b) }
func (s *Service) replay(c application.Caller, op string, q, out any) (string, bool, error) {
	if c.RequestID == "" {
		return "", false, apicore.InvalidRequest()
	}
	key := subject(c) + "/" + c.RequestID
	if r, ok := s.receipts[key]; ok {
		if r.input != fingerprint([]any{op, q}) {
			return key, false, apicore.PreconditionFailed()
		}
		if json.Unmarshal(s.unseal(r.result), out) != nil {
			return key, false, apicore.InternalError()
		}
		return key, true, nil
	}
	return key, false, nil
}
func (s *Service) remember(key, op string, q, v any) {
	b, _ := json.Marshal(v)
	s.receipts[key] = receipt{fingerprint([]any{op, q}), s.seal(b)}
}
func (s *Service) token() (string, error) {
	if s.initialError != nil {
		var typed *apicore.APIError
		if errors.As(s.initialError, &typed) {
			return "", typed
		}
		return "", apicore.InternalError()
	}
	var b [32]byte
	if _, e := io.ReadFull(s.options.Random, b[:]); e != nil {
		return "", apicore.InternalError()
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}
func (s *Service) issue(r *relay, generation string) (api.MediaLease, error) {
	secret, e := s.token()
	if e != nil {
		return api.MediaLease{}, e
	}
	hash := sha256.Sum256([]byte(secret))
	if s.leases[hash] != nil {
		return api.MediaLease{}, apicore.InternalError()
	}
	v := api.MediaLease{LeaseId: "lse_" + base64.RawURLEncoding.EncodeToString(hash[:16]), AssetId: r.value.RelayId, RenditionId: "live", SubjectDeviceId: r.value.PrimaryReceiverDeviceId, CredentialGeneration: generation, ExpiresAt: s.options.Clock().Add(relayLeaseTTL), TtlSeconds: api.MediaLeaseTtlSeconds(relayLeaseTTL / time.Second), Renewable: true, Etag: `"` + strconv.FormatUint(r.generation, 10) + `"`, Url: "/v1/relays/" + r.value.RelayId + "/stream?lease=" + secret}
	stored := v
	stored.Url = ""
	l := &lease{value: stored, done: make(chan struct{})}
	s.leases[hash] = l
	l.timer = time.AfterFunc(relayLeaseTTL, s.Sweep)
	return v, nil
}
func (s *Service) CreateRelay(ctx context.Context, c application.Caller, q api.CreateRelayRequest) (api.Relay, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out api.Relay
	key, ok, e := s.replay(c, "createRelay", q, &out)
	if e != nil || ok {
		return out, e
	}
	if s.closed {
		return out, apicore.CapabilityUnavailable()
	}
	if q.Body.SessionId == "" || q.Body.PrimaryReceiverDeviceId == "" || (q.Body.Source != "hostAudio" && q.Body.Source != "officialEmbed") {
		return out, apicore.InvalidRequest()
	}
	if s.options.Sessions == nil || s.options.Devices == nil {
		return out, apicore.CapabilityUnavailable()
	}
	session, e := s.options.Sessions.GetPlaybackSession(ctx, c, api.GetPlaybackSessionRequest{Path: api.GetPlaybackSessionPath{Id: q.Body.SessionId}})
	if e != nil {
		return out, failure(e)
	}
	if session.State != "open" {
		return out, apicore.NotFound()
	}
	generation, paired, e := s.options.Devices.Paired(ctx, q.Body.PrimaryReceiverDeviceId)
	if e != nil {
		return out, failure(e)
	}
	if !paired {
		return out, apicore.NotFound()
	}
	if generation == "" {
		return out, apicore.InternalError()
	}
	r := s.sessions[q.Body.SessionId]
	if r != nil && r.value.State != "stopped" {
		if r.owner != subject(c) {
			return out, apicore.PermissionDenied()
		}
		if r.source != q.Body.Source || r.value.PrimaryReceiverDeviceId != q.Body.PrimaryReceiverDeviceId {
			return out, apicore.PreconditionFailed()
		}
		// A relay whose pump failed (or whose run was halted after an idle
		// grace period) has no producer. Start a fresh run, as the read paths
		// do, instead of issuing a lease for a relay that can never stream.
		if r.run == nil {
			if e = s.startLocked(r); e != nil {
				return out, e
			}
		}
	}
	if r == nil || r.value.State == "stopped" {
		id, e := s.token()
		if e != nil {
			return out, e
		}
		r = &relay{value: api.Relay{RelayId: "rly_" + id, SessionId: q.Body.SessionId, PrimaryReceiverDeviceId: q.Body.PrimaryReceiverDeviceId, State: "starting"}, source: q.Body.Source, owner: subject(c), subs: map[*subscriber]struct{}{}}
		if e = s.startLocked(r); e != nil {
			return out, e
		}
		s.relays[r.value.RelayId] = r
		s.sessions[q.Body.SessionId] = r
	}
	l, e := s.issue(r, generation)
	if e != nil {
		if r.value.Lease.LeaseId == "" {
			s.stopLocked(r)
			delete(s.relays, r.value.RelayId)
			delete(s.sessions, r.value.SessionId)
		}
		return out, e
	}
	r.url = s.seal([]byte(l.Url))
	r.value.Lease = l
	r.value.Lease.Url = ""
	out = r.value
	out.Lease.Url = l.Url
	s.remember(key, "createRelay", q, out)
	return out, nil
}
func (s *Service) startLocked(r *relay) error {
	tap := s.options.HostAudio
	if r.source == "officialEmbed" {
		tap = s.options.EmbedAudio
	} else if s.options.Headless {
		return apicore.CapabilityUnavailable()
	}
	if tap == nil || s.options.Encoder == nil {
		return apicore.CapabilityUnavailable()
	}
	ctx, cancel := context.WithCancel(context.Background())
	pcm, e := tap.Open(ctx, r.value.SessionId)
	if e != nil {
		cancel()
		return failure(e)
	}
	frames, e := s.options.Encoder.Open(ctx, pcm)
	if e != nil {
		cancel()
		pcm.Close()
		return failure(e)
	}
	r.generation++
	r.failure = nil
	r.value.State = "starting"
	run := &run{cancel: cancel, pcm: pcm, frames: frames}
	r.run = run
	r.ring = make([][]byte, s.options.RingFrames)
	r.ringNext = 0
	s.armGraceLocked(r)
	s.wg.Add(1)
	go s.pump(ctx, r, run)
	return nil
}
func (s *Service) armGraceLocked(r *relay) {
	if r.timer != nil {
		r.timer.Stop()
	}
	r.idle = s.options.Clock().Add(s.options.Grace)
	r.timer = time.AfterFunc(s.options.Grace, s.Sweep)
}
func (s *Service) pump(ctx context.Context, r *relay, run *run) {
	defer s.wg.Done()
	defer run.close()
	for {
		b, e := run.frames.Next(ctx)
		if e == nil && !validADTS(b) {
			e = apicore.MediaFormatUnavailable()
		}
		s.mu.Lock()
		if r.run != run {
			s.mu.Unlock()
			return
		}
		if e != nil {
			r.run = nil
			r.ring = nil
			r.failure = failure(e)
			r.value.State = "failed"
			s.detachLocked(r)
			s.mu.Unlock()
			return
		}
		r.value.State = "active"
		b = append([]byte(nil), b...)
		r.ring[r.ringNext] = b
		r.ringNext = (r.ringNext + 1) % len(r.ring)
		subs := make([]*subscriber, 0, len(r.subs))
		for sub := range r.subs {
			subs = append(subs, sub)
		}
		s.mu.Unlock()
		for _, sub := range subs {
			if !sub.send(b) {
				sub.Close()
			}
		}
	}
}
func validADTS(b []byte) bool {
	if len(b) < 7 || b[0] != 0xff || b[1]&0xf6 != 0xf0 || (b[2]>>2)&15 > 12 {
		return false
	}
	n := int(b[3]&3)<<11 | int(b[4])<<3 | int(b[5]>>5)
	header := 7
	if b[1]&1 == 0 {
		header = 9
	}
	return n == len(b) && n >= header
}
func (s *Service) detachLocked(r *relay) {
	for sub := range r.subs {
		sub.end()
	}
	r.subs = map[*subscriber]struct{}{}
}

// Detach inactive leases without waiting for another read from the receiver.
func (s *Service) detachInactiveLocked() {
	for _, r := range s.relays {
		removed := false
		for sub := range r.subs {
			if sub.lease.expired || sub.lease.revoked {
				sub.end()
				delete(r.subs, sub)
				removed = true
			}
		}
		if removed && len(r.subs) == 0 && r.run != nil {
			s.armGraceLocked(r)
		}
	}
}
func (s *Service) haltLocked(r *relay) {
	r.ring = nil
	if r.timer != nil {
		r.timer.Stop()
	}
	s.detachLocked(r)
	if r.run != nil {
		run := r.run
		r.run = nil
		run.close()
	}
}
func (s *Service) stopLocked(r *relay) {
	s.haltLocked(r)
	r.value.State = "stopped"
	for _, l := range s.leases {
		if l.value.AssetId == r.value.RelayId && !l.revoked {
			l.revoked = true
			if !l.expired {
				close(l.done)
			}
			if l.timer != nil {
				l.timer.Stop()
			}
		}
	}
}
func (s *Service) StopRelay(ctx context.Context, c application.Caller, q api.StopRelayRequest) (api.MutationReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out api.MutationReceipt
	key, ok, e := s.replay(c, "stopRelay", q, &out)
	if e != nil || ok {
		return out, e
	}
	if q.Path.Id == "" || q.Path.Id != q.Body.Id {
		return out, apicore.InvalidRequest()
	}
	r := s.relays[q.Path.Id]
	if r == nil {
		return out, apicore.NotFound()
	}
	if r.owner != subject(c) {
		return out, apicore.PermissionDenied()
	}
	snap, e := s.options.Repository.Snapshot(ctx)
	if e != nil {
		return out, apicore.InternalError()
	}
	defer snap.Close()
	if snap.Err() != nil {
		return out, apicore.InternalError()
	}
	s.stopLocked(r)
	out = api.MutationReceipt{RequestId: c.RequestID, AcceptedRevision: snap.Revision(), CommitId: r.value.RelayId}
	s.remember(key, "stopRelay", q, out)
	return out, nil
}

// SessionClosed is called by the playback core after a session closes.
func (s *Service) SessionClosed(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.sessions[id]; r != nil {
		s.stopLocked(r)
	}
}

// SourceChanged ends old streams; the next read opens the new source generation.
// Embed End, epoch changes and tap replacement must call this hook.
func (s *Service) SourceChanged(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.sessions[id]; r != nil && r.value.State != "stopped" {
		s.haltLocked(r)
		r.failure = nil
	}
}

// Sweep applies injected-clock deadlines, and is also invoked by real timers.
func (s *Service) Sweep() {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.options.Clock()
	for _, l := range s.leases {
		if !l.expired && !l.revoked && !now.Before(l.value.ExpiresAt) {
			l.expired = true
			close(l.done)
		}
	}
	s.detachInactiveLocked()
	for _, r := range s.relays {
		if len(r.subs) == 0 && r.run != nil && !now.Before(r.idle) {
			s.haltLocked(r)
			r.value.State = "active"
		}
	}
	for key, c := range s.cursors {
		if !now.Before(c.expires) {
			delete(s.cursors, key)
		}
	}
}
func (s *Service) Close() error {
	s.mu.Lock()
	s.closed = true
	for _, r := range s.relays {
		s.stopLocked(r)
	}
	s.mu.Unlock()
	s.wg.Wait()
	return nil
}
