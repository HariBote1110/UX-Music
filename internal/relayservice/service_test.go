package relayservice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/apihttp"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

var ctx = context.Background()
var schemaOnce sync.Once
var schemaSpec *openapi3.T
var schemaError error

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time          { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *fakeClock) advance(d time.Duration) { c.mu.Lock(); c.now = c.now.Add(d); c.mu.Unlock() }

type sessions struct{}

func (sessions) GetPlaybackSession(context.Context, application.Caller, api.GetPlaybackSessionRequest) (api.PlaybackSession, error) {
	return api.PlaybackSession{State: "open"}, nil
}

type devices struct{}

func (devices) Paired(context.Context, string) (string, bool, error) { return "1", true, nil }

type pcm struct {
	once sync.Once
	done chan struct{}
}

func (p *pcm) Read(b []byte) (int, error) { <-p.done; return 0, io.EOF }
func (p *pcm) Close() error               { p.once.Do(func() { close(p.done) }); return nil }
func (*pcm) Format() PCMFormat            { return PCMFormat{SampleRate: 44100, Channels: 2} }

type tap struct {
	mu          sync.Mutex
	sources     []*pcm
	unavailable bool
}

func (t *tap) Open(context.Context, string) (PCMSource, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.unavailable {
		return nil, apicore.CapabilityUnavailable()
	}
	p := &pcm{done: make(chan struct{})}
	t.sources = append(t.sources, p)
	return p, nil
}

type encoded struct {
	frames chan []byte
	done   chan struct{}
	once   sync.Once
}

func (e *encoded) Next(c context.Context) ([]byte, error) {
	select {
	case <-c.Done():
		return nil, c.Err()
	case <-e.done:
		return nil, io.EOF
	case b := <-e.frames:
		return b, nil
	}
}
func (e *encoded) Close() error { e.once.Do(func() { close(e.done) }); return nil }

type encoder struct {
	mu   sync.Mutex
	runs []*encoded
}

func (e *encoder) Open(context.Context, PCMSource) (apihttp.FrameReader, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	r := &encoded{frames: make(chan []byte), done: make(chan struct{})}
	e.runs = append(e.runs, r)
	return r, nil
}
func (e *encoder) latest() *encoded { e.mu.Lock(); defer e.mu.Unlock(); return e.runs[len(e.runs)-1] }

type fixture struct {
	s      *Service
	clock  *fakeClock
	tap    *tap
	enc    *encoder
	caller application.Caller
	q      api.CreateRelayRequest
}

