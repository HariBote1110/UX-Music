package pairingservice

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/storage"
)

// getFailingSecrets fails every Get with a fixed error, simulating a
// transient secret-store failure rather than an absent entry.
type getFailingSecrets struct {
	inner SecretStore
	err   error
}

func (w *getFailingSecrets) Put(ref string, data []byte) error { return w.inner.Put(ref, data) }
func (w *getFailingSecrets) Get(string) ([]byte, error)        { return nil, w.err }
func (w *getFailingSecrets) Delete(ref string) error           { return w.inner.Delete(ref) }

// TestTLSTransientSecretFailureKeepsIdentity covers F334: a secret-store
// failure that is neither an absent key nor an unusable entry must surface
// as an error instead of being mistaken for a missing key, which would
// replace the TLS key and invalidate every existing pairing.
func TestTLSTransientSecretFailureKeepsIdentity(t *testing.T) {
	f := newFixture(t)
	_, pin, e := f.s.TLSIdentity(ctx)
	if e != nil {
		t.Fatal(e)
	}
	f.s.options.Secrets = &getFailingSecrets{inner: f.secrets, err: errors.New("secret store unavailable")}
	if _, _, e := f.s.TLSIdentity(ctx); e == nil {
		t.Fatal("transient secret failure was treated as a missing key")
	}
	record := readRecord[api.TlsIdentityRecord](t, f.r, storage.TlsIdentity, storage.SingletonID)
	if record.SpkiFingerprint != pin || record.Generation != "1" {
		t.Fatalf("identity changed after a transient failure: %+v", record)
	}
	f.s.options.Secrets = f.secrets
	_, again, e := f.s.TLSIdentity(ctx)
	if e != nil || again != pin {
		t.Fatalf("identity did not recover with the same pin: %v %v", again, e)
	}
}

// TestFileSecretStoreRejectsSymlinkDirectory covers F332: the store
// directory itself must not be a symlink, or the constructor's Chmod would
// follow it and tighten an arbitrary directory.
func TestFileSecretStoreRejectsSymlinkDirectory(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "real")
	if e := os.Mkdir(target, 0700); e != nil {
		t.Fatal(e)
	}
	link := filepath.Join(base, "link")
	if e := os.Symlink(target, link); e != nil {
		t.Fatal(e)
	}
	if _, e := NewFileSecretStore(link); e == nil {
		t.Fatal("symlinked secret directory was accepted")
	}
	if _, e := NewFileSecretStore(target); e != nil {
		t.Fatalf("real secret directory rejected: %v", e)
	}
}
