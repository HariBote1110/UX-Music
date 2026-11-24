//go:build unix

package mediadownloads

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/internal/uploadservice"
)

// putBlob stores data as a committed blob and returns the asset descriptor for it.
func putBlob(t *testing.T, f *fixture, data []byte) api.Asset {
	t.Helper()
	hash := digest(data)
	ref, e := f.blobs.Create(f.ctx)
	f.check(e)
	f.check(f.blobs.Append(f.ctx, ref, 0, bytes.NewReader(data), int64(len(data))))
	f.check(f.blobs.Promote(f.ctx, ref, hash))
	return api.Asset{AssetId: assetID(hash), Sha256: hash, ByteSize: strconv.Itoa(len(data)), ContentType: "audio/mpeg"}
}

// referenceWith runs the content-comparing reference check as the download and eviction paths do.
func referenceWith(ctx context.Context, f *fixture, a api.Asset) (bool, error) {
	snap, e := f.repo.Snapshot(f.ctx)
	if e != nil {
		return false, e
	}
	defer snap.Close()
	return assetReferencedBy(ctx, snap, a, referenceSize(ctx, f.blobs, a), true)
}

// TestReferenceCheckOpensOnlySameSizeLocators: a locator of another length cannot hold the blob's
// bytes, so it must never be opened (the FIFOs below would block forever). A same-length locator with
// the same bytes still counts as a reference.
func TestReferenceCheckOpensOnlySameSizeLocators(t *testing.T) {
	f := setup(t)
	content := []byte("0123456789abcdef")
	a := putBlob(t, f, content)
	dir := t.TempDir()
	for i := 0; i < 200; i++ {
		path := filepath.Join(dir, fmt.Sprintf("fifo-%03d.mp3", i))
		f.check(syscall.Mkfifo(path, 0o600))
		f.put(storage.FileLocators, fmt.Sprintf("trk_a_%03d", i), api.FileLocator{Path: path})
	}
	short := filepath.Join(dir, "short.mp3")
	f.check(os.WriteFile(short, []byte("0123"), 0o600))
	f.put(storage.FileLocators, "trk_b_short", api.FileLocator{Path: short})
	match := filepath.Join(dir, "match.mp3")
	f.check(os.WriteFile(match, content, 0o600))
	f.put(storage.FileLocators, "trk_z_match", api.FileLocator{Path: match})

	type result struct {
		ok  bool
		err error
	}
	done := make(chan result, 1)
	go func() {
		ok, err := referenceWith(f.ctx, f, a)
		done <- result{ok, err}
	}()
	select {
	case r := <-done:
		f.check(r.err)
		if !r.ok {
			t.Fatal("same-length locator with identical bytes not counted as a reference")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reference check opened a locator whose length differs from the blob")
	}
}

// TestReferenceCheckRejectsSameSizeDifferentContent: a same-length locator with other bytes is not a reference.
func TestReferenceCheckRejectsSameSizeDifferentContent(t *testing.T) {
	f := setup(t)
	a := putBlob(t, f, []byte("0123456789abcdef"))
	other := filepath.Join(t.TempDir(), "other.mp3")
	f.check(os.WriteFile(other, []byte("fedcba9876543210"), 0o600))
	f.put(storage.FileLocators, "trk_other", api.FileLocator{Path: other})
	ok, e := referenceWith(f.ctx, f, a)
	f.check(e)
	if ok {
		t.Fatal("different content counted as a reference")
	}
}

// TestReferenceCheckHonoursCancellation: a cancelled context stops the locator scan with its error.
func TestReferenceCheckHonoursCancellation(t *testing.T) {
	f := setup(t)
	a := putBlob(t, f, []byte("0123456789abcdef"))
	dir := t.TempDir()
	for i := 0; i < 50; i++ {
		path := filepath.Join(dir, fmt.Sprintf("same-%02d.mp3", i))
		f.check(os.WriteFile(path, []byte("fedcba9876543210"), 0o600))
		f.put(storage.FileLocators, fmt.Sprintf("trk_c_%02d", i), api.FileLocator{Path: path})
	}
	ctx, cancel := context.WithCancel(f.ctx)
	cancel()
	_, e := referenceWith(ctx, f, a)
	if e != context.Canceled {
		t.Fatal("cancelled reference check returned", e)
	}
}

// cancelAfterDelete cancels the reconcile context once its first blob is deleted.
type cancelAfterDelete struct {
	*uploadservice.FileBlobStore
	cancel context.CancelFunc
}

func (s *cancelAfterDelete) DeleteBlob(ctx context.Context, hash string) error {
	if err := s.FileBlobStore.DeleteBlob(ctx, hash); err != nil {
		return err
	}
	s.cancel()
	return nil
}

// TestReconcileStopsOnCancellation: after cancellation Reconcile returns promptly and deletes nothing more.
func TestReconcileStopsOnCancellation(t *testing.T) {
	f := setup(t)
	var hashes []string
	for i := 0; i < 40; i++ {
		a := putBlob(t, f, []byte(fmt.Sprintf("orphan-%02d", i)))
		hashes = append(hashes, a.Sha256)
	}
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	blobs := &cancelAfterDelete{FileBlobStore: f.blobs, cancel: cancel}
	s := New(Options{Repository: f.repo, Blobs: blobs, Leases: leaseFake{}})
	done := make(chan error, 1)
	go func() {
		_, e := s.Reconcile(ctx)
		done <- e
	}()
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("cancelled reconcile reported success")
		}
	case <-time.After(1 * time.Second):
		t.Fatal("cancelled reconcile did not return promptly")
	}
	remaining := 0
	for _, hash := range hashes {
		if _, e := f.blobs.StatBlob(f.ctx, hash); e == nil {
			remaining++
		}
	}
	if remaining != len(hashes)-1 {
		t.Fatal("reconcile deleted after cancellation, remaining:", remaining)
	}
}

// TestBlobReferencedByAliasedAsset: with includeAssets false (the eviction
// check) the victim's own asset record is not a reference, but a second
// asset record over the same content is — deleting the shared blob would
// break that asset.
func TestBlobReferencedByAliasedAsset(t *testing.T) {
	f := setup(t)
	a := putBlob(t, f, []byte("0123456789abcdef"))
	f.put(storage.Assets, a.AssetId, a)
	snap, e := f.repo.Snapshot(f.ctx)
	f.check(e)
	ref, e := blobReferenced(f.ctx, snap, a, -1, false, false)
	f.check(e)
	snap.Close()
	if ref {
		t.Fatal("own asset counted as a reference")
	}
	alias := a
	alias.AssetId = "ast_alias"
	f.put(storage.Assets, alias.AssetId, alias)
	snap, e = f.repo.Snapshot(f.ctx)
	f.check(e)
	defer snap.Close()
	ref, e = blobReferenced(f.ctx, snap, a, -1, false, false)
	f.check(e)
	if !ref {
		t.Fatal("aliased asset not counted as a reference")
	}
}
