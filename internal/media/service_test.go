package media

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/apihttp"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

type fixture struct {
	s       *Service
	repo    repository.Repository
	path    string
	data    []byte
	now     atomic.Int64
	caller  application.Caller
	commits atomic.Int32
}

func setup(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{data: bytes.Repeat([]byte("0123456789abcdef"), 512*1024)}
	f.now.Store(time.Now().UnixNano())
	f.path = filepath.Join(t.TempDir(), "test.flac")
	if e := os.WriteFile(f.path, f.data, 0600); e != nil {
		t.Fatal(e)
	}
	r, e := repository.Open(t.TempDir(), repository.Options{})
	if e != nil {
		t.Fatal(e)
	}
	f.repo = r
	t.Cleanup(func() { r.Close() })
	put(t, r, storage.Tracks, "track", json.RawMessage(`{"id":"track","source":{"kind":"file"}}`))
	put(t, r, storage.FileLocators, "track", api.FileLocator{Path: f.path})
	r.Subscribe(func(repository.CommitResult) { f.commits.Add(1) })
	f.caller = application.Caller{Principal: apicore.DevicePrincipal("dev_one", apicore.DefaultDeviceGrant())}
	f.caller.Principal.CredentialGeneration = "1"
	f.s = New(Options{Repository: r, Clock: func() time.Time { return time.Unix(0, f.now.Load()) }})
	t.Cleanup(func() { f.s.RevokeSubject("dev_one"); f.s.RevokeSubject("local"); f.s.RevokeSubject("dev_host") })
	return f
}
func put(t *testing.T, r repository.Repository, c, id string, v any) {
	t.Helper()
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	_, e = r.Commit(context.Background(), repository.CommitRequest{Entities: []repository.EntityChange{{Collection: c, ID: id, Value: b}}})
	if e != nil {
		t.Fatal(e)
	}
}
func resolveRequest() api.ResolveMediaRequest {
	var resource api.MediaResource
	_ = json.Unmarshal([]byte(`{"kind":"track","trackId":"track"}`), &resource)
	return api.ResolveMediaRequest{Body: api.MediaResolve{Resource: resource, AcceptedProfiles: []string{"original"}, Purpose: "download"}}
}
func ready(t *testing.T, f *fixture, req api.ResolveMediaRequest) api.MediaReady {
	t.Helper()
	r, e := f.s.ResolveMedia(context.Background(), f.caller, req)
	if e != nil {
		t.Fatal(e)
	}
	v, e := r.AsMediaReady()
	if e != nil || v.Kind != "ready" {
		t.Fatalf("ready: %+v %v", v, e)
	}
	return v
}
func secret(t *testing.T, l api.MediaLease) string {
	t.Helper()
	u, e := url.Parse(l.Url)
	if e != nil {
		t.Fatal(e)
	}
	return u.Query().Get("lease")
}
func apiRequest(a api.MediaReady) *apicore.Request {
	b, _ := json.Marshal(api.ReadMediaRequest{Path: api.ReadMediaPath{Id: a.AssetId, RenditionId: a.RenditionId}})
	return &apicore.Request{OperationID: "readMedia", Input: b}
}
func TestResolveMedia(t *testing.T) {
	f := setup(t)
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, e := f.s.ResolveMedia(context.Background(), f.caller, resolveRequest())
			if e != nil {
				t.Error(e)
				return
			}
			v, _ := r.AsMediaReady()
			if v.Kind != "ready" || v.ByteSize != "8388608" {
				t.Errorf("%+v", v)
			}
		}()
	}
	wg.Wait()
	if f.commits.Load() != 1 {
		t.Fatalf("asset commits: %d", f.commits.Load())
	}
	a := ready(t, f, resolveRequest())
	if a.Sha256 != fmt.Sprintf("%x", sha256.Sum256(f.data)) || a.Etag != `"`+a.Sha256+`"` {
		t.Fatal(a)
	}
	req := resolveRequest()
	_ = req.Body.Resource.FromAssetRef(api.AssetRef{Kind: "asset", AssetId: a.AssetId})
	if ready(t, f, req).AssetId != a.AssetId {
		t.Fatal("asset mismatch")
	}
	req = resolveRequest()
	req.Body.AcceptedProfiles = []string{"aac"}
	r, e := f.s.ResolveMedia(context.Background(), f.caller, req)
	u, _ := r.AsMediaUnavailable()
	if e != nil || u.Reason != "profile_not_accepted" {
		t.Fatalf("%+v %v", u, e)
	}
	put(t, f.repo, storage.Tracks, "track", json.RawMessage(`{"id":"track","source":{"kind":"youtube"}}`))
	r, e = f.s.ResolveMedia(context.Background(), f.caller, resolveRequest())
	u, _ = r.AsMediaUnavailable()
	if e != nil || u.Reason != "official_player_required" {
		t.Fatal(u, e)
	}
	put(t, f.repo, storage.Tracks, "track", json.RawMessage(`{"id":"track","source":{"kind":"file"}}`))
	os.Remove(f.path)
	r, e = f.s.ResolveMedia(context.Background(), f.caller, resolveRequest())
	u, _ = r.AsMediaUnavailable()
	if e != nil || u.Reason != "file_missing" {
		t.Fatal(u, e)
	}
}
func TestLeaseIsolation(t *testing.T) {
	f := setup(t)
	a := ready(t, f, resolveRequest())
	if strings.Contains(a.Lease.Url, "Bearer") || strings.Contains(a.Lease.Url, "long-lived-token") {
		t.Fatal(a.Lease.Url)
	}
	r := apiRequest(a)
	r.Principal = apicore.DevicePrincipal("dev_other", nil)
	if _, e := f.s.LeaseVerifier().VerifyLease(context.Background(), secret(t, a.Lease), r); e == nil {
		t.Fatal("foreign subject accepted")
	}
	r = apiRequest(a)
	r.Input = bytes.ReplaceAll(r.Input, []byte(a.AssetId), []byte("ast_other"))
	if _, e := f.s.LeaseVerifier().VerifyLease(context.Background(), secret(t, a.Lease), r); e == nil {
		t.Fatal("foreign asset accepted")
	}
	req := resolveRequest()
	req.Body.RenewLeaseId = &a.Lease.LeaseId
	other := f.caller
	other.Principal.DeviceID = "dev_other"
	if _, e := f.s.ResolveMedia(context.Background(), other, req); e == nil {
		t.Fatal("foreign renewal")
	}
}

