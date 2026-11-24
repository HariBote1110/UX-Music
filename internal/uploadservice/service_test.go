package uploadservice

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
)

var ctx = context.Background()

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func size(n int) string   { return strconv.Itoa(n) }

type fixture struct {
	s       *Service
	repo    repository.Repository
	store   *FileBlobStore
	now     time.Time
	serial  int
	commits int
	fail    bool
}
type failingRepository struct {
	repository.Repository
	f *fixture
}

func (r failingRepository) Commit(c context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	if r.f.fail {
		r.f.fail = false
		return repository.CommitResult{}, errors.New("injected")
	}
	out, e := r.Repository.Commit(c, q)
	if e == nil {
		r.f.commits++
	}
	return out, e
}
func setup(t *testing.T, change func(*Options)) *fixture {
	t.Helper()
	f := &fixture{now: time.Now().UTC().Truncate(time.Second)}
	r, e := repository.Open(filepath.Join(t.TempDir(), "repo"), repository.Options{})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { r.Close() })
	f.repo = r
	f.store = NewFileBlobStore(filepath.Join(t.TempDir(), "store"))
	o := Options{Repository: failingRepository{r, f}, Clock: func() time.Time { return f.now }, Store: f.store, HostDeviceID: func() string { return "dev_host" }}
	if change != nil {
		change(&o)
	}
	f.s = New(o)
	return f
}
func (f *fixture) caller() application.Caller {
	f.serial++
	return application.Caller{RequestID: fmt.Sprintf("req_%d", f.serial), Principal: apicore.DevicePrincipal("dev_a", apicore.ScopeSet{"library.write": {}, "sync.write": {}})}
}

var schemaOnce sync.Once
var schemaDoc *openapi3.T
var schemaErr error