func setup(t *testing.T) *fixture {
	t.Helper()
	r, e := repository.Open(t.TempDir(), repository.Options{})
	if e != nil {
		t.Fatal(e)
	}
	c := &fakeClock{now: time.Now().UTC().Truncate(time.Second)}
	snap, e := r.Snapshot(ctx)
	if e != nil {
		t.Fatal(e)
	}
	n, e := strconv.ParseUint(snap.Revision(), 10, 64)
	if e != nil {
		t.Fatal(e)
	}
	revision := snap.Revision()
	snap.Close()
	device := api.Device{DeviceId: "dev_receiver", DisplayName: "Receiver", CredentialExpiresAt: c.Now().Add(365 * 24 * time.Hour), Revision: strconv.FormatUint(n+1, 10), ReportRelayDeviceIds: []string{}, Roles: []api.DeviceRoles{}, Scopes: []api.FeatureScope{}}
	valid(t, "Device", device)
	raw, _ := json.Marshal(device)
	_, e = r.Commit(ctx, repository.CommitRequest{ExpectedRevision: revision, Entities: []repository.EntityChange{{Collection: storage.Devices, ID: device.DeviceId, Value: raw}}, ChangeLog: []repository.ChangeLogEntry{{Collection: storage.Devices, ID: device.DeviceId, Value: raw}}})
	if e != nil {
		r.Close()
		t.Fatal(e)
	}
	a := &tap{}
	enc := &encoder{}
	s := New(Options{Repository: r, Clock: c.Now, Sessions: sessions{}, Devices: devices{}, HostAudio: a, EmbedAudio: a, Encoder: enc, SubscriberBuffer: 2, Grace: time.Second})
	t.Cleanup(func() { s.Close(); r.Close() })
	return &fixture{s, c, a, enc, application.Caller{Principal: apicore.LocalPrincipal(), RequestID: "create"}, api.CreateRelayRequest{Body: api.RelayCreate{SessionId: "ses_session", Source: "hostAudio", PrimaryReceiverDeviceId: "dev_receiver"}}}
}
func valid(t *testing.T, name string, v any) {
	t.Helper()
	schemaOnce.Do(func() { schemaSpec, schemaError = openapi3.NewLoader().LoadFromFile("../../api/openapi.yaml") })
	spec, e := schemaSpec, schemaError
	if e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(v)
	var x any
	json.Unmarshal(b, &x)
	if e = spec.Components.Schemas[name].Value.VisitJSON(x); e != nil {
		t.Fatalf("%s: %s: %v", name, b, e)
	}
}
func code(t *testing.T, e error, want string) {
	t.Helper()
	var a *apicore.APIError
	if !errors.As(e, &a) || a.Code != want {
		t.Fatalf("got %v, want %s", e, want)
	}
	valid(t, "ApiError", a.ErrorDTO())
}
func (f *fixture) create(t *testing.T) api.Relay {
	t.Helper()
	v, e := f.s.CreateRelay(ctx, f.caller, f.q)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "Relay", v)
	return v
}
func (f *fixture) request(v api.Relay) *apicore.Request {
	u, _ := url.Parse(v.Lease.Url)
	secret := u.Query().Get("lease")
	b, _ := json.Marshal(api.ReadRelayRequest{Path: api.ReadRelayPath{Id: v.RelayId}, Query: &api.ReadRelayQuery{Lease: &secret}})
	return &apicore.Request{Input: b, Principal: apicore.Principal{Kind: apicore.Device, DeviceID: "dev_receiver", CredentialGeneration: "1"}}
}
func (f *fixture) open(t *testing.T, v api.Relay) apihttp.FrameReader {
	t.Helper()
	r, e := f.s.OpenRelay(ctx, f.request(v))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { r.Close() })
	return r
}
func frame(payload byte) []byte {
	n := 7 + 11
	b := make([]byte, n)
	copy(b, []byte{0xff, 0xf1, 0x50, 0x80, 0, 0x1f, 0xfc})
	b[3] |= byte(n >> 11)
	b[4] = byte(n >> 3)
	b[5] |= byte(n&7) << 5
	for i := 7; i < n; i++ {
		b[i] = payload
	}
	return b
}
func next(t *testing.T, r apihttp.FrameReader) []byte {
	t.Helper()
	c, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	b, e := r.Next(c)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func emit(t *testing.T, f *fixture, b []byte) {
	t.Helper()
	select {
	case f.enc.latest().frames <- b:
	case <-time.After(time.Second):
		t.Fatal("pump did not read")
	}
}
func eventually(t *testing.T, p func() bool) {
	t.Helper()
	end := time.Now().Add(time.Second)
	for !p() {
		if time.Now().After(end) {
			t.Fatal("condition timed out")
		}
		time.Sleep(time.Millisecond)
	}
}
func TestRelayFrames(t *testing.T) {
	f := setup(t)
	v := f.create(t)
	emit(t, f, frame(0))
	eventually(t, func() bool {
		f.s.mu.Lock()
		defer f.s.mu.Unlock()
		return f.s.relays[v.RelayId].value.State == "active"
	})
	r := f.open(t, v)
	for i := 1; i < 6; i++ {
		b := frame(byte(i))
		emit(t, f, b)
		got := next(t, r)
		n := (int(got[3]&3) << 11) | (int(got[4]) << 3) | int(got[5]>>5)
		if n != len(got) || !bytes.Equal(got, b) {
			t.Fatal("incomplete or replayed frame")
		}
	}
	var q api.ReadRelayRequest
	json.Unmarshal(f.request(v).Input, &q)
	q.Query = nil
	d, e := f.s.ReadRelay(ctx, application.Caller{Principal: descriptorPrincipal(f.request(v).Principal)}, q)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "RelayStreamDescriptor", d)
}
func TestRelayRangeRejected(t *testing.T) {
	f := setup(t)
	v := f.create(t)
	req := f.request(v)
	var x map[string]any
	json.Unmarshal(req.Input, &x)
	x["headers"] = map[string]string{"range": "bytes=0-"}
	req.Input, _ = json.Marshal(x)
	_, e := f.s.OpenRelay(ctx, req)
	code(t, e, "range_not_supported")
}
func TestRelaySlowSubscriber(t *testing.T) {
	f := setup(t)
	v := f.create(t)
	slow := f.open(t, v)
	fast := f.open(t, v)
	for i := 0; i < 8; i++ {
		b := frame(byte(i))
		emit(t, f, b)
		if !bytes.Equal(next(t, fast), b) {
			t.Fatal("fast lost frame")
		}
	}
	c, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	_, e := slow.Next(c)
	if e != io.EOF {
		t.Fatal(e)
	}
}
func TestRelayGeneration(t *testing.T) {
	f := setup(t)
	v := f.create(t)
	old := f.open(t, v)
	f.s.SourceChanged(v.SessionId)
	_, e := old.Next(ctx)
	if e != io.EOF {
		t.Fatal(e)
	}
	r := f.open(t, v)
	var q api.ReadRelayRequest
	json.Unmarshal(f.request(v).Input, &q)
	q.Query = nil
	d, e := f.s.ReadRelay(ctx, application.Caller{Principal: descriptorPrincipal(f.request(v).Principal)}, q)
	if e != nil || d.Generation != "2" {
		t.Fatal(d, e)
	}
	valid(t, "RelayStreamDescriptor", d)
	emit(t, f, frame(2))
	next(t, r)
}
func TestRelayGrace(t *testing.T) {
	f := setup(t)
	v := f.create(t)
	r := f.open(t, v)
	r.Close()
	p := f.tap.sources[0]
	f.clock.advance(time.Second - time.Nanosecond)
	f.s.Sweep()
	select {
	case <-p.done:
		t.Fatal("closed early")
	default:
	}
	f.clock.advance(time.Nanosecond)
	f.s.Sweep()
	select {
	case <-p.done:
	default:
		t.Fatal("tap still open")
	}
	f.open(t, v)
	if len(f.enc.runs) != 2 {
		t.Fatal("did not restart")
	}
	var q api.ReadRelayRequest
	json.Unmarshal(f.request(v).Input, &q)
	q.Query = nil
	d, e := f.s.ReadRelay(ctx, application.Caller{Principal: descriptorPrincipal(f.request(v).Principal)}, q)
	if e != nil || d.Generation != "2" {
		t.Fatal(d, e)
	}
	valid(t, "RelayStreamDescriptor", d)
}
func TestRelayHeadless(t *testing.T) {
	f := setup(t)
	f.s.options.Headless = true
	_, e := f.s.CreateRelay(ctx, f.caller, f.q)
	code(t, e, "capability_unavailable")
	f.q.Body.Source = "officialEmbed"
	f.tap.unavailable = true
	_, e = f.s.CreateRelay(ctx, f.caller, f.q)
	code(t, e, "capability_unavailable")
}
func TestRelayLifecycle(t *testing.T) {
	f := setup(t)
	v := f.create(t)
	same := f.create(t)
	if same.Lease.Url != v.Lease.Url {
		t.Fatal("non-idempotent")
	}
	q := f.q
	q.Body.SessionId = "ses_different"
	_, e := f.s.CreateRelay(ctx, f.caller, q)
	code(t, e, "precondition_failed")
	r := f.open(t, v)
	req := f.request(v)
	req.Principal.DeviceID = "wrong"
	_, e = f.s.OpenRelay(ctx, req)
	code(t, e, "permission_denied")
	stop := api.StopRelayRequest{Path: api.StopRelayPath{Id: v.RelayId}, Body: api.RelayIdRequest{Id: v.RelayId}}
	c := f.caller
	c.RequestID = "stop"
	receipt, e := f.s.StopRelay(ctx, c, stop)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "MutationReceipt", receipt)
	_, e = r.Next(ctx)
	if e != io.EOF {
		t.Fatal(e)
	}
	_, e = f.s.OpenRelay(ctx, f.request(v))
	code(t, e, "unauthenticated")
	f.q.Body.SessionId = "ses_second"
	f.caller.RequestID = "second"
	v = f.create(t)
	r = f.open(t, v)
	f.s.SessionClosed(v.SessionId)
	_, e = r.Next(ctx)
	if e != io.EOF {
		t.Fatal(e)
	}
	_, e = f.s.OpenRelay(ctx, f.request(v))
	code(t, e, "unauthenticated")
	f.q.Body.SessionId = "ses_third"
	f.caller.RequestID = "third"
	v = f.create(t)
	f.clock.advance(301 * time.Second)
	_, e = f.s.OpenRelay(ctx, f.request(v))
	code(t, e, "credential_expired")
}
func TestRelayList(t *testing.T) {
	f := setup(t)
	for _, id := range []string{"ses_one", "ses_two", "ses_three"} {
		f.q.Body.SessionId = id
		f.caller.RequestID = id
		f.create(t)
	}
	n := 2
	q := api.ListRelaysRequest{Query: &api.ListRelaysQuery{Limit: &n}}
	p, e := f.s.ListRelays(ctx, f.caller, q)
	if e != nil || len(p.Items) != 2 || p.NextCursor == nil {
		t.Fatal(p, e)
	}
	valid(t, "RelayPage", p)
	snap, _ := f.s.options.Repository.Snapshot(ctx)
	entries, _ := snap.ChangeLog("", 200)
	if p.Revision != snap.Revision() || p.EventWatermark != entries[len(entries)-1].Sequence {
		t.Fatal("incorrect snapshot metadata")
	}
	snap.Close()
	q.Query.Cursor = p.NextCursor
	p, e = f.s.ListRelays(ctx, f.caller, q)
	if e != nil || len(p.Items) != 1 {
		t.Fatal(p, e)
	}
	valid(t, "RelayPage", p)
	c := f.caller
	c.Principal.DeviceID = "other"
	_, e = f.s.ListRelays(ctx, c, q)
	code(t, e, "cursor_expired")
	n = 1
	_, e = f.s.ListRelays(ctx, f.caller, q)
	code(t, e, "cursor_expired")
}

