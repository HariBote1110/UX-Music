package contracttest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"testing"
	"time"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/phase3adapters"
	"ux-music-sidecar/internal/repository"
	"ux-music-sidecar/server"
)

func TestPhase3TwoRuntimeRepositories(t *testing.T) {
	a := newFixture(t, server.APIRuntimeOptions{})
	repo, err := repository.Open(t.TempDir(), repository.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	b, err := server.NewAPIRuntime(context.Background(), server.APIRuntimeOptions{DataDir: t.TempDir(), Phase3: phase3TestOptions(phase3adapters.Options{Repository: repo})})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if a.runtime == b {
		t.Fatal("runtimes share identity")
	}
}

type scheduledClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *scheduledClock) read() time.Time         { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *scheduledClock) advance(d time.Duration) { c.mu.Lock(); c.now = c.now.Add(d); c.mu.Unlock() }

type scheduleTicker struct{ ch chan time.Time }

func (t *scheduleTicker) C() <-chan time.Time { return t.ch }
func (t *scheduleTicker) Stop()               {}
func TestPhase3UploadExpirySchedule(t *testing.T) {
	for _, tr := range transports {
		t.Run(string(tr), func(t *testing.T) {
			clock := &scheduledClock{now: fixedTime}
			tickers := map[time.Duration]*scheduleTicker{}
			f := newFixture(t, server.APIRuntimeOptions{Clock: clock.read, Phase3: phase3adapters.Options{NewTicker: func(d time.Duration) phase3adapters.Ticker {
				ticker := &scheduleTicker{ch: make(chan time.Time, 1)}
				tickers[d] = ticker
				return ticker
			}}})
			e := newEndpoint(t, f, tr)
			u := invoke[api.Upload](t, e, "createUpload", map[string]any{"body": api.UploadCreate{Purpose: "lyrics", ByteSize: "1", Sha256: hashByte('x'), ContentType: "text/plain"}})
			clock.advance(u.ExpiresAt.Sub(clock.read()) + time.Second)
			tickers[time.Minute].ch <- clock.read()
			waitFor(t, func() bool { return stored[api.UploadRecord](t, f, "uploads", u.UploadId).State == "expired" })
		})
	}
}

func hashByte(v byte) string { sum := sha256.Sum256([]byte{v}); return hex.EncodeToString(sum[:]) }