type verifier struct{ p apicore.Principal }

func (v verifier) Verify(context.Context, string) (apicore.Principal, error) { return v.p, nil }
func router(t *testing.T, f *fixture) http.Handler {
	t.Helper()
	d, e := apicore.NewDispatcher(apicore.Options{})
	if e != nil {
		t.Fatal(e)
	}
	for _, op := range []string{"readMedia", "inspectMedia"} {
		if e = d.Register(op, func(ctx context.Context, r *apicore.Request) (apicore.Result, error) {
			var in api.ReadMediaRequest
			if e := json.Unmarshal(r.Input, &in); e != nil {
				return apicore.Result{}, e
			}
			v, e := f.s.ReadMedia(ctx, application.Caller{Principal: r.Principal}, in)
			return apicore.Result{Body: v}, e
		}); e != nil {
			t.Fatal(e)
		}
	}
	h, e := apihttp.NewRouter(apihttp.RouterOptions{Dispatcher: d, Verifier: verifier{f.caller.Principal}, Bytes: f.s.ByteSource(), Leases: f.s.LeaseVerifier(), Clock: func() time.Time { return time.Unix(0, f.now.Load()) }})
	if e != nil {
		t.Fatal(e)
	}
	return h
}
func TestLeaseRangeResume(t *testing.T) {
	f := setup(t)
	a := ready(t, f, resolveRequest())
	h := router(t, f)
	srv := httptest.NewServer(h)
	defer srv.Close()
	resp, e := http.Get(srv.URL + a.Lease.Url)
	if e != nil {
		t.Fatal(e)
	}
	part := make([]byte, 12345)
	if _, e = io.ReadFull(resp.Body, part); e != nil {
		t.Fatal(e)
	}
	resp.Body.Close()
	f.now.Add(int64(4*time.Minute + 59*time.Second))
	req := resolveRequest()
	req.Body.RenewLeaseId = &a.Lease.LeaseId
	b := ready(t, f, req)
	if a.Lease.LeaseId == b.Lease.LeaseId || a.Lease.Etag != b.Lease.Etag {
		t.Fatal("renewal")
	}
	f.now.Add(int64(2 * time.Second))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", a.Lease.Url, nil))
	if w.Code != 401 || !strings.Contains(w.Body.String(), "credential_expired") {
		t.Fatal(w.Code, w.Body.String())
	}
	request, _ := http.NewRequest("GET", srv.URL+b.Lease.Url, nil)
	request.Header.Set("Range", fmt.Sprintf("bytes=%d-", len(part)))
	request.Header.Set("If-Range", b.Etag)
	resp, e = http.DefaultClient.Do(request)
	if e != nil {
		t.Fatal(e)
	}
	rest, e := io.ReadAll(resp.Body)
	resp.Body.Close()
	if e != nil || resp.StatusCode != 206 || sha256.Sum256(append(part, rest...)) != sha256.Sum256(f.data) {
		t.Fatal("resume", resp.StatusCode, e)
	}
	w = httptest.NewRecorder()
	request = httptest.NewRequest("GET", b.Lease.Url, nil)
	request.Header.Set("Range", "bytes=99999999-")
	h.ServeHTTP(w, request)
	if w.Code != 416 {
		t.Fatal(w.Code, w.Body.String())
	}
	grant, e := f.s.LeaseVerifier().VerifyLease(context.Background(), secret(t, b.Lease), apiRequest(b))
	if e != nil {
		t.Fatal(e)
	}
	resp, e = http.Get(srv.URL + b.Lease.Url)
	if e != nil {
		t.Fatal(e)
	}
	io.ReadFull(resp.Body, make([]byte, 1024))
	f.s.RevokeSubject("dev_one")
	select {
	case <-grant.Done:
	case <-time.After(time.Second):
		t.Fatal("revoke signal")
	}
	body, e := io.ReadAll(resp.Body)
	resp.Body.Close()
	if e == nil && len(body)+1024 == len(f.data) {
		t.Fatal("revocation did not interrupt download")
	}
	changed := []byte("changed rendition bytes")
	if e = os.WriteFile(f.path, changed, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = f.s.ByteSource().Open(context.Background(), apiRequest(a)); e == nil {
		t.Fatal("old asset remains readable")
	}
	c := ready(t, f, resolveRequest())
	w = httptest.NewRecorder()
	request = httptest.NewRequest("GET", c.Lease.Url, nil)
	request.Header.Set("Range", "bytes=2-")
	request.Header.Set("If-Range", a.Etag)
	h.ServeHTTP(w, request)
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), changed) {
		t.Fatal(w.Code, w.Body.String())
	}
}