func TestRelayLeaseAuthentication(t *testing.T) {
	f := setup(t)
	v := f.create(t)
	req := f.request(v)
	var q api.ReadRelayRequest
	json.Unmarshal(req.Input, &q)
	req.Principal = apicore.Principal{Kind: apicore.Anonymous}
	grant, e := f.s.VerifyLease(ctx, *q.Query.Lease, req)
	if e != nil {
		t.Fatal(e)
	}
	if grant.Principal.DeviceID != v.PrimaryReceiverDeviceId || grant.Principal.CredentialGeneration != "1" {
		t.Fatal(grant)
	}
	req.Principal = grant.Principal
	req.Principal.CredentialGeneration = "2"
	_, e = f.s.OpenRelay(ctx, req)
	code(t, e, "permission_denied")
	req.Principal = grant.Principal
	r, e := f.s.OpenRelay(ctx, req)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	f.s.RevokeGeneration(v.PrimaryReceiverDeviceId, "1")
	_, e = r.Next(ctx)
	if e != io.EOF {
		t.Fatal(e)
	}
	_, e = f.s.OpenRelay(ctx, req)
	code(t, e, "unauthenticated")
}
func TestRelayFailure(t *testing.T) {
	f := setup(t)
	v := f.create(t)
	r := f.open(t, v)
	emit(t, f, []byte{0xff})
	eventually(t, func() bool {
		f.s.mu.Lock()
		defer f.s.mu.Unlock()
		return f.s.relays[v.RelayId].value.State == "failed"
	})
	_, e := r.Next(ctx)
	if e != io.EOF {
		t.Fatal(e)
	}
	_, e = f.s.OpenRelay(ctx, f.request(v))
	code(t, e, "media_format_unavailable")
	f.s.SourceChanged(v.SessionId)
	f.open(t, v)
}
func TestRelayNoPersistentMutation(t *testing.T) {
	f := setup(t)
	before, _ := f.s.options.Repository.Snapshot(ctx)
	revision := before.Revision()
	before.Close()
	v := f.create(t)
	f.caller.RequestID = "renew"
	renewed := f.create(t)
	if renewed.RelayId != v.RelayId || renewed.Lease.Url == v.Lease.Url {
		t.Fatal("renewal failed")
	}
	r := f.open(t, v)
	r.Close()
	f.caller.RequestID = ""
	_, e := f.s.CreateRelay(ctx, f.caller, f.q)
	code(t, e, "invalid_request")
	after, _ := f.s.options.Repository.Snapshot(ctx)
	defer after.Close()
	if after.Revision() != revision {
		t.Fatal("relay committed persistent state")
	}
}
func TestRelayConcurrentLifecycle(t *testing.T) {
	f := setup(t)
	v := f.create(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				r, e := f.s.OpenRelay(ctx, f.request(v))
				if e == nil {
					r.Close()
				}
				f.s.SourceChanged(v.SessionId)
				f.s.Sweep()
			}
		}()
	}
	wg.Wait()
	f.s.SessionClosed(v.SessionId)
}

