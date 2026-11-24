package phase3adapters

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strconv"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/storage"
)

func errorCode(t *testing.T, err error) string {
	t.Helper()
	var a *apicore.APIError
	if !errors.As(err, &a) {
		t.Fatalf("error %v is not an APIError", err)
	}
	return a.Code
}

// TestStoreArtworkRejectsOversize covers F336: artwork larger than the
// 32 MiB load limit must be refused at store time instead of being
// persisted as bytes that can never be read back.
func TestStoreArtworkRejectsOversize(t *testing.T) {
	c := fixture(t)
	ctx := context.Background()
	b := bytes.Repeat([]byte{7}, maxArtworkBytes+1)
	id := "art_" + hashBytes(b)[:32]
	if err := c.storeArtwork(ctx, id, b); errorCode(t, err) != "invalid_request" {
		t.Fatalf("oversize artwork stored or wrong error: %v", err)
	}
	small := []byte("small artwork")
	smallID := "art_" + hashBytes(small)[:32]
	if err := c.storeArtwork(ctx, smallID, small); err != nil {
		t.Fatalf("ordinary artwork rejected: %v", err)
	}
}

// TestLoadArtworkVerifiesContentHash covers F337: served artwork bytes must
// hash to the content-addressed ID they are served under, and the asset
// record must name that same blob.
func TestLoadArtworkVerifiesContentHash(t *testing.T) {
	c := fixture(t)
	ctx := context.Background()
	b := []byte("artwork bytes under test")
	hash := hashBytes(b)
	id := "art_" + hash[:32]
	if err := c.storeArtwork(ctx, id, b); err != nil {
		t.Fatal(err)
	}
	put(t, c, storage.Assets, "ast_"+hash[:32], api.Asset{AssetId: "ast_" + hash[:32], Sha256: hash, ByteSize: strconv.Itoa(len(b)), ContentType: "image/png"})
	got, err := c.loadArtwork(ctx, id)
	if err != nil || !bytes.Equal(got, b) {
		t.Fatalf("loadArtwork=%v, %v", got, err)
	}
	// Bit-rot in the blob must not be served as the artwork.
	path, err := c.blobs.BlobPath(ctx, hash)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(path, 0600)
	if err = os.WriteFile(path, bytes.Repeat([]byte{9}, len(b)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = c.loadArtwork(ctx, id); err == nil {
		t.Fatal("corrupted blob was served as artwork")
	}
	// An asset record pointing at another blob must not be served either.
	other := []byte("someone else's artwork")
	otherHash := hashBytes(other)
	if err = c.storeArtwork(ctx, "art_"+otherHash[:32], other); err != nil {
		t.Fatal(err)
	}
	put(t, c, storage.Assets, "ast_"+hash[:32], api.Asset{AssetId: "ast_" + hash[:32], Sha256: otherHash, ByteSize: strconv.Itoa(len(other)), ContentType: "image/png"})
	if _, err = c.loadArtwork(ctx, id); err == nil {
		t.Fatal("asset pointing at a different blob was served")
	}
}

// TestStartReconcilePanicSurfaces covers F349: a panic in Reconcile must
// propagate as itself, not as a fatal unlock-of-unlocked-mutex from a
// deferred unlock spanning the interval where the lock is released.
func TestStartReconcilePanicSurfaces(t *testing.T) {
	c := &Composition{attached: true}
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("start did not panic on a nil downloads service")
		}
		if !c.mu.TryLock() {
			t.Fatal("lifecycle mutex left locked after the panic")
		}
		c.mu.Unlock()
	}()
	_ = c.start(context.Background(), nil)
}
