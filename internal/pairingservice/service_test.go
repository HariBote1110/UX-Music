package pairingservice

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net/netip"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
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
var _ application.PairingService = (*Service)(nil)
var _ apihttp.CredentialVerifier = (*Service)(nil)

type memorySecrets struct {
	mu      sync.Mutex
	entries map[string][]byte
}

func (m *memorySecrets) Put(k string, b []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.entries[k] = bytes.Clone(b)
	return nil
}
func (m *memorySecrets) Get(k string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.entries[k]
	if !ok {
		return nil, os.ErrNotExist
	}
	return bytes.Clone(b), nil
}
func (m *memorySecrets) Delete(k string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.entries, k)
	return nil
}

type observedRepo struct {
	repository.Repository
	mu              sync.Mutex
	commits         []repository.CommitRequest
	fail            bool
	conflicts       int
	snapshots       atomic.Int64
	credentialLists atomic.Int64
}

func (r *observedRepo) Commit(c context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fail {
		return repository.CommitResult{}, errors.New("injected failure")
	}
	if r.conflicts > 0 {
		r.conflicts--
		return repository.CommitResult{}, repository.ErrRevisionConflict
	}
	res, e := r.Repository.Commit(c, q)
	if e == nil {
		r.commits = append(r.commits, q)
	}
	return res, e
}

type observedSnapshot struct {
	repository.Snapshot
	credentialLists *atomic.Int64
}

func (s observedSnapshot) List(collection string, options repository.ListOptions) ([]repository.Entity, string) {
	if collection == storage.Credentials {
		s.credentialLists.Add(1)
	}
	return s.Snapshot.List(collection, options)
}
func (r *observedRepo) Snapshot(ctx context.Context) (repository.Snapshot, error) {
	r.snapshots.Add(1)
	snap, err := r.Repository.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	return observedSnapshot{Snapshot: snap, credentialLists: &r.credentialLists}, nil
}

type fixture struct {
	s       *Service
	r       *observedRepo
	secrets *memorySecrets
	now     atomic.Int64
	ids     atomic.Int64
	revoked atomic.Int64
}
type revokerFunc func(string)

func (f revokerFunc) RevokeDevice(id string) { f(id) }
func newFixture(t *testing.T) *fixture {
	t.Helper()
	r, e := repository.Open(t.TempDir(), repository.Options{})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { r.Close() })
	f := &fixture{r: &observedRepo{Repository: r}, secrets: &memorySecrets{entries: map[string][]byte{}}}
	f.now.Store(time.Now().UTC().Truncate(time.Second).UnixNano())
	f.s = New(Options{Repository: f.r, Clock: f.clock, Random: rand.New(rand.NewSource(7)), Secrets: f.secrets, HostDeviceID: func() string { return "dev_host" }, Revoker: revokerFunc(func(id string) {
		snap, e := r.Snapshot(ctx)
		if e != nil {
			t.Error(e)
			return
		}
		defer snap.Close()
		b, _ := snap.Get(storage.Credentials, id)
		var v api.CredentialRecord
		json.Unmarshal(b, &v)
		if v.RevokedAt == nil {
			t.Error("revoker ran before commit")
		}
		f.revoked.Add(1)
	})})
	return f
}
func (f *fixture) clock() time.Time { return time.Unix(0, f.now.Load()).UTC() }
func (f *fixture) caller(local bool) application.Caller {
	p := apicore.Principal{Kind: apicore.Anonymous}
	if local {
		p = apicore.LocalPrincipal()
	}
	return application.Caller{Principal: p, RequestID: fmt.Sprint("request-", f.ids.Add(1))}
}
func decode[T any](t *testing.T, b string) T {
	t.Helper()
	var v T
	if e := json.Unmarshal([]byte(b), &v); e != nil {
		t.Fatal(e)
	}
	return v
}

var contractOnce sync.Once
var contract *openapi3.T
var contractErr error

