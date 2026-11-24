package media

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/internal/uploadservice"
)

type localLeaseChecker interface{ ActiveLease(string) bool }

var _ localLeaseChecker = (*Service)(nil)

func TestActiveLease(t *testing.T) {
	f := setup(t)
	a := ready(t, f, resolveRequest())
	if !f.s.ActiveLease(a.AssetId) || f.s.ActiveLease("missing") {
		t.Fatal("live lease lookup")
	}
	f.now.Add(int64(f.s.options.LeaseTTL))
	if f.s.ActiveLease(a.AssetId) {
		t.Fatal("expired lease active")
	}
	a = ready(t, f, resolveRequest())
	f.s.RevokeSubject(f.caller.Principal.DeviceID)
	if f.s.ActiveLease(a.AssetId) {
		t.Fatal("revoked lease active")
	}
}
func TestLeaseGuard(t *testing.T) {
	f := setup(t)
	var inside atomic.Bool
	var calls atomic.Int32
	f.s.options.LeaseGuard = func(ctx context.Context, issue func() error) error {
		inside.Store(true)
		defer inside.Store(false)
		calls.Add(1)
		before := len(f.s.leases)
		err := issue()
		if err == nil && len(f.s.leases) != before+1 {
			t.Error("issue outside guard")
		}
		return err
	}
	a := ready(t, f, resolveRequest())
	q := resolveRequest()
	q.Body.RenewLeaseId = &a.Lease.LeaseId
	ready(t, f, q)
	if calls.Load() != 2 || inside.Load() {
		t.Fatal("guard calls", calls.Load())
	}
	rejected := errors.New("guard rejected")
	f.s.options.LeaseGuard = func(context.Context, func() error) error { return rejected }
	before := len(f.s.leases)
	if _, err := f.s.ResolveMedia(context.Background(), f.caller, q); !errors.Is(err, rejected) {
		t.Fatal(err)
	}
	if len(f.s.leases) != before {
		t.Fatal("guard rejection issued lease")
	}
	f.s.options.LeaseGuard = func(_ context.Context, issue func() error) error {
		if err := issue(); err != nil {
			return err
		}
		return rejected
	}
	if _, err := f.s.ResolveMedia(context.Background(), f.caller, q); !errors.Is(err, rejected) {
		t.Fatal(err)
	}
	if len(f.s.leases) != before {
		t.Fatal("guard error retained issued lease")
	}

}
func TestOnLocalRead(t *testing.T) {
	f := setup(t)
	a := ready(t, f, resolveRequest())
	called := make(chan string, 4)
	release := make(chan struct{})
	defer close(release)
	f.s.options.OnLocalRead = func(_ context.Context, id string) {
		f.s.leasesMu.Lock()
		f.s.leasesMu.Unlock()
		f.s.filesMu.Lock()
		f.s.filesMu.Unlock()
		called <- id
		<-release
		panic("isolated callback")
	}
	opened, err := f.s.Open(context.Background(), apiRequest(a))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.Copy(io.Discard, opened.Content); err != nil {
		t.Fatal(err)
	}
	select {
	case <-called:
		t.Fatal("called before response close")
	default:
	}
	done := make(chan struct{})
	go func() { opened.Close(); opened.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("slow callback blocked close")
	}
	select {
	case id := <-called:
		if id != a.AssetId {
			t.Fatal(id)
		}
	case <-time.After(time.Second):
		t.Fatal("callback absent")
	}

	// Metadata-only opens and interrupted streams do not count as local reads.
	metadata, err := f.s.Open(context.Background(), apiRequest(a))
	if err != nil {
		t.Fatal(err)
	}
	metadata.Close()
	cancelled, cancel := context.WithCancel(context.Background())
	interrupted, err := f.s.Open(cancelled, apiRequest(a))
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err = io.Copy(io.Discard, interrupted.Content); err == nil {
		t.Fatal("cancelled stream succeeded")
	}
	interrupted.Close()
	if err = os.Remove(f.path); err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.Open(context.Background(), apiRequest(a)); err == nil {
		t.Fatal("missing read succeeded")
	}
	select {
	case <-called:
		t.Fatal("duplicate or failed read callback")
	case <-time.After(20 * time.Millisecond):
	}
}
func TestBlobFallback(t *testing.T) {
	for _, staleLocator := range []bool{false, true} {
		t.Run(fmt.Sprint(staleLocator), func(t *testing.T) {
			f := setup(t)
			a := ready(t, f, resolveRequest())
			store := uploadservice.NewFileBlobStore(t.TempDir())
			ctx := context.Background()
			ref, err := store.Create(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err = store.Append(ctx, ref, 0, bytes.NewReader(f.data), int64(len(f.data))); err != nil {
				t.Fatal(err)
			}
			if err = store.Promote(ctx, ref, a.Sha256); err != nil {
				t.Fatal(err)
			}
			f.s.options.Blobs = store
			put(t, f.repo, storage.CacheEntries, a.AssetId, api.CacheEntryRecord{AssetId: a.AssetId, ByteSize: a.ByteSize, State: "ready", LastAccessedAt: time.Unix(0, f.now.Load())})
			put(t, f.repo, storage.Tracks, "track", map[string]any{"id": "track", "source": map[string]any{"kind": "file", "assetId": a.AssetId}})
			if err = os.Remove(f.path); err != nil {
				t.Fatal(err)
			}
			if !staleLocator {
				if _, err = f.repo.Commit(ctx, repository.CommitRequest{Entities: []repository.EntityChange{{Collection: storage.FileLocators, ID: "track", Delete: true}}}); err != nil {
					t.Fatal(err)
				}
			}
			f.s.RevokeSubject(f.caller.Principal.DeviceID)
			f.s = New(f.s.options)
			b := ready(t, f, resolveRequest())
			if b.AssetId != a.AssetId || b.Etag != a.Etag || b.ByteSize != strconv.Itoa(len(f.data)) {
				t.Fatal("blob descriptor mismatch")
			}
			called := make(chan string, 1)
			f.s.options.OnLocalRead = func(_ context.Context, id string) { called <- id }
			h := router(t, f)
			w := httptest.NewRecorder()
			r := httptest.NewRequest("GET", b.Lease.Url, nil)
			r.Header.Set("Range", "bytes=7-31")
			h.ServeHTTP(w, r)
			if w.Code != 206 || !bytes.Equal(w.Body.Bytes(), f.data[7:32]) || w.Header().Get("ETag") != a.Etag {
				t.Fatal("blob range mismatch", w.Code)
			}
			select {
			case id := <-called:
				if id != a.AssetId {
					t.Fatal(id)
				}
			case <-time.After(time.Second):
				t.Fatal("blob touch absent")
			}
			q := resolveRequest()
			_ = q.Body.Resource.FromAssetRef(api.AssetRef{Kind: "asset", AssetId: a.AssetId})
			ready(t, f, q)
			put(t, f.repo, storage.CacheEntries, a.AssetId, api.CacheEntryRecord{AssetId: a.AssetId, ByteSize: a.ByteSize, State: "evicting"})
			resolution, err := f.s.ResolveMedia(ctx, f.caller, resolveRequest())
			unavailable, _ := resolution.AsMediaUnavailable()
			if err != nil || unavailable.Reason != "file_missing" {
				t.Fatal("evicting blob served", err)
			}
		})
	}
}

func TestPublishBlobAsset(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	data := []byte("exported lyrics")
	hash := sha256.Sum256(data)
	digest := hex.EncodeToString(hash[:])
	asset := api.Asset{AssetId: "ast_" + digest[:32], Sha256: digest, ByteSize: strconv.Itoa(len(data)), ContentType: "text/plain; charset=utf-8"}
	store := uploadservice.NewFileBlobStore(t.TempDir())
	ref, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Append(ctx, ref, 0, bytes.NewReader(data), int64(len(data))); err != nil {
		t.Fatal(err)
	}
	if err = store.Promote(ctx, ref, digest); err != nil {
		t.Fatal(err)
	}
	f.s.options.Blobs = store
	lease, err := f.s.PublishBlobAsset(ctx, f.caller, asset)
	if err != nil {
		t.Fatal(err)
	}
	a := api.MediaReady{AssetId: asset.AssetId, RenditionId: "original", Lease: lease}
	request := apiRequest(a)
	leaseURL, _ := url.Parse(lease.Url)
	token := leaseURL.Query().Get("lease")
	request.Input, _ = json.Marshal(api.ReadMediaRequest{Path: api.ReadMediaPath{Id: asset.AssetId, RenditionId: "original"}, Query: &api.ReadMediaQuery{Lease: &token}})
	opened, err := f.s.Open(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(opened.Content)
	opened.Close()
	if err != nil || !bytes.Equal(b, data) {
		t.Fatal("export bytes differ")
	}
	foreignValue := *request
	foreign := &foreignValue
	foreign.Principal.Kind = apicore.Device
	foreign.Principal.DeviceID = "dev_other"
	if _, err = f.s.Open(ctx, foreign); err == nil {
		t.Fatal("lease ownership bypass")
	}
	broken := asset
	broken.ByteSize = strconv.Itoa(len(data) + 1)
	if _, err = f.s.PublishBlobAsset(ctx, f.caller, broken); err == nil {
		t.Fatal("invalid asset accepted")
	}
	f.s.RevokeSubject(f.caller.Principal.DeviceID)
	if _, err = f.s.Open(ctx, request); err == nil {
		t.Fatal("revoked export lease accepted")
	}
}

// The locator scan behind assetPath must skip a locator that cannot be
// identified (here a directory) and still resolve the asset from a later one.
func TestAssetPathSkipsUnidentifiableLocators(t *testing.T) {
	f := setup(t)
	a := ready(t, f, resolveRequest())
	put(t, f.repo, storage.FileLocators, "0bad", api.FileLocator{Path: t.TempDir()})
	fresh := New(Options{Repository: f.repo, Clock: func() time.Time { return time.Unix(0, f.now.Load()) }})
	opened, e := fresh.Open(context.Background(), apiRequest(a))
	if e != nil {
		t.Fatal(e)
	}
	defer opened.Close()
	b, e := io.ReadAll(opened.Content)
	if e != nil || !bytes.Equal(b, f.data) {
		t.Fatalf("%v %d", e, len(b))
	}
}