func TestRelaySecretStorage(t *testing.T) {
	f := setup(t)
	v := f.create(t)
	u, _ := url.Parse(v.Lease.Url)
	secret := []byte(u.Query().Get("lease"))
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	for _, l := range f.s.leases {
		if bytes.Contains([]byte(l.value.Url), secret) {
			t.Fatal("lease table retained secret")
		}
	}
	if bytes.Contains([]byte(f.s.relays[v.RelayId].value.Lease.Url), secret) {
		t.Fatal("registry retained plaintext secret")
	}
	for _, receipt := range f.s.receipts {
		if bytes.Contains(receipt.result, secret) {
			t.Fatal("receipt retained plaintext secret")
		}
	}
}

func TestRelayLeaseTTLContract(t *testing.T) {
	if _, ok := reflect.TypeOf(Options{}).FieldByName("LeaseTTL"); ok {
		t.Fatal("internal LeaseTTL remains configurable")
	}
	f := setup(t)
	v := f.create(t)
	if v.Lease.TtlSeconds != 300 || !v.Lease.ExpiresAt.Equal(f.clock.Now().Add(300*time.Second)) {
		t.Fatal("relay TTL is not fixed")
	}
}
func TestRelayExpiryAndFrameIsolation(t *testing.T) {
	f := setup(t)
	v := f.create(t)
	a := f.open(t, v)
	b := f.open(t, v)
	want := frame(4)
	emit(t, f, want)
	got := next(t, a)
	got[len(got)-1]++
	if !bytes.Equal(next(t, b), want) {
		t.Fatal("readers shared mutable frame")
	}
	f.clock.advance(300 * time.Second)
	f.s.Sweep()
	_, e := a.Next(ctx)
	if e != io.EOF {
		t.Fatal(e)
	}
	_, e = b.Next(ctx)
	if e != io.EOF {
		t.Fatal(e)
	}
}