func valid(t *testing.T, name string, v any) {
	t.Helper()
	contractOnce.Do(func() { contract, contractErr = openapi3.NewLoader().LoadFromFile("../../api/openapi.yaml") })
	if contractErr != nil {
		t.Fatal(contractErr)
	}
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	var value any
	json.Unmarshal(b, &value)
	if e = contract.Components.Schemas[name].Value.VisitJSON(value); e != nil {
		t.Fatalf("%s: %v\n%s", name, e, b)
	}
}
func code(t *testing.T, e error, want string) {
	t.Helper()
	var a *apicore.APIError
	if !errors.As(e, &a) || a.Code != want {
		t.Fatalf("got %v want %s", e, want)
	}
	valid(t, "ApiError", a.ErrorDTO())
}
func token(n byte) string { return base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{n}, 32)) }
func candidate() api.DeviceCandidate {
	return api.DeviceCandidate{DeviceId: "dev_phone", DisplayName: "Phone", Roles: []api.DeviceCandidateRoles{"syncPeer"}}
}
func (f *fixture) invite(t *testing.T, mode string) api.PairingInvitation {
	t.Helper()
	v, e := f.s.CreatePairingInvitation(ctx, f.caller(true), api.CreatePairingInvitationRequest{Body: api.PairingInvitationCreate{Mode: api.PairingInvitationCreateMode(mode)}})
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "PairingInvitation", v)
	return v
}
func (f *fixture) start(t *testing.T, v api.PairingInvitation) api.PairingSession {
	t.Helper()
	out, e := f.s.StartPairingSession(ctx, f.caller(false), api.StartPairingSessionRequest{Body: api.PairingStart{InvitationId: invitationRef(v.InvitationId), Candidate: candidate(), Nonce: "nonce"}})
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "PairingSession", out)
	return out
}
func redeemRequest(v api.PairingInvitation) api.RedeemPairingInvitationRequest {
	return api.RedeemPairingInvitationRequest{Body: api.PairingRedeem{InvitationId: v.InvitationId, Candidate: candidate(), Nonce: "nonce", Secret: *v.Secret, ReplacementToken: token(1)}}
}
func (f *fixture) redeem(t *testing.T, v api.PairingInvitation) api.DeviceCredential {
	t.Helper()
	out, e := f.s.RedeemPairingInvitation(ctx, f.caller(false), redeemRequest(v))
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "DeviceCredential", out)
	return out
}
func readRecord[T any](t *testing.T, r repository.Repository, col, id string) T {
	t.Helper()
	s, e := r.Snapshot(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	b, ok := s.Get(col, id)
	if !ok || s.Err() != nil {
		t.Fatalf("missing %s/%s: %v", col, id, s.Err())
	}
	return decode[T](t, string(b))
}
func verifyCommits(t *testing.T, f *fixture) {
	t.Helper()
	for _, q := range f.r.commits {
		if len(q.Entities) != len(q.ChangeLog) || len(q.Receipts) != 1 {
			t.Fatalf("incomplete atomic commit: entities=%d changes=%d receipts=%d", len(q.Entities), len(q.ChangeLog), len(q.Receipts))
		}
		for i, e := range q.Entities {
			c := q.ChangeLog[i]
			if e.Collection != c.Collection || e.ID != c.ID || !bytes.Equal(e.Value, c.Value) {
				t.Fatal("change log differs")
			}
			valid(t, storage.Schemas[e.Collection], json.RawMessage(e.Value))
		}
	}
}

func TestInvitationExpiry(t *testing.T) {
	for _, mode := range []string{"qr", "code"} {
		t.Run(mode, func(t *testing.T) {
			f := newFixture(t)
			before := f.clock()
			v := f.invite(t, mode)
			ttl := 2 * time.Minute
			if mode == "qr" {
				ttl = 5 * time.Minute
			}
			if !v.ExpiresAt.Equal(before.Add(ttl)) {
				t.Fatal("expiry", v.ExpiresAt)
			}
			f.now.Store(v.ExpiresAt.Add(-time.Nanosecond).UnixNano())
			got, e := f.s.GetPairingInvitation(ctx, f.caller(true), api.GetPairingInvitationRequest{Path: api.GetPairingInvitationPath{Id: v.InvitationId}})
			if e != nil || got.State != "awaitingCandidate" {
				t.Fatal(got, e)
			}
			valid(t, "PairingInvitation", got)
			f.now.Store(v.ExpiresAt.UnixNano())
			got, e = f.s.GetPairingInvitation(ctx, f.caller(true), api.GetPairingInvitationRequest{Path: api.GetPairingInvitationPath{Id: v.InvitationId}})
			if e != nil || got.State != "expired" {
				t.Fatal(got, e)
			}
			valid(t, "PairingInvitation", got)
			if mode == "qr" {
				_, e = f.s.RedeemPairingInvitation(ctx, f.caller(false), redeemRequest(v))
			} else {
				_, e = f.s.StartPairingSession(ctx, f.caller(false), api.StartPairingSessionRequest{Body: api.PairingStart{InvitationId: invitationRef(v.InvitationId), Candidate: candidate(), Nonce: "nonce"}})
			}
			code(t, e, "not_found")
			verifyCommits(t, f)
		})
	}
}
func TestAttemptsAndRateLimit(t *testing.T) {
	f := newFixture(t)
	v := f.invite(t, "code")
	session := f.start(t, v)
	if _, err := f.s.ApprovePairingSession(ctx, f.caller(true), api.ApprovePairingSessionRequest{Path: api.ApprovePairingSessionPath{Id: session.SessionId}}); err != nil {
		t.Fatal(err)
	}
	wrong := "000000"
	if *v.Code == wrong {
		wrong = "000001"
	}
	for i := 0; i < 5; i++ {
		_, e := f.s.ConfirmPairingSession(ctx, f.caller(false), api.ConfirmPairingSessionRequest{Path: api.ConfirmPairingSessionPath{Id: session.SessionId}, Body: api.PairingConfirm{SessionId: session.SessionId, Code: wrong, ReplacementToken: token(1)}})
		code(t, e, "not_found")
	}
	_, e := f.s.ConfirmPairingSession(ctx, f.caller(false), api.ConfirmPairingSessionRequest{Path: api.ConfirmPairingSessionPath{Id: session.SessionId}, Body: api.PairingConfirm{SessionId: session.SessionId, Code: *v.Code, ReplacementToken: token(1)}})
	code(t, e, "not_found")
	secret := readRecord[api.PairingSecretRecord](t, f.r, storage.PairingSecrets, v.InvitationId)
	if secret.AttemptsRemaining != 0 {
		t.Fatal(secret.AttemptsRemaining)
	}
	address := WithSourceAddress(ctx, netip.MustParseAddr("192.0.2.1"))
	request := api.StartPairingSessionRequest{Body: api.PairingStart{InvitationId: invitationRef("missing"), Candidate: candidate(), Nonce: "nonce"}}
	for i := 0; i < 10; i++ {
		_, e = f.s.StartPairingSession(address, f.caller(false), request)
		code(t, e, "not_found")
	}
	_, e = f.s.StartPairingSession(address, f.caller(false), request)
	code(t, e, "rate_limited")
	if e.(*apicore.APIError).RetryAfter != time.Minute {
		t.Fatal(e)
	}
	_, e = f.s.StartPairingSession(WithSourceAddress(ctx, netip.MustParseAddr("192.0.2.2")), f.caller(false), request)
	code(t, e, "not_found")
	f.now.Add(int64(time.Minute))
	_, e = f.s.StartPairingSession(address, f.caller(false), request)
	code(t, e, "not_found")
	verifyCommits(t, f)
}
func TestStartHidesCode(t *testing.T) {
	f := newFixture(t)
	v := f.invite(t, "code")
	session := f.start(t, v)
	b, _ := json.Marshal(session)
	if bytes.Contains(b, []byte(*v.Code)) || bytes.Contains(b, []byte("secret")) || bytes.Contains(b, []byte("code")) {
		t.Fatal("start exposes a secret")
	}
	if _, err := f.s.ApprovePairingSession(ctx, f.caller(true), api.ApprovePairingSessionRequest{Path: api.ApprovePairingSessionPath{Id: session.SessionId}}); err != nil {
		t.Fatal(err)
	}
	req := api.StartPairingSessionRequest{Body: api.PairingStart{InvitationId: invitationRef("missing"), Candidate: candidate(), Nonce: "nonce"}}
	_, unknown := f.s.StartPairingSession(ctx, f.caller(false), req)
	_, e := f.s.ConfirmPairingSession(ctx, f.caller(false), api.ConfirmPairingSessionRequest{Path: api.ConfirmPairingSessionPath{Id: session.SessionId}, Body: api.PairingConfirm{SessionId: session.SessionId, Code: *v.Code, ReplacementToken: token(1)}})
	if e != nil {
		t.Fatal(e)
	}
	req.Body.InvitationId = invitationRef(v.InvitationId)
	_, consumed := f.s.StartPairingSession(ctx, f.caller(false), req)
	expired := f.invite(t, "code")
	f.now.Store(expired.ExpiresAt.UnixNano())
	req.Body.InvitationId = invitationRef(expired.InvitationId)
	_, expiry := f.s.StartPairingSession(ctx, f.caller(false), req)
	if !reflect.DeepEqual(unknown, consumed) || !reflect.DeepEqual(unknown, expiry) {
		t.Fatal("public error reveals invitation state", unknown, consumed, expiry)
	}
	code(t, unknown, "not_found")
	for _, q := range f.r.commits {
		for _, ent := range q.Entities {
			if bytes.Contains(ent.Value, []byte(*v.Code)) || bytes.Contains(ent.Value, []byte(token(1))) {
				t.Fatal("plaintext secret stored")
			}
		}
		for _, r := range q.Receipts {
			if bytes.Contains(r.Response, []byte(*v.Code)) || bytes.Contains(r.Response, []byte(token(1))) {
				t.Fatal("plaintext receipt")
			}
		}
	}
}
func TestRedeemAtomic(t *testing.T) {
	f := newFixture(t)
	v := f.invite(t, "qr")
	before := len(f.r.commits)
	f.r.fail = true
	_, e := f.s.RedeemPairingInvitation(ctx, f.caller(false), redeemRequest(v))
	code(t, e, "internal_error")
	f.r.fail = false
	secret := readRecord[api.PairingSecretRecord](t, f.r, storage.PairingSecrets, v.InvitationId)
	if secret.ConsumedAt != nil {
		t.Fatal("failed commit consumed invitation")
	}
	snap, _ := f.r.Snapshot(ctx)
	_, exists := snap.Get(storage.Credentials, "dev_phone")
	snap.Close()
	if exists || len(f.r.commits) != before {
		t.Fatal("partial commit")
	}
	var wg sync.WaitGroup
	var successes atomic.Int64
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, e := f.s.RedeemPairingInvitation(ctx, f.caller(false), redeemRequest(v))
			if e == nil {
				successes.Add(1)
				valid(t, "DeviceCredential", out)
			} else {
				code(t, e, "not_found")
			}
		}()
	}
	wg.Wait()
	if successes.Load() != 1 || len(f.r.commits) != before+1 {
		t.Fatal("double redemption")
	}
	q := f.r.commits[len(f.r.commits)-1]
	if len(q.Entities) != 4 {
		t.Fatal("redeem entity count", len(q.Entities))
	}
	verifyCommits(t, f)
}
func TestCredentialLifecycle(t *testing.T) {
	f := newFixture(t)
	cred := f.redeem(t, f.invite(t, "qr"))
	p, e := f.s.Verify(ctx, token(1))
	if e != nil || p.DeviceID != cred.DeviceId || p.CredentialGeneration != "1" {
		t.Fatal(p, e)
	}
	c := f.caller(false)
	c.Principal = p
	rotated, e := f.s.RotateCredential(ctx, c, api.RotateCredentialRequest{Body: api.CredentialRotate{ExpectedGeneration: "1", ReplacementToken: token(2)}})
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "DeviceCredential", rotated)
	_, e = f.s.Verify(ctx, token(1))
	code(t, e, "unauthenticated")
	p, e = f.s.Verify(ctx, token(2))
	if e != nil || p.CredentialGeneration != "2" {
		t.Fatal(p, e)
	}
	c.RequestID = "stale"
	_, e = f.s.RotateCredential(ctx, c, api.RotateCredentialRequest{Body: api.CredentialRotate{ExpectedGeneration: "1", ReplacementToken: token(3)}})
	code(t, e, "revision_conflict")
	if e.(*apicore.APIError).CurrentRevision != "2" {
		t.Fatal(e)
	}
	f.now.Store(rotated.ExpiresAt.UnixNano())
	_, e = f.s.Verify(ctx, token(2))
	code(t, e, "credential_expired")
	f.now.Add(-int64(time.Second))
	req := api.RevokeDeviceRequest{Path: api.RevokeDevicePath{Id: cred.DeviceId}, Body: api.DeviceIdRequest{Id: cred.DeviceId}}
	c = f.caller(true)
	out, e := f.s.RevokeDevice(ctx, c, req)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "MutationReceipt", out)
	_, e = f.s.Verify(ctx, token(2))
	code(t, e, "unauthenticated")
	_, e = f.s.RevokeDevice(ctx, c, req)
	if e != nil {
		t.Fatal(e)
	}
	_, e = f.s.RevokeDevice(ctx, f.caller(true), req)
	if e != nil || f.revoked.Load() != 1 {
		t.Fatal("repeat revoke", e, f.revoked.Load())
	}
	verifyCommits(t, f)
}
func TestTLSIdentity(t *testing.T) {
	f := newFixture(t)
	var wg sync.WaitGroup
	pins := make(chan string, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cert, pin, e := f.s.TLSIdentity(ctx)
			if e != nil {
				t.Error(e)
				return
			}
			leaf, e := x509.ParseCertificate(cert.Certificate[0])
			if e != nil {
				t.Error(e)
				return
			}
			hash := sha256.Sum256(leaf.RawSubjectPublicKeyInfo)
			if pin != base64.RawURLEncoding.EncodeToString(hash[:]) {
				t.Error("wrong pin")
			}
			if e = leaf.VerifyHostname("ux-music.local"); e != nil {
				t.Error(e)
			}
			pins <- pin
		}()
	}
	wg.Wait()
	close(pins)
	var pin string
	for p := range pins {
		if pin != "" && pin != p {
			t.Fatal("concurrent key changed")
		}
		pin = p
	}
	if len(f.r.commits) != 1 {
		t.Fatal("generated more than once", len(f.r.commits))
	}
	reload := New(Options{Repository: f.r, Clock: f.clock, Secrets: f.secrets})
	_, p, e := reload.TLSIdentity(ctx)
	if e != nil || p != pin {
		t.Fatal(p, e)
	}
	config, e := reload.TLSConfig(ctx)
	if e != nil || config.MinVersion != tls.VersionTLS13 || !reflect.DeepEqual(config.NextProtos, []string{"h2", "http/1.1"}) {
		t.Fatal(config, e)
	}
	record := readRecord[api.TlsIdentityRecord](t, f.r, storage.TlsIdentity, storage.SingletonID)
	f.secrets.Delete(record.PrivateKeyRef)
	_, replaced, e := reload.TLSIdentity(ctx)
	if e != nil || replaced == pin || len(f.r.commits) != 2 {
		t.Fatal("missing key did not replace the identity", replaced, e)
	}
	next := readRecord[api.TlsIdentityRecord](t, f.r, storage.TlsIdentity, storage.SingletonID)
	if next.Generation != "2" {
		t.Fatal(next.Generation)
	}
	// Expiry of the replaced identity renews the same key: the pin is kept.
	f.now.Store(next.NotAfter.UnixNano())
	_, p, e = reload.TLSIdentity(ctx)
	if e != nil || p != replaced {
		t.Fatal("expired identity changed pin on renewal", p, e)
	}
	verifyCommits(t, f)
	dir := t.TempDir() + "/secrets"
	store, e := NewFileSecretStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	if e = store.Put("key_1", []byte("key")); e != nil {
		t.Fatal(e)
	}
	info, _ := os.Stat(dir + "/key_1")
	directory, _ := os.Stat(dir)
	if info.Mode().Perm() != 0600 || directory.Mode().Perm() != 0700 {
		t.Fatal("permissions")
	}
	for _, ref := range []string{"../escape", "/absolute", "", strings.Repeat("a", 65)} {
		if store.Put(ref, nil) == nil {
			t.Fatal("unsafe ref accepted")
		}
		if _, e = store.Get(ref); e == nil {
			t.Fatal("unsafe read")
		}
		if store.Delete(ref) == nil {
			t.Fatal("unsafe deletion")
		}
	}
}
func TestIdempotencyReadsAndRePair(t *testing.T) {
	f := newFixture(t)
	caller := f.caller(true)
	req := api.CreatePairingInvitationRequest{Body: api.PairingInvitationCreate{Mode: "qr"}}
	v, e := f.s.CreatePairingInvitation(ctx, caller, req)
	if e != nil {
		t.Fatal(e)
	}
	again, e := f.s.CreatePairingInvitation(ctx, caller, req)
	if e != nil || !reflect.DeepEqual(v, again) || len(f.r.commits) != 1 {
		t.Fatal("replay", e)
	}
	req.Body.Mode = "code"
	_, e = f.s.CreatePairingInvitation(ctx, caller, req)
	code(t, e, "precondition_failed")
	caller.RequestID = ""
	_, e = f.s.CreatePairingInvitation(ctx, caller, req)
	code(t, e, "invalid_request")
	page, e := f.s.ListPairingInvitations(ctx, f.caller(true), api.ListPairingInvitationsRequest{})
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "PairingInvitationPage", page)
	if len(page.Items) != 1 || page.Items[0].Secret != nil {
		t.Fatal("list exposes secret")
	}
	f.redeem(t, v)
	second := f.invite(t, "qr")
	repaired := f.redeem(t, second)
	if repaired.CredentialGeneration != "2" {
		t.Fatal(repaired)
	}
	stored := readRecord[api.CredentialRecord](t, f.r, storage.Credentials, "dev_phone")
	hash := sha256.Sum256([]byte(token(1)))
	if stored.TokenHash != hex.EncodeToString(hash[:]) || stored.NeedsPairing || stored.SecretRef != "none" {
		t.Fatal("credential storage")
	}
	invitation := f.invite(t, "code")
	session := f.start(t, invitation)
	out, e := f.s.GetPairingSession(ctx, f.caller(false), api.GetPairingSessionRequest{Path: api.GetPairingSessionPath{Id: session.SessionId}})
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "PairingSession", out)
	cancel, e := f.s.CancelPairingInvitation(ctx, f.caller(true), api.CancelPairingInvitationRequest{Path: api.CancelPairingInvitationPath{Id: invitation.InvitationId}, Body: api.PairingInvitationCancel{ExpectedRevision: invitation.Revision}})
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "PairingInvitation", cancel)
	out, e = f.s.GetPairingSession(ctx, f.caller(false), api.GetPairingSessionRequest{Path: api.GetPairingSessionPath{Id: session.SessionId}})
	if e != nil || out.State != "cancelled" {
		t.Fatal(out, e)
	}
	valid(t, "PairingSession", out)
	verifyCommits(t, f)
}

