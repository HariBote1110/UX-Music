package pairingservice

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/rand"
	"net/netip"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

func TestPublicReplayDoesNotSpendRateLimit(t *testing.T) {
	f := newFixture(t)
	inv := f.invite(t, "qr")
	c := f.caller(false)
	r := redeemRequest(inv)
	address := WithSourceAddress(ctx, netip.MustParseAddr("192.0.2.1"))
	out, e := f.s.RedeemPairingInvitation(address, c, r)
	if e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 12; i++ {
		again, e := f.s.RedeemPairingInvitation(address, c, r)
		if e != nil || !reflect.DeepEqual(again, out) {
			t.Fatalf("retry %d: %v", i, e)
		}
		valid(t, "DeviceCredential", again)
	}
	if len(f.r.commits) != 2 {
		t.Fatal("replay committed")
	}
	r.Body.Secret = "different"
	_, e = f.s.RedeemPairingInvitation(address, c, r)
	code(t, e, "precondition_failed")
}
func TestMalformedAttemptsAreRateLimited(t *testing.T) {
	f := newFixture(t)
	address := WithSourceAddress(ctx, netip.MustParseAddr("192.0.2.3"))
	for i := 0; i < 10; i++ {
		_, e := f.s.RedeemPairingInvitation(address, f.caller(false), api.RedeemPairingInvitationRequest{})
		code(t, e, "invalid_request")
	}
	_, e := f.s.RedeemPairingInvitation(address, f.caller(false), api.RedeemPairingInvitationRequest{})
	code(t, e, "rate_limited")
}
func TestConcurrentLimiter(t *testing.T) {
	f := newFixture(t)
	address := WithSourceAddress(ctx, netip.MustParseAddr("::ffff:192.0.2.4"))
	var wg sync.WaitGroup
	var limited atomic.Int64
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, e := f.s.StartPairingSession(address, f.caller(false), api.StartPairingSessionRequest{Body: api.PairingStart{Candidate: candidate(), Nonce: "nonce", InvitationId: invitationRef("missing")}})
			var a *apicore.APIError
			if !errors.As(e, &a) {
				t.Error(e)
				return
			}
			if a.Code == "rate_limited" {
				limited.Add(1)
			} else if a.Code != "not_found" {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
	if limited.Load() != 14 {
		t.Fatal("limit count", limited.Load())
	}
	_, e := f.s.StartPairingSession(WithSourceAddress(ctx, netip.MustParseAddr("192.0.2.4")), f.caller(false), api.StartPairingSessionRequest{Body: api.PairingStart{Candidate: candidate(), Nonce: "nonce"}})
	code(t, e, "rate_limited")
}
func TestRedeemRollbackInsideTransaction(t *testing.T) {
	f := newFixture(t)
	var inject atomic.Bool
	r, e := repository.Open(t.TempDir(), repository.Options{CrashHook: func(point repository.CrashPoint) error {
		if inject.Load() && point == repository.AfterReceipts {
			return errors.New("injected rollback")
		}
		return nil
	}})
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	f.r = &observedRepo{Repository: r}
	f.s = New(Options{Repository: f.r, Clock: f.clock, Secrets: f.secrets, Random: rand.New(rand.NewSource(17))})
	inv := f.invite(t, "qr")
	before, _ := r.Snapshot(ctx)
	revision := before.Revision()
	logs, _ := before.ChangeLog("", 100)
	before.Close()
	caller := f.caller(false)
	request := redeemRequest(inv)
	inject.Store(true)
	_, e = f.s.RedeemPairingInvitation(ctx, caller, request)
	code(t, e, "internal_error")
	inject.Store(false)
	snap, _ := r.Snapshot(ctx)
	if snap.Revision() != revision {
		t.Fatal("revision changed")
	}
	for _, col := range []string{storage.Devices, storage.Credentials} {
		if _, ok := snap.Get(col, "dev_phone"); ok {
			t.Fatal("partial entity", col)
		}
	}
	after, _ := snap.ChangeLog("", 100)
	if !reflect.DeepEqual(logs, after) {
		t.Fatal("partial change log")
	}
	snap.Close()
	secret := readRecord[api.PairingSecretRecord](t, r, storage.PairingSecrets, inv.InvitationId)
	invitation := readRecord[api.PairingInvitation](t, r, storage.PairingInvites, inv.InvitationId)
	if secret.ConsumedAt != nil || invitation.State != "awaitingCandidate" {
		t.Fatal("partial consumption")
	}
	out, e := f.s.RedeemPairingInvitation(ctx, caller, request)
	if e != nil {
		t.Fatal("failed commit retained receipt", e)
	}
	valid(t, "DeviceCredential", out)
	verifyCommits(t, f)
}
func TestCrossInstanceRedeemAndConflictRetry(t *testing.T) {
	f := newFixture(t)
	v := f.invite(t, "qr")
	other := New(Options{Repository: f.r, Clock: f.clock, Secrets: f.secrets, Random: rand.New(rand.NewSource(19))})
	var successes atomic.Int64
	var wg sync.WaitGroup
	for _, service := range []*Service{f.s, other} {
		wg.Add(1)
		go func(s *Service) {
			defer wg.Done()
			out, e := s.RedeemPairingInvitation(ctx, f.caller(false), redeemRequest(v))
			if e == nil {
				successes.Add(1)
				valid(t, "DeviceCredential", out)
			} else {
				code(t, e, "not_found")
			}
		}(service)
	}
	wg.Wait()
	if successes.Load() != 1 {
		t.Fatal("double consumption")
	}
	f.r.conflicts = 2
	inv := f.invite(t, "code")
	if inv.Revision != "3" {
		t.Fatal("retry revision", inv.Revision)
	}
	f.r.conflicts = 8
	_, e := f.s.CancelPairingInvitation(ctx, f.caller(true), api.CancelPairingInvitationRequest{Path: api.CancelPairingInvitationPath{Id: inv.InvitationId}, Body: api.PairingInvitationCancel{ExpectedRevision: inv.Revision}})
	code(t, e, "resource_busy")
	verifyCommits(t, f)
}
func TestQRWrongAttemptsAndBoundCandidate(t *testing.T) {
	f := newFixture(t)
	v := f.invite(t, "qr")
	r := redeemRequest(v)
	c := f.caller(false)
	r.Body.Secret = "wrong"
	for i := 0; i < 5; i++ {
		c.RequestID = string(rune('a' + i))
		_, e := f.s.RedeemPairingInvitation(ctx, c, r)
		code(t, e, "not_found")
		count := len(f.r.commits)
		_, e = f.s.RedeemPairingInvitation(ctx, c, r)
		code(t, e, "not_found")
		if len(f.r.commits) != count {
			t.Fatal("wrong attempt replay committed")
		}
	}
	r.Body.Secret = *v.Secret
	_, e := f.s.RedeemPairingInvitation(ctx, f.caller(false), r)
	code(t, e, "not_found")
	verifyCommits(t, f)
	f = newFixture(t)
	who := candidate()
	inv, e := f.s.CreatePairingInvitation(ctx, f.caller(true), api.CreatePairingInvitationRequest{Body: api.PairingInvitationCreate{Mode: "qr", Candidate: &who}})
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "PairingInvitation", inv)
	r = redeemRequest(inv)
	r.Body.Candidate.DeviceId = "dev_other"
	_, e = f.s.RedeemPairingInvitation(ctx, f.caller(false), r)
	code(t, e, "not_found")
	secret := readRecord[api.PairingSecretRecord](t, f.r, storage.PairingSecrets, inv.InvitationId)
	if secret.ConsumedAt != nil {
		t.Fatal("wrong candidate consumed invitation")
	}
}
func TestMigratedNeedsPairingAndTokenValidation(t *testing.T) {
	f := newFixture(t)
	now := f.clock()
	h := sha256.Sum256([]byte(token(9)))
	record := api.CredentialRecord{DeviceId: "dev_phone", TokenHash: hex.EncodeToString(h[:]), Scopes: []api.FeatureScope{}, CreatedAt: now, ExpiresAt: now, RevokedAt: &now, CredentialGeneration: "0", SecretRef: "pending:dev_phone", NeedsPairing: true}
	q := repository.CommitRequest{ExpectedRevision: "0"}
	put(&q, storage.Credentials, record.DeviceId, record)
	if _, e := f.r.Repository.Commit(ctx, q); e != nil {
		t.Fatal(e)
	}
	_, e := f.s.Verify(ctx, token(9))
	code(t, e, "unauthenticated")
	v := f.invite(t, "qr")
	req := redeemRequest(v)
	for _, bad := range []string{"short", strings.Repeat("!", 43), base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{1}, 31)), token(1) + "=", token(1) + "\n"} {
		req.Body.ReplacementToken = bad
		_, e = f.s.RedeemPairingInvitation(ctx, f.caller(false), req)
		code(t, e, "invalid_request")
	}
	req.Body.ReplacementToken = token(2)
	cred, e := f.s.RedeemPairingInvitation(ctx, f.caller(false), req)
	if e != nil || cred.CredentialGeneration != "1" {
		t.Fatal(cred, e)
	}
	valid(t, "DeviceCredential", cred)
	_, e = f.s.Verify(ctx, token(9))
	code(t, e, "unauthenticated")
	p, e := f.s.Verify(ctx, token(2))
	if e != nil || p.DeviceID != "dev_phone" {
		t.Fatal(p, e)
	}
	stored := readRecord[api.CredentialRecord](t, f.r, storage.Credentials, "dev_phone")
	if stored.NeedsPairing || stored.RevokedAt != nil {
		t.Fatal("migration flags retained")
	}
	verifyCommits(t, f)
}
func TestLocalOnlyAndScopeGrants(t *testing.T) {
	f := newFixture(t)
	for _, c := range []application.Caller{f.caller(false), {Principal: apicore.DevicePrincipal("dev_attacker", apicore.LocalPrincipal().Scopes), RequestID: "forged"}} {
		_, e := f.s.CreatePairingInvitation(ctx, c, api.CreatePairingInvitationRequest{Body: api.PairingInvitationCreate{Mode: "qr"}})
		code(t, e, "permission_denied")
		_, e = f.s.ListPairingInvitations(ctx, c, api.ListPairingInvitationsRequest{})
		code(t, e, "permission_denied")
		_, e = f.s.RevokeDevice(ctx, c, api.RevokeDeviceRequest{})
		code(t, e, "permission_denied")
	}
	requested := []api.FeatureScope{"devices.manage"}
	_, e := f.s.CreatePairingInvitation(ctx, f.caller(true), api.CreatePairingInvitationRequest{Body: api.PairingInvitationCreate{Mode: "qr", GrantedScopes: &requested}})
	code(t, e, "invalid_request")
	v := f.invite(t, "qr")
	if !reflect.DeepEqual(scopes(v.GrantedScopes), apicore.DefaultDeviceGrant()) {
		t.Fatal("default grant")
	}
	requested = []api.FeatureScope{}
	v, e = f.s.CreatePairingInvitation(ctx, f.caller(true), api.CreatePairingInvitationRequest{Body: api.PairingInvitationCreate{Mode: "qr", GrantedScopes: &requested}})
	if e != nil || v.GrantedScopes == nil || len(v.GrantedScopes) != 0 {
		t.Fatal(v, e)
	}
	valid(t, "PairingInvitation", v)
}
func TestInvitationPaginationAndSessionRestart(t *testing.T) {
	f := newFixture(t)
	for i := 0; i < 3; i++ {
		f.invite(t, "code")
	}
	c := f.caller(true)
	limit := 1
	req := api.ListPairingInvitationsRequest{Query: &api.ListPairingInvitationsQuery{Limit: &limit}}
	page, e := f.s.ListPairingInvitations(ctx, c, req)
	if e != nil || page.NextCursor == nil {
		t.Fatal(page, e)
	}
	valid(t, "PairingInvitationPage", page)
	seen := map[string]bool{page.Items[0].InvitationId: true}
	for page.NextCursor != nil {
		req.Query.Cursor = page.NextCursor
		page, e = f.s.ListPairingInvitations(ctx, c, req)
		if e != nil {
			t.Fatal(e)
		}
		valid(t, "PairingInvitationPage", page)
		for _, item := range page.Items {
			if seen[item.InvitationId] {
				t.Fatal("duplicate page")
			}
			seen[item.InvitationId] = true
		}
	}
	if len(seen) != 3 {
		t.Fatal("missing invitations")
	}
	req.Query.Cursor = &page.SnapshotCursor
	changed := c
	changed.Principal.CredentialGeneration = "2"
	_, e = f.s.ListPairingInvitations(ctx, changed, req)
	code(t, e, "cursor_expired")
	sort := "-expiresAt"
	req.Query.Sort = &sort
	_, e = f.s.ListPairingInvitations(ctx, c, req)
	code(t, e, "invalid_request")
	req.Query.Sort = nil
	f.invite(t, "qr")
	_, e = f.s.ListPairingInvitations(ctx, c, req)
	code(t, e, "cursor_expired")
	inv := f.invite(t, "code")
	session := f.start(t, inv)
	other := New(Options{Repository: f.r, Clock: f.clock, Secrets: f.secrets})
	_, e = other.ConfirmPairingSession(ctx, f.caller(false), api.ConfirmPairingSessionRequest{Body: api.PairingConfirm{SessionId: session.SessionId, Code: *inv.Code, ReplacementToken: token(2)}})
	code(t, e, "not_found")
	f.now.Store(session.ExpiresAt.UnixNano())
	expired, e := f.s.GetPairingSession(ctx, f.caller(false), api.GetPairingSessionRequest{Path: api.GetPairingSessionPath{Id: session.SessionId}})
	if e != nil || expired.State != "expired" {
		t.Fatal(expired, e)
	}
	valid(t, "PairingSession", expired)
}
func TestTLSKeyMismatchAndFileAtomicity(t *testing.T) {
	f := newFixture(t)
	cert, pin, e := f.s.TLSIdentity(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if e = cert.Leaf.VerifyHostname("dev-host"); e != nil {
		t.Fatal(e)
	}
	if e = cert.Leaf.CheckSignature(cert.Leaf.SignatureAlgorithm, cert.Leaf.RawTBSCertificate, cert.Leaf.Signature); e != nil {
		t.Fatal(e)
	}
	if !cert.Leaf.NotAfter.Equal(f.clock().AddDate(10, 0, 0)) {
		t.Fatal("certificate lifetime")
	}
	other := newFixture(t)
	other.s.options.Random = rand.New(rand.NewSource(42))
	other.s.TLSIdentity(ctx)
	wrong := readRecord[api.TlsIdentityRecord](t, other.r, storage.TlsIdentity, storage.SingletonID)
	key, _ := other.secrets.Get(wrong.PrivateKeyRef)
	record := readRecord[api.TlsIdentityRecord](t, f.r, storage.TlsIdentity, storage.SingletonID)
	f.secrets.Put(record.PrivateKeyRef, key)
	// A key that does not match the stored certificate is replaced: the pin
	// changes and exactly one replacement commit is made.
	_, replacedPin, e := f.s.TLSIdentity(ctx)
	if e != nil || replacedPin == pin || len(f.r.commits) != 2 {
		t.Fatal("mismatched key did not replace the identity", replacedPin, e)
	}
	store, e := NewFileSecretStore(t.TempDir() + "/secret")
	if e != nil {
		t.Fatal(e)
	}
	store.Put("shared", bytes.Repeat([]byte{1}, 4096))
	var wg sync.WaitGroup
	for i := 1; i <= 12; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			b := bytes.Repeat([]byte{byte(n)}, 4096)
			if e := store.Put("shared", b); e != nil {
				t.Error(e)
			}
			got, e := store.Get("shared")
			if e != nil || len(got) != 4096 || !bytes.Equal(got, bytes.Repeat(got[:1], 4096)) {
				t.Error("partial secret read", e)
			}
		}(i)
	}
	wg.Wait()
	if e = store.Delete("shared"); e != nil {
		t.Fatal(e)
	}
	if _, e = store.Get("shared"); !errors.Is(e, os.ErrNotExist) {
		t.Fatal(e)
	}
}
func TestCreateReceiptSurvivesReload(t *testing.T) {
	f := newFixture(t)
	c := f.caller(true)
	r := api.CreatePairingInvitationRequest{Body: api.PairingInvitationCreate{Mode: "code"}}
	inv, e := f.s.CreatePairingInvitation(ctx, c, r)
	if e != nil {
		t.Fatal(e)
	}
	other := New(Options{Repository: f.r, Clock: f.clock, Secrets: f.secrets})
	again, e := other.CreatePairingInvitation(ctx, c, r)
	if e != nil || !reflect.DeepEqual(again, inv) {
		t.Fatal("encrypted replay", e)
	}
	valid(t, "PairingInvitation", again)
	q := f.r.commits[0]
	var stored map[string]any
	if e = json.Unmarshal(q.Receipts[0].Response, &stored); e != nil {
		t.Fatal(e)
	}
	if stored["keyRef"] == nil || stored["sealed"] == nil || stored["response"] != nil {
		t.Fatal("receipt not encrypted")
	}
	verifyCommits(t, f)
}
func TestContextCancellation(t *testing.T) {
	f := newFixture(t)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, e := f.s.CreatePairingInvitation(cancelled, f.caller(true), api.CreatePairingInvitationRequest{Body: api.PairingInvitationCreate{Mode: "qr"}})
	code(t, e, "cancelled")
	_, _, e = f.s.TLSIdentity(cancelled)
	code(t, e, "cancelled")
	if len(f.r.commits) != 0 {
		t.Fatal("cancelled mutation committed")
	}
}

func TestVerifierUsesRevisionIndex(t *testing.T) {
	f := newFixture(t)
	f.redeem(t, f.invite(t, "qr"))
	beforeSnapshots := f.r.snapshots.Load()
	beforeLists := f.r.credentialLists.Load()
	for i := 0; i < 8; i++ {
		if _, err := f.s.Verify(ctx, token(1)); err != nil {
			t.Fatal(err)
		}
	}
	if f.r.snapshots.Load()-beforeSnapshots != 8 || f.r.credentialLists.Load()-beforeLists != 1 {
		t.Fatal("verifier must reuse its index within a revision")
	}
	f.invite(t, "qr")
	beforeLists = f.r.credentialLists.Load()
	if _, err := f.s.Verify(ctx, token(1)); err != nil {
		t.Fatal(err)
	}
	if f.r.credentialLists.Load()-beforeLists != 1 {
		t.Fatal("index did not refresh after revision changed")
	}
}