func errorCode(t *testing.T, err error, want string) {
	t.Helper()
	var a *apicore.APIError
	if !errors.As(err, &a) || a.Code != want {
		t.Fatalf("error = %v; want %s", err, want)
	}
}
func TestLeaseLifecycle(t *testing.T) {
	t.Run("recent expiry and renewal binding", func(t *testing.T) {
		f := setup(t)
		a := ready(t, f, resolveRequest())
		req := resolveRequest()
		unknown := "lse_unknown"
		req.Body.RenewLeaseId = &unknown
		_, e := f.s.ResolveMedia(context.Background(), f.caller, req)
		errorCode(t, e, "not_found")
		f.now.Add(int64(5*time.Minute + time.Second))
		_, e = f.s.VerifyLease(context.Background(), secret(t, a.Lease), apiRequest(a))
		errorCode(t, e, "credential_expired")
		req.Body.RenewLeaseId = &a.Lease.LeaseId
		b := ready(t, f, req)
		if b.Etag != a.Etag {
			t.Fatal("renewal changed etag")
		}
		if e = os.WriteFile(f.path, []byte("different"), 0600); e != nil {
			t.Fatal(e)
		}
		_, e = f.s.ResolveMedia(context.Background(), f.caller, req)
		errorCode(t, e, "invalid_request")
		f.now.Add(int64(5 * time.Minute))
		_, e = f.s.ResolveMedia(context.Background(), f.caller, req)
		errorCode(t, e, "not_found")
	})
	t.Run("generation and cap", func(t *testing.T) {
		f := setup(t)
		a := ready(t, f, resolveRequest())
		g, e := f.s.VerifyLease(context.Background(), secret(t, a.Lease), apiRequest(a))
		if e != nil {
			t.Fatal(e)
		}
		f.caller.Principal.CredentialGeneration = "2"
		b := ready(t, f, resolveRequest())
		h, e := f.s.VerifyLease(context.Background(), secret(t, b.Lease), apiRequest(b))
		if e != nil {
			t.Fatal(e)
		}
		f.s.RevokeGeneration("dev_one", "1")
		select {
		case <-g.Done:
		default:
			t.Fatal("generation not revoked")
		}
		select {
		case <-h.Done:
			t.Fatal("other generation revoked")
		default:
		}
		for i := 0; i < 63; i++ {
			ready(t, f, resolveRequest())
		}
		_, e = f.s.VerifyLease(context.Background(), secret(t, a.Lease), apiRequest(a))
		errorCode(t, e, "unauthenticated")
		if len(f.s.leases) != 64 {
			t.Fatal(len(f.s.leases))
		}
	})
	t.Run("local identity and restart", func(t *testing.T) {
		f := setup(t)
		put(t, f.repo, storage.LocalIdentity, storage.SingletonID, api.LocalIdentity{DeviceId: "dev_host"})
		f.caller.Principal = apicore.LocalPrincipal()
		a := ready(t, f, resolveRequest())
		if a.Lease.SubjectDeviceId != "dev_host" || a.Lease.CredentialGeneration != "0" {
			t.Fatal(a.Lease)
		}
		previous := f.s
		f.s = New(Options{Repository: f.repo})
		t.Cleanup(func() { previous.RevokeSubject("dev_host"); f.s.RevokeSubject("dev_host") })
		req := resolveRequest()
		_ = req.Body.Resource.FromAssetRef(api.AssetRef{Kind: "asset", AssetId: a.AssetId})
		b := ready(t, f, req)
		if a.Etag != b.Etag {
			t.Fatal("restart changed asset")
		}
		r := apiRequest(b)
		r.Principal = apicore.LocalPrincipal()
		r.Input, _ = json.Marshal(api.ReadMediaRequest{Path: api.ReadMediaPath{Id: b.AssetId, RenditionId: b.RenditionId}, Query: &api.ReadMediaQuery{Lease: ptr(secret(t, b.Lease))}})
		opened, e := f.s.Open(context.Background(), r)
		if e != nil {
			t.Fatal(e)
		}
		opened.Close()
	})
	t.Run("active expiry", func(t *testing.T) {
		f := setup(t)
		f.s.options.LeaseTTL = 20 * time.Millisecond
		a := ready(t, f, resolveRequest())
		g, e := f.s.VerifyLease(context.Background(), secret(t, a.Lease), apiRequest(a))
		if e != nil {
			t.Fatal(e)
		}
		select {
		case <-g.Done:
		case <-time.After(time.Second):
			t.Fatal("expiry did not close Done")
		}
	})
}
func ptr(v string) *string { return &v }