func TestRelayInactiveLeaseReleasesTap(t *testing.T) {
	for _, reason := range []string{"expired", "revoked"} {
		t.Run(reason, func(t *testing.T) {
			f := setup(t)
			v := f.create(t)
			r := f.open(t, v)
			p := f.tap.sources[0]
			if reason == "expired" {
				f.clock.advance(300 * time.Second)
				f.s.Sweep()
			} else {
				f.s.RevokeSubject(v.PrimaryReceiverDeviceId)
			}
			// A disconnected receiver need not call Next again to release its tap.
			f.s.mu.Lock()
			remaining := len(f.s.relays[v.RelayId].subs)
			f.s.mu.Unlock()
			if remaining != 0 {
				t.Fatalf("inactive lease retained %d subscribers", remaining)
			}
			select {
			case <-p.done:
				t.Fatal("tap closed before grace")
			default:
			}
			f.clock.advance(time.Second)
			f.s.Sweep()
			select {
			case <-p.done:
			default:
				t.Fatal("inactive receiver retained tap after grace")
			}
			if _, e := r.Next(ctx); e != io.EOF {
				t.Fatal(e)
			}
		})
	}
}

func TestRelayDescriptorLease(t *testing.T) {
	f := setup(t)
	v := f.create(t)
	receiver := application.Caller{Principal: apicore.Principal{Kind: apicore.Device, DeviceID: v.PrimaryReceiverDeviceId, CredentialGeneration: v.Lease.CredentialGeneration, Scopes: apicore.ScopeSet{"media.read": {}}}}
	q := api.ReadRelayRequest{Path: api.ReadRelayPath{Id: v.RelayId}}
	f.clock.advance(time.Second)
	d, e := f.s.ReadRelay(ctx, receiver, q)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "RelayStreamDescriptor", d)
	if d.Lease == nil || d.Lease.LeaseId == v.Lease.LeaseId || d.Lease.TtlSeconds != 300 || !d.Lease.ExpiresAt.Equal(f.clock.Now().Add(300*time.Second)) {
		t.Fatal("descriptor did not issue a fresh fixed lease")
	}
	again, e := f.s.ReadRelay(ctx, receiver, q)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "RelayStreamDescriptor", again)
	if again.Lease == nil || again.Lease.LeaseId == d.Lease.LeaseId {
		t.Fatal("descriptor reused a lease")
	}
	old := f.request(v)
	if _, e = f.s.VerifyLease(ctx, secretFrom(v.Lease.Url), old); e != nil {
		t.Fatal("old lease revoked early", e)
	}
	leaseOnly := api.ReadRelayRequest{}
	if e = json.Unmarshal(old.Input, &leaseOnly); e != nil {
		t.Fatal(e)
	}
	grant, e := f.s.VerifyLease(ctx, secretFrom(v.Lease.Url), old)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := f.s.ReadRelay(ctx, application.Caller{Principal: grant.Principal}, leaseOnly); e == nil {
		t.Fatal("lease-authenticated principal obtained a fresh lease")
	}
	for _, p := range []apicore.Principal{
		{Kind: apicore.Anonymous},
		{Kind: apicore.Device, DeviceID: receiver.Principal.DeviceID, CredentialGeneration: receiver.Principal.CredentialGeneration},
		{Kind: apicore.Device, DeviceID: "dev_other", CredentialGeneration: receiver.Principal.CredentialGeneration, Scopes: receiver.Principal.Scopes},
		{Kind: apicore.Device, DeviceID: receiver.Principal.DeviceID, CredentialGeneration: "stale", Scopes: receiver.Principal.Scopes},
	} {
		_, e := f.s.ReadRelay(ctx, application.Caller{Principal: p}, q)
		want := "permission_denied"
		if p.Kind == apicore.Anonymous {
			want = "unauthenticated"
		}
		code(t, e, want)
	}
	f.clock.advance(v.Lease.ExpiresAt.Sub(f.clock.Now()))
	f.s.Sweep()
	if _, e = f.s.VerifyLease(ctx, secretFrom(v.Lease.Url), old); e == nil {
		t.Fatal("old lease did not expire")
	}
	renewed := v
	renewed.Lease = *d.Lease
	if _, e = f.s.VerifyLease(ctx, secretFrom(d.Lease.Url), f.request(renewed)); e != nil {
		t.Fatal("new lease expired with old lease", e)
	}
}
func secretFrom(raw string) string { u, _ := url.Parse(raw); return u.Query().Get("lease") }

