//go:build unix

package mediadownloads

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/storage"
)

// TestReconcileStartUpDoesNotReadLocatorContents pins the start-up blob collection to durable
// records. Each locator is a named pipe: opening it for reading blocks until a writer appears,
// so any content read of a locator makes Reconcile miss the deadline. Referenced blobs must
// survive and unreferenced blobs must still be collected.
func TestReconcileStartUpDoesNotReadLocatorContents(t *testing.T) {
	f := setup(t)
	dir := t.TempDir()
	for i := 0; i < 200; i++ {
		path := filepath.Join(dir, fmt.Sprintf("local-%03d.mp3", i))
		if e := syscall.Mkfifo(path, 0o600); e != nil {
			t.Fatal(e)
		}
		f.put(storage.FileLocators, fmt.Sprintf("trk_local_%03d", i), api.FileLocator{Path: path})
	}
	referenced := map[string]bool{}
	orphans := map[string]bool{}
	for i := 0; i < 40; i++ {
		data := []byte(fmt.Sprintf("artwork-%02d", i))
		hash := digest(data)
		ref, e := f.blobs.Create(f.ctx)
		f.check(e)
		f.check(f.blobs.Append(f.ctx, ref, 0, bytes.NewReader(data), int64(len(data))))
		f.check(f.blobs.Promote(f.ctx, ref, hash))
		if i%2 == 0 {
			a := api.Asset{AssetId: assetID(hash), Sha256: hash, ByteSize: strconv.Itoa(len(data)), ContentType: "image/jpeg"}
			f.put(storage.Assets, a.AssetId, a)
			referenced[hash] = true
		} else {
			orphans[hash] = true
		}
	}
	done := make(chan error, 1)
	go func() {
		_, e := f.s.Reconcile(f.ctx)
		done <- e
	}()
	select {
	case e := <-done:
		f.check(e)
	case <-time.After(10 * time.Second):
		t.Fatal("start-up reconcile blocked: it opened locator contents")
	}
	for hash := range referenced {
		if _, e := f.blobs.StatBlob(f.ctx, hash); e != nil {
			t.Fatal("referenced blob removed")
		}
	}
	for hash := range orphans {
		if _, e := f.blobs.StatBlob(f.ctx, hash); e == nil {
			t.Fatal("unreferenced blob retained")
		}
	}
}