func startWithoutInvitation(t *testing.T, f *fixture) (api.PairingSession, error) {
	t.Helper()
	return f.s.StartPairingSession(ctx, f.caller(false), api.StartPairingSessionRequest{Body: api.PairingStart{Candidate: candidate(), Nonce: "nonce"}})
}

func TestStartWithoutInvitationBindsSingleCodeInvitation(t *testing.T) {
	f := newFixture(t)
	v := f.invite(t, "code")
	f.invite(t, "qr")
	session, e := startWithoutInvitation(t, f)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "PairingSession", session)
	if got := f.s.sessions[session.SessionId].InvitationID; got != v.InvitationId {
		t.Fatalf("bound to %q, want the single code invitation %q", got, v.InvitationId)
	}
	confirm := api.ConfirmPairingSessionRequest{Path: api.ConfirmPairingSessionPath{Id: session.SessionId}, Body: api.PairingConfirm{SessionId: session.SessionId, Code: *v.Code, ReplacementToken: token(1)}}
	_, e = f.s.ConfirmPairingSession(ctx, f.caller(false), confirm)
	code(t, e, "resource_busy")
	if _, e := f.s.ApprovePairingSession(ctx, f.caller(true), api.ApprovePairingSessionRequest{Path: api.ApprovePairingSessionPath{Id: session.SessionId}}); e != nil {
		t.Fatal(e)
	}
	if _, e := f.s.ConfirmPairingSession(ctx, f.caller(false), confirm); e != nil {
		t.Fatal(e)
	}
}

func TestStartWithoutInvitationNoCodeInvitationIsNotFound(t *testing.T) {
	f := newFixture(t)
	f.invite(t, "qr")
	_, e := startWithoutInvitation(t, f)
	code(t, e, "not_found")
	expired := f.invite(t, "code")
	f.now.Store(expired.ExpiresAt.UnixNano())
	_, e = startWithoutInvitation(t, f)
	code(t, e, "not_found")
	if len(f.s.sessions) != 0 {
		t.Fatal("a session was created without an invitation")
	}
}

func TestStartWithoutInvitationAmbiguousIsResourceBusy(t *testing.T) {
	f := newFixture(t)
	f.invite(t, "code")
	f.invite(t, "code")
	_, e := startWithoutInvitation(t, f)
	code(t, e, "resource_busy")
	if len(f.s.sessions) != 0 {
		t.Fatal("a session was created for an ambiguous start")
	}
}

func invitationRef(id api.InvitationId) *api.InvitationId { return &id }