func valid(t *testing.T, name string, v any) {
	t.Helper()
	schemaOnce.Do(func() { schemaDoc, schemaErr = openapi3.NewLoader().LoadFromFile("../../api/openapi.yaml") })
	if schemaErr != nil {
		t.Fatal(schemaErr)
	}
	d := schemaDoc
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	var x any
	if e = json.Unmarshal(b, &x); e != nil {
		t.Fatal(e)
	}
	if e = d.Components.Schemas[name].Value.VisitJSON(x); e != nil {
		t.Fatalf("%s: %v (%s)", name, e, b)
	}
}
func code(t *testing.T, e error, want string) {
	t.Helper()
	var a *apicore.APIError
	if !errors.As(e, &a) || a.Code != want {
		t.Fatalf("error %v, want %s", e, want)
	}
	valid(t, "ApiError", a.ErrorDTO())
}
func (f *fixture) create(t *testing.T, b []byte) api.Upload {
	t.Helper()
	v, e := f.s.CreateUpload(ctx, f.caller(), api.CreateUploadRequest{Body: api.UploadCreate{ByteSize: size(len(b)), Sha256: sum(b), ContentType: "audio/flac", Purpose: "library"}})
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "Upload", v)
	return v
}
func (f *fixture) write(t *testing.T, id string, off int, b []byte) (api.UploadOffset, error) {
	t.Helper()
	v, e := f.s.WriteUpload(WithUploadBody(ctx, bytes.NewReader(b)), f.caller(), api.WriteUploadRequest{Path: api.WriteUploadPath{Id: id}, Headers: api.WriteUploadHeaders{UploadOffset: size(off)}, Transfer: api.UploadBytes{Offset: size(off), ByteSize: size(len(b))}})
	if e == nil {
		valid(t, "UploadOffset", v)
	}
	return v, e
}
func commitRequest(id string, b []byte) api.CommitUploadRequest {
	return api.CommitUploadRequest{Path: api.CommitUploadPath{Id: id}, Body: api.UploadCommit{ExpectedByteSize: size(len(b)), Sha256: sum(b)}}
}
func (f *fixture) commit(t *testing.T, id string, b []byte) api.Asset {
	t.Helper()
	a, e := f.s.CommitUpload(ctx, f.caller(), commitRequest(id, b))
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "Asset", a)
	return a
}
func record(t *testing.T, f *fixture, id string) api.UploadRecord {
	t.Helper()
	s, e := f.repo.Snapshot(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	b, ok := s.Get(storage.Uploads, id)
	if !ok {
		t.Fatal("missing upload")
	}
	var r api.UploadRecord
	if e = json.Unmarshal(b, &r); e != nil {
		t.Fatal(e)
	}
	valid(t, "UploadRecord", r)
	return r
}
func TestUploadOffsets(t *testing.T) {
	f := setup(t, nil)
	b := []byte("abcdefghijkl")
	u := f.create(t, b)
	for _, p := range []struct {
		o int
		b []byte
	}{{0, b[:3]}, {3, b[3:7]}, {7, b[7:]}} {
		if _, e := f.write(t, u.UploadId, p.o, p.b); e != nil {
			t.Fatal(e)
		}
	}
	before := f.commits
	_, e := f.write(t, u.UploadId, 0, []byte("x"))
	code(t, e, "revision_conflict")
	_, e = f.write(t, u.UploadId, len(b), []byte("x"))
	code(t, e, "payload_too_large")
	if f.commits != before {
		t.Fatal("rejected write committed")
	}
	a := f.commit(t, u.UploadId, b)
	r, got, e := f.s.OpenAsset(ctx, a.AssetId)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	out, _ := io.ReadAll(r)
	if !bytes.Equal(out, b) || got != a {
		t.Fatal("asset mismatch")
	}
	valid(t, "Asset", got)
}
func TestUploadResume(t *testing.T) {
	f := setup(t, nil)
	b := []byte("resume after crash")
	u := f.create(t, b)
	f.fail = true
	_, e := f.write(t, u.UploadId, 0, b[:5])
	code(t, e, "internal_error")
	f.s = New(f.s.o)
	if record(t, f, u.UploadId).ReceivedBytes != "0" {
		t.Fatal("offset advanced")
	}
	if _, e = f.write(t, u.UploadId, 0, b); e != nil {
		t.Fatal(e)
	}
	f.commit(t, u.UploadId, b)
}
func TestUploadCommitRetry(t *testing.T) {
	f := setup(t, nil)
	b := []byte("retry")
	u := f.create(t, b)
	f.write(t, u.UploadId, 0, b)
	c := f.caller()
	req := commitRequest(u.UploadId, b)
	a, e := f.s.CommitUpload(ctx, c, req)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "Asset", a)
	n := f.commits
	a2, e := f.s.CommitUpload(ctx, c, req)
	if e != nil || a2 != a || f.commits != n {
		t.Fatal("retry committed", e)
	}
	a2 = f.commit(t, u.UploadId, b)
	if a2 != a {
		t.Fatal("new key changed asset")
	}
	u = f.create(t, b)
	f.write(t, u.UploadId, 0, b)
	req = commitRequest(u.UploadId, []byte("wrong"))
	_, e = f.s.CommitUpload(ctx, f.caller(), req)
	code(t, e, "precondition_failed")
	if record(t, f, u.UploadId).State != "cancelled" {
		t.Fatal("not cancelled")
	}
	refs, e := f.store.ListStaging(ctx)
	if e != nil || len(refs) != 0 {
		t.Fatal("staging retained", refs, e)
	}
}
func TestUploadCancelAndExpiry(t *testing.T) {
	f := setup(t, nil)
	u := f.create(t, []byte("x"))
	c := f.caller()
	r := api.CancelUploadRequest{Path: api.CancelUploadPath{Id: u.UploadId}, Body: api.UploadIdRequest{Id: u.UploadId}}
	v, e := f.s.CancelUpload(ctx, c, r)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "MutationReceipt", v)
	n := f.commits
	v, e = f.s.CancelUpload(ctx, c, r)
	if e != nil || f.commits != n {
		t.Fatal(e)
	}
	valid(t, "MutationReceipt", v)
	_, e = f.write(t, u.UploadId, 0, []byte("x"))
	code(t, e, "precondition_failed")
	u = f.create(t, []byte("y"))
	f.now = f.now.Add(25 * time.Hour)
	n, e = f.s.ExpireUploads(ctx)
	if e != nil || n != 1 {
		t.Fatal(n, e)
	}
	_, e = f.write(t, u.UploadId, 0, []byte("y"))
	code(t, e, "precondition_failed")
	if _, e = f.store.Create(ctx); e != nil {
		t.Fatal(e)
	}
	if _, e = f.s.ExpireUploads(ctx); e != nil {
		t.Fatal(e)
	}
	refs, e := f.store.ListStaging(ctx)
	if e != nil || len(refs) != 0 {
		t.Fatal(refs, e)
	}
}
func TestUploadOwnershipAndPurpose(t *testing.T) {
	f := setup(t, nil)
	u := f.create(t, []byte("x"))
	c := f.caller()
	c.Principal.DeviceID = "dev_other"
	_, e := f.s.CommitUpload(ctx, c, commitRequest(u.UploadId, []byte("x")))
	code(t, e, "not_found")
	for _, p := range []api.UploadCreatePurpose{"sync", "library", "lyrics", "artwork"} {
		c = f.caller()
		c.Principal.Scopes = apicore.ScopeSet{}
		_, e = f.s.CreateUpload(ctx, c, api.CreateUploadRequest{Body: api.UploadCreate{ByteSize: "1", Sha256: sum([]byte("x")), ContentType: "audio/flac", Purpose: p}})
		code(t, e, "permission_denied")
	}
}
func TestUploadNotInLibrary(t *testing.T) {
	f := setup(t, nil)
	b := []byte("only an asset")
	u := f.create(t, b)
	f.write(t, u.UploadId, 0, b)
	a := f.commit(t, u.UploadId, b)
	if a.AssetId != "ast_"+sum(b)[:32] || a.Sha256 != sum(b) {
		t.Fatal(a)
	}
	s, _ := f.repo.Snapshot(ctx)
	defer s.Close()
	for _, col := range []string{storage.Tracks, storage.Albums, storage.FileLocators} {
		rows, _ := s.List(col, repository.ListOptions{})
		if len(rows) != 0 {
			t.Fatal(col)
		}
	}
}
func TestUploadCapacity(t *testing.T) {
	f := setup(t, func(o *Options) { o.MaxUploadBytes = 3; o.MaxOpenPerOwner = 1 })
	_, e := f.s.CreateUpload(ctx, f.caller(), api.CreateUploadRequest{Body: api.UploadCreate{ByteSize: "4", Purpose: "library", Sha256: sum(nil), ContentType: "audio/flac"}})
	code(t, e, "payload_too_large")
	f.create(t, []byte("a"))
	_, e = f.s.CreateUpload(ctx, f.caller(), api.CreateUploadRequest{Body: api.UploadCreate{ByteSize: "1", Purpose: "library", Sha256: sum([]byte("b")), ContentType: "audio/flac"}})
	code(t, e, "rate_limited")
	f = setup(t, func(o *Options) { o.FreeSpace = func(context.Context) (int64, error) { return 2, nil } })
	f.create(t, []byte("ab"))
	_, e = f.s.CreateUpload(ctx, f.caller(), api.CreateUploadRequest{Body: api.UploadCreate{ByteSize: "1", Purpose: "library", Sha256: sum([]byte("b")), ContentType: "audio/flac"}})
	code(t, e, "insufficient_storage")
}
func TestFileBlobStore(t *testing.T) {
	root := filepath.Join(t.TempDir(), "store")
	s := NewFileBlobStore(root)
	b := []byte("durable blob")
	ref, e := s.Create(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Append(ctx, ref, 0, bytes.NewReader(b), int64(len(b))); e != nil {
		t.Fatal(e)
	}
	for p, m := range map[string]os.FileMode{root: 0700, filepath.Join(root, "staging"): 0700, filepath.Join(root, "staging", ref): 0600} {
		st, e := os.Stat(p)
		if e != nil || st.Mode().Perm() != m {
			t.Fatal(p, st, e)
		}
	}
	if e = s.Promote(ctx, ref, sum(b)); e != nil {
		t.Fatal(e)
	}
	ref, e = s.Create(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Append(ctx, ref, 0, bytes.NewReader(b), int64(len(b))); e != nil {
		t.Fatal(e)
	}
	if e = s.Promote(ctx, ref, sum(b)); e != nil {
		t.Fatal(e)
	}
	r, e := s.OpenBlob(ctx, sum(b))
	if e != nil {
		t.Fatal(e)
	}
	out, _ := io.ReadAll(r)
	r.Close()
	if !bytes.Equal(out, b) {
		t.Fatal("blob mismatch")
	}
	st, e := os.Stat(filepath.Join(root, "blobs", sum(b)))
	if e != nil || st.Mode().Perm() != 0600 {
		t.Fatal(st, e)
	}
}

func TestWriteIdempotencyBindsBody(t *testing.T) {
	f := setup(t, nil)
	u := f.create(t, []byte("abc"))
	c := f.caller()
	req := api.WriteUploadRequest{Path: api.WriteUploadPath{Id: u.UploadId}, Headers: api.WriteUploadHeaders{UploadOffset: "0"}, Transfer: api.UploadBytes{Offset: "0", ByteSize: "3"}}
	for i, b := range []string{"abc", "abc", "xyz"} {
		v, e := f.s.WriteUpload(WithUploadBody(ctx, bytes.NewBufferString(b)), c, req)
		if i == 2 {
			code(t, e, "precondition_failed")
		} else {
			if e != nil {
				t.Fatal(e)
			}
			valid(t, "UploadOffset", v)
		}
	}
}
func TestFailedCancelPreservesStaging(t *testing.T) {
	f := setup(t, nil)
	b := []byte("abc")
	u := f.create(t, b)
	f.write(t, u.UploadId, 0, b)
	f.fail = true
	_, e := f.s.CancelUpload(ctx, f.caller(), api.CancelUploadRequest{Path: api.CancelUploadPath{Id: u.UploadId}, Body: api.UploadIdRequest{Id: u.UploadId}})
	code(t, e, "internal_error")
	f.commit(t, u.UploadId, b)
}

type heldReader struct {
	entered chan struct{}
	release chan struct{}
	r       io.Reader
	once    bool
}

func (r *heldReader) Read(b []byte) (int, error) {
	if !r.once {
		r.once = true
		close(r.entered)
		<-r.release
	}
	return r.r.Read(b)
}
func TestConcurrentWriter(t *testing.T) {
	f := setup(t, nil)
	u := f.create(t, []byte("abc"))
	h := &heldReader{entered: make(chan struct{}), release: make(chan struct{}), r: bytes.NewBufferString("abc")}
	c := f.caller()
	other := f.caller()
	done := make(chan error, 1)
	req := api.WriteUploadRequest{Path: api.WriteUploadPath{Id: u.UploadId}, Headers: api.WriteUploadHeaders{UploadOffset: "0"}, Transfer: api.UploadBytes{Offset: "0", ByteSize: "3"}}
	go func() { _, e := f.s.WriteUpload(WithUploadBody(ctx, h), c, req); done <- e }()
	<-h.entered
	_, e := f.s.WriteUpload(WithUploadBody(ctx, bytes.NewBufferString("abc")), other, req)
	close(h.release)
	first := <-done
	code(t, e, "resource_busy")
	if first != nil {
		t.Fatal(first)
	}
}

type conflictRepository struct {
	repository.Repository
	remaining int
	requests  []repository.CommitRequest
}

func (r *conflictRepository) Commit(c context.Context, q repository.CommitRequest) (repository.CommitResult, error) {
	if r.remaining > 0 {
		r.remaining--
		return repository.CommitResult{}, repository.ErrRevisionConflict
	}
	out, e := r.Repository.Commit(c, q)
	if e == nil {
		r.requests = append(r.requests, q)
	}
	return out, e
}
func TestRevisionRetriesAndAtomicRecords(t *testing.T) {
	f := setup(t, nil)
	r := &conflictRepository{Repository: f.repo, remaining: 2}
	f.s.o.Repository = r
	b := []byte("conflicts")
	u := f.create(t, b)
	r.remaining = 2
	if _, e := f.write(t, u.UploadId, 0, b); e != nil {
		t.Fatal(e)
	}
	r.remaining = 2
	f.commit(t, u.UploadId, b)
	if len(r.requests) != 3 {
		t.Fatal("successful commit count", len(r.requests))
	}
	for _, q := range r.requests {
		if len(q.Receipts) != 1 || len(q.ChangeLog) != len(q.Entities) {
			t.Fatal("incomplete transaction")
		}
		for i, v := range q.Entities {
			if q.ChangeLog[i].Collection != v.Collection || !bytes.Equal(q.ChangeLog[i].Value, v.Value) {
				t.Fatal("changelog differs")
			}
			var x any
			if e := json.Unmarshal(v.Value, &x); e != nil {
				t.Fatal(e)
			}
			valid(t, storage.Schemas[v.Collection], x)
		}
	}
}
func TestCreateIdempotencyAndScopeReplay(t *testing.T) {
	f := setup(t, nil)
	c := f.caller()
	b := []byte("abc")
	req := api.CreateUploadRequest{Body: api.UploadCreate{ByteSize: "3", Sha256: sum(b), ContentType: "audio/flac", Purpose: "sync"}}
	u, e := f.s.CreateUpload(ctx, c, req)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "Upload", u)
	n := f.commits
	v, e := f.s.CreateUpload(ctx, c, req)
	if e != nil || v != u || f.commits != n {
		t.Fatal("create replay", e)
	}
	valid(t, "Upload", v)
	req.Body.Purpose = "library"
	_, e = f.s.CreateUpload(ctx, c, req)
	code(t, e, "precondition_failed")
	c.RequestID = ""
	_, e = f.s.CreateUpload(ctx, c, req)
	code(t, e, "invalid_request")
	writeCaller := f.caller()
	w := api.WriteUploadRequest{Path: api.WriteUploadPath{Id: u.UploadId}, Headers: api.WriteUploadHeaders{UploadOffset: "0"}, Transfer: api.UploadBytes{Offset: "0", ByteSize: "3"}}
	o, e := f.s.WriteUpload(WithUploadBody(ctx, bytes.NewReader(b)), writeCaller, w)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "UploadOffset", o)
	writeCaller.Principal.Scopes = apicore.ScopeSet{"library.write": {}}
	_, e = f.s.WriteUpload(WithUploadBody(ctx, bytes.NewReader(b)), writeCaller, w)
	code(t, e, "permission_denied")
}
func TestCommitFailureAfterPromotion(t *testing.T) {
	f := setup(t, nil)
	b := []byte("promoted before failed commit")
	u := f.create(t, b)
	f.write(t, u.UploadId, 0, b)
	c := f.caller()
	req := commitRequest(u.UploadId, b)
	f.fail = true
	_, e := f.s.CommitUpload(ctx, c, req)
	code(t, e, "internal_error")
	f.s = New(f.s.o)
	a, e := f.s.CommitUpload(ctx, c, req)
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "Asset", a)
	if a.Sha256 != sum(b) {
		t.Fatal(a)
	}
}
func TestCommitStreamHashMismatch(t *testing.T) {
	f := setup(t, nil)
	b := []byte("abc")
	u := f.create(t, b)
	f.write(t, u.UploadId, 0, []byte("xyz"))
	c := f.caller()
	req := commitRequest(u.UploadId, b)
	_, e := f.s.CommitUpload(ctx, c, req)
	code(t, e, "precondition_failed")
	n := f.commits
	_, e = f.s.CommitUpload(ctx, c, req)
	code(t, e, "precondition_failed")
	if n != f.commits {
		t.Fatal("mismatch replay committed")
	}
	refs, e := f.store.ListStaging(ctx)
	if e != nil || len(refs) != 0 {
		t.Fatal("staging retained")
	}
}
func TestLocalOwnerAndBodyLengths(t *testing.T) {
	f := setup(t, nil)
	c := f.caller()
	c.Principal = apicore.LocalPrincipal()
	u, e := f.s.CreateUpload(ctx, c, api.CreateUploadRequest{Body: api.UploadCreate{ByteSize: "3", Sha256: sum([]byte("abc")), ContentType: "audio/flac", Purpose: "library"}})
	if e != nil {
		t.Fatal(e)
	}
	valid(t, "Upload", u)
	if record(t, f, u.UploadId).OwnerDeviceId != "dev_host" {
		t.Fatal("local owner")
	}
	for _, tt := range []struct{ body, want string }{{"a", "invalid_request"}, {"abcd", "payload_too_large"}} {
		c = f.caller()
		c.Principal = apicore.LocalPrincipal()
		_, e = f.s.WriteUpload(WithUploadBody(ctx, bytes.NewBufferString(tt.body)), c, api.WriteUploadRequest{Path: api.WriteUploadPath{Id: u.UploadId}, Headers: api.WriteUploadHeaders{UploadOffset: "0"}, Transfer: api.UploadBytes{Offset: "0", ByteSize: "3"}})
		code(t, e, tt.want)
		if record(t, f, u.UploadId).ReceivedBytes != "0" {
			t.Fatal("offset changed")
		}
	}
}

