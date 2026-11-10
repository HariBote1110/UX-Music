package pairingservice

import (
	"io"
	"os"
	"strings"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/storage"
)

// tlsRenewalWindow is the lead time before NotAfter at which the same key is
// re-certified (P4-T1 decision).
const tlsRenewalWindow = 30 * 24 * time.Hour

func TestTLSRenewalKeepsPin(t *testing.T) {
	f := newFixture(t)
	_, pin, e := f.s.TLSIdentity(ctx)
	if e != nil {
		t.Fatal(e)
	}
	record := readRecord[api.TlsIdentityRecord](t, f.r, storage.TlsIdentity, storage.SingletonID)

	// Still outside the 30-day window: no reissue.
	f.now.Store(record.NotAfter.Add(-tlsRenewalWindow - time.Hour).UnixNano())
	commits := len(f.r.commits)
	if _, p, e := f.s.TLSIdentity(ctx); e != nil || p != pin || len(f.r.commits) != commits {
		t.Fatal("certificate reissued outside the renewal window", p, e)
	}

	// Inside the window: reissued for the same key, so the pin is unchanged.
	f.now.Store(record.NotAfter.Add(-tlsRenewalWindow + time.Hour).UnixNano())
	cert, p, e := f.s.TLSIdentity(ctx)
	if e != nil || p != pin {
		t.Fatal("renewal changed pin", p, pin, e)
	}
	if len(f.r.commits) == commits || !cert.Leaf.NotAfter.After(f.clock()) {
		t.Fatal("certificate not reissued inside the renewal window")
	}
	renewed := readRecord[api.TlsIdentityRecord](t, f.r, storage.TlsIdentity, storage.SingletonID)
	if renewed.SpkiFingerprint != pin || renewed.PrivateKeyRef != record.PrivateKeyRef || renewed.Generation != record.Generation {
		t.Fatal("renewal rotated the key", renewed)
	}
	if _, p, e = f.s.TLSIdentity(ctx); e != nil || p != pin {
		t.Fatal("renewed identity not stable on reload", p, e)
	}
	verifyCommits(t, f)
}

func TestTLSExpiredCertificateRenewsWithSamePin(t *testing.T) {
	f := newFixture(t)
	_, pin, e := f.s.TLSIdentity(ctx)
	if e != nil {
		t.Fatal(e)
	}
	record := readRecord[api.TlsIdentityRecord](t, f.r, storage.TlsIdentity, storage.SingletonID)
	f.now.Store(record.NotAfter.Add(time.Hour).UnixNano())
	cert, p, e := f.s.TLSIdentity(ctx)
	if e != nil || p != pin || !cert.Leaf.NotAfter.After(f.clock()) {
		t.Fatal("expired certificate not renewed with the same pin", p, e)
	}
	verifyCommits(t, f)
}

func TestTLSMissingKeyReplacesPinAndLogs(t *testing.T) {
	f := newFixture(t)
	_, pin, e := f.s.TLSIdentity(ctx)
	if e != nil {
		t.Fatal(e)
	}
	record := readRecord[api.TlsIdentityRecord](t, f.r, storage.TlsIdentity, storage.SingletonID)
	f.secrets.Delete(record.PrivateKeyRef)

	stdout := captureStdout(t)
	_, p, e := f.s.TLSIdentity(ctx)
	if e != nil || p == pin {
		t.Fatal("missing key did not produce a new pin", p, e)
	}
	if out := stdout(); !strings.Contains(out, "[LAN] TLS key replaced; paired devices must pair again") {
		t.Fatalf("replacement notice missing, got %q", out)
	}
	next := readRecord[api.TlsIdentityRecord](t, f.r, storage.TlsIdentity, storage.SingletonID)
	if next.Generation != "2" {
		t.Fatal(next.Generation)
	}
	verifyCommits(t, f)
}

// captureStdout redirects os.Stdout until the returned function is called.
func captureStdout(t *testing.T) func() string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	var once bool
	var got string
	restore := func() string {
		if !once {
			once = true
			os.Stdout = old
			w.Close()
			got = <-done
			r.Close()
		}
		return got
	}
	t.Cleanup(func() { restore() })
	return restore
}