func TestRelayCreateAfterFailureRestarts(t *testing.T) {
	f := setup(t)
	v := f.create(t)
	r := f.open(t, v)
	emit(t, f, []byte{0xff})
	eventually(t, func() bool {
		f.s.mu.Lock()
		defer f.s.mu.Unlock()
		return f.s.relays[v.RelayId].value.State == "failed"
	})
	r.Close()
	f.enc.mu.Lock()
	runs := len(f.enc.runs)
	f.enc.mu.Unlock()
	f.caller.RequestID = "create-again"
	again := f.create(t)
	if again.RelayId != v.RelayId {
		t.Fatalf("relay replaced: %s, want %s", again.RelayId, v.RelayId)
	}
	eventually(t, func() bool {
		f.enc.mu.Lock()
		defer f.enc.mu.Unlock()
		return len(f.enc.runs) > runs
	})
	stream := f.open(t, again)
	b := frame(7)
	emit(t, f, b)
	if got := next(t, stream); !bytes.Equal(got, b) {
		t.Fatal("restarted relay did not deliver frames")
	}
}

func TestRelayListLimitRepresentationIsCanonical(t *testing.T) {
	f := setup(t)
	for i := 0; i < 101; i++ {
		id := "ses_" + strconv.Itoa(i)
		f.q.Body.SessionId = id
		f.caller.RequestID = id
		f.create(t)
	}
	// First page with the limit omitted (effective limit 100).
	p, e := f.s.ListRelays(ctx, f.caller, api.ListRelaysRequest{})
	if e != nil || len(p.Items) != 100 || p.NextCursor == nil {
		t.Fatalf("first page: %d items, err %v", len(p.Items), e)
	}
	valid(t, "RelayPage", p)
	// Resume with the same limit spelled out explicitly.
	n := 100
	q := api.ListRelaysRequest{Query: &api.ListRelaysQuery{Limit: &n, Cursor: p.NextCursor}}
	p, e = f.s.ListRelays(ctx, f.caller, q)
	if e != nil {
		t.Fatalf("resumed page rejected: %v", e)
	}
	if len(p.Items) != 1 || p.NextCursor != nil {
		t.Fatalf("resumed page: %d items", len(p.Items))
	}
	valid(t, "RelayPage", p)
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("no entropy") }

func TestSealingFailureDoesNotPanic(t *testing.T) {
	s := New(Options{Random: failingReader{}})
	if s.initialError == nil {
		t.Fatal("expected an initialisation error")
	}
	if got := s.seal([]byte("secret")); got != nil {
		t.Fatalf("seal = %v, want nil", got)
	}
	if got := s.unseal([]byte("sealed data")); got != nil {
		t.Fatalf("unseal = %v, want nil", got)
	}
}

func descriptorPrincipal(p apicore.Principal) apicore.Principal {
	p.Scopes = apicore.ScopeSet{"media.read": {}}
	return p
}