func TestOpenCommittedUpload(t *testing.T) {
	f := setup(t, nil)
	data := []byte("lyrics text")
	c := f.caller()
	u, e := f.s.CreateUpload(ctx, c, api.CreateUploadRequest{Body: api.UploadCreate{Purpose: "lyrics", ContentType: "text/plain", ByteSize: size(len(data)), Sha256: sum(data)}})
	if e != nil {
		t.Fatal(e)
	}
	_, _, e = f.s.OpenCommittedUpload(ctx, c, u.UploadId, "lyrics")
	code(t, e, "precondition_failed")
	if _, e = f.write(t, u.UploadId, 0, data); e != nil {
		t.Fatal(e)
	}
	a := f.commit(t, u.UploadId, data)
	r, got, e := f.s.OpenCommittedUpload(ctx, c, u.UploadId, "lyrics")
	if e != nil {
		t.Fatal(e)
	}
	b, e := io.ReadAll(r)
	r.Close()
	if e != nil || !bytes.Equal(b, data) || got != a {
		t.Fatal("committed bytes differ")
	}
	other := c
	other.Principal.DeviceID = "dev_other"
	_, _, e = f.s.OpenCommittedUpload(ctx, other, u.UploadId, "lyrics")
	code(t, e, "not_found")
	_, _, e = f.s.OpenCommittedUpload(ctx, c, u.UploadId, "library")
	code(t, e, "permission_denied")
}

// One record with unreadable staging metadata must not abort expiry for
// every other record, run after run.
func TestExpireUploadsSkipsCorruptRecord(t *testing.T) {
	f := setup(t, nil)
	bad := f.create(t, []byte("x"))
	good := f.create(t, []byte("y"))
	rec := record(t, f, bad.UploadId)
	rec.StagingRef = "not-json"
	snap, e := f.repo.Snapshot(ctx)
	if e != nil {
		t.Fatal(e)
	}
	rev := snap.Revision()
	snap.Close()
	if _, e = f.repo.Commit(ctx, repository.CommitRequest{ExpectedRevision: rev, Entities: []repository.EntityChange{{Collection: storage.Uploads, ID: rec.UploadId, Value: raw(rec)}}}); e != nil {
		t.Fatal(e)
	}
	f.now = f.now.Add(25 * time.Hour)
	n, e := f.s.ExpireUploads(ctx)
	if e != nil || n != 2 {
		t.Fatal(n, e)
	}
	if record(t, f, good.UploadId).State != "expired" {
		t.Fatal("good record not expired")
	}
	if record(t, f, bad.UploadId).State != "expired" {
		t.Fatal("corrupt record not expired")
	}
}