func TestChangedOriginalSameSize(t *testing.T) {
	f := setup(t)
	a := ready(t, f, resolveRequest())
	st, e := os.Stat(f.path)
	if e != nil {
		t.Fatal(e)
	}
	changed := bytes.Repeat([]byte("fedcba9876543210"), len(f.data)/16)
	if e = os.WriteFile(f.path, changed, 0600); e != nil {
		t.Fatal(e)
	}
	next := st.ModTime().Add(time.Second)
	if e = os.Chtimes(f.path, next, next); e != nil {
		t.Fatal(e)
	}
	_, e = f.s.Open(context.Background(), apiRequest(a))
	errorCode(t, e, "not_found")
	_, e = f.s.InspectMedia(context.Background(), f.caller, api.InspectMediaRequest{Path: api.InspectMediaPath{Id: a.AssetId, RenditionId: a.RenditionId}})
	errorCode(t, e, "not_found")
	b := ready(t, f, resolveRequest())
	if a.Etag == b.Etag || a.AssetId == b.AssetId {
		t.Fatal("mtime change did not invalidate hash")
	}
	opened, e := f.s.Open(context.Background(), apiRequest(b))
	if e != nil {
		t.Fatal(e)
	}
	defer opened.Close()
	body, e := io.ReadAll(opened.Content)
	if e != nil || !bytes.Equal(body, changed) {
		t.Fatal("changed content", e)
	}
}
func TestInspectAndLocalBridge(t *testing.T) {
	f := setup(t)
	f.caller.Principal = apicore.LocalPrincipal()
	a := ready(t, f, resolveRequest())
	if a.Lease.SubjectDeviceId != "local" {
		t.Fatal(a.Lease.SubjectDeviceId)
	}
	token := secret(t, a.Lease)
	decoded, e := base64.RawURLEncoding.DecodeString(token)
	if e != nil || len(decoded) != 32 {
		t.Fatal("secret length", len(decoded), e)
	}
	headers, e := f.s.InspectMedia(context.Background(), f.caller, api.InspectMediaRequest{Path: api.InspectMediaPath{Id: a.AssetId, RenditionId: a.RenditionId}, Query: &api.InspectMediaQuery{Lease: &token}})
	if e != nil || headers.Etag != a.Etag || headers.ContentLength != a.ByteSize {
		t.Fatal(headers, e)
	}
	d, e := apicore.NewDispatcher(apicore.Options{})
	if e != nil {
		t.Fatal(e)
	}
	if e = d.Register("readMedia", func(ctx context.Context, r *apicore.Request) (apicore.Result, error) {
		in, e := apicore.DecodeInput[api.ReadMediaRequest](r)
		if e != nil {
			return apicore.Result{}, e
		}
		v, e := f.s.ReadMedia(ctx, application.Caller{Principal: r.Principal}, in)
		return apicore.Result{Body: v}, e
	}); e != nil {
		t.Fatal(e)
	}
	h, e := apihttp.NewBridgeRouter(apihttp.RouterOptions{Dispatcher: d, Bytes: f.s.ByteSource(), Leases: f.s.LeaseVerifier()})
	if e != nil {
		t.Fatal(e)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", a.Lease.Url, nil)
	r.Header.Set("Range", "bytes=0-15")
	h.ServeHTTP(w, r)
	if w.Code != 206 || !bytes.Equal(w.Body.Bytes(), f.data[:16]) {
		t.Fatal(w.Code, w.Body.String())
	}
	f.s.RevokeSubject("local")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", a.Lease.Url, nil))
	if w.Code != 401 {
		t.Fatal(w.Code, w.Body.String())
	}
}
