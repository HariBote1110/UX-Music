package mtpservice

import (
	"context"
	"errors"
	"testing"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/pkg/mtp"
)

// The production composition lends the backend the legacy App's manager so
// the process holds one MTP session; only a self-created manager is owned
// (and therefore disposable) by the backend.
func TestProductionBackendManagerOwnership(t *testing.T) {
	own := NewProductionBackend(nil)
	if own.manager == nil || !own.ownsManager {
		t.Fatalf("nil manager: ownsManager=%v manager=%v", own.ownsManager, own.manager)
	}
	shared := mtp.NewManager()
	borrowed := NewProductionBackend(shared)
	if borrowed.manager != shared || borrowed.ownsManager {
		t.Fatalf("borrowed manager: ownsManager=%v same=%v", borrowed.ownsManager, borrowed.manager == shared)
	}
}

// Closing a borrowed backend drops only its logical handle: it must not
// dispose the owner's manager (Dispose on an idle manager is a no-op, so
// this pins the contract at the state level — opened cleared, no error).
func TestBorrowedBackendCloseKeepsOwnerSession(t *testing.T) {
	b := NewProductionBackend(mtp.NewManager())
	b.device = api.MtpDevice{DeviceId: "dev_borrowed"}
	b.opened = true
	if err := b.Close(context.Background(), "dev_borrowed"); err != nil {
		t.Fatalf("close borrowed: %v", err)
	}
	if b.opened {
		t.Fatal("close must clear the logical handle")
	}
}

// While the owner has ejected the device (reconnect suppressed), a borrowed
// backend must not resurrect the session: Devices reports the dependency as
// unavailable and Open reports disconnected, without touching the device.
func TestBorrowedBackendRespectsReconnectSuppression(t *testing.T) {
	manager := mtp.NewManager()
	state := &manager.ConnectionState
	state.Mu.Lock()
	state.ReconnectSuppressed = true
	state.Mu.Unlock()

	b := NewProductionBackend(manager)
	if _, err := b.Devices(context.Background()); err == nil {
		t.Fatal("Devices must fail while reconnection is suppressed")
	}
	b.device = api.MtpDevice{DeviceId: "dev_suppressed"}
	if err := b.Open(context.Background(), "dev_suppressed"); !errors.Is(err, ErrDisconnected) {
		t.Fatalf("Open error = %v, want ErrDisconnected", err)
	}
	if b.opened {
		t.Fatal("Open must not mark the backend opened while suppressed")
	}
}
