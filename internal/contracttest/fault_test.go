package contracttest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	apitypes "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/internal/application"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/internal/storage"
	"ux-music-sidecar/server"
)

type interruptedRepository struct {
	repository.Repository
	armed    bool
	after    bool
	once     sync.Once
	captured repository.CommitRequest
	hit      bool
}

func (r *interruptedRepository) Commit(ctx context.Context, q repository.CommitRequest) (out repository.CommitResult, err error) {
	if !r.armed {
		return r.Repository.Commit(ctx, q)
	}
	interrupt := false
	r.once.Do(func() { interrupt = true; r.hit = true; r.captured = q })
	if !interrupt {
		return r.Repository.Commit(ctx, q)
	}
	if r.after {
		out, err = r.Repository.Commit(ctx, q)
		if err != nil {
			return out, err
		}
	}
	// The durable write may have happened, but no successful receipt reaches the caller.
	return out, errors.New("simulated interruption before response")
}
func TestCrashCommitParity(t *testing.T) {
	for _, tr := range transports {
		if !allows(t, tr, "updateSettings") {
			continue
		}
		for _, after := range []bool{false, true} {
			name := "beforeCommit"
			if after {
				name = "afterCommit"
			}
			t.Run(string(tr)+"/"+name, func(t *testing.T) {
				dir := t.TempDir()
				var decorated *interruptedRepository
				f := newFixture(t, server.APIRuntimeOptions{DataDir: dir, RepositoryDecorator: func(repo repository.Repository) repository.Repository {
					decorated = &interruptedRepository{Repository: repo, after: after}
					return decorated
				}})
				decorated.armed = true
				before := snapshot(t, f.repo)
				baselineSnapshot, err := f.repo.Snapshot(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				baselineLog, _ := baselineSnapshot.ChangeLog("0", 100)
				logBaseline := "0"
				if len(baselineLog) > 0 {
					logBaseline = baselineLog[len(baselineLog)-1].Sequence
				}
				if err := baselineSnapshot.Err(); err != nil {
					t.Fatal(err)
				}
				baselineSnapshot.Close()
				e := newEndpoint(t, f, tr)
				input := settingsInput("0")
				key := "crash-" + string(tr) + "-" + name
				failed := e.call(t, "updateSettings", key, input)
				requireCode(t, failed, "internal_error")
				if !decorated.hit {
					t.Fatal("commit interruption was not reached")
				}
				f.close()
				reopened := newFixture(t, server.APIRuntimeOptions{DataDir: dir})
				next := newEndpoint(t, reopened, tr)
				current := snapshot(t, reopened.repo)
				if current.revision-before.revision > 1 {
					t.Fatalf("crash added more than one revision: %d -> %d", before.revision, current.revision)
				}
				applied := current.revision == before.revision+1
				if applied != after {
					t.Errorf("commit application = %v, injected after = %v", applied, after)
				}
				snap, err := reopened.repo.Snapshot(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				if len(decorated.captured.Receipts) != 1 || len(decorated.captured.Entities) != 1 || len(decorated.captured.ChangeLog) != 1 {
					snap.Close()
					t.Fatal("settings commit must atomically contain entity, log and receipt")
				}
				receipt, hasReceipt := snap.Receipt(decorated.captured.Receipts[0].Key)
				entity, hasEntity := snap.Get(storage.Settings, storage.SingletonID)
				log, _ := snap.ChangeLog(logBaseline, 100)
				readErr := snap.Err()
				snap.Close()
				if readErr != nil {
					t.Fatal(readErr)
				}
				if hasReceipt != applied || hasEntity != applied || len(log) != int(current.revision-before.revision) {
					t.Fatalf("partial commit: entity=%v receipt=%v log=%d revision=%d", hasEntity, hasReceipt, len(log), current.revision)
				}
				if applied {
					requireSame(t, "durable entity", entity, decorated.captured.Entities[0].Value)
					requireSame(t, "durable receipt", receipt.Response, decorated.captured.Receipts[0].Response)
					if log[0].Collection != storage.Settings || log[0].ID != storage.SingletonID || !bytes.Equal(log[0].Value, entity) {
						t.Fatal("change log does not match entity")
					}
				} else {
					requireNoEffect(t, before, current)
				}
				replay := next.call(t, "updateSettings", key, input)
				requireCode(t, replay, "")
				var stored struct {
					Response json.RawMessage `json:"response"`
				}
				if err := json.Unmarshal(decorated.captured.Receipts[0].Response, &stored); err != nil {
					t.Fatal(err)
				}
				requireSame(t, "replayed receipt", normalise(t, resultDTO(t, replay.Result)), normalise(t, stored.Response))
				final := snapshot(t, reopened.repo)
				if final.revision != before.revision+1 {
					t.Errorf("replay revision = %d, want %d", final.revision, before.revision+1)
				}
				requireCollections(t, difference(t, before, final), 1, storage.Settings)
				if applied {
					requireNoEffect(t, current, final)
				}
				requireSame(t, "persisted settings", final.entities[storage.Settings][storage.SingletonID], decorated.captured.Entities[0].Value)
				committed, err := reopened.repo.Snapshot(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				finalReceipt, exists := committed.Receipt(decorated.captured.Receipts[0].Key)
				finalLog, _ := committed.ChangeLog(logBaseline, 100)
				readErr = committed.Err()
				committed.Close()
				if readErr != nil {
					t.Fatal(readErr)
				}
				if !exists || len(finalLog) != 1 {
					t.Fatal("replay did not persist exactly one receipt and change")
				}
				requireSame(t, "replay receipt persistence", finalReceipt.Response, decorated.captured.Receipts[0].Response)
				currentSettings := next.call(t, "getSettings", "current-"+key, []byte(`{}`))
				requireCode(t, currentSettings, "")
				requireSame(t, "current settings after replay", normalise(t, resultDTO(t, currentSettings.Result)), normalise(t, stored.Response))
				again := next.call(t, "updateSettings", key, input)
				requireSame(t, "second replay", canonicalResponse(t, again), canonicalResponse(t, replay))
				requireNoEffect(t, final, snapshot(t, reopened.repo))
				// Alter current state so a replay must return the historical receipt,
				// rather than merely reading settings and pretending to deduplicate.
				newer := next.call(t, "updateSettings", "newer-"+key, []byte(fmt.Sprintf(`{"body":{"expectedRevision":%q,"playback":{"defaultShuffle":{"kind":"set","value":false}}}}`, fmt.Sprint(final.revision))))
				requireCode(t, newer, "")
				newerState := snapshot(t, reopened.repo)
				historical := next.call(t, "updateSettings", key, input)
				requireCode(t, historical, "")
				requireSame(t, "historical receipt", normalise(t, resultDTO(t, historical.Result)), normalise(t, resultDTO(t, replay.Result)))
				requireNoEffect(t, newerState, snapshot(t, reopened.repo))
			})
		}
	}
}

type blockingDevice struct {
	application.DeviceService
	entered chan struct{}
	exited  chan struct{}
}

func (p blockingDevice) GetIdentity(ctx context.Context, _ application.Caller, _ apitypes.GetIdentityRequest) (apitypes.Identity, error) {
	close(p.entered)
	defer close(p.exited)
	<-ctx.Done()
	return apitypes.Identity{}, ctx.Err()
}
func TestCancellationParity(t *testing.T) {
	var baseline []byte
	for _, tr := range transports {
		t.Run(string(tr), func(t *testing.T) {
			port := blockingDevice{entered: make(chan struct{}), exited: make(chan struct{})}
			f := newFixture(t, server.APIRuntimeOptions{Ports: application.Deps{Device: port}})
			e := newEndpoint(t, f, tr)
			before := snapshot(t, f.repo)
			done := make(chan response, 1)
			const key = "cancel-in-flight"
			go func() { done <- e.call(t, "getIdentity", key, []byte(`{}`)) }()
			select {
			case <-port.entered:
			case <-time.After(waitLimit):
				t.Fatal("test port was not entered")
			}
			// Cancel the shared request context while retaining the HTTP connection to
			// observe its error envelope. A client disconnect cannot carry a response.
			switch tr {
			case bridge:
				if e.core.Cancel(e.next) != 0 {
					t.Fatal("native cancellation failed")
				}
			case wails:
				if !e.facade.CancelRequest(key) {
					t.Fatal("Wails cancellation failed")
				}
			default:
				principal := apicore.LocalPrincipal()
				if tr == lan {
					principal = devicePrincipal()
				}
				if !f.runtime.Dispatcher.Cancel(principal, key) {
					t.Fatal("HTTP request cancellation failed")
				}
			}
			var r response
			select {
			case r = <-done:
			case <-time.After(waitLimit):
				t.Fatal("cancelled request did not complete")
			}
			requireCode(t, r, "cancelled")
			select {
			case <-port.exited:
			case <-time.After(waitLimit):
				t.Fatal("cancelled port did not exit")
			}
			requireNoEffect(t, before, snapshot(t, f.repo))
			// cancelled has no HTTP status in the contract; HTTP uses 500 while native
			// completions carry the code directly. Compare the common error payload.
			if e.client != nil && r.Class != 5 {
				t.Errorf("HTTP cancellation class = %d", r.Class)
			}
			if e.client == nil && r.Class != 0 {
				t.Errorf("completion cancellation class = %d", r.Class)
			}
			raw := jsonBytes(t, r.Error)
			if baseline == nil {
				baseline = raw
			} else {
				requireSame(t, "cancelled error", raw, baseline)
			}
		})
	}
}
